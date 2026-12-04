// Package reranking is the single rerank stage shared by the chat pipeline,
// the agent search_knowledge tool and the retrieval APIs: passage building,
// model scoring, threshold filtering with degradation, composite scoring and
// MMR selection.
package reranking

import (
	"context"
	"maps"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// DefaultThreshold is the minimum rerank score used when no configuration
	// supplies one. It matches RetrievalConfig.GetEffectiveRerankThreshold.
	DefaultThreshold = 0.2
	// DefaultFallbackMinScore is the score the best candidate needs to be kept
	// when nothing passes the threshold. Below it, returning nothing beats
	// forcing an irrelevant result on the caller.
	DefaultFallbackMinScore = 0.15
	// DefaultMinKeep is the minimum number of threshold-passing rows kept
	// before MMR. A score cliff cannot cut below this.
	DefaultMinKeep = 4
	// DefaultElbowFloor keeps rows whose final score is at least this fraction
	// of the top final score.
	DefaultElbowFloor = 0.35

	// A threshold above degradeFloor that rejects every candidate is retried
	// at degradeFactor times itself, but never below degradeFloor.
	degradeFloor  = 0.3
	degradeFactor = 0.7

	// DefaultMaxCandidates bounds how many candidates the chat pipeline and
	// the agent tool send to the rerank model. Query expansion and
	// per-document or per-tag targets each add a full retrieval list, and
	// every candidate is a billed passage and a share of the latency.
	DefaultMaxCandidates = 200
)

// FallbackMinScore returns the score the best candidate needs to survive an
// all-rejecting threshold. When the caller explicitly scoped the search to a
// tag or document set, its best candidate is kept regardless, rather than
// letting a global threshold erase the whole authoritative scope. Model
// scores can be negative, so "regardless" is -Inf rather than 0.
func FallbackMinScore(explicitScope bool) float64 {
	if explicitScope {
		return math.Inf(-1)
	}
	return DefaultFallbackMinScore
}

// Options configures one rerank run.
type Options struct {
	// Threshold is the minimum model score a candidate needs.
	Threshold float64
	// TopK, when positive, MMR-selects at most TopK results. Otherwise every
	// candidate that passed the threshold is returned, best first.
	TopK int
	// FallbackMinScore is the score the best candidate needs to be kept when
	// nothing passes the threshold. See FallbackMinScore().
	FallbackMinScore float64
	// MaxCandidates, when positive, reranks only the MaxCandidates rows with
	// the highest retrieval score. Retrieval scores share one [0, 1] scale
	// across searches, so the cut keeps the strongest candidates of each.
	MaxCandidates int
	// FAQScoreBoost, when above 1, multiplies the composite score of FAQ
	// entries, capped at 1 so scores stay on the [0, 1] scale. FAQs tied at
	// the cap are ordered by their pre-boost score. Compare absolute
	// thresholds against PreBoostScore.
	FAQScoreBoost float64
	// LoadImage reads the image an image_vector hit shows. With it, a model
	// that reads images scores those hits by their image; without it they
	// are scored by their text like any other row.
	LoadImage func(ctx context.Context, r *types.SearchResult) ([]byte, error)
	// ImageKeepScore, when positive, keeps a pictorial image_vector hit a
	// text reranker rejected if its VectorScore reaches this, at most
	// maxKeptImages of them, after the ranked results and marked with
	// types.MetadataKeptBy. A text reranker cannot judge what a caption leaves
	// out; the vector can. Callers pass the text vector threshold or more.
	// Kept results ride outside TopK; see types.MetadataKeptBy.
	ImageKeepScore float64
	// FallbackKeepTop, when positive, keeps up to that many positive-scoring
	// candidates when every score falls below every threshold (including the
	// degraded one and the top-1 fallback). This trades an empty result and
	// ErrSearchNothing for a weak-relevance context set; callers that omit it
	// keep the old empty-result behaviour.
	FallbackKeepTop int
	// MinKeep is the minimum number of rows kept before MMR. Zero uses
	// DefaultMinKeep; negative disables the minimum.
	MinKeep int
	// ElbowFloor cuts the ranked tail at a score cliff: keep rows whose score
	// is at least top*ElbowFloor, never fewer than MinKeep, never more than
	// TopK. Zero uses DefaultElbowFloor; negative disables the elbow.
	ElbowFloor float64
	// AlwaysKeepTop re-admits the N highest-retrieval-score candidates a
	// threshold rejected, marked KeptByAlwaysKeepTop, and guarantees they
	// survive MMR. Used only by the LLM path; zero disables.
	AlwaysKeepTop int
	// SelectionMode labels the caller's selection mode for observability.
	// Rerank records it before the deferred selection event fires.
	SelectionMode string
}

