package ctlauth_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rest-sh/restish/v2/auth"
	"github.com/stretchr/testify/require"

	"go-backend/internal/shoplannerctl/ctlauth"
)

var errNotFound = errors.New("not found")

type memStore struct {
	mu sync.Mutex
	m  map[string]auth.CachedToken
}

func newStore() *memStore { return &memStore{mu: sync.Mutex{}, m: map[string]auth.CachedToken{}} }

func (s *memStore) Get(key string) (*auth.CachedToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.m[key]
	if !ok {
		return nil, errNotFound
	}
	return &t, nil
}

func (s *memStore) Set(key string, token auth.CachedToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = token
	return nil
}

func (s *memStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}

func (s *memStore) DeletePrefix(string) error { return nil }

type prompter struct {
	prompts []string
	secrets []string
}

func (p *prompter) Prompt(s string) (string, error) {
	p.prompts = append(p.prompts, s)
	return "alice", nil
}

func (p *prompter) PromptSecret(s string) (string, error) {
	p.secrets = append(p.secrets, s)
	return "pw", nil
}

func jwtWithExp(exp time.Time, tag string) string {
	enc := base64.RawURLEncoding
	body, _ := json.Marshal(map[string]any{"exp": exp.Unix(), "tag": tag})
	return enc.EncodeToString([]byte(`{"alg":"ES256"}`)) + "." + enc.EncodeToString(body) + ".sig"
}

type fixture struct {
	srv           *httptest.Server
	loginHits     int
	refreshHits   int
	loginStatus   int
	refreshStatus int
	loginBody     map[string]string
	refreshBody   map[string]string
	access        string
	refresh       string
	store         *memStore
	pr            *prompter
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		loginStatus:   http.StatusOK,
		refreshStatus: http.StatusOK,
		access:        jwtWithExp(time.Now().Add(time.Hour), "new-access"),
		refresh:       jwtWithExp(time.Now().Add(24*time.Hour), "new-refresh"),
		store:         newStore(),
		pr:            &prompter{},
	}
	respond := func(w http.ResponseWriter, status int) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": f.access, "refresh_token": f.refresh, "type": "Bearer", "expires": 1, "user_id": "u",
		})
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		f.loginHits++
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &f.loginBody)
		respond(w, f.loginStatus)
	})
	mux.HandleFunc("/api/v1/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		f.refreshHits++
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &f.refreshBody)
		respond(w, f.refreshStatus)
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) base() string { return f.srv.URL + "/api/v1" }

func (f *fixture) ac(force bool, params map[string]string) auth.AuthContext {
	return auth.AuthContext{
		APIName: "shoplanner", ProfileName: "default", BaseURL: f.base(), CacheKey: "restish-own",
		Params: params, TokenStore: f.store, Prompter: f.pr, Stderr: io.Discard,
		HTTPClient: f.srv.Client(), Logger: nil, Force: force,
	}
}

func (f *fixture) seed(t *testing.T, accessExp, refreshExp time.Time) auth.CachedToken {
	t.Helper()
	tok := auth.CachedToken{
		AccessToken:  jwtWithExp(accessExp, "old-access"),
		RefreshToken: jwtWithExp(refreshExp, "old-refresh"),
		TokenType:    "Bearer",
		Expiry:       accessExp,
	}
	require.NoError(t, f.store.Set(ctlauth.CacheKey(f.base()), tok))
	return tok
}

func authenticate(t *testing.T, f *fixture, ac auth.AuthContext) (*http.Request, error) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, f.base()+"/lists", nil)
	require.NoError(t, err)
	return req, ctlauth.New().Authenticate(context.Background(), req, ac)
}

