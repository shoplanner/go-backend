//go:build unix

package main_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/rest-sh/restish/v2/auth"
	"github.com/stretchr/testify/require"

	"go-backend/internal/shoplannerctl/ctlauth"
)

// binary is shoplannerctl built once by TestMain. The tests run it as a subprocess, exactly as a user would,
// so they cover main's wiring of restish: the default config, the credential binding and the exit codes.
var binary string

func TestMain(m *testing.M) {
	os.Exit(buildAndRun(m))
}

func buildAndRun(m *testing.M) int {
	dir, err := os.MkdirTemp("", "shoplannerctl-test-")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		return 1
	}
	defer os.RemoveAll(dir)

	binary = filepath.Join(dir, "shoplannerctl")

	build := exec.Command("go", "build", "-o", binary, ".")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr

	if err := build.Run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "build shoplannerctl:", err)

		return 1
	}

	return m.Run()
}

type request struct {
	Method, Path, Auth, Body string
}

// server is a stand-in for the backend that records every request it gets. Requests without a route
// answer 404.
type server struct {
	*httptest.Server

	mu       sync.Mutex
	requests []request
}

func newServer(t *testing.T, routes map[string]http.HandlerFunc) *server {
	t.Helper()

	s := &server{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))

		s.mu.Lock()
		s.requests = append(s.requests, request{
			Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Auth"), Body: string(body),
		})
		s.mu.Unlock()

		if route, ok := routes[r.Method+" "+r.URL.Path]; ok {
			route(w, r)

			return
		}

		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)

	return s
}

func (s *server) got() []request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]request(nil), s.requests...)
}

func (s *server) apiRoot() string { return s.URL + "/api/v1" }

func jsonRoute(body any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
}

func jwt(exp time.Time, tag string) string {
	enc := base64.RawURLEncoding
	payload, _ := json.Marshal(map[string]any{"exp": exp.Unix(), "tag": tag})

	return enc.EncodeToString([]byte(`{"alg":"ES256","typ":"JWT"}`)) + "." + enc.EncodeToString(payload) + ".sig"
}

// env is one isolated shoplannerctl installation: its own restish config dir (holding the token cache)
// and cache dir, and a HOME that is not the real one.
type env struct {
	configDir, cacheDir, home string
}

func newEnv(t *testing.T) env {
	t.Helper()

	root := t.TempDir()
	e := env{
		configDir: filepath.Join(root, "config"),
		cacheDir:  filepath.Join(root, "cache"),
		home:      filepath.Join(root, "home"),
	}

	for _, d := range []string{e.configDir, e.cacheDir, e.home} {
		require.NoError(t, os.MkdirAll(d, 0o700))
	}

	return e
}

// seed stores a token pair the way the ctlauth handler does: in restish's token cache file, as resolved by
// restish itself for this RSH_CONFIG_DIR, under the key of the resolved API root.
func (e env) seed(t *testing.T, apiRoot string, token auth.CachedToken) {
	t.Helper()

	t.Setenv("RSH_CONFIG_DIR", e.configDir)
	path := auth.DefaultTokenCachePath()
	require.Equal(t, e.configDir, filepath.Dir(path), "token cache outside the test config dir")
	require.NoError(t, auth.NewTokenCache(path).Set(ctlauth.CacheKey(apiRoot), token))
}

type result struct {
	code           int
	stdout, stderr string
}

