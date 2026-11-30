// Package structure wires the favorite domain into a do injector.
package structure

import (
	"github.com/samber/do/v2"

	"go-backend/internal/backend/favorite/api"
	"go-backend/internal/backend/favorite/repo"
	"go-backend/internal/backend/favorite/service"
)

// Register provides the favorite repo, service and REST handlers.
func Register(i do.Injector) {
	repo.Register(i)
	service.Register(i)
	api.Register(i)
}