func TestAuthenticate_NoCache_LogsIn(t *testing.T) {
	f := newFixture(t)
	req, err := authenticate(t, f, f.ac(false, nil))
	require.NoError(t, err)
	require.Equal(t, 1, f.loginHits)
	require.Equal(t, 0, f.refreshHits)
	require.Equal(t, []string{"password"}, f.pr.secrets)
	require.Equal(t, "Bearer "+f.access, req.Header.Get("Auth"))
	require.Equal(t, "alice", f.loginBody["login"])
	require.Equal(t, "pw", f.loginBody["password"])
	require.Equal(t, "shoplannerctl", f.loginBody["device_id"])
	got, err := f.store.Get(ctlauth.CacheKey(f.base()))
	require.NoError(t, err)
	require.Equal(t, f.access, got.AccessToken)
	require.Equal(t, f.refresh, got.RefreshToken)
	require.Equal(t, "Bearer", got.TokenType)
	require.False(t, got.Expiry.IsZero())
}

func TestAuthenticate_FreshCache_NoNetwork(t *testing.T) {
	f := newFixture(t)
	tok := f.seed(t, time.Now().Add(time.Hour), time.Now().Add(24*time.Hour))
	req, err := authenticate(t, f, f.ac(false, nil))
	require.NoError(t, err)
	require.Equal(t, 0, f.loginHits+f.refreshHits)
	require.Empty(t, f.pr.prompts)
	require.Empty(t, f.pr.secrets)
	require.Equal(t, "Bearer "+tok.AccessToken, req.Header.Get("Auth"))
}

func TestAuthenticate_ExpiredAccess_Refreshes(t *testing.T) {
	f := newFixture(t)
	old := f.seed(t, time.Now().Add(-time.Minute), time.Now().Add(24*time.Hour))
	req, err := authenticate(t, f, f.ac(false, nil))
	require.NoError(t, err)
	require.Equal(t, 1, f.refreshHits)
	require.Equal(t, 0, f.loginHits)
	require.Empty(t, f.pr.prompts)
	require.Empty(t, f.pr.secrets)
	require.Equal(t, old.RefreshToken, f.refreshBody["refresh_token"])
	require.Equal(t, "Bearer "+f.access, req.Header.Get("Auth"))
	got, err := f.store.Get(ctlauth.CacheKey(f.base()))
	require.NoError(t, err)
	require.Equal(t, f.access, got.AccessToken)
}

func TestAuthenticate_RefreshRejected_FallsBackToLogin(t *testing.T) {
	f := newFixture(t)
	f.seed(t, time.Now().Add(-time.Minute), time.Now().Add(24*time.Hour))
	f.refreshStatus = http.StatusUnauthorized
	req, err := authenticate(t, f, f.ac(false, nil))
	require.NoError(t, err)
	require.Equal(t, 1, f.refreshHits)
	require.Equal(t, 1, f.loginHits)
	require.Equal(t, "Bearer "+f.access, req.Header.Get("Auth"))
}

func TestAuthenticate_Force_IgnoresCachedAccess(t *testing.T) {
	f := newFixture(t)
	f.seed(t, time.Now().Add(time.Hour), time.Now().Add(24*time.Hour))
	req, err := authenticate(t, f, f.ac(true, nil))
	require.NoError(t, err)
	require.Equal(t, 1, f.refreshHits)
	require.Equal(t, 0, f.loginHits)
	require.Equal(t, "Bearer "+f.access, req.Header.Get("Auth"))
}

func TestAuthenticate_LoginRejected_ReturnsError(t *testing.T) {
	f := newFixture(t)
	f.loginStatus = http.StatusUnauthorized
	_, err := authenticate(t, f, f.ac(false, nil))
	require.ErrorIs(t, err, ctlauth.ErrLoginRejected)
	require.Empty(t, f.store.m)
}

func TestAuthenticate_LoginFromParams_NotPrompted(t *testing.T) {
	f := newFixture(t)
	_, err := authenticate(t, f, f.ac(false, map[string]string{"login": "bob"}))
	require.NoError(t, err)
	require.Empty(t, f.pr.prompts)
	require.Equal(t, "bob", f.loginBody["login"])
}

func TestParametersAndCacheKey(t *testing.T) {
	params := ctlauth.New().Parameters()
	require.Len(t, params, 2)
	require.Equal(t, "login", params[0].Name)
	require.False(t, params[0].Required)
	require.Equal(t, "password", params[1].Name)
	require.True(t, params[1].Secret)
	require.Equal(t, "shoplannerctl|http://x/api/v1", ctlauth.CacheKey("http://x/api/v1/"))
}
