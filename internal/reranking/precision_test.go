package reranking

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func precisionRows(scores ...float64) []*types.SearchResult {
	out := make([]*types.SearchResult, len(scores))
	for i, s := range scores {
		out[i] = &types.SearchResult{
			ID:      string(rune('a' + i)),
			Content: string(rune('a' + i)),
			Score:   s,
		}
	}
	return out
}

func TestElbowK(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		scores  []float64
		minKeep int
		floor   float64
		limit   int
		want    int
	}{
		{name: "cliff cuts tail", scores: []float64{0.9, 0.85, 0.8, 0.2, 0.1}, minKeep: 2, floor: 0.35, limit: 5, want: 3},
		{name: "min keep fills", scores: []float64{0.9, 0.1, 0.1, 0.1, 0.1}, minKeep: 4, floor: 0.35, limit: 5, want: 4},
		{name: "flat keeps limit", scores: []float64{0.5, 0.5, 0.5, 0.5}, minKeep: 4, floor: 0.35, limit: 4, want: 4},
		{name: "negative disables", scores: []float64{0.9, 0.1, 0.1}, minKeep: 4, floor: -1, limit: 3, want: 3},
		{name: "limit wins", scores: []float64{0.9, 0.85, 0.8, 0.2}, minKeep: 2, floor: 0.35, limit: 2, want: 2},
		{name: "zero scores", scores: []float64{0, 0, 0, 0, 0}, minKeep: 2, floor: 0.35, limit: 4, want: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := elbowK(precisionRows(tt.scores...), tt.minKeep, tt.floor, tt.limit); got != tt.want {
				t.Fatalf("elbowK = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestRerankAlwaysKeepTopReaddsRejectedCandidate(t *testing.T) {
	t.Parallel()
	in := precisionRows(0.9, 0.8, 0.7)
	res := Rerank(context.Background(), &stubReranker{scores: []float64{0.9, 0.05, 0.04}}, "q", in,
		Options{Threshold: 0.5, TopK: 3, FallbackMinScore: DefaultFallbackMinScore, AlwaysKeepTop: 2})

	if got := ids(res.Results); !strings.Contains(got, "b") {
		t.Fatalf("always-keep candidate missing: %s", got)
	}
	var kept *types.SearchResult
	for _, r := range res.Results {
		if r.ID == "b" {
			kept = r
		}
	}
	if kept == nil || kept.Metadata[types.MetadataKeptBy] != types.KeptByAlwaysKeepTop {
		t.Fatalf("candidate b not marked kept_by=always_keep_top: %+v", kept)
	}
}

func TestRerankAlwaysKeepTopPreventsEmpty(t *testing.T) {
	t.Parallel()
	res := Rerank(context.Background(), &stubReranker{scores: []float64{0.05, 0.04, 0.03}}, "q",
		precisionRows(0.9, 0.8, 0.7),
		Options{Threshold: 0.5, TopK: 3, FallbackMinScore: 0.15, AlwaysKeepTop: 1})

	if len(res.Results) != 1 || res.Results[0].ID != "a" {
		t.Fatalf("results = %+v, want the single always-keep candidate", res.Results)
	}
	if res.Diagnostics.Outcome != types.RerankOutcomeAllBelowThresholdKept {
		t.Fatalf("outcome = %s, want all_below_threshold_kept", res.Diagnostics.Outcome)
	}
}

func TestRerankAlwaysKeepTopSurvivesMMR(t *testing.T) {
	t.Parallel()
	res := Rerank(context.Background(), &stubReranker{scores: []float64{0.9, 0.05, 0.04}}, "q",
		precisionRows(0.9, 0.8, 0.7),
		Options{Threshold: 0.5, TopK: 1, FallbackMinScore: DefaultFallbackMinScore, AlwaysKeepTop: 2})

	if got := ids(res.Results); got != "a,b" {
		t.Fatalf("results = %s, want a,b (MMR top-1 plus the always-keep candidate)", got)
	}
}

func TestRerankSortsMMRSelectionByFinalScore(t *testing.T) {
	t.Parallel()
	in := []*types.SearchResult{
		{ID: "a", Content: "alpha beta", Score: 0.9},
		{ID: "b", Content: "alpha beta", Score: 0.8},
		{ID: "c", Content: "gamma", Score: 0.7},
	}
	res := Rerank(context.Background(), &stubReranker{scores: []float64{0.9, 0.8, 0.7}}, "q", in,
		Options{Threshold: 0.5, TopK: 3, FallbackMinScore: DefaultFallbackMinScore})

	// MMR picks a, c, b for diversity; output must be a, b, c by final score.
	if got := ids(res.Results); got != "a,b,c" {
		t.Fatalf("results = %s, want a,b,c", got)
	}
}
