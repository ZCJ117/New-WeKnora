package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const qualityTestDDL = `
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'unknown',
    score INTEGER NOT NULL DEFAULT 0,
    doc_type VARCHAR(32) NOT NULL DEFAULT '',
    doc_type_source VARCHAR(16) NOT NULL DEFAULT '',
    error_count INTEGER NOT NULL DEFAULT 0,
    warning_count INTEGER NOT NULL DEFAULT 0,
    issues TEXT NOT NULL DEFAULT '[]',
    snapshot TEXT NOT NULL DEFAULT '{}',
    snapshot_version INTEGER NOT NULL DEFAULT 1,
    ruleset_version INTEGER NOT NULL DEFAULT 1,
    checked_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE TABLE IF NOT EXISTS knowledges (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    type VARCHAR(50) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    source VARCHAR(2048) NOT NULL DEFAULT '',
    quality_status VARCHAR(16) NOT NULL DEFAULT '',
    quality_checked_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
`

func setupQualityTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(qualityTestDDL).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func seedKnowledge(t *testing.T, db *gorm.DB, id, kbID string) {
	t.Helper()
	require.NoError(t, db.Exec(
		`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, source) VALUES (?, 1, ?, 'document', 'doc', 'manual')`,
		id, kbID,
	).Error)
}

func TestQualityRepoUpsertSnapshotThenReport(t *testing.T) {
	db := setupQualityTestDB(t)
	repo := NewKnowledgeQualityRepository(db)
	ctx := context.Background()
	kid, kbid := uuid.New().String(), uuid.New().String()
	seedKnowledge(t, db, kid, kbid)

	outline := &types.Outline{HeadingCount: 1, Headings: []types.Heading{{Level: 1, Text: "标题", Line: 1}}}
	require.NoError(t, repo.UpsertSnapshot(ctx, 1, kid, kbid, outline, 1))

	got, err := repo.GetByKnowledgeID(ctx, kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, types.QualityStatusUnknown, got.Status)
	require.NotNil(t, got.Snapshot)
	assert.Equal(t, 1, got.Snapshot.HeadingCount)

	report := &types.KnowledgeQualityReport{
		TenantID: 1, KnowledgeID: kid, KnowledgeBaseID: kbid,
		Status: types.QualityStatusFail, Score: 70, DocType: types.QualityDocTypeHowTo,
		DocTypeSource: types.QualityDocTypeSourceModel, ErrorCount: 1,
		Issues:    types.IssueList{{Code: "structure.missing_section", Severity: types.QualitySeverityError}},
		CheckedAt: time.Now(), RulesetVersion: 1,
	}
	require.NoError(t, repo.UpsertReport(ctx, report))

	got, err = repo.GetByKnowledgeID(ctx, kid)
	require.NoError(t, err)
	assert.Equal(t, types.QualityStatusFail, got.Status)
	assert.Equal(t, 1, got.ErrorCount)
	require.Len(t, got.Issues, 1)
	require.NotNil(t, got.Snapshot)
	assert.Equal(t, 1, got.Snapshot.HeadingCount)

	var qs string
	require.NoError(t, db.Raw(`SELECT quality_status FROM knowledges WHERE id = ?`, kid).Scan(&qs).Error)
	assert.Equal(t, types.QualityStatusFail, qs, "UpsertReport must mirror status onto knowledges")
}

func TestQualityRepoListByKBOrderedCheckedAtDesc(t *testing.T) {
	db := setupQualityTestDB(t)
	repo := NewKnowledgeQualityRepository(db)
	ctx := context.Background()
	kbid := uuid.New().String()

	base := time.Now().Add(-time.Hour)
	checkedAts := []time.Time{base, base.Add(10 * time.Minute), base.Add(20 * time.Minute)}
	for _, at := range checkedAts {
		kid := uuid.New().String()
		seedKnowledge(t, db, kid, kbid)
		require.NoError(t, repo.UpsertReport(ctx, &types.KnowledgeQualityReport{
			TenantID: 1, KnowledgeID: kid, KnowledgeBaseID: kbid,
			Status: types.QualityStatusPass, CheckedAt: at,
		}))
	}

	rows, err := repo.ListByKB(ctx, kbid, types.QualityReportFilter{})
	require.NoError(t, err)
	require.Len(t, rows, 3)
	assert.True(t, rows[0].CheckedAt.After(rows[1].CheckedAt) || rows[0].CheckedAt.Equal(rows[1].CheckedAt))
	assert.True(t, rows[1].CheckedAt.After(rows[2].CheckedAt) || rows[1].CheckedAt.Equal(rows[2].CheckedAt))
	assert.Equal(t, checkedAts[2].UTC().Truncate(time.Second), rows[0].CheckedAt.UTC().Truncate(time.Second))
	assert.Equal(t, checkedAts[0].UTC().Truncate(time.Second), rows[2].CheckedAt.UTC().Truncate(time.Second))
}

func TestQualityRepoCountByStatus(t *testing.T) {
	db := setupQualityTestDB(t)
	repo := NewKnowledgeQualityRepository(db)
	ctx := context.Background()
	kbid := uuid.New().String()
	for _, status := range []string{types.QualityStatusPass, types.QualityStatusPass, types.QualityStatusFail} {
		kid := uuid.New().String()
		seedKnowledge(t, db, kid, kbid)
		require.NoError(t, repo.UpsertReport(ctx, &types.KnowledgeQualityReport{
			TenantID: 1, KnowledgeID: kid, KnowledgeBaseID: kbid, Status: status, CheckedAt: time.Now(),
		}))
	}
	counts, err := repo.CountByStatus(ctx, kbid)
	require.NoError(t, err)
	assert.Equal(t, 2, counts[types.QualityStatusPass])
	assert.Equal(t, 1, counts[types.QualityStatusFail])
}
