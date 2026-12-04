package reranking

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

func selectResults() []*types.SearchResult {
	return []*types.SearchResult{
		{ID: "a", Content: "alpha beta", Score: 0.9},
		{ID: "b", Content: "alpha beta", Score: 0.8},
		{ID: "c", Content: "gamma", Score: 0.7},
		{ID: "d", Content: "delta", Score: 0.2},
		{ID: "e", Content: "epsilon", Score: 0.1},
		{ID: "f", Content: "zeta", Score: 0.05},
	}
}

func baseSelectOptions(mode SelectionMode) SelectOptions {
	return SelectOptions{
		Threshold:        0.3,
		TopK:             10,
		MaxCandidates:    DefaultMaxCandidates,
		FallbackMinScore: DefaultFallbackMinScore,
		MinKeep:          DefaultMinKeep,
		ElbowFloor:       DefaultElbowFloor,
		RelativeFloor:    DefaultRelativeFloor,
		Mode:             mode,
	}
}

func TestSelectScoreFallbackDropsRelativeTail(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), nil, "q", selectResults(),
		baseSelectOptions(SelectionModeScoreFallback))

	if got := ids(res.Results); got != "a,b,c,d" {
		t.Fatalf("results = %s, want a,b,c,d", got)
	}
	d := res.Diagnostics
	if d.SelectionMode != string(SelectionModeScoreFallback) ||
		d.Outcome != types.RerankOutcomeScoreFallback ||
		d.DroppedByThreshold != 2 || d.RelativeFloor != DefaultRelativeFloor {
		t.Fatalf("diagnostics = %+v", d)
	}
	if d.Applied {
		t.Fatal("score_fallback must not report Applied=true")
	}
}

func TestSelectScoreFallbackAlwaysRunsMMR(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), nil, "q", selectResults(), SelectOptions{
		TopK: 2, MinKeep: 1, ElbowFloor: -1, RelativeFloor: -1,
		Mode: SelectionModeScoreFallback,
	})
	// a and b are duplicate text; MMR must pick c as the second row.
	if got := ids(res.Results); got != "a,c" {
		t.Fatalf("results = %s, want a,c", got)
	}
}

func TestSelectScoreFallbackAllZeroKeepsMinKeep(t *testing.T) {
	t.Parallel()
	in := precisionRows(0, 0, 0, 0, 0)
	res := Select(context.Background(), nil, "q", in, SelectOptions{
		TopK: 2, MinKeep: 2, RelativeFloor: DefaultRelativeFloor,
		Mode: SelectionModeScoreFallback,
	})
	if len(res.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(res.Results))
	}
}

func TestSelectScoreFallbackTopKZeroKeepsAll(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), nil, "q", selectResults(), SelectOptions{
		TopK: 0, MinKeep: 1, RelativeFloor: -1, ElbowFloor: -1,
		Mode: SelectionModeScoreFallback,
	})
	if len(res.Results) != len(selectResults()) {
		t.Fatalf("TopK=0 kept %d results, want all", len(res.Results))
	}
}

func TestSelectScoreFallbackTieKeepsInputOrder(t *testing.T) {
	t.Parallel()
	in := []*types.SearchResult{
		{ID: "a", Content: "alpha", Score: 0.5},
		{ID: "b", Content: "beta", Score: 0.5},
		{ID: "c", Content: "gamma", Score: 0.5},
	}
	res := Select(context.Background(), nil, "q", in, SelectOptions{
		TopK: 0, MinKeep: 1, RelativeFloor: -1, ElbowFloor: -1,
		Mode: SelectionModeScoreFallback,
	})
	if got := ids(res.Results); got != "a,b,c" {
		t.Fatalf("tie order = %s, want a,b,c", got)
	}
}

