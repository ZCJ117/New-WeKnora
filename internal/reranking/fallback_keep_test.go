package reranking

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestApplyThresholdKeepsTopNWhenAllBelowFallback(t *testing.T) {
	scores := []rerank.RankResult{
		{Index: 0, RelevanceScore: 0.02},
		{Index: 1, RelevanceScore: 0.05},
		{Index: 2, RelevanceScore: 0.01},
	}
	kept, outcome, _ := applyThreshold(scores, Options{
		Threshold: 0.3, FallbackMinScore: 0.15, FallbackKeepTop: 2,
	})
	if outcome != types.RerankOutcomeAllBelowThresholdKept {
		t.Fatalf("outcome = %q", outcome)
	}
	if len(kept) != 2 {
		t.Fatalf("len = %d, want 2", len(kept))
	}
	if kept[0].Index != 1 || kept[1].Index != 0 {
		t.Fatalf("order = [%d,%d], want [1,0]", kept[0].Index, kept[1].Index)
	}
}

func TestApplyThresholdWithoutFallbackKeepReturnsEmpty(t *testing.T) {
	scores := []rerank.RankResult{
		{Index: 0, RelevanceScore: 0.02},
		{Index: 1, RelevanceScore: 0.05},
	}
	kept, outcome, _ := applyThreshold(scores, Options{
		Threshold: 0.3, FallbackMinScore: 0.15,
	})
	if outcome != types.RerankOutcomeAllBelowThreshold {
		t.Fatalf("outcome = %q", outcome)
	}
	if len(kept) != 0 {
		t.Fatalf("len = %d, want 0", len(kept))
	}
}

func TestApplyThresholdFallbackKeepSkipsNonPositiveScores(t *testing.T) {
	scores := []rerank.RankResult{
		{Index: 0, RelevanceScore: 0},
		{Index: 1, RelevanceScore: -0.1},
	}
	kept, outcome, _ := applyThreshold(scores, Options{
		Threshold: 0.3, FallbackMinScore: 0.15, FallbackKeepTop: 5,
	})
	if outcome != types.RerankOutcomeAllBelowThreshold {
		t.Fatalf("outcome = %q", outcome)
	}
	if len(kept) != 0 {
		t.Fatalf("len = %d, want 0", len(kept))
	}
}
