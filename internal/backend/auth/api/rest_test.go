package api_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"go-backend/pkg/myerr"
)

func refreshBody(t *testing.T, token string) string {
	t.Helper()

	body, err := json.Marshal(map[string]string{"refresh_token": token})
	require.NoError(t, err)

	return string(body)
}

func TestRefresh_ExpiredToken_Returns401(t *testing.T) {
	key := newKey(t)
	router := newRouter(t, key, stubUsers{})

	token := refreshToken(t, key, time.Now().Add(-time.Minute))

	require.Equal(t, http.StatusUnauthorized,
		do(router, http.MethodPost, "/api/v1/auth/refresh", "", refreshBody(t, token)).Code)
}

func TestRefresh_ForeignToken_Returns401(t *testing.T) {
	router := newRouter(t, newKey(t), stubUsers{})

	token := refreshToken(t, newKey(t), time.Now().Add(time.Hour))

	require.Equal(t, http.StatusUnauthorized,
		do(router, http.MethodPost, "/api/v1/auth/refresh", "", refreshBody(t, token)).Code)
}

func TestLogin_BadCredentials_Returns401(t *testing.T) {
	router := newRouter(t, newKey(t), stubUsers{validateErr: myerr.ErrForbidden})

	rec := do(router, http.MethodPost, "/api/v1/auth/login", "", `{"login":"a","password":"b","device_id":"d"}`)

	require.Equal(t, http.StatusUnauthorized, rec.Code)
}
