package service

import (
	"context"
	"fmt"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// resolveRerankModelID picks the rerank model for a retrieval API request:
// the requested ID, else the tenant RetrievalConfig, else the tenant's first
// rerank model. It returns the ID and its source (types.RerankModelSource*),
// or an empty ID when the tenant has no rerank model.
//
// A requested ID must name an active rerank model of the tenant; anything
// else is the caller's mistake and fails with a bad request instead of
// silently falling back to another model.
func resolveRerankModelID(
	ctx context.Context,
	modelService interfaces.ModelService,
	requested string,
	rc *types.RetrievalConfig,
) (string, string, error) {
	if requested != "" {
		model, err := modelService.GetModelByID(ctx, requested)
		if err != nil || model == nil {
			return "", "", apperrors.NewBadRequestError(
				fmt.Sprintf("rerank model %q not found or not active", requested))
		}
		if model.Type != types.ModelTypeRerank {
			return "", "", apperrors.NewBadRequestError(
				fmt.Sprintf("model %q is a %s model, not a rerank model", requested, model.Type))
		}
		return model.ID, types.RerankModelSourceRequest, nil
	}
	if rc != nil && rc.RerankModelID != "" {
		return rc.RerankModelID, types.RerankModelSourceTenant, nil
	}
	models, err := modelService.ListModels(ctx)
	if err != nil {
		// Auto-detection is best effort: without a model the search still
		// answers, in retrieval order, and the diagnostics say why.
		logger.Warnf(ctx, "Rerank model auto-detection failed: %v", err)
		return "", "", nil
	}
	if model := types.PickDefaultModel(models, types.ModelTypeRerank); model != nil {
		return model.ID, types.RerankModelSourceAuto, nil
	}
	return "", "", nil
}

// HybridSearchWithRerank runs HybridSearch and, when params.Rerank asks for
// it, reranks the fused candidates before cutting to the requested count.
//
// The rerank candidate pool is the top max(top_k, DefaultRetrievalTopK)
// fused chunks, so a small match_count still gives the model a meaningful
// pool to choose from. Context enrichment (parent / nearby / relation
// chunks) runs on the reranked rows only.
func (s *knowledgeBaseService) HybridSearchWithRerank(ctx context.Context,
	id string,
	params types.SearchParams,
) (*types.RetrievalResult, error) {
	if !params.Rerank.IsEnabled() {
		results, err := s.HybridSearch(ctx, id, params)
		if err != nil {
			return nil, err
		}
		out := &types.RetrievalResult{Results: results}
		if params.Rerank != nil {
			out.Meta.Rerank = &types.RerankDiagnostics{
				Outcome:        types.RerankOutcomeDisabled,
				CandidateCount: len(results),
				ResultCount:    len(results),
			}
		}
		return out, nil
	}

	opts := params.Rerank
	params.MatchCount = normalizedMatchCount(params.MatchCount)
	topK := opts.TopK
	if topK <= 0 {
		topK = params.MatchCount
	}
	topK = min(topK, maxRetrievalPoolSize)

	var rc *types.RetrievalConfig
	if tenantInfo, ok := types.TenantInfoFromContext(ctx); ok && tenantInfo != nil {
		rc = tenantInfo.RetrievalConfig
	}
	// Rerank models belong to the caller. A shared KB request executes in
	// the owner's tenant, so resolve models back in the caller's.
	modelCtx := ctx
	if caller := types.CallerFromContext(ctx); caller.TenantID != 0 {
		modelCtx = types.WithExecutionTenant(ctx, caller.TenantID)
	}
	// Resolve before retrieving so a bad model_id costs nothing.
	modelID, modelSource, err := resolveRerankModelID(modelCtx, s.modelService, opts.ModelID, rc)
	if err != nil {
		return nil, err
	}
	threshold := rc.GetEffectiveRerankThreshold()
	if opts.Threshold != nil {
		threshold = *opts.Threshold
	}
	diag := &types.RerankDiagnostics{
		ModelID:            modelID,
		ModelSource:        modelSource,
		Threshold:          threshold,
		EffectiveThreshold: threshold,
	}
	out := &types.RetrievalResult{Meta: types.RetrievalMeta{Rerank: diag}}

	// Recall at least as deep as the rerank asks for: with match_count=5 and
	// rerank.top_k=200 the pool used to stop at the 50-hit floor.
	params.MatchCount = max(params.MatchCount, topK)
	chunks, err := s.hybridSearchCandidates(ctx, id, params)
	if err != nil {
		return nil, err
	}
	if len(chunks) == 0 {
		diag.Outcome = types.RerankOutcomeNoCandidates
		return out, nil
	}
	pool := chunks[:min(len(chunks), maxRetrievalPoolSize)]
	candidates, err := s.processSearchResults(ctx, pool, max(topK, types.DefaultRetrievalTopK), true, params.IncludeLifecycleStates)
	if err != nil {
		return nil, err
	}
	diag.CandidateCount = len(candidates)

	final := s.rerankCandidates(modelCtx, modelID, params.QueryText, candidates, s.rerankSelectOptions(params, threshold, topK), diag)
	diag.ResultCount = len(final)
	logger.Infof(ctx, "Hybrid search rerank: kb=%s model=%s(%s) outcome=%s candidates=%d results=%d",
		secutils.SanitizeForLog(id), modelID, modelSource, diag.Outcome, len(candidates), len(final))

	if params.SkipContextEnrichment || len(final) == 0 {
		out.Results = final
		return out, nil
	}
	out.Results, err = s.enrichRerankedResults(ctx, pool, final, params.IncludeLifecycleStates)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// rerankSelectOptions builds the selection options for a retrieval API
// request: the requested threshold and top_k, fixed deterministic-fallback
// defaults (MinKeep=4, ElbowFloor=0.35, RelativeFloor=0.55), and the same
// image handling the rerank core always had.
func (s *knowledgeBaseService) rerankSelectOptions(
	params types.SearchParams,
	threshold float64,
	topK int,
) reranking.SelectOptions {
	return reranking.SelectOptions{
		Threshold:        threshold,
		TopK:             topK,
		MaxCandidates:    reranking.DefaultMaxCandidates,
		FallbackMinScore: reranking.DefaultFallbackMinScore,
		LoadImage:        s.ReadChunkImage,
		ImageKeepScore:   reranking.ImageKeepScoreFor(params.VectorThreshold),
		MinKeep:          reranking.DefaultMinKeep,
		ElbowFloor:       reranking.DefaultElbowFloor,
		RelativeFloor:    reranking.DefaultRelativeFloor,
		Mode:             reranking.SelectionModeCrossEncoder,
	}
}

// rerankCandidates selects at most opts.TopK rows. A missing model, a load
// failure and a model call failure all degrade to deterministic selection;
// the outcome records the model failure while selection_mode says
// score_fallback. The retrieval order is never returned unfiltered.
func (s *knowledgeBaseService) rerankCandidates(
	ctx context.Context,
	modelID, query string,
	candidates []*types.SearchResult,
	opts reranking.SelectOptions,
	diag *types.RerankDiagnostics,
) []*types.SearchResult {
	if len(candidates) == 0 {
		diag.Outcome = types.RerankOutcomeNoCandidates
		return nil
	}
	// questions_skipped must reach the passages regardless of which path
	// scores them, so mark before any selection.
	s.markSkipGeneratedQuestions(ctx, candidates)

	var scorer rerank.Reranker
	if modelID != "" {
		model, err := s.modelService.GetRerankModel(ctx, modelID)
		if err != nil {
			logger.Warnf(ctx, "Rerank model %s unavailable, using deterministic selection: %v", modelID, err)
			opts.Mode = reranking.SelectionModeScoreFallback
			res := reranking.Select(ctx, nil, query, candidates, opts)
			source := diag.ModelSource
			*diag = res.Diagnostics
			diag.ModelID, diag.ModelSource = modelID, source
			diag.Outcome = types.RerankOutcomeModelUnavailable
			diag.Error = err.Error()
			return res.Results
		}
		scorer = model
	} else {
		opts.Mode = reranking.SelectionModeScoreFallback
	}

	res := reranking.Select(ctx, scorer, query, candidates, opts)
	source := diag.ModelSource
	*diag = res.Diagnostics
	diag.ModelID, diag.ModelSource = modelID, source
	return res.Results
}

// enrichRerankedResults adds the parent / nearby / relation context chunks
// of the reranked rows. processSearchResults rebuilds the primary rows from
// storage, so they are swapped back for the reranked rows, which carry the
// rerank scores and metadata.
func (s *knowledgeBaseService) enrichRerankedResults(
	ctx context.Context,
	pool []*types.IndexWithScore,
	reranked []*types.SearchResult,
	includeStates []string,
) ([]*types.SearchResult, error) {
	byChunkID := make(map[string]*types.IndexWithScore, len(pool))
	for _, c := range pool {
		byChunkID[c.ChunkID] = c
	}
	rerankedByID := make(map[string]*types.SearchResult, len(reranked))
	revisions := make(map[string]int, len(reranked))
	primary := make([]*types.IndexWithScore, 0, len(reranked))
	for _, r := range reranked {
		c, ok := byChunkID[r.ID]
		if !ok {
			continue
		}
		scored := *c
		scored.Score = r.Score
		primary = append(primary, &scored)
		rerankedByID[r.ID] = r
		revisions[r.ID] = r.ContentRevision
	}

	enriched, err := s.processSearchResultsAtRevisions(ctx, primary, len(primary), false, revisions, includeStates)
	if err != nil {
		return nil, err
	}
	for i, r := range enriched {
		if rr, ok := rerankedByID[r.ID]; ok && rr.ContentRevision == r.ContentRevision {
			enriched[i] = rr
		}
	}
	return enriched, nil
}
