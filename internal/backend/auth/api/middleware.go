package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"

	"go-backend/internal/backend/auth"
	"go-backend/internal/backend/auth/service"
	"go-backend/internal/backend/user"
	"go-backend/pkg/api/rest/rerr"
	"go-backend/pkg/id"
)

const (
	userRoleKey = "userRole"
	userIDKey   = "userId"
	deviceIDKey = "deviceId"

	authHeader = "Auth"
)

type JWTMiddleware struct {
	rerr.BaseHandler

	auth *service.Service
	log  zerolog.Logger
}

func NewAuthMiddleware(log zerolog.Logger, auth *service.Service) *JWTMiddleware {
	return &JWTMiddleware{
		BaseHandler: rerr.NewBaseHandler(log),
		auth:        auth,
		log:         log.With().Str("component", "auth middleware").Logger(),
	}
}

func (m *JWTMiddleware) Middleware() func(*gin.Context) {
	return func(c *gin.Context) {
		header := c.GetHeader(authHeader)

		rawToken, cut := strings.CutPrefix(header, "Bearer ")
		if !cut {
			c.String(http.StatusUnauthorized, "only 'Bearer' tokens accepted")
			c.Abort()
			return
		}

		token, err := m.auth.IsAccessTokenValid(c, auth.EncodedAccessToken(rawToken))
		if err != nil {
			// Expired, malformed and foreign-key tokens all mean "authenticate again": clients
			// retry with fresh credentials only on 401.
			m.log.Error().
				Str("method", c.Request.Method).
				Str("uri", c.Request.RequestURI).
				Err(err).
				Msg("access token rejected")
			c.String(http.StatusUnauthorized, "unauthorized")
			c.Abort()

			return
		}

		c.Set(userIDKey, token.UserID)
		c.Set(userRoleKey, token.Role)
		c.Set(deviceIDKey, token.DeviceID)
	}
}

func NewRoleMiddleware(targetRole user.Role) func(*gin.Context) {
	return func(c *gin.Context) {
		role, casted := c.Value(userRoleKey).(user.Role)
		if !role.IsValid() || !casted {
			c.String(http.StatusForbidden, "forbidden")
			c.Abort()
			return
		}

		if role > targetRole {
			c.String(http.StatusForbidden, "forbidden")
			c.Abort()
			return
		}

		c.Next()
	}
}

func GetUserID(c context.Context) id.ID[user.User] {
	userID, _ := c.Value(userIDKey).(id.ID[user.User])
	return userID
}

func GetDeviceID(c context.Context) auth.DeviceID {
	deviceID, _ := c.Value(deviceIDKey).(auth.DeviceID)
	return deviceID
}
