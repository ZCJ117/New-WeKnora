package tools

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSearchFormatOutputPublishesRetrievalMeta(t *testing.T) {
	tool := &SearchKnowledgeTool{}
	results := []*searchResultWithMeta{
		{SearchResult: &types.SearchResult{ID: "c1", KnowledgeID: "d1", Score: 0.91}},
		{SearchResult: &types.SearchResult{ID: "c2", KnowledgeID: "d1", Score: 0.42}},
	}
	res := tool.formatOutput(context.Background(), results, []string{"kb"}, "permissions", SearchModeHybrid)
	meta, ok := res.Data["retrieval_meta"].(types.DeepRetrievalMeta)
	require.True(t, ok)
	require.Equal(t, "search", meta.Kind)
	require.Equal(t, "permissions", meta.Query)
	require.Equal(t, SearchModeHybrid, meta.Mode)
	require.Equal(t, 2, meta.ResultCount)
	require.Equal(t, 0.91, meta.TopScore)
	require.Equal(t, []string{"c1", "c2"}, meta.ChunkIDs)
}

func TestSearchFormatOutputKeepsExistingDataKeys(t *testing.T) {
	tool := &SearchKnowledgeTool{}
	res := tool.formatOutput(context.Background(), nil, []string{"kb"}, "missing", SearchModeKeyword)
	require.Contains(t, res.Data, "knowledge_base_ids")
	require.Contains(t, res.Data, "results")
	require.Contains(t, res.Data, "count")
	require.Contains(t, res.Data, "display_type")
	meta, ok := res.Data["retrieval_meta"].(types.DeepRetrievalMeta)
	require.True(t, ok)
	require.Equal(t, 0, meta.ResultCount)
}

func TestReadRetrievalMetaKindAndIDs(t *testing.T) {
	knowledge := &types.Knowledge{ID: "doc-1"}
	res := &types.ToolResult{
		Success: true,
		Data: map[string]interface{}{
			"chunk_ids":   []string{"c1", "c2"},
			"match_count": 1,
		},
	}
	meta := readRetrievalMeta("read_query", knowledge, "permission", res)
	require.Equal(t, "read_query", meta.Kind)
	require.Equal(t, "doc-1", meta.DocID)
	require.Equal(t, "permission", meta.Query)
	require.Equal(t, 1, meta.ResultCount)
	require.Equal(t, []string{"c1", "c2"}, meta.ChunkIDs)
}

func TestListRetrievalMeta(t *testing.T) {
	meta := listRetrievalMeta("permissions", 3)
	require.Equal(t, "list", meta.Kind)
	require.Equal(t, "permissions", meta.Query)
	require.Equal(t, 3, meta.ResultCount)
}
