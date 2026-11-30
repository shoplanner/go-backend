// Package structure wires the user domain into a do injector.
package structure

import (
	"github.com/samber/do/v2"

	"go-backend/internal/backend/user/api"
	"go-backend/internal/backend/user/repo"
	"go-backend/internal/backend/user/service"
	"go-backend/pkg/hashing"
)

// Register provides the user repo, service (with its password hasher) and /user handler.
func Register(i do.Injector) {
	do.ProvideValue[service.HashMaster](i, hashing.HashMaster{})
	repo.Register(i)
	service.Register(i)
	api.Register(i)
}