// Result is the outcome of a rerank run.
type Result struct {
	// Results are the returned rows, best first. They are copies carrying the
	// composite score and base_score / model_score metadata; the input rows
	// are never modified. On a model error they are the input rows unchanged.
	Results []*types.SearchResult
	// Indices[i] is the position of Results[i] in the input slice.
	Indices []int
	// Diagnostics summarises the run for API callers and logs.
	Diagnostics types.RerankDiagnostics

	// Candidates are the input rows with a non-empty passage, in input
	// order; Passages are what the model scored for them. ModelScores index
	// into Candidates. Scored are the rows that passed the threshold, with
	// composite scores, before MMR. Kept for tracing.
	Candidates  []*types.SearchResult
	Passages    []string
	ModelScores []rerank.RankResult
	Scored      []*types.SearchResult
}

// Rerank scores results against query with model and returns the rows that
// pass opts, best first. A failed model call is not an error: the result
// carries the input rows unchanged and a model_error outcome, so callers can
// degrade to the retrieval order.
func Rerank(
	ctx context.Context,
	model rerank.Reranker,
	query string,
	results []*types.SearchResult,
	opts Options,
) *Result {
	res := &Result{
		Diagnostics: types.RerankDiagnostics{
			Threshold:          opts.Threshold,
			EffectiveThreshold: opts.Threshold,
			SelectionMode:      opts.SelectionMode,
		},
	}

	var scoredAsImage map[int]bool
	defer func() { recordSelection(ctx, results, res, opts, scoredAsImage) }()

	keep := topByScore(results, opts.MaxCandidates)
	candidateIdx := make([]int, 0, len(results))
	for i, r := range results {
		if r == nil || (keep != nil && !keep[i]) {
			continue
		}
		passage := ModelPassage(ctx, r)
		if strings.TrimSpace(passage) == "" {
			continue
		}
		candidateIdx = append(candidateIdx, i)
		res.Candidates = append(res.Candidates, r)
		res.Passages = append(res.Passages, passage)
	}
	res.Diagnostics.CandidateCount = len(res.Candidates)
	if len(res.Candidates) == 0 {
		res.Diagnostics.Outcome = types.RerankOutcomeNoCandidates
		return res
	}
	fitPassages(ctx, res.Passages, rerank.MaxPassageRunes(model, query))

	imagePositions, images := imageCandidates(ctx, model, res.Candidates, opts)
	scores, scoredAsImage, err := scoreCandidates(ctx, model, query, res.Passages, imagePositions, images)
	res.Diagnostics.ImagesScored = len(scoredAsImage)
	if err != nil {
		logger.Warnf(ctx, "[Rerank] Model call failed, keeping retrieval order: %v", err)
		res.Diagnostics.Outcome = types.RerankOutcomeModelError
		res.Diagnostics.Error = err.Error()
		res.Results = results
		res.Indices = make([]int, len(results))
		for i := range results {
			res.Indices[i] = i
		}
		res.Diagnostics.ResultCount = len(results)
		return res
	}
	// Drop out-of-range indices once so nothing below has to re-check them.
	valid := scores[:0:0]
	for _, s := range scores {
		if s.Index >= 0 && s.Index < len(res.Candidates) {
			valid = append(valid, s)
		}
	}
	res.ModelScores = valid
	res.Diagnostics.Applied = true
	top, hasTop := bestScore(valid)
	if hasTop {
		res.Diagnostics.TopScore = top.RelevanceScore
	}

	passing, outcome, effective := applyThreshold(valid, opts)
	hadPassing := len(passing) > 0
	passing, alwaysKeep, forced := forceIncludeTop(passing, valid, res.Candidates, opts.AlwaysKeepTop)
	if forced > 0 && !hadPassing {
		outcome = types.RerankOutcomeAllBelowThresholdKept
	}
	res.Diagnostics.Outcome = outcome
	res.Diagnostics.EffectiveThreshold = effective
	res.Diagnostics.DroppedByThreshold = len(res.Candidates) - len(passing)
	res.Diagnostics.MinKeep = effectiveMinKeep(opts.MinKeep)
	res.Diagnostics.ElbowFloor = effectiveElbowFloor(opts.ElbowFloor)
	res.Diagnostics.AlwaysKeepTop = opts.AlwaysKeepTop

	scored := make([]*types.SearchResult, 0, len(passing))
	scoredIdx := make([]int, 0, len(passing))
	for _, rr := range passing {
		row := scoredCopy(res.Candidates[rr.Index], rr.RelevanceScore, opts.FAQScoreBoost)
		if opts.SelectionMode != "" {
			row.Metadata["selection_mode"] = opts.SelectionMode
		}
		if alwaysKeep[rr.Index] {
			row.Metadata[types.MetadataKeptBy] = types.KeptByAlwaysKeepTop
		}
		scored = append(scored, row)
		scoredIdx = append(scoredIdx, candidateIdx[rr.Index])
	}
	order := make([]int, len(scored))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		sa, sb := scored[order[a]], scored[order[b]]
		if sa.Score != sb.Score {
			return sa.Score > sb.Score
		}
		// Boosted FAQs capped at 1 tie; keep them in relevance order.
		return PreBoostScore(sa) > PreBoostScore(sb)
	})
	res.Scored = make([]*types.SearchResult, len(order))
	sortedIdx := make([]int, len(order))
	for i, o := range order {
		res.Scored[i] = scored[o]
		sortedIdx[i] = scoredIdx[o]
	}

	type alwaysKeepRow struct {
		row      *types.SearchResult
		inputIdx int
	}
	alwaysKeepRows := make([]alwaysKeepRow, 0, len(alwaysKeep))
	for i, row := range res.Scored {
		if row.Metadata[types.MetadataKeptBy] == types.KeptByAlwaysKeepTop {
			alwaysKeepRows = append(alwaysKeepRows, alwaysKeepRow{row: row, inputIdx: sortedIdx[i]})
		}
	}

	picks := make([]int, len(res.Scored))
	for i := range picks {
		picks[i] = i
	}
	k := len(res.Scored)
	if opts.TopK > 0 {
		k = elbowK(res.Scored, opts.MinKeep, opts.ElbowFloor, min(opts.TopK, len(res.Scored)))
		picks = SelectMMR(ctx, res.Scored, k, DefaultMMRLambda)
	}
	res.Diagnostics.ElbowK = k
	res.Diagnostics.DroppedByElbow = len(res.Scored) - k
	if res.Diagnostics.DroppedByElbow < 0 {
		res.Diagnostics.DroppedByElbow = 0
	}

	type pickedRow struct {
		row      *types.SearchResult
		inputIdx int
		ord      int
	}
	chosen := make([]pickedRow, 0, len(picks))
	for _, p := range picks {
		chosen = append(chosen, pickedRow{row: res.Scored[p], inputIdx: sortedIdx[p], ord: p})
	}
	sort.SliceStable(chosen, func(i, j int) bool {
		if chosen[i].row.Score != chosen[j].row.Score {
			return chosen[i].row.Score > chosen[j].row.Score
		}
		// FAQ boosts cap at 1 and tie; keep the pre-boost relevance order
		// that Scored already established instead of input order.
		if PreBoostScore(chosen[i].row) != PreBoostScore(chosen[j].row) {
			return PreBoostScore(chosen[i].row) > PreBoostScore(chosen[j].row)
		}
		// Exact ties keep their position in Scored (relevance/model order for
		// the fallback path), not the input order pre-MMR returned.
		return chosen[i].ord < chosen[j].ord
	})
	res.Results = make([]*types.SearchResult, 0, len(chosen)+len(alwaysKeepRows))
	res.Indices = make([]int, 0, len(chosen)+len(alwaysKeepRows))
	for _, c := range chosen {
		res.Results = append(res.Results, c.row)
		res.Indices = append(res.Indices, c.inputIdx)
	}
	selected := make(map[*types.SearchResult]bool, len(chosen))
	for _, c := range chosen {
		selected[c.row] = true
	}
	reappended := 0
	for _, ak := range alwaysKeepRows {
		if selected[ak.row] {
			continue
		}
		res.Results = append(res.Results, ak.row)
		res.Indices = append(res.Indices, ak.inputIdx)
		reappended++
	}
	if opts.TopK > 0 {
		res.Diagnostics.DroppedByElbow = len(res.Scored) - k - reappended
		if res.Diagnostics.DroppedByElbow < 0 {
			res.Diagnostics.DroppedByElbow = 0
		}
	}
	for _, k := range keptImages(ctx, res.Candidates, valid, passing, scoredAsImage, opts) {
		kept := scoredCopy(res.Candidates[k.Index], k.RelevanceScore, opts.FAQScoreBoost)
		kept.Metadata[types.MetadataKeptBy] = types.KeptByImageVector
		res.Results = append(res.Results, kept)
		res.Indices = append(res.Indices, candidateIdx[k.Index])
		res.Diagnostics.ImagesKept++
	}
	res.Diagnostics.ResultCount = len(res.Results)

	logger.Infof(ctx, "[Rerank] %d candidates -> %d results, outcome=%s threshold=%.3f effective=%.3f top=%.4f",
		len(res.Candidates), len(res.Results), outcome, opts.Threshold, effective, res.Diagnostics.TopScore)
	return res
}

