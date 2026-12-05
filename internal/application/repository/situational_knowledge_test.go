package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const sksTestDDL = `
CREATE TABLE IF NOT EXISTS situational_knowledge_sessions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    turn_count INTEGER NOT NULL DEFAULT 0,
    max_turns INTEGER NOT NULL DEFAULT 5,
    messages TEXT NOT NULL DEFAULT '[]',
    generated_knowledge_id VARCHAR(36),
    created_by INTEGER,
    error_message TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
`

func setupSKSTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(sksTestDDL).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestSKSRepoCreateAndGet(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{
		ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1",
		Status: types.SKSStatusActive, MaxTurns: types.SKSDefaultMaxTurns,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, s.SetMessages([]types.SessionMessage{{Role: "assistant", Content: "q1", Kind: types.SKSKindQuestion, Turn: 1}}))
	require.NoError(t, repo.Create(ctx, s))

	got, err := repo.GetByID(ctx, 1, s.ID)
	require.NoError(t, err)
	require.Equal(t, s.ID, got.ID)
	msgs, err := got.GetMessages()
	require.NoError(t, err)
	require.Len(t, msgs, 1)
}

func TestSKSRepoGetLatestSkipsDeleted(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	old := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusCancelled, MaxTurns: 5, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, old))
	require.NoError(t, repo.SoftDelete(ctx, 1, old.ID))

	got, err := repo.GetLatestByKnowledgeID(ctx, 1, "k1")
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestSKSRepoUpdate(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusActive, MaxTurns: 5, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, s))
	s.Status = types.SKSStatusCompleted
	s.TurnCount = 3
	require.NoError(t, repo.Update(ctx, s))

	got, err := repo.GetByID(ctx, 1, s.ID)
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusCompleted, got.Status)
	require.Equal(t, 3, got.TurnCount)
}

func TestSKSRepoClaimForExtractionIsExclusive(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusCompleted, MaxTurns: 5, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, s))

	lease := 6 * time.Minute
	claimed, err := repo.ClaimForExtraction(ctx, 1, s.ID, lease)
	require.NoError(t, err)
	require.True(t, claimed, "first claim on a finalizable session must win")

	// A fresh extracting claim blocks a second caller.
	claimed, err = repo.ClaimForExtraction(ctx, 1, s.ID, lease)
	require.NoError(t, err)
	require.False(t, claimed, "second claim while extracting must lose")

	got, err := repo.GetByID(ctx, 1, s.ID)
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusExtracting, got.Status)
}

func TestSKSRepoClaimForExtractionStealsStale(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusExtracting, MaxTurns: 5, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, s))
	// Backdate updated_at far beyond any lease.
	require.NoError(t, db.Model(&types.SituationalKnowledgeSession{}).
		Where("id = ?", s.ID).
		Update("updated_at", time.Now().Add(-time.Hour)).Error)

	claimed, err := repo.ClaimForExtraction(ctx, 1, s.ID, 6*time.Minute)
	require.NoError(t, err)
	require.True(t, claimed, "a stale extracting claim must be recoverable")
}

func TestSKSRepoClaimForExtractionRefusesGenerated(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusCompleted, MaxTurns: 5, GeneratedKnowledgeID: "gen-1", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, s))

	claimed, err := repo.ClaimForExtraction(ctx, 1, s.ID, 6*time.Minute)
	require.NoError(t, err)
	require.False(t, claimed, "a session that already generated must not be re-claimed")
}
