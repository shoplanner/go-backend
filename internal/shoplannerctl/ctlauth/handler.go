// Package ctlauth is the restish auth handler of shoplannerctl: it logs in against the
// shoplanner API, refreshes tokens and keeps them in restish's token cache.
package ctlauth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rest-sh/restish/v2/auth"
)

const (
	// HandlerName is the name the handler is registered under in restish.
	HandlerName = "shoplanner"

	deviceID   = "shoplannerctl"
	skewMargin = 30 * time.Second
	authHeader = "Auth"
	tokenType  = "Bearer"

	// Prompt labels carry their own separator: restish's prompter prints a label verbatim.
	loginPrompt    = "login: "
	passwordPrompt = "password: "
)

var (
	// ErrLoginRejected is returned when the server refuses the credentials.
	ErrLoginRejected = errors.New("login rejected by server")
	// ErrMalformedToken is returned when a token is not a JWT with an exp claim.
	ErrMalformedToken = errors.New("malformed token")
	// ErrUnexpectedStatus is returned when the auth endpoints answer with an unexpected status.
	ErrUnexpectedStatus = errors.New("unexpected response status")
	// ErrNoPrompter is returned when credentials are needed but cannot be asked for.
	ErrNoPrompter = errors.New("credentials required but no prompter available")
)

// Handler implements auth.Handler and auth.ForceCapable.
type Handler struct {
	now  func() time.Time
	skew time.Duration
}

// New returns a Handler using the wall clock.
func New() *Handler {
	return &Handler{now: time.Now, skew: skewMargin}
}

// CacheKey is the token cache key for a base URL. The handler uses it instead of
// auth.AuthContext.CacheKey so other commands can find the token.
func CacheKey(baseURL string) string {
	return "shoplannerctl|" + strings.TrimRight(baseURL, "/")
}

// Parameters lists the profile parameters: the login may be preconfigured. The password is deliberately
// absent: restish's configure flow asks for every declared parameter and stores it in its config file,
// while the password is always prompted for and never stored.
func (h *Handler) Parameters() []auth.Param {
	return []auth.Param{
		{Name: "login", Description: "account login (prompted if absent)", Required: false, Secret: false},
	}
}

// SupportsForce marks the handler as able to bypass cached access tokens on retry.
func (h *Handler) SupportsForce() {}

// Authenticate sets the Auth header on the request.
func (h *Handler) Authenticate(ctx context.Context, req *http.Request, ac auth.AuthContext) error {
	token, err := h.Token(ctx, ac)
	if err != nil {
		return err
	}

	req.Header.Set(authHeader, tokenType+" "+token)

	return nil
}

// Token returns a usable access token: cached, refreshed or freshly logged in.
func (h *Handler) Token(ctx context.Context, ac auth.AuthContext) (string, error) {
	key := CacheKey(ac.BaseURL)

	cached, err := ac.TokenStore.Get(key)
	if err != nil {
		cached = nil
	}

	if cached != nil && !ac.Force && h.fresh(cached.AccessToken) {
		return cached.AccessToken, nil
	}

	if cached != nil && cached.RefreshToken != "" && h.fresh(cached.RefreshToken) {
		resp, err := h.post(ctx, ac, "/auth/refresh", map[string]string{"refresh_token": cached.RefreshToken})

		switch {
		case err == nil:
			return h.store(ac, key, resp)
		// Only a server that answered and refused the refresh token is a reason to ask for the password.
		// A transport failure or a cancelled context would fail the login the same way, after a pointless
		// prompt.
		case !errors.Is(err, ErrLoginRejected) && !errors.Is(err, ErrUnexpectedStatus):
			return "", fmt.Errorf("refresh: %w", err)
		}
	}

	resp, err := h.login(ctx, ac)
	if err != nil {
		return "", err
	}

	return h.store(ac, key, resp)
}

func (h *Handler) fresh(token string) bool {
	exp, err := expiry(token)

	return err == nil && exp.After(h.now().Add(h.skew))
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func (h *Handler) store(ac auth.AuthContext, key string, resp tokenResponse) (string, error) {
	exp, err := expiry(resp.AccessToken)
	if err != nil {
		return "", fmt.Errorf("access token from server: %w", err)
	}

	err = ac.TokenStore.Set(key, auth.CachedToken{
		AccessToken:  resp.AccessToken,
		TokenType:    tokenType,
		RefreshToken: resp.RefreshToken,
		Expiry:       exp,
	})
	if err != nil {
		return "", fmt.Errorf("cache token: %w", err)
	}

	return resp.AccessToken, nil
}

func (h *Handler) login(ctx context.Context, ac auth.AuthContext) (tokenResponse, error) {
	if ac.Prompter == nil {
		return tokenResponse{}, ErrNoPrompter
	}

	login := ac.Params["login"]
	if login == "" {
		var err error

		login, err = ac.Prompter.Prompt(loginPrompt)
		if err != nil {
			return tokenResponse{}, fmt.Errorf("prompt login: %w", err)
		}
	}

	password, err := ac.Prompter.PromptSecret(passwordPrompt)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("prompt password: %w", err)
	}

	resp, err := h.post(ctx, ac, "/auth/login", map[string]string{
		"login": login, "password": password, "device_id": deviceID,
	})
	if err != nil {
		return tokenResponse{}, fmt.Errorf("login: %w", err)
	}

	return resp, nil
}

func (h *Handler) post(ctx context.Context, ac auth.AuthContext, path string, body any) (tokenResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("encode request: %w", err)
	}

	url := strings.TrimRight(ac.BaseURL, "/") + path

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return tokenResponse{}, fmt.Errorf("build request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")

	client := ac.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}

	res, err := client.Do(req)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("post %s: %w", url, err)
	}

	defer func() { _ = res.Body.Close() }()

	switch {
	case res.StatusCode == http.StatusOK:
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return tokenResponse{}, fmt.Errorf("%w: %s answered %s", ErrLoginRejected, path, res.Status)
	default:
		return tokenResponse{}, fmt.Errorf("%w: %s answered %s", ErrUnexpectedStatus, path, res.Status)
	}

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("read response: %w", err)
	}

	var out tokenResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return tokenResponse{}, fmt.Errorf("decode response: %w", err)
	}

	return out, nil
}
