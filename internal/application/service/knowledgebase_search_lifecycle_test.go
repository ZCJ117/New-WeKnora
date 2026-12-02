package service

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestProcessSearchResultsExcludesNonActiveLifecycle proves the whole recall
// path end to end: knowledge rows are loaded from the database, and a document
// that is historical or read-time-expired is dropped before it can take a
// result slot. This is the "检索区分新旧" guarantee the unit test on
// lifecycleAllowFilter alone cannot show.
func TestProcessSearchResultsExcludesNonActiveLifecycle(t *testing.T) {
	svc, db := newKnowledgeSharedAccessService(t, nil)
	require.NoError(t, db.AutoMigrate(&types.Chunk{}))
	search := &knowledgeBaseService{kgRepo: svc.repo, chunkRepo: repository.NewChunkRepository(db)}

	past := time.Now().Add(-time.Hour)
	seedKnowledge(t, db, &types.Knowledge{
		ID: "doc-active", TenantID: 1, KnowledgeBaseID: "kb", Type: "file",
		ParseStatus: types.ParseStatusCompleted, LifecycleStatus: types.LifecycleStatusActive,
	})
	seedKnowledge(t, db, &types.Knowledge{
		ID: "doc-historical", TenantID: 1, KnowledgeBaseID: "kb", Type: "file",
		ParseStatus: types.ParseStatusCompleted, LifecycleStatus: types.LifecycleStatusHistorical,
	})
	seedKnowledge(t, db, &types.Knowledge{
		ID: "doc-expired", TenantID: 1, KnowledgeBaseID: "kb", Type: "file",
		ParseStatus: types.ParseStatusCompleted, LifecycleStatus: types.LifecycleStatusActive,
		ValidTo: &past, // active in the row but past valid_to -> reads as expired
	})
	for _, docID := range []string{"doc-active", "doc-historical", "doc-expired"} {
		require.NoError(t, db.Create(&types.Chunk{
			ID: "chunk-" + docID, TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: docID,
			Content: docID, ChunkType: types.ChunkTypeText, IsEnabled: true, IndexStatus: "ready",
		}).Error)
	}

	hits := []*types.IndexWithScore{
		{ChunkID: "chunk-doc-historical", KnowledgeID: "doc-historical", Score: 0.9},
		{ChunkID: "chunk-doc-expired", KnowledgeID: "doc-expired", Score: 0.8},
		{ChunkID: "chunk-doc-active", KnowledgeID: "doc-active", Score: 0.7},
	}

	// Default scope (nil includeStates) keeps only currently-effective documents.
	results, err := search.processSearchResults(newSharedAccessContext(), hits, 3, true, nil)
	require.NoError(t, err)
	require.Len(t, results, 1, "only the active document may be recalled")
	require.Equal(t, "doc-active", results[0].KnowledgeID)

	// Explicitly asking for the superseded/historical scope recalls them instead.
	relaxed, err := search.processSearchResults(
		newSharedAccessContext(), hits, 3, true,
		[]string{types.LifecycleStatusHistorical, types.LifecycleStatusExpired},
	)
	require.NoError(t, err)
	got := make(map[string]bool, len(relaxed))
	for _, r := range relaxed {
		got[r.KnowledgeID] = true
	}
	require.True(t, got["doc-historical"])
	require.True(t, got["doc-expired"])
	require.False(t, got["doc-active"])
}

func TestLifecycleAllowFilter(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)

	active := &types.Knowledge{LifecycleStatus: types.LifecycleStatusActive}
	historical := &types.Knowledge{LifecycleStatus: types.LifecycleStatusHistorical}
	expiredVirtual := &types.Knowledge{LifecycleStatus: types.LifecycleStatusActive, ValidTo: &past}

	def := lifecycleAllowFilter(nil)
	require.True(t, def(active, now))
	require.False(t, def(historical, now))
	require.False(t, def(expiredVirtual, now))

	relaxed := lifecycleAllowFilter([]string{types.LifecycleStatusHistorical, types.LifecycleStatusExpired})
	require.False(t, relaxed(active, now))
	require.True(t, relaxed(historical, now))
	require.True(t, relaxed(expiredVirtual, now))
}
