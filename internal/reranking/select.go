package reranking

import (
	"context"
	"maps"
	"sort"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

// SelectionMode identifies how relevance was decided for one request.
type SelectionMode string

const (
	SelectionModeCrossEncoder  SelectionMode = "cross_encoder"
	SelectionModeLLMFallback   SelectionMode = "llm_fallback"
	SelectionModeScoreFallback SelectionMode = "score_fallback"
	SelectionModeDisabled      SelectionMode = "disabled"
)

// DefaultRelativeFloor is the fallback threshold used only when no scoring
// model is available: a row must reach this fraction of the top retrieval
// score, or sit inside MinKeep.
const DefaultRelativeFloor = 0.55

// SelectOptions configures one call to Select.
type SelectOptions struct {
	Threshold        float64
	TopK             int
	MaxCandidates    int
	FallbackMinScore float64
	FallbackKeepTop  int
	FAQScoreBoost    float64
	ImageKeepScore   float64
	LoadImage        func(ctx context.Context, r *types.SearchResult) ([]byte, error)

	MinKeep       int
	ElbowFloor    float64
	RelativeFloor float64
	AlwaysKeepTop int
	Mode          SelectionMode
}

// Select is the single relevance-selection entry shared by quick answers, the
// retrieval APIs and the agent search tool. With a scorer it delegates to
// Rerank; with scorer == nil it ranks by retrieval evidence. Both paths apply
// the elbow and MMR. A model error degrades to the deterministic path and
// keeps the model_error outcome so callers can report why.
func Select(
	ctx context.Context,
	scorer rerank.Reranker,
	query string,
	results []*types.SearchResult,
	opts SelectOptions,
) *Result {
	if opts.Mode == "" {
		if scorer != nil {
			opts.Mode = SelectionModeCrossEncoder
		} else {
			opts.Mode = SelectionModeScoreFallback
		}
	}
	if opts.Mode == SelectionModeDisabled {
		return disabledResult(results)
	}
	if opts.Mode == SelectionModeScoreFallback || scorer == nil {
		return selectWithoutModel(ctx, query, results, opts)
	}

	start := time.Now()
	res := Rerank(ctx, scorer, query, results, Options{
		Threshold:        opts.Threshold,
		TopK:             opts.TopK,
		FallbackMinScore: opts.FallbackMinScore,
		MaxCandidates:    opts.MaxCandidates,
		FAQScoreBoost:    opts.FAQScoreBoost,
		LoadImage:        opts.LoadImage,
		ImageKeepScore:   opts.ImageKeepScore,
		FallbackKeepTop:  opts.FallbackKeepTop,
		MinKeep:          opts.MinKeep,
		ElbowFloor:       opts.ElbowFloor,
		AlwaysKeepTop:    opts.AlwaysKeepTop,
		SelectionMode:    string(opts.Mode),
	})
	res.Diagnostics.SelectionMode = string(opts.Mode)
	if opts.Mode == SelectionModeLLMFallback {
		res.Diagnostics.LLMLatencyMS = time.Since(start).Milliseconds()
		res.Diagnostics.LLMCandidateCount = len(res.Candidates)
		if res.Diagnostics.Outcome == types.RerankOutcomeOK {
			res.Diagnostics.Outcome = types.RerankOutcomeLLMFallback
		}
	}
	if res.Diagnostics.Outcome == types.RerankOutcomeModelError {
		fallback := selectWithoutModel(ctx, query, results, opts)
		fallback.Diagnostics.Outcome = types.RerankOutcomeModelError
		fallback.Diagnostics.Error = res.Diagnostics.Error
		fallback.Diagnostics.SelectionMode = string(SelectionModeScoreFallback)
		if opts.Mode == SelectionModeLLMFallback {
			fallback.Diagnostics.LLMCandidateCount = len(res.Candidates)
			fallback.Diagnostics.LLMLatencyMS = time.Since(start).Milliseconds()
		}
		return fallback
	}
	return res
}

func disabledResult(results []*types.SearchResult) *Result {
	res := &Result{
		Results: append([]*types.SearchResult(nil), results...),
		Indices: make([]int, len(results)),
		Diagnostics: types.RerankDiagnostics{
			Outcome:        types.RerankOutcomeDisabled,
			SelectionMode:  string(SelectionModeDisabled),
			CandidateCount: len(results),
			ResultCount:    len(results),
		},
	}
	for i := range results {
		res.Indices[i] = i
	}
	return res
}

type indexedRow struct {
	row *types.SearchResult
	idx int
}

func selectWithoutModel(
	ctx context.Context,
	query string,
	results []*types.SearchResult,
	opts SelectOptions,
) *Result {
	relFloor := effectiveRelativeFloor(opts.RelativeFloor)
	minKeep := effectiveMinKeep(opts.MinKeep)
	res := &Result{Diagnostics: types.RerankDiagnostics{
		Threshold:          opts.Threshold,
		EffectiveThreshold: relFloor,
		SelectionMode:      string(SelectionModeScoreFallback),
		RelativeFloor:      relFloor,
		MinKeep:            minKeep,
		ElbowFloor:         effectiveElbowFloor(opts.ElbowFloor),
		AlwaysKeepTop:      opts.AlwaysKeepTop,
		CandidateCount:     len(results),
	}}
	if len(results) == 0 {
		res.Diagnostics.Outcome = types.RerankOutcomeNoCandidates
		return res
	}

	all := make([]indexedRow, 0, len(results))
	for i, r := range results {
		if r == nil {
			continue
		}
		all = append(all, indexedRow{row: r, idx: i})
		res.Candidates = append(res.Candidates, r)
	}
	if len(all) == 0 {
		res.Diagnostics.CandidateCount = 0
		res.Diagnostics.Outcome = types.RerankOutcomeNoCandidates
		return res
	}
	res.Diagnostics.CandidateCount = len(all)
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].row.Score != all[j].row.Score {
			return all[i].row.Score > all[j].row.Score
		}
		return all[i].idx < all[j].idx
	})
	res.Diagnostics.TopScore = all[0].row.Score

	graph := make([]indexedRow, 0)
	ranked := make([]indexedRow, 0, len(all))
	for _, x := range all {
		if x.row.MatchType == types.MatchTypeGraph {
			graph = append(graph, x)
		} else {
			ranked = append(ranked, x)
		}
	}

	limit := len(ranked)
	if opts.TopK > 0 && opts.TopK < limit {
		limit = opts.TopK
	}
	if minKeep > limit {
		minKeep = limit
	}

	kept := make([]*types.SearchResult, 0, len(ranked))
	keptIdx := make([]int, 0, len(ranked))
	if res.Diagnostics.TopScore <= 0 || relFloor < 0 {
		for _, x := range ranked {
			kept = append(kept, deterministicCopy(x.row))
			keptIdx = append(keptIdx, x.idx)
		}
	} else {
		floor := relFloor
		if floor > 1 {
			floor = 1
		}
		for i, x := range ranked {
			if i < minKeep || relativeScore(x.row, res.Diagnostics.TopScore) >= floor {
				kept = append(kept, deterministicCopy(x.row))
				keptIdx = append(keptIdx, x.idx)
			}
		}
	}
	res.Diagnostics.DroppedByThreshold = len(ranked) - len(kept)
	res.Diagnostics.MinKeep = minKeep
	res.Scored = kept

	k := len(kept)
	if opts.TopK > 0 {
		k = elbowK(kept, opts.MinKeep, opts.ElbowFloor, min(opts.TopK, len(kept)))
	}
	res.Diagnostics.ElbowK = k
	res.Diagnostics.DroppedByElbow = len(kept) - k
	if res.Diagnostics.DroppedByElbow < 0 {
		res.Diagnostics.DroppedByElbow = 0
	}

	picks := make([]int, len(kept))
	for i := range picks {
		picks[i] = i
	}
	if opts.TopK > 0 {
		picks = SelectMMR(ctx, kept, k, DefaultMMRLambda)
	}
	type pickedRow struct {
		row *types.SearchResult
		idx int
	}
	chosen := make([]pickedRow, 0, len(picks))
	for _, p := range picks {
		chosen = append(chosen, pickedRow{row: kept[p], idx: keptIdx[p]})
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		if chosen[i].row.Score != chosen[j].row.Score {
			return chosen[i].row.Score > chosen[j].row.Score
		}
		return chosen[i].idx < chosen[j].idx
	})

	res.Results = make([]*types.SearchResult, 0, len(chosen)+len(graph))
	res.Indices = make([]int, 0, len(chosen)+len(graph))
	for _, c := range chosen {
		res.Results = append(res.Results, c.row)
		res.Indices = append(res.Indices, c.idx)
	}
	for _, g := range graph {
		res.Results = append(res.Results, deterministicCopy(g.row))
		res.Indices = append(res.Indices, g.idx)
	}
	res.Diagnostics.ResultCount = len(res.Results)
	res.Diagnostics.Outcome = types.RerankOutcomeScoreFallback

	recordSelection(ctx, results, res, Options{
		Threshold:     relFloor,
		TopK:          opts.TopK,
		MaxCandidates: opts.MaxCandidates,
		MinKeep:       opts.MinKeep,
		ElbowFloor:    opts.ElbowFloor,
		AlwaysKeepTop: opts.AlwaysKeepTop,
	}, nil)
	return res
}

func effectiveRelativeFloor(v float64) float64 {
	if v == 0 {
		return DefaultRelativeFloor
	}
	if v > 1 {
		return 1
	}
	return v
}

// relativeScore puts a row on the [0,1] scale the fallback threshold expects:
// the engine's own vector similarity when present, otherwise the RRF score
// relative to the top hit.
func relativeScore(r *types.SearchResult, top float64) float64 {
	if r == nil {
		return 0
	}
	rel := 0.0
	if top > 0 {
		rel = r.Score / top
	}
	if r.VectorScore > rel {
		rel = r.VectorScore
	}
	if rel > 1 {
		return 1
	}
	return rel
}

func deterministicCopy(r *types.SearchResult) *types.SearchResult {
	c := *r
	c.Metadata = maps.Clone(r.Metadata)
	if c.Metadata == nil {
		c.Metadata = make(map[string]string, 3)
	}
	c.Metadata["base_score"] = strconv.FormatFloat(r.Score, 'f', 4, 64)
	c.Metadata["final_score"] = strconv.FormatFloat(r.Score, 'f', 4, 64)
	c.Metadata["selection_mode"] = string(SelectionModeScoreFallback)
	return &c
}
