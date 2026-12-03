package chatpipeline

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func subQueryResult(id string) *types.SearchResult {
	return &types.SearchResult{ID: id, Content: id}
}

func TestFuseSubQueryResultsRanksSharedResultsFirst(t *testing.T) {
	main := []*types.SearchResult{subQueryResult("a"), subQueryResult("b")}
	sub1 := []*types.SearchResult{subQueryResult("b"), subQueryResult("c")}
	sub2 := []*types.SearchResult{subQueryResult("d")}

	got := fuseSubQueryResults(main, sub1, sub2)
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4", len(got))
	}
	if got[0].ID != "b" {
		t.Fatalf("top = %q, want b (appears in two lists)", got[0].ID)
	}
	if got[0].Score != 1 {
		t.Fatalf("top score = %v, want normalized 1", got[0].Score)
	}
	seen := map[string]bool{}
	for _, r := range got {
		seen[r.ID] = true
		if r.Score < 0 || r.Score > 1 {
			t.Fatalf("score %v outside [0,1]", r.Score)
		}
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		if !seen[id] {
			t.Fatalf("missing result %q", id)
		}
	}
}

func TestFuseSubQueryResultsCountsOneRankPerList(t *testing.T) {
	main := []*types.SearchResult{subQueryResult("a"), subQueryResult("a")}
	got := fuseSubQueryResults(main)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (duplicate inside one list collapsed)", len(got))
	}
	if got[0].Score != 1 {
		t.Fatalf("score = %v, want 1", got[0].Score)
	}
}

func TestFuseSubQueryResultsEmpty(t *testing.T) {
	if got := fuseSubQueryResults(); len(got) != 0 {
		t.Fatalf("len = %d, want 0", len(got))
	}
}
