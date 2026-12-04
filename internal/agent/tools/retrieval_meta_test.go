package tools

import (
	"context"
	"encoding/json"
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

// The Execute-level attachment in read_document.go is what the task exists
// to ship; these tests drive the tool end to end so a regression back to
// inline-only output (no Data["retrieval_meta"]) fails here.
func TestReadDocumentExecutePublishesRetrievalMetaPerKind(t *testing.T) {
	cases := []struct {
		name       string
		args       string
		kind       string
		query      string
		wantCount  int
		wantFirst  []string // leading chunk IDs, checked when non-empty
		wantChunkN int      // len(ChunkIDs) when it differs from the match count
	}{
		{
			name:      "read_page",
			args:      `{"id":"doc-1","offset":0,"limit":3}`,
			kind:      "read_page",
			wantCount: 3,
			wantFirst: []string{"chunk-0", "chunk-1", "chunk-2"},
		},
		{
			name:      "read_query",
			args:      `{"id":"doc-1","query":"PSIONIC engine"}`,
			kind:      "read_query",
			query:     "PSIONIC engine",
			wantCount: 2,
			// ChunkIDs carries every returned chunk (matches + context), while
			// ResultCount follows match_count, matching the pre-existing helper.
			wantChunkN: 6,
		},
		{
			name:      "read_neighbor",
			args:      `{"id":"chunk-4","context":1}`,
			kind:      "read_neighbor",
			wantCount: 3,
			wantFirst: []string{"chunk-3", "chunk-4", "chunk-5"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool, _ := newReadDocumentFixture(12)
			res, err := tool.Execute(context.Background(), json.RawMessage(tc.args))
			require.NoError(t, err)
			require.True(t, res.Success)
			meta, ok := res.Data["retrieval_meta"].(types.DeepRetrievalMeta)
			require.True(t, ok, "retrieval_meta missing or wrong type: %#v", res.Data["retrieval_meta"])
			require.Equal(t, tc.kind, meta.Kind)
			require.Equal(t, "doc-1", meta.DocID)
			require.Equal(t, tc.query, meta.Query)
			require.False(t, meta.Failed)
			require.Equal(t, tc.wantCount, meta.ResultCount)
			wantChunkN := tc.wantChunkN
			if wantChunkN == 0 {
				wantChunkN = tc.wantCount
			}
			require.Len(t, meta.ChunkIDs, wantChunkN)
			if len(tc.wantFirst) > 0 {
				require.Equal(t, tc.wantFirst, meta.ChunkIDs)
			}
		})
	}
}

// The attach also runs on error results, otherwise a failed read carries no
// evidence row for the controller.
func TestReadDocumentExecuteMarksFailedRetrievalMeta(t *testing.T) {
	tool, _ := newReadDocumentFixture(3)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"id":"doc-1","offset":40,"limit":20}`))
	require.NoError(t, err)
	require.False(t, res.Success)
	meta, ok := res.Data["retrieval_meta"].(types.DeepRetrievalMeta)
	require.True(t, ok)
	require.Equal(t, "read_page", meta.Kind)
	require.Equal(t, "doc-1", meta.DocID)
	require.True(t, meta.Failed)
}

func TestListRetrievalMeta(t *testing.T) {
	meta := listRetrievalMeta("permissions", 3)
	require.Equal(t, "list", meta.Kind)
	require.Equal(t, "permissions", meta.Query)
	require.Equal(t, 3, meta.ResultCount)
}
