package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// projectScopeKBTestDDL is a trimmed knowledge_bases schema that carries the
// project_id column, enough to exercise ListKnowledgeBasesByProject's scope
// rules without pulling in the jsonb-typed columns AutoMigrate can't map.
const projectScopeKBTestDDL = `
CREATE TABLE knowledge_bases (
    id VARCHAR(36) PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    tenant_id INTEGER NOT NULL,
    type VARCHAR(32) NOT NULL DEFAULT 'document',
    is_temporary BOOLEAN NOT NULL DEFAULT 0,
    project_id VARCHAR(36) NULL DEFAULT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
`

func setupProjectScopeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(projectScopeKBTestDDL).Error)
	return db
}

func strPtr(s string) *string { return &s }

func TestListKnowledgeBasesByProject_Scope(t *testing.T) {
	db := setupProjectScopeDB(t)
	repo := NewKnowledgeBaseRepository(db)
	ctx := context.Background()

	// Insert with raw SQL so the trimmed schema (which omits most of the
	// KnowledgeBase columns) is enough; db.Create would emit every column.
	insert := func(id string, tenantID uint64, projectID *string, temporary bool) {
		var pid any
		if projectID != nil {
			pid = *projectID
		}
		require.NoError(t, db.Exec(
			`INSERT INTO knowledge_bases (id, name, tenant_id, is_temporary, project_id) VALUES (?, ?, ?, ?, ?)`,
			id, id, tenantID, temporary, pid,
		).Error)
	}
	// Tenant 7: one universal KB, one in p1, one in p2, plus a temporary KB.
	insert("kb-universal", 7, nil, false)
	insert("kb-p1", 7, strPtr("p1"), false)
	insert("kb-p2", 7, strPtr("p2"), false)
	insert("kb-temp", 7, nil, true)
	// Other tenant must never leak.
	insert("kb-other-tenant", 8, strPtr("p1"), false)

	ids := func(kbs []*types.KnowledgeBase) []string {
		out := make([]string, len(kbs))
		for i, kb := range kbs {
			out[i] = kb.ID
		}
		return out
	}

	// Universal scope: only the project_id IS NULL row, temporary excluded.
	got, err := repo.ListKnowledgeBasesByProject(ctx, 7, "", false)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"kb-universal"}, ids(got))

	// Project scope without universal: only p1's KB.
	got, err = repo.ListKnowledgeBasesByProject(ctx, 7, "p1", false)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"kb-p1"}, ids(got))

	// Project scope including universal: p1's KB plus the universal one.
	got, err = repo.ListKnowledgeBasesByProject(ctx, 7, "p1", true)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"kb-p1", "kb-universal"}, ids(got))

	// No cross-project or cross-tenant leakage.
	require.NotContains(t, ids(got), "kb-p2")
	require.NotContains(t, ids(got), "kb-other-tenant")
	require.NotContains(t, ids(got), "kb-temp")
}
