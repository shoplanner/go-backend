// Package structure wires the shopmap domain into a do injector.
package structure

import (
	"github.com/samber/do/v2"

	"go-backend/internal/backend/shopmap/api"
	"go-backend/internal/backend/shopmap/repo"
	"go-backend/internal/backend/shopmap/service"
)

// Register provides the shopmap repo, service and REST handlers.
func Register(i do.Injector) {
	repo.Register(i)
	service.Register(i)
	api.Register(i)
}
