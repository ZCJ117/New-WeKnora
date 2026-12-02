package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// ProjectRepository persists project entities.
type ProjectRepository interface {
	CreateProject(ctx context.Context, p *types.Project) error
	GetProjectByID(ctx context.Context, id string) (*types.Project, error)
	GetProjectByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.Project, error)
	ListProjectsByTenant(ctx context.Context, tenantID uint64) ([]*types.Project, error)
	UpdateProject(ctx context.Context, p *types.Project) error
	DeleteProject(ctx context.Context, id string) error
	NameExists(ctx context.Context, tenantID uint64, name, excludeID string) (bool, error)
}