// run executes shoplannerctl with stdin on /dev/null and in a new session, so it has no controlling terminal
// and any attempt to prompt fails instead of waiting on the developer's terminal.
func (e env) run(t *testing.T, shoplannerURL string, args ...string) result {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	devNull, err := os.Open(os.DevNull)
	require.NoError(t, err)
	defer devNull.Close()

	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Stdin = devNull
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = append(cleanEnviron(),
		"SHOPLANNER_URL="+shoplannerURL,
		"RSH_CONFIG_DIR="+e.configDir,
		"RSH_CACHE_DIR="+e.cacheDir,
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_CACHE_HOME="+filepath.Join(e.home, ".cache"),
		"NO_COLOR=1",
	)

	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err = cmd.Run()
	require.NoError(t, ctx.Err(), "shoplannerctl timed out; stderr:\n%s", stderr.String())

	code := 0

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else {
		require.NoError(t, err)
	}

	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// cleanEnviron is the test's environment minus everything that could point shoplannerctl at a real server,
// a real config or a real token cache.
func cleanEnviron() []string {
	var out []string

	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "SHOPLANNER_URL" || name == "HOME" || strings.HasPrefix(name, "RSH_") ||
			strings.HasPrefix(name, "XDG_") {
			continue
		}

		out = append(out, kv)
	}

	return out
}

// baseForms are the two accepted forms of SHOPLANNER_URL: with and without the /api/v1 prefix. Both must put
// /api/v1 into every request exactly once, and both resolve to the same API root and so the same cache key.
var baseForms = []struct {
	name string
	url  func(s *server) string
}{
	{name: "with prefix", url: (*server).apiRoot},
	{name: "without prefix", url: func(s *server) string { return s.URL }},
}

func TestUserRegister_NoAuthNoPrompt(t *testing.T) {
	user := map[string]any{"id": "3f1c7a52-6a8e-4c5e-9d55-2b9f0f1e8a10", "login": "bob", "role": "user"}

	for _, form := range baseForms {
		t.Run(form.name, func(t *testing.T) {
			srv := newServer(t, map[string]http.HandlerFunc{"POST /api/v1/user/register": jsonRoute(user)})

			res := newEnv(t).run(t, form.url(srv), "user-register", "login: bob, password: pw")
			require.Equal(t, 0, res.code, "stderr:\n%s", res.stderr)
			require.NotContains(t, res.stderr, "login", "prompted for credentials")
			require.Contains(t, res.stdout, "bob")

			require.Equal(t, []request{{
				Method: http.MethodPost,
				Path:   "/api/v1/user/register",
				Auth:   "",
				Body:   `{"login":"bob","password":"pw"}`,
			}}, normalizeBodies(t, srv.got()))
		})
	}
}

func TestProductListGet_SendsCachedToken(t *testing.T) {
	for _, form := range baseForms {
		t.Run(form.name, func(t *testing.T) {
			srv := newServer(t, map[string]http.HandlerFunc{"GET /api/v1/lists": jsonRoute([]any{})})
			e := newEnv(t)
			access := jwt(time.Now().Add(time.Hour), "access")
			e.seed(t, srv.apiRoot(), auth.CachedToken{
				AccessToken:  access,
				TokenType:    "Bearer",
				RefreshToken: jwt(time.Now().Add(24*time.Hour), "refresh"),
				Expiry:       time.Now().Add(time.Hour),
			})

			res := e.run(t, form.url(srv), "product-list-get")
			require.Equal(t, 0, res.code, "stderr:\n%s", res.stderr)

			require.Equal(t, []request{{
				Method: http.MethodGet, Path: "/api/v1/lists", Auth: "Bearer " + access, Body: "",
			}}, srv.got())
		})
	}
}

// TestProductListGet_RefreshesUnderAPIRoot covers the auth handler's own requests: with an expired access
// token it must refresh at <api root>/auth/refresh, also when SHOPLANNER_URL lacks /api/v1.
func TestProductListGet_RefreshesUnderAPIRoot(t *testing.T) {
	fresh := jwt(time.Now().Add(time.Hour), "fresh-access")
	refresh := jwt(time.Now().Add(24*time.Hour), "refresh")

	for _, form := range baseForms {
		t.Run(form.name, func(t *testing.T) {
			srv := newServer(t, map[string]http.HandlerFunc{
				"POST /api/v1/auth/refresh": jsonRoute(map[string]any{
					"access_token": fresh, "refresh_token": refresh, "type": "Bearer", "expires": 3600,
				}),
				"GET /api/v1/lists": jsonRoute([]any{}),
			})
			e := newEnv(t)
			e.seed(t, srv.apiRoot(), auth.CachedToken{
				AccessToken:  jwt(time.Now().Add(-time.Minute), "expired-access"),
				TokenType:    "Bearer",
				RefreshToken: refresh,
				Expiry:       time.Now().Add(-time.Minute),
			})

			res := e.run(t, form.url(srv), "product-list-get")
			require.Equal(t, 0, res.code, "stderr:\n%s", res.stderr)

			require.Equal(t, []request{
				{
					Method: http.MethodPost, Path: "/api/v1/auth/refresh", Auth: "",
					Body: `{"refresh_token":"` + refresh + `"}`,
				},
				{Method: http.MethodGet, Path: "/api/v1/lists", Auth: "Bearer " + fresh, Body: ""},
			}, normalizeBodies(t, srv.got()))
		})
	}
}

