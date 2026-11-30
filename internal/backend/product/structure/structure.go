// Package structure wires the product domain into a do injector.
package structure

import (
	"github.com/samber/do/v2"

	"go-backend/internal/backend/product/api"
	"go-backend/internal/backend/product/repo"
	"go-backend/internal/backend/product/service"
)

// Register provides the product repo, service and REST handlers.
func Register(i do.Injector) {
	repo.Register(i)
	service.Register(i)
	api.Register(i)
}
