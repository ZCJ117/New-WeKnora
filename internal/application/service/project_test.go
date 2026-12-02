package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newProjectServiceTest(t *testing.T) (interfacesProjectService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE projects (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL,
		description TEXT, color VARCHAR(32), created_by VARCHAR(36),
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE knowledge_bases (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, project_id VARCHAR(36) DEFAULT NULL)`).Error)
	svc := NewProjectService(repository.NewProjectRepository(db), db)
	return svc, db
}

// helper alias to avoid importing interfaces in test signatures
type interfacesProjectService = interface {
	CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error)
	GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error)
	ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error)
	UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error)
	DeleteProject(ctx context.Context, id string, tenantID uint64) error
}

func TestProjectServiceCRUDAndDeleteFallback(t *testing.T) {
	svc, db := newProjectServiceTest(t)
	ctx := context.Background()

	p, err := svc.CreateProject(ctx, 7, "user-1", "Alpha", "desc", "#fff")
	require.NoError(t, err)
	require.Equal(t, "Alpha", p.Name)

	// duplicate name → error
	_, err = svc.CreateProject(ctx, 7, "user-1", "Alpha", "", "")
	require.Error(t, err)

	// cross-tenant get → error
	_, err = svc.GetProject(ctx, p.ID, 8)
	require.Error(t, err)

	// attach a KB to the project
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, project_id) VALUES ('kb-1', 7, ?)`, p.ID).Error)

	// delete → KB falls back to NULL
	require.NoError(t, svc.DeleteProject(ctx, p.ID, 7))
	var pid *string
	require.NoError(t, db.Raw(`SELECT project_id FROM knowledge_bases WHERE id='kb-1'`).Scan(&pid).Error)
	require.Nil(t, pid)

	// project gone
	_, err = svc.GetProject(ctx, p.ID, 7)
	require.Error(t, err)
}