func TestStatusExitCode_NotFoundIsFour(t *testing.T) {
	srv := newServer(t, nil)
	e := newEnv(t)
	access := jwt(time.Now().Add(time.Hour), "access")
	e.seed(t, srv.apiRoot(), auth.CachedToken{
		AccessToken: access, TokenType: "Bearer", RefreshToken: "", Expiry: time.Now().Add(time.Hour),
	})

	res := e.run(t, srv.URL, "product-list-get")

	// restish maps 4xx to 4 (output.StatusToExitCode); 1 would mean the status was lost on the way out.
	require.Equal(t, 4, res.code, "stdout:\n%s\nstderr:\n%s", res.stdout, res.stderr)
	require.Equal(t, []request{{
		Method: http.MethodGet, Path: "/api/v1/lists", Auth: "Bearer " + access, Body: "",
	}}, srv.got())
}

// TestWatch_DialsUnderAPIRoot covers watch's URL: the WebSocket is at <api root>/lists/{id}/ws, also when
// SHOPLANNER_URL lacks /api/v1. The server sends one event and closes, which watch reports as an error.
func TestWatch_DialsUnderAPIRoot(t *testing.T) {
	const listID = "8d0c2f4e-1b7a-4f39-a6c1-5e2d9b0a7f13"

	upgrader := websocket.Upgrader{}

	for _, form := range baseForms {
		t.Run(form.name, func(t *testing.T) {
			srv := newServer(t, map[string]http.HandlerFunc{
				"GET /api/v1/lists/" + listID + "/ws": func(w http.ResponseWriter, r *http.Request) {
					conn, err := upgrader.Upgrade(w, r, nil)
					if err != nil {
						return
					}
					defer conn.Close()

					_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"full"}`))
					_ = conn.WriteMessage(websocket.CloseMessage,
						websocket.FormatCloseMessage(websocket.CloseGoingAway, "bye"))
				},
			})
			e := newEnv(t)
			access := jwt(time.Now().Add(time.Hour), "access")
			e.seed(t, srv.apiRoot(), auth.CachedToken{
				AccessToken: access, TokenType: "Bearer", RefreshToken: "", Expiry: time.Now().Add(time.Hour),
			})

			res := e.run(t, form.url(srv), "watch", listID)
			require.Equal(t, 1, res.code, "stderr:\n%s", res.stderr)
			require.Equal(t, `{"type":"full"}`+"\n", res.stdout)
			require.Contains(t, res.stderr, "server closed the event stream")

			got := srv.got()
			require.Len(t, got, 1, "requests: %+v", got)
			require.Equal(t, "/api/v1/lists/"+listID+"/ws", got[0].Path)
			require.Equal(t, "Bearer "+access, got[0].Auth)
		})
	}
}

// normalizeBodies re-encodes JSON bodies so they compare independently of key order and spacing.
func normalizeBodies(t *testing.T, reqs []request) []request {
	t.Helper()

	for i, r := range reqs {
		if r.Body == "" {
			continue
		}

		var v any
		require.NoError(t, json.Unmarshal([]byte(r.Body), &v), "body %q", r.Body)
		b, err := json.Marshal(v)
		require.NoError(t, err)
		reqs[i].Body = string(b)
	}

	return reqs
}
