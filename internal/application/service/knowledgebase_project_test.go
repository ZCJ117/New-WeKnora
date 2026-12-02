package service

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
)

func TestValidateProjectBinding(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE projects (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL,
		description TEXT, color VARCHAR(32), created_by VARCHAR(36),
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO projects (id, tenant_id, name) VALUES ('p1', 7, 'A')`).Error)

	svc := &knowledgeBaseService{projectRepo: repository.NewProjectRepository(db)}
	ctx := context.Background()

	// nil → ok
	require.NoError(t, svc.validateProjectBinding(ctx, 7, nil))
	// own tenant project → ok
	pid := "p1"
	require.NoError(t, svc.validateProjectBinding(ctx, 7, &pid))
	// wrong tenant → error
	require.Error(t, svc.validateProjectBinding(ctx, 8, &pid))
	// unknown project → error
	unknown := "nope"
	require.Error(t, svc.validateProjectBinding(ctx, 7, &unknown))
}
