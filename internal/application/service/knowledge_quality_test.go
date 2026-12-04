package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupQualitySvcDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL, status VARCHAR(16) DEFAULT 'unknown', score INTEGER DEFAULT 0,
    doc_type VARCHAR(32) DEFAULT '', doc_type_source VARCHAR(16) DEFAULT '', error_count INTEGER DEFAULT 0,
    warning_count INTEGER DEFAULT 0, issues TEXT DEFAULT '[]', snapshot TEXT DEFAULT '{}',
    snapshot_version INTEGER DEFAULT 1, ruleset_version INTEGER DEFAULT 1, checked_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE TABLE IF NOT EXISTS knowledges (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, knowledge_base_id VARCHAR(36) NOT NULL,
    type VARCHAR(50) DEFAULT '', title VARCHAR(255) DEFAULT '', source VARCHAR(2048) DEFAULT '',
    custom_metadata TEXT, profile TEXT, quality_status VARCHAR(16) DEFAULT '', quality_checked_at DATETIME,
    parse_status VARCHAR(50) DEFAULT 'completed',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
CREATE TABLE IF NOT EXISTS knowledge_bases (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) DEFAULT '',
    type VARCHAR(32) DEFAULT 'document', quality_config TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
`).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestQualityServiceEvaluateFromSnapshot(t *testing.T) {
	db := setupQualitySvcDB(t)
	kid, kbid := uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, '配置单点登录')`, kid, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	// Seed a snapshot directly.
	require.NoError(t, qualityRepo.UpsertSnapshot(context.Background(), 1, kid, kbid,
		&types.Outline{HeadingCount: 1, Headings: []types.Heading{{Level: 1, Text: "目标", Line: 1}}, CharCount: 300}, 1))

	svc := NewKnowledgeQualityService(repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db), qualityRepo, nil, nil)
	err := svc.evaluate(context.Background(), 1, kid, kbid, 0)
	require.NoError(t, err)

	got, err := qualityRepo.GetByKnowledgeID(context.Background(), kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.NotEqual(t, types.QualityStatusUnknown, got.Status, "评估后应有确定状态")
	assert.NotEmpty(t, got.DocType)
	assert.WithinDuration(t, time.Now(), got.CheckedAt, time.Minute)
}

func TestQualityServiceNoSnapshotWritesUnknown(t *testing.T) {
	db := setupQualitySvcDB(t)
	kid, kbid := uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, 'doc')`, kid, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	svc := NewKnowledgeQualityService(repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db), qualityRepo, nil, nil)
	require.NoError(t, svc.evaluate(context.Background(), 1, kid, kbid, 0))

	got, err := qualityRepo.GetByKnowledgeID(context.Background(), kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, types.QualityStatusUnknown, got.Status)
}
