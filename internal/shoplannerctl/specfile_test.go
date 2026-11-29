package shoplannerctl_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go-backend/internal/shoplannerctl"
)

func TestMaterializeSpec_WritesOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	spec := []byte(`{"openapi":"3.0.3"}`)

	path, err := shoplannerctl.MaterializeSpec(dir, spec)
	require.NoError(t, err)
	require.Equal(t, filepath.Join(dir, "openapi3.json"), path)

	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	require.NoError(t, os.Chtimes(path, past, past))

	again, err := shoplannerctl.MaterializeSpec(dir, spec)
	require.NoError(t, err)
	require.Equal(t, path, again)

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, info.ModTime().Equal(past), "file rewritten: mtime %v, want %v", info.ModTime(), past)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, spec, got)
}

func TestMaterializeSpec_RewritesOnChange(t *testing.T) {
	dir := t.TempDir()

	path, err := shoplannerctl.MaterializeSpec(dir, []byte(`{"v":1}`))
	require.NoError(t, err)

	again, err := shoplannerctl.MaterializeSpec(dir, []byte(`{"v":2}`))
	require.NoError(t, err)
	require.Equal(t, path, again)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.JSONEq(t, `{"v":2}`, string(got))
}

func TestBaseURL(t *testing.T) {
	t.Setenv("SHOPLANNER_URL", "")
	require.Equal(t, shoplannerctl.DefaultBaseURL, shoplannerctl.BaseURL())
	require.Equal(t, "http://localhost:3000/api/v1", shoplannerctl.DefaultBaseURL)

	t.Setenv("SHOPLANNER_URL", "https://example.test/api/v1/")
	require.Equal(t, "https://example.test/api/v1", shoplannerctl.BaseURL())
}

func TestResolveBaseURL(t *testing.T) {
	spec := []byte(`{"openapi":"3.0.3","servers":[{"url":"/api/v1"}]}`)

	cases := []struct {
		name, raw, want string
	}{
		{name: "no path", raw: "http://host:3000", want: "http://host:3000/api/v1"},
		{name: "root path", raw: "http://host:3000/", want: "http://host:3000/api/v1"},
		{name: "api root", raw: "http://host:3000/api/v1", want: "http://host:3000/api/v1"},
		{name: "api root, trailing slash", raw: "https://host/api/v1/", want: "https://host/api/v1"},
		{name: "own path kept", raw: "https://host/proxy", want: "https://host/proxy"},
		{name: "own path, trailing slash", raw: "https://host/proxy/", want: "https://host/proxy"},
		{name: "surrounding space", raw: " http://host:3000 ", want: "http://host:3000/api/v1"},
		{name: "default", raw: shoplannerctl.DefaultBaseURL, want: "http://localhost:3000/api/v1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := shoplannerctl.ResolveBaseURL(tc.raw, spec)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestResolveBaseURL_ServerPathFromSpec(t *testing.T) {
	got, err := shoplannerctl.ResolveBaseURL("http://host",
		[]byte(`{"servers":[{"url":"https://elsewhere.test/api/v2/"},{"url":"/api/v1"}]}`))
	require.NoError(t, err)
	require.Equal(t, "http://host/api/v2", got)

	// A server at the root means there is no prefix to add.
	got, err = shoplannerctl.ResolveBaseURL("http://host/", []byte(`{"servers":[{"url":"/"}]}`))
	require.NoError(t, err)
	require.Equal(t, "http://host", got)
}

func TestResolveBaseURL_Errors(t *testing.T) {
	spec := []byte(`{"servers":[{"url":"/api/v1"}]}`)

	for _, raw := range []string{"", "localhost:3000", "/api/v1", "http://"} {
		_, err := shoplannerctl.ResolveBaseURL(raw, spec)
		require.ErrorIs(t, err, shoplannerctl.ErrInvalidBaseURL, "raw %q", raw)
	}

	for _, bad := range []string{`{}`, `{"servers":[]}`, `{"servers":[{"url":""}]}`} {
		_, err := shoplannerctl.ResolveBaseURL("http://host", []byte(bad))
		require.ErrorIs(t, err, shoplannerctl.ErrNoSpecServer, "spec %s", bad)
	}

	_, err := shoplannerctl.ResolveBaseURL("http://host", []byte(`not json`))
	require.Error(t, err)
}