// topByScore returns the positions of the limit highest-scoring rows, or nil
// when limit is not positive or every row fits. Ties keep the earlier row.
// Graph hits are always kept outside the limit: they carry no retrieval score
// (CompositeScore substitutes the model score) and would otherwise always be
// cut; their number is bounded where they are added.
func topByScore(results []*types.SearchResult, limit int) map[int]bool {
	if limit <= 0 || len(results) <= limit {
		return nil
	}
	keep := make(map[int]bool, limit)
	order := make([]int, 0, len(results))
	for i, r := range results {
		switch {
		case r == nil:
		case r.MatchType == types.MatchTypeGraph:
			keep[i] = true
		default:
			order = append(order, i)
		}
	}
	if len(order) <= limit {
		return nil
	}
	sort.SliceStable(order, func(a, b int) bool { return results[order[a]].Score > results[order[b]].Score })
	for _, i := range order[:limit] {
		keep[i] = true
	}
	return keep
}

// fitPassages trims passages longer than limit runes (0 = no limit). A
// passage is the title, then the chunk body, then captions, OCR text and
// generated questions, so trimming the tail drops the least essential text
// first. Vendors reject an oversized document, and the protocol layer fails
// the whole request rather than truncate it, so a single chunk with a large
// screenshot's OCR text used to cost every candidate its rerank score.
func fitPassages(ctx context.Context, passages []string, limit int) {
	if limit <= 0 {
		return
	}
	trimmed := 0
	for i, p := range passages {
		if utf8.RuneCountInString(p) > limit {
			passages[i] = string([]rune(p)[:limit])
			trimmed++
		}
	}
	if trimmed > 0 {
		logger.Infof(ctx, "[Rerank] Trimmed %d passages to the model's %d-character limit", trimmed, limit)
	}
}

