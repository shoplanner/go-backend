package api_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"go-backend/internal/backend/auth"
	"go-backend/internal/backend/auth/api"
	"go-backend/internal/backend/auth/provider"
	"go-backend/internal/backend/auth/service"
	"go-backend/internal/backend/user"
	"go-backend/pkg/id"
)

type stubUsers struct {
	validateErr error
}

func (s stubUsers) ValidatePassword(_ context.Context, _ user.Login, _ string) (user.User, error) {
	return user.User{}, s.validateErr
}

func (s stubUsers) GetByID(_ context.Context, _ id.ID[user.User]) (user.User, error) {
	return user.User{}, nil
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	return key
}

func newRouter(t *testing.T, key *ecdsa.PrivateKey, users stubUsers) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	log := zerolog.Nop()
	svc := service.New(log, users, provider.NewJWT(key), service.Options{
		AccessTokenExpires:  time.Hour,
		RefreshTokenExpires: time.Hour,
	})
	middle := api.NewAuthMiddleware(log, svc)

	router := gin.New()
	group := router.Group("/api/v1")
	api.RegisterREST(group, svc, middle)
	group.GET("/ping", middle.Middleware(), func(c *gin.Context) { c.Status(http.StatusOK) })
	group.GET("/admin", middle.Middleware(), api.NewRoleMiddleware(user.RoleAdmin),
		func(c *gin.Context) { c.Status(http.StatusOK) })

	return router
}

func accessToken(t *testing.T, key *ecdsa.PrivateKey, role user.Role, expires time.Time) string {
	t.Helper()

	token, err := provider.NewJWT(key).EncodeAccessToken(context.Background(), auth.AccessTokenOptions{
		TokenID: auth.TokenID[auth.AccessToken]{
			ID:       id.NewID[auth.AccessToken](),
			UserID:   id.NewID[user.User](),
			DeviceID: "dev",
		},
		Role:     role,
		Expires:  expires,
		IssuedAt: time.Now().Add(-2 * time.Hour),
	})
	require.NoError(t, err)

	return string(token)
}

func refreshToken(t *testing.T, key *ecdsa.PrivateKey, expires time.Time) string {
	t.Helper()

	token, err := provider.NewJWT(key).EncodeRefreshToken(context.Background(), auth.RefreshTokenOptions{
		TokenID: auth.TokenID[auth.RefreshToken]{
			ID:       id.NewID[auth.RefreshToken](),
			UserID:   id.NewID[user.User](),
			DeviceID: "dev",
		},
		Expires:  expires,
		IssuedAt: time.Now().Add(-2 * time.Hour),
	})
	require.NoError(t, err)

	return string(token)
}

func do(router *gin.Engine, method, path, header, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	if header != "" {
		req.Header.Set("Auth", header)
	}

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func TestMiddleware_ExpiredToken_Returns401(t *testing.T) {
	key := newKey(t)
	router := newRouter(t, key, stubUsers{})

	token := accessToken(t, key, user.RoleAdmin, time.Now().Add(-time.Minute))

	require.Equal(t, http.StatusUnauthorized, do(router, http.MethodGet, "/api/v1/ping", "Bearer "+token, "").Code)
}

func TestMiddleware_ForeignKeyToken_Returns401(t *testing.T) {
	router := newRouter(t, newKey(t), stubUsers{})

	token := accessToken(t, newKey(t), user.RoleAdmin, time.Now().Add(time.Hour))

	require.Equal(t, http.StatusUnauthorized, do(router, http.MethodGet, "/api/v1/ping", "Bearer "+token, "").Code)
}

func TestMiddleware_MissingBearer_Returns401(t *testing.T) {
	router := newRouter(t, newKey(t), stubUsers{})

	require.Equal(t, http.StatusUnauthorized, do(router, http.MethodGet, "/api/v1/ping", "abc", "").Code)
}

func TestMiddleware_ValidToken_Passes(t *testing.T) {
	key := newKey(t)
	router := newRouter(t, key, stubUsers{})

	token := accessToken(t, key, user.RoleAdmin, time.Now().Add(time.Hour))

	require.Equal(t, http.StatusOK, do(router, http.MethodGet, "/api/v1/ping", "Bearer "+token, "").Code)
}

func TestRoleMiddleware_InsufficientRole_Returns403(t *testing.T) {
	key := newKey(t)
	router := newRouter(t, key, stubUsers{})

	token := accessToken(t, key, user.RoleUser, time.Now().Add(time.Hour))

	require.Equal(t, http.StatusForbidden, do(router, http.MethodGet, "/api/v1/admin", "Bearer "+token, "").Code)
}
