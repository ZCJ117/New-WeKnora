package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newUniversalDocTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.UniversalDocBatch{},
		&types.UniversalDocBatchItem{},
		&types.UniversalDocBinding{},
		&types.Knowledge{},
	))
	return db
}

func TestUniversalDocRepository_BatchAndItemsRoundTrip(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	b := &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}
	require.NoError(t, repo.CreateBatch(ctx, b))
	require.NoError(t, repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "b1", KnowledgeID: "k1", TenantID: 7},
		{BatchID: "b1", KnowledgeID: "k2", TenantID: 7},
	}))

	got, err := repo.GetBatchByIDAndTenant(ctx, "b1", 7)
	require.NoError(t, err)
	assert.Equal(t, "a.md", got.DisplayName)

	items, err := repo.ListBatchItems(ctx, "b1")
	require.NoError(t, err)
	assert.Len(t, items, 2)
}

func TestUniversalDocRepository_ReplaceBindingsDedupesAndReplaces(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	require.NoError(t, repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))
	require.NoError(t, repo.ReplaceBindings(ctx, 7, "b1", []string{"kb1", "kb2"}))
	require.NoError(t, repo.ReplaceBindings(ctx, 7, "b1", []string{"kb2", "kb3"}))

	bindings, err := repo.ListBindingsByBatch(ctx, "b1")
	require.NoError(t, err)
	ids := make([]string, 0, len(bindings))
	for _, bd := range bindings {
		ids = append(ids, bd.TargetKBID)
	}
	assert.ElementsMatch(t, []string{"kb2", "kb3"}, ids)
}

func TestUniversalDocRepository_ListKnowledgeIDsByFolderPrefix(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	rows := []*types.Knowledge{
		{ID: "k1", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "batchA/sub"},
		{ID: "k2", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "batchA"},
		{ID: "k3", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "batchAB"},
		{ID: "k4", TenantID: 7, KnowledgeBaseID: "other", FolderPath: "batchA/sub"},
	}
	require.NoError(t, db.Create(&rows).Error)

	ids, err := repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, "ukb", "batchA")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"k1", "k2"}, ids)

	// An empty prefix must never mean "all docs in the KB".
	ids, err = repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, "ukb", "")
	require.NoError(t, err)
	assert.Empty(t, ids)
}
