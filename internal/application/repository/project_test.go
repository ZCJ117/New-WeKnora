package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newProjectTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE projects (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL,
		description TEXT, color VARCHAR(32), created_by VARCHAR(36),
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)`).Error)
	return db
}

func TestProjectRepositoryCRUD(t *testing.T) {
	db := newProjectTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := &types.Project{ID: "p1", TenantID: 7, Name: "Alpha"}
	require.NoError(t, repo.CreateProject(ctx, p))

	got, err := repo.GetProjectByIDAndTenant(ctx, "p1", 7)
	require.NoError(t, err)
	require.Equal(t, "Alpha", got.Name)

	// wrong tenant → not found
	_, err = repo.GetProjectByIDAndTenant(ctx, "p1", 8)
	require.ErrorIs(t, err, ErrProjectNotFound)

	// list
	list, err := repo.ListProjectsByTenant(ctx, 7)
	require.NoError(t, err)
	require.Len(t, list, 1)

	// name exists (exclude none)
	exists, err := repo.NameExists(ctx, 7, "Alpha", "")
	require.NoError(t, err)
	require.True(t, exists)
	// exclude self → false
	exists, err = repo.NameExists(ctx, 7, "Alpha", "p1")
	require.NoError(t, err)
	require.False(t, exists)

	// soft delete
	require.NoError(t, repo.DeleteProject(ctx, "p1"))
	_, err = repo.GetProjectByIDAndTenant(ctx, "p1", 7)
	require.ErrorIs(t, err, ErrProjectNotFound)
}