// applyThreshold keeps the scores at or above opts.Threshold. When none
// pass, a threshold above degradeFloor is lowered once; when still none
// pass, the best candidate is kept if it reaches opts.FallbackMinScore.
func applyThreshold(
	scores []rerank.RankResult,
	opts Options,
) ([]rerank.RankResult, types.RerankOutcome, float64) {
	threshold := opts.Threshold
	if passing := filterScores(scores, threshold); len(passing) > 0 {
		return passing, types.RerankOutcomeOK, threshold
	}
	if threshold > degradeFloor {
		threshold = math.Max(threshold*degradeFactor, degradeFloor)
		if passing := filterScores(scores, threshold); len(passing) > 0 {
			return passing, types.RerankOutcomeThresholdDegraded, threshold
		}
	}
	if opts.FallbackKeepTop > 0 {
		positive := make([]rerank.RankResult, 0, len(scores))
		for _, s := range scores {
			if s.RelevanceScore > 0 {
				positive = append(positive, s)
			}
		}
		if len(positive) > 0 {
			sort.SliceStable(positive, func(i, j int) bool {
				return positive[i].RelevanceScore > positive[j].RelevanceScore
			})
			if len(positive) > opts.FallbackKeepTop {
				positive = positive[:opts.FallbackKeepTop]
			}
			return positive, types.RerankOutcomeAllBelowThresholdKept, threshold
		}
	}
	if top, ok := bestScore(scores); ok && top.RelevanceScore >= opts.FallbackMinScore {
		return []rerank.RankResult{top}, types.RerankOutcomeFallbackTop1, threshold
	}
	return nil, types.RerankOutcomeAllBelowThreshold, threshold
}

