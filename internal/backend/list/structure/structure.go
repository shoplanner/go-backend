// Package structure wires the list domain into a do injector.
package structure

import (
	"github.com/samber/do/v2"

	"go-backend/internal/backend/list/api"
	"go-backend/internal/backend/list/repo"
	"go-backend/internal/backend/list/service"
)

// Register provides the list repo, service and REST handlers.
func Register(i do.Injector) {
	repo.Register(i)
	service.Register(i)
	api.Register(i)
}
