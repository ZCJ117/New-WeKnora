package database

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSQLiteKnowledgeUploaderBackfill exercises 000058: rows created before
// per-file attribution existed (uploader_id = '') recover their uploader from
// the knowledge.created audit trail, mirroring uploaderIDFromContext's
// synthetic-principal exclusion and tenant scoping.
func TestSQLiteKnowledgeUploaderBackfill(t *testing.T) {
	repoRoot := sqliteRepoRoot(t)
	chdirAndRestore(t, copySQLiteMigrationsThrough(t, repoRoot, 57))
	dbPath := filepath.Join(t.TempDir(), "uploader.db")
	opts := MigrationOptions{SQLiteDBPath: dbPath}
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	db := openSQLiteDB(t, dbPath)

	insertKnowledge := func(id string, tenantID int, uploader string) {
		_, err := db.Exec(`INSERT INTO knowledges
			(id, tenant_id, knowledge_base_id, type, title, source, uploader_id)
			VALUES (?, ?, 'kb1', 'file', ?, ?, ?)`, id, tenantID, id, id, uploader)
		require.NoError(t, err)
	}
	insertAudit := func(tenantID int, actor, targetID string) {
		_, err := db.Exec(`INSERT INTO audit_logs
			(tenant_id, actor_user_id, action, target_type, target_id)
			VALUES (?, ?, 'knowledge.created', 'knowledge', ?)`, tenantID, actor, targetID)
		require.NoError(t, err)
	}

	insertKnowledge("k-legacy", 7, "")
	insertAudit(7, "user-1", "k-legacy")
	insertKnowledge("k-synthetic", 7, "")
	insertAudit(7, "system-7", "k-synthetic")
	insertKnowledge("k-unlogged", 7, "")
	insertKnowledge("k-other-tenant", 7, "")
	insertAudit(8, "user-other", "k-other-tenant")
	insertKnowledge("k-already-set", 7, "user-3")
	insertAudit(7, "user-1", "k-already-set")

	chdirAndRestore(t, repoRoot)
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))

	uploader := func(id string) string {
		var got string
		require.NoError(t, db.QueryRow(
			"SELECT uploader_id FROM knowledges WHERE id = ?", id).Scan(&got))
		return got
	}

	assert.Equal(t, "user-1", uploader("k-legacy"))
	assert.Empty(t, uploader("k-synthetic"), "synthetic principals are not real uploaders")
	assert.Empty(t, uploader("k-unlogged"), "no audit actor means no recoverable uploader")
	assert.Empty(t, uploader("k-other-tenant"), "audit actors never cross tenant boundaries")
	assert.Equal(t, "user-3", uploader("k-already-set"), "recorded uploaders stay authoritative")
}