func TestSelectScoreFallbackIgnoresAlwaysKeepTop(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), nil, "q", selectResults(), SelectOptions{
		TopK: 10, MinKeep: 1, RelativeFloor: -1, ElbowFloor: -1,
		AlwaysKeepTop: 3, Mode: SelectionModeScoreFallback,
	})
	for _, r := range res.Results {
		if r.Metadata[types.MetadataKeptBy] == types.KeptByAlwaysKeepTop {
			t.Fatalf("score_fallback applied always_keep_top: %+v", r)
		}
	}
}

func TestSelectDisabledLeavesInputUnchanged(t *testing.T) {
	t.Parallel()
	in := selectResults()
	res := Select(context.Background(), nil, "q", in, baseSelectOptions(SelectionModeDisabled))
	if len(res.Results) != len(in) || res.Results[0] != in[0] {
		t.Fatalf("disabled selection changed results: %+v", res.Results)
	}
	if res.Diagnostics.Outcome != types.RerankOutcomeDisabled ||
		res.Diagnostics.SelectionMode != string(SelectionModeDisabled) {
		t.Fatalf("diagnostics = %+v", res.Diagnostics)
	}
}

func TestSelectCrossEncoderDelegatesAndSetsMode(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), &stubReranker{scores: []float64{0.9, 0.4, 0.2, 0.1, 0.1, 0.1}},
		"q", selectResults(), baseSelectOptions(SelectionModeCrossEncoder))
	if res.Diagnostics.SelectionMode != string(SelectionModeCrossEncoder) ||
		res.Diagnostics.Outcome != types.RerankOutcomeOK {
		t.Fatalf("diagnostics = %+v", res.Diagnostics)
	}
	if len(res.Results) == 0 {
		t.Fatal("cross-encoder selection returned no results")
	}
}

type errorReranker struct{}

func (errorReranker) Rerank(context.Context, string, []string) ([]rerank.RankResult, error) {
	return nil, errors.New("upstream 500")
}
func (errorReranker) GetModelName() string { return "error" }
func (errorReranker) GetModelID() string   { return "error" }

func TestSelectModelErrorFallsBackDeterministically(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), errorReranker{}, "q", selectResults(),
		baseSelectOptions(SelectionModeCrossEncoder))

	if res.Diagnostics.Outcome != types.RerankOutcomeModelError {
		t.Fatalf("outcome = %s, want model_error", res.Diagnostics.Outcome)
	}
	if res.Diagnostics.SelectionMode != string(SelectionModeScoreFallback) {
		t.Fatalf("selection mode = %s, want score_fallback", res.Diagnostics.SelectionMode)
	}
	if len(res.Results) == 0 {
		t.Fatal("model error must degrade to a non-empty deterministic selection")
	}
}

type llmStubReranker struct {
	stubReranker
}

func TestSelectLLMSuccessSetsModeAndOutcome(t *testing.T) {
	t.Parallel()
	res := Select(context.Background(), &stubReranker{scores: []float64{0.9, 0.4, 0.2, 0.1, 0.1, 0.1}},
		"q", selectResults(), baseSelectOptions(SelectionModeLLMFallback))
	if res.Diagnostics.SelectionMode != string(SelectionModeLLMFallback) ||
		res.Diagnostics.Outcome != types.RerankOutcomeLLMFallback {
		t.Fatalf("diagnostics = %+v", res.Diagnostics)
	}
	if res.Diagnostics.LLMCandidateCount == 0 {
		t.Fatal("LLM diagnostics did not record the candidate count")
	}
}

func TestSelectGraphHitSurvivesScoreFallback(t *testing.T) {
	t.Parallel()
	in := append(selectResults(), &types.SearchResult{
		ID: "g", Content: "graph", Score: 0, MatchType: types.MatchTypeGraph,
	})
	res := Select(context.Background(), nil, "q", in, baseSelectOptions(SelectionModeScoreFallback))
	if !strings.Contains(ids(res.Results), "g") {
		t.Fatalf("graph hit dropped: %s", ids(res.Results))
	}
}
