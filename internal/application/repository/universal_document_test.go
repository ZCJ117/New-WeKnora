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

func TestUniversalDocRepository_ListKnowledgeIDsByFolderPrefix_Boundary(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	rows := []*types.Knowledge{
		{ID: "inside", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "bd/a.md"},
		{ID: "root", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "bd"},
		{ID: "sibling", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "bdx/a.md"},
		// LIKE metacharacters in the prefix must not be treated as wildcards.
		{ID: "underscore-inside", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "b_d/x.md"},
		{ID: "underscore-sibling", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "bXd/x.md"},
	}
	require.NoError(t, db.Create(&rows).Error)

	ids, err := repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, "ukb", "bd")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"inside", "root"}, ids, "prefix bd must not match bdx/")

	ids, err = repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, "ukb", "b_d")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"underscore-inside"}, ids, "underscore in prefix must be literal, not a wildcard")
}

// TestUniversalDocRepository_ListBatchesByKnowledge_FolderRootBoundary pins that
// folder-batch membership is determined by the batch ID being the FIRST path
// segment of FolderPath ("<batchID>/..."). A row under a root sharing a prefix
// ("bdx/...") must not resolve to batch "bd".
func TestUniversalDocRepository_ListBatchesByKnowledge_FolderRootBoundary(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	require.NoError(t, repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bd", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder, DisplayName: "folder",
	}))

	// Matching: file under the folder root.
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k-in", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "bd/a.md",
	}).Error)
	batches, err := repo.ListBatchesByKnowledge(ctx, 7, "k-in", "bd")
	require.NoError(t, err)
	require.Len(t, batches, 1)
	assert.Equal(t, "bd", batches[0].ID)

	// Also matching: the folder root itself (exact id).
	batches, err = repo.ListBatchesByKnowledge(ctx, 7, "k-root", "bd")
	require.NoError(t, err)
	require.Len(t, batches, 1)
	assert.Equal(t, "bd", batches[0].ID)

	// Near-miss: folderRoot "bdx" must NOT resolve to batch "bd".
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k-out", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "bdx/a.md",
	}).Error)
	batches, err = repo.ListBatchesByKnowledge(ctx, 7, "k-out", "bdx")
	require.NoError(t, err)
	assert.Empty(t, batches, "a bdx/ row must not match batch bd")
}
