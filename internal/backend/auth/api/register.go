package api

import (
	"github.com/gin-gonic/gin"
	"github.com/rs/zerolog"
	"github.com/samber/do/v2"

	"go-backend/internal/backend/auth/service"
)

// Public is the /api/v1 group: routes mounted on it are reachable without a token. main provides it.
type Public struct{ *gin.RouterGroup }

// Protected is /api/v1 behind JWTMiddleware. It is a subgroup rather than a Use() on Public, so whether a route
// is authenticated depends on which group it is mounted on, not on when do happens to build its handler.
type Protected struct{ *gin.RouterGroup }

// Register provides the JWT middleware, the Protected group and the /auth handler. Building the handler mounts
// its routes.
func Register(i do.Injector) {
	do.Provide(i, func(i do.Injector) (*JWTMiddleware, error) {
		return NewAuthMiddleware(do.MustInvoke[zerolog.Logger](i), do.MustInvoke[*service.Service](i)), nil
	})
	do.Provide(i, func(i do.Injector) (Protected, error) {
		public := do.MustInvoke[Public](i)
		middleware := do.MustInvoke[*JWTMiddleware](i)

		return Protected{RouterGroup: public.Group("", middleware.Middleware())}, nil
	})
	do.Provide(i, func(i do.Injector) (*Handler, error) {
		return RegisterREST(
			do.MustInvoke[Public](i).RouterGroup,
			do.MustInvoke[*service.Service](i),
			do.MustInvoke[*JWTMiddleware](i),
		), nil
	})
}
