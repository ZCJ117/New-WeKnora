package chatpipeline

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestExpandShortContextSkipsRanksBeyondLimit(t *testing.T) {
	repo := &expandChunkRepo{chunks: map[string]*types.Chunk{
		"a": {ID: "a", KnowledgeID: "doc-a", ChunkType: types.ChunkTypeText, Content: "a", NextChunkID: "a-next"},
		"a-next": {ID: "a-next", KnowledgeID: "doc-a", ChunkType: types.ChunkTypeText, Content: "a neighbor", PreChunkID: "a"},
		"b": {ID: "b", KnowledgeID: "doc-b", ChunkType: types.ChunkTypeText, Content: "b", NextChunkID: "b-next"},
		"b-next": {ID: "b-next", KnowledgeID: "doc-b", ChunkType: types.ChunkTypeText, Content: "b neighbor", PreChunkID: "b"},
	}}
	results := []*types.SearchResult{
		{ID: "a", KnowledgeID: "doc-a", ChunkType: string(types.ChunkTypeText), Content: "a"},
		{ID: "b", KnowledgeID: "doc-b", ChunkType: string(types.ChunkTypeText), Content: "b"},
	}
	got := (&PluginMerge{chunkRepo: repo}).expandShortContextWithNeighbors(context.Background(), results, 1)
	if !strings.Contains(got[0].Content, "a neighbor") {
		t.Fatalf("rank 0 not expanded: %q", got[0].Content)
	}
	if strings.Contains(got[1].Content, "b neighbor") {
		t.Fatalf("rank 1 expanded beyond max_rank=1: %q", got[1].Content)
	}
}

func TestExpandShortContextDisabledByNegativeRank(t *testing.T) {
	repo := &expandChunkRepo{chunks: map[string]*types.Chunk{
		"a": {ID: "a", KnowledgeID: "doc", ChunkType: types.ChunkTypeText, Content: "a", NextChunkID: "a-next"},
		"a-next": {ID: "a-next", KnowledgeID: "doc", ChunkType: types.ChunkTypeText, Content: "a neighbor", PreChunkID: "a"},
	}}
	results := []*types.SearchResult{
		{ID: "a", KnowledgeID: "doc", ChunkType: string(types.ChunkTypeText), Content: "a"},
	}
	got := (&PluginMerge{chunkRepo: repo}).expandShortContextWithNeighbors(context.Background(), results, -1)
	if got[0].Content != "a" {
		t.Fatalf("negative max_rank expanded: %q", got[0].Content)
	}
}