func filterScores(scores []rerank.RankResult, threshold float64) []rerank.RankResult {
	var out []rerank.RankResult
	for _, s := range scores {
		if s.RelevanceScore >= threshold {
			out = append(out, s)
		}
	}
	return out
}

// bestScore returns the highest score. Providers usually return scores
// sorted, but nothing guarantees it.
func bestScore(scores []rerank.RankResult) (rerank.RankResult, bool) {
	if len(scores) == 0 {
		return rerank.RankResult{}, false
	}
	top := scores[0]
	for _, s := range scores[1:] {
		if s.RelevanceScore > top.RelevanceScore {
			top = s
		}
	}
	return top, true
}

// CompositeScoreKey is the Metadata key holding a reranked row's composite
// score before any boost (FAQ boost here, wiki or memory boosts later in the
// chat pipeline) changes Score.
const CompositeScoreKey = "composite_score"

// scoredCopy returns a copy of r whose Score is the composite of the model
// score and its retrieval score, recording both in Metadata.
func scoredCopy(r *types.SearchResult, modelScore, faqBoost float64) *types.SearchResult {
	c := *r
	c.Metadata = maps.Clone(r.Metadata)
	if c.Metadata == nil {
		c.Metadata = make(map[string]string, 3)
	}
	base := r.Score
	c.Metadata["base_score"] = strconv.FormatFloat(base, 'f', 4, 64)
	c.Metadata["model_score"] = strconv.FormatFloat(modelScore, 'f', 4, 64)
	c.Score = CompositeScore(&c, modelScore, base)
	c.Metadata[CompositeScoreKey] = strconv.FormatFloat(c.Score, 'f', 4, 64)
	if faqBoost > 1.0 && c.ChunkType == string(types.ChunkTypeFAQ) {
		c.Metadata["faq_boosted"] = "true"
		c.Metadata["faq_original_score"] = strconv.FormatFloat(c.Score, 'f', 4, 64)
		c.Score = math.Min(c.Score*faqBoost, 1.0)
	}
	return &c
}

