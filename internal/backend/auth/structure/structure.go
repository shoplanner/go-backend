// Package structure wires the auth domain into a do injector.
package structure

import (
	"github.com/samber/do/v2"

	"go-backend/internal/backend/auth/api"
	"go-backend/internal/backend/auth/provider"
	"go-backend/internal/backend/auth/service"
)

// Register provides the JWT token provider, the auth service, the JWT middleware with the Protected group, and the
// /auth handler. Needs *ecdsa.PrivateKey, service.Options and api.Public from main.
func Register(i do.Injector) {
	provider.Register(i)
	service.Register(i)
	api.Register(i)
}
