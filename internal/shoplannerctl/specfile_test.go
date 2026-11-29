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