// CompositeScore blends the rerank model score with the retrieval score and a
// source weight, clamped to [0, 1]. Graph hits carry no retrieval score (they
// come from entity lookups, not similarity search), so the model score stands
// in for it rather than a made-up constant.
func CompositeScore(r *types.SearchResult, modelScore, baseScore float64) float64 {
	sourceWeight := 1.0
	if strings.EqualFold(r.KnowledgeSource, "web_search") {
		sourceWeight = 0.95
	}
	if r.MatchType == types.MatchTypeGraph {
		baseScore = modelScore
	}
	composite := 0.6*modelScore + 0.3*baseScore + 0.1*sourceWeight
	return math.Min(math.Max(composite, 0), 1)
}

// PreBoostScore returns the score to compare against absolute thresholds such
// as the FAQ direct-answer threshold: the composite score before any boost
// when the row was reranked, and its retrieval score otherwise.
func PreBoostScore(r *types.SearchResult) float64 {
	if r == nil {
		return 0
	}
	if v, ok := r.Metadata[CompositeScoreKey]; ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return r.Score
}

func effectiveMinKeep(v int) int {
	if v < 0 {
		return 0
	}
	if v == 0 {
		return DefaultMinKeep
	}
	return v
}

func effectiveElbowFloor(v float64) float64 {
	if v == 0 {
		return DefaultElbowFloor
	}
	return v
}

// elbowK returns the number of ranked rows to keep before MMR. It keeps every
// row whose score is at least top*floor, but never fewer than minKeep and
// never more than limit. A negative floor disables the elbow; a non-positive
// top score has no cliff to find, so limit is returned.
func elbowK(rows []*types.SearchResult, minKeep int, floor float64, limit int) int {
	n := len(rows)
	if n == 0 {
		return 0
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	minKeep = effectiveMinKeep(minKeep)
	if minKeep > limit {
		minKeep = limit
	}
	if floor < 0 {
		return limit
	}
	if floor == 0 {
		floor = DefaultElbowFloor
	}
	top := 0.0
	for _, r := range rows {
		if r != nil && r.Score > top {
			top = r.Score
		}
	}
	if top <= 0 {
		return limit
	}
	count := 0
	for _, r := range rows {
		if r != nil && r.Score >= top*floor {
			count++
		}
	}
	if count < minKeep {
		count = minKeep
	}
	if count > limit {
		count = limit
	}
	return count
}

// forceIncludeTop re-admits the n highest-retrieval-score candidates that the
// threshold rejected. It returns the extended passing list, the positions that
// were added, and how many were added. Graph hits are never forced: their
// retrieval score is zero and they are preserved by their own path.
func forceIncludeTop(
	passing []rerank.RankResult,
	scores []rerank.RankResult,
	candidates []*types.SearchResult,
	n int,
) ([]rerank.RankResult, map[int]bool, int) {
	if n <= 0 || len(candidates) == 0 {
		return passing, nil, 0
	}
	inPassing := make(map[int]bool, len(passing))
	for _, s := range passing {
		inPassing[s.Index] = true
	}
	scoreByIndex := make(map[int]float64, len(scores))
	for _, s := range scores {
		scoreByIndex[s.Index] = s.RelevanceScore
	}
	order := make([]int, 0, len(candidates))
	for i, r := range candidates {
		if r != nil && r.MatchType != types.MatchTypeGraph {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		return candidates[order[a]].Score > candidates[order[b]].Score
	})
	if len(order) > n {
		order = order[:n]
	}
	alwaysKeep := make(map[int]bool, n)
	added := 0
	out := passing
	for _, idx := range order {
		if inPassing[idx] {
			continue
		}
		out = append(out, rerank.RankResult{Index: idx, RelevanceScore: scoreByIndex[idx]})
		alwaysKeep[idx] = true
		added++
	}
	return out, alwaysKeep, added
}
