package chatpipeline

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// PluginRerank implements reranking functionality for chat pipeline
type PluginRerank struct {
	modelService interfaces.ModelService // Service to access rerank models
	// kbService reads the images of image hits for a reranker that scores
	// images. Nil scores them by their text.
	kbService interfaces.KnowledgeBaseService
}

// NewPluginRerank creates a new rerank plugin instance
func NewPluginRerank(
	eventManager *EventManager, modelService interfaces.ModelService, kbService interfaces.KnowledgeBaseService,
) *PluginRerank {
	res := &PluginRerank{
		modelService: modelService,
		kbService:    kbService,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns the event types this plugin handles
func (p *PluginRerank) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHUNK_RERANK}
}

// OnEvent handles reranking events in the chat pipeline
func (p *PluginRerank) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	if !chatManage.NeedsRetrieval() {
		return next()
	}
	pipelineInfo(ctx, "Rerank", "input", map[string]interface{}{
		"session_id":    chatManage.SessionID,
		"candidate_cnt": len(chatManage.SearchResult),
		"rerank_model":  chatManage.RerankModelID,
		"rerank_thresh": chatManage.RerankThreshold,
		"rewrite_query": chatManage.RewriteQuery,
	})
	diag := &types.RerankDiagnostics{
		ModelID:            chatManage.RerankModelID,
		Threshold:          chatManage.RerankThreshold,
		EffectiveThreshold: chatManage.RerankThreshold,
		CandidateCount:     len(chatManage.SearchResult),
		ResultCount:        len(chatManage.SearchResult),
	}
	chatManage.RerankDiagnostics = diag
	if len(chatManage.SearchResult) == 0 {
		diag.Outcome = types.RerankOutcomeNoCandidates
		pipelineInfo(ctx, "Rerank", "skip", map[string]interface{}{
			"reason": "empty_search_result",
		})
		return next()
	}
	if !chatManage.EnableRerank {
		diag.Outcome = types.RerankOutcomeDisabled
		diag.SelectionMode = string(reranking.SelectionModeDisabled)
		pipelineInfo(ctx, "Rerank", "skip", map[string]interface{}{
			"reason": "disabled",
		})
		return next()
	}

	mode := reranking.SelectionModeScoreFallback
	var scorer rerank.Reranker
	var modelErr error
	if chatManage.RerankModelID != "" {
		m, err := p.modelService.GetRerankModel(ctx, chatManage.RerankModelID)
		if err == nil {
			scorer, mode = m, reranking.SelectionModeCrossEncoder
		} else {
			modelErr = err
			pipelineWarn(ctx, "Rerank", "get_model_fallback", map[string]interface{}{
				"model_id": chatManage.RerankModelID,
				"error":    err.Error(),
			})
		}
	}
	llmModelID := ""
	if scorer == nil && chatManage.RerankLLMFallback {
		llm, err := p.resolveLLMReranker(ctx, chatManage)
		if err == nil {
			scorer, mode = llm, reranking.SelectionModeLLMFallback
			llmModelID = llm.GetModelID()
		} else {
			diag.LLMError = err.Error()
			if modelErr == nil {
				modelErr = err
			}
		}
	}

	rerankCtx, rerankSpan := langfuse.GetManager().StartSpan(ctx, langfuse.SpanOptions{
		Name: "rerank",
		Input: map[string]interface{}{
			"query":           chatManage.RewriteQuery,
			"candidate_count": len(chatManage.SearchResult),
			"rerank_model_id": chatManage.RerankModelID,
			"threshold":       chatManage.RerankThreshold,
			"rerank_top_k":    chatManage.RerankTopK,
			"faq_priority":    chatManage.FAQPriorityEnabled,
			"faq_score_boost": chatManage.FAQScoreBoost,
		},
		Metadata: map[string]interface{}{
			"session_id": chatManage.SessionID,
		},
	})
	ctx = rerankCtx

	logRerankInputScoreSample(ctx, chatManage.SearchResult)
	p.skipDisabledGeneratedQuestions(ctx, chatManage.SearchResult)

	opts := reranking.SelectOptions{
		Threshold:        chatManage.RerankThreshold,
		TopK:             max(1, chatManage.RerankTopK),
		MaxCandidates:    max(reranking.DefaultMaxCandidates, chatManage.RerankTopK),
		FallbackMinScore: reranking.FallbackMinScore(chatManage.SearchTargets.HasRecallThresholdOverride()),
		ImageKeepScore:   reranking.ImageKeepScoreFor(chatManage.VectorThreshold),
		FallbackKeepTop:  chatManage.RerankFallbackKeepTop,
		MinKeep:          chatManage.RerankMinKeep,
		ElbowFloor:       chatManage.RerankElbowFloor,
		RelativeFloor:    chatManage.RerankRelativeFloor,
		Mode:             mode,
	}
	if mode == reranking.SelectionModeLLMFallback {
		opts.MaxCandidates = chatManage.RerankLLMMaxCandidates
		if opts.MaxCandidates <= 0 {
			opts.MaxCandidates = 20
		}
		opts.AlwaysKeepTop = chatManage.RerankLLMKeepTop
		if opts.AlwaysKeepTop == 0 {
			opts.AlwaysKeepTop = 3
		}
		if opts.AlwaysKeepTop < 0 {
			opts.AlwaysKeepTop = 0
		}
	}
	if p.kbService != nil {
		opts.LoadImage = p.kbService.ReadChunkImage
	}
	if chatManage.FAQPriorityEnabled {
		opts.FAQScoreBoost = chatManage.FAQScoreBoost
	}
	llmErr := diag.LLMError
	res := reranking.Select(ctx, scorer, chatManage.RewriteQuery, chatManage.SearchResult, opts)
	*diag = res.Diagnostics
	diag.ModelID = chatManage.RerankModelID
	diag.LLMModelID = llmModelID
	diag.LLMError = llmErr
	if scorer == nil && chatManage.RerankModelID != "" && modelErr != nil {
		diag.Outcome = types.RerankOutcomeModelUnavailable
		diag.Error = modelErr.Error()
		diag.SelectionMode = string(reranking.SelectionModeScoreFallback)
	}
	if mode == reranking.SelectionModeLLMFallback && diag.Outcome == types.RerankOutcomeModelError {
		diag.LLMError = diag.Error
		diag.Outcome = types.RerankOutcomeScoreFallback
		diag.Error = ""
		diag.SelectionMode = string(reranking.SelectionModeScoreFallback)
	}

	chatManage.RerankResult = res.Results
	for i := 0; i < min(3, len(res.Scored)); i++ {
		pipelineInfo(ctx, "Rerank", "composite_top", map[string]interface{}{
			"rank":        i + 1,
			"chunk_id":    res.Scored[i].ID,
			"base_score":  res.Scored[i].Metadata["base_score"],
			"final_score": fmt.Sprintf("%.4f", res.Scored[i].Score),
		})
	}
	rerankSpan.Finish(buildRerankSpanOutput(res, chatManage), nil, nil)

	if len(chatManage.RerankResult) == 0 {
		pipelineWarn(ctx, "Rerank", "output", map[string]interface{}{
			"filtered_cnt": 0,
			"outcome":      diag.Outcome,
			"top_score":    diag.TopScore,
			"threshold":    diag.EffectiveThreshold,
		})
		return ErrSearchNothing
	}
	// Rerank drops candidates before FILTER_TOP_K ever runs: threshold
	// rejection, the MaxCandidates cap and the MMR top-k all hide passage
	// candidates that retrieval produced. Record the cut from the pool the
	// stage received so the prompt can say its passages are a subset, whether
	// or not FILTER_TOP_K finds anything left to cut.
	if dropped := len(chatManage.SearchResult) - len(chatManage.RerankResult); dropped > 0 {
		chatManage.RecordRetrievalCut(types.RetrievalStageRerank, len(chatManage.SearchResult))
		pipelineInfo(ctx, "Rerank", "truncation", map[string]interface{}{
			"stage":            types.RetrievalStageRerank,
			"candidates":       len(chatManage.SearchResult),
			"kept":             len(chatManage.RerankResult),
			"dropped":          dropped,
			"elbow_k":          diag.ElbowK,
			"dropped_by_elbow": diag.DroppedByElbow,
		})
	}
	pipelineInfo(ctx, "Rerank", "output", map[string]interface{}{
		"filtered_cnt": len(chatManage.RerankResult),
		"outcome":      diag.Outcome,
	})
	return next()
}

func buildRerankSpanOutput(res *reranking.Result, chatManage *types.ChatManage) map[string]interface{} {
	candidates, passages, modelScores := res.Candidates, res.Passages, res.ModelScores
	modelRows := make([]map[string]interface{}, 0, len(modelScores))
	for i, rr := range modelScores {
		row := map[string]interface{}{
			"rank":        i + 1,
			"index":       rr.Index,
			"model_score": rr.RelevanceScore,
		}
		if rr.Index >= 0 && rr.Index < len(candidates) {
			row["chunk_id"] = candidates[rr.Index].ID
			row["knowledge_id"] = candidates[rr.Index].KnowledgeID
			row["knowledge_title"] = candidates[rr.Index].KnowledgeTitle
			row["match_type"] = candidates[rr.Index].MatchType
			row["retrieval_score"] = candidates[rr.Index].Score
			if rr.Index < len(passages) {
				row["preview"] = langfuse.TruncateRunes(passages[rr.Index], 160)
			}
		}
		modelRows = append(modelRows, row)
	}

	out := map[string]interface{}{
		"candidate_count":      len(candidates),
		"model_result_count":   len(modelScores),
		"composite_count":      len(res.Scored),
		"final_count":          len(res.Results),
		"threshold":            chatManage.RerankThreshold,
		"effective_threshold":  res.Diagnostics.EffectiveThreshold,
		"rerank_top_k":         chatManage.RerankTopK,
		"outcome":              res.Diagnostics.Outcome,
		"threshold_degraded":   res.Diagnostics.Outcome == types.RerankOutcomeThresholdDegraded,
		"selection_mode":       res.Diagnostics.SelectionMode,
		"elbow_k":              res.Diagnostics.ElbowK,
		"dropped_by_elbow":     res.Diagnostics.DroppedByElbow,
		"dropped_by_threshold": res.Diagnostics.DroppedByThreshold,
		"passages_preview":     langfuse.SummarizePassagePreviews(candidates, passages, 25),
		"model_scores":         langfuse.SummarizeRankScores(modelRows, 50),
		"composite_results":    langfuse.SummarizeSearchResults(res.Scored, 25),
		"final_results":        langfuse.SummarizeSearchResults(res.Results, 25),
	}
	if len(modelScores) > 50 {
		out["model_scores_truncated"] = len(modelScores) - 50
	}
	if res.Diagnostics.SelectionMode == string(reranking.SelectionModeScoreFallback) {
		delete(out, "model_scores")
		delete(out, "passages_preview")
	}
	return out
}

// resolveLLMReranker picks the configured LLM rerank model, then the request
// chat model, then the tenant's default knowledge-QA model. It returns nil, err
// when none can be loaded; the caller then uses score_fallback.
func (p *PluginRerank) resolveLLMReranker(
	ctx context.Context, cm *types.ChatManage,
) (rerank.Reranker, error) {
	if p.modelService == nil {
		return nil, fmt.Errorf("model service unavailable")
	}
	modelCtx := cm.ChatModelContext(ctx)
	ids := make([]string, 0, 2)
	if cm.RerankLLMModelID != "" {
		ids = append(ids, cm.RerankLLMModelID)
	}
	if cm.ChatModelID != "" && cm.ChatModelID != cm.RerankLLMModelID {
		ids = append(ids, cm.ChatModelID)
	}
	if len(ids) == 0 {
		models, err := p.modelService.ListModels(modelCtx)
		if err != nil {
			return nil, err
		}
		if m := types.PickDefaultModel(models, types.ModelTypeKnowledgeQA); m != nil {
			ids = append(ids, m.ID)
		}
	}
	var lastErr error
	for _, id := range ids {
		model, err := p.modelService.GetChatModel(modelCtx, id)
		if err != nil {
			lastErr = err
			continue
		}
		scorer := reranking.NewLLMListwiseReranker(model, reranking.LLMListwiseOptions{
			MaxCandidates: cm.RerankLLMMaxCandidates,
			Timeout:       cm.RerankLLMTimeout,
			PassageChars:  cm.RerankLLMPassageChars,
		})
		if scorer == nil {
			lastErr = fmt.Errorf("chat model %s is not usable", id)
			continue
		}
		return scorer, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no chat model available")
	}
	return nil, lastErr
}

// skipDisabledGeneratedQuestions applies the live question-generation switch
// to passages that were added after hybrid search, such as graph hits.
func (p *PluginRerank) skipDisabledGeneratedQuestions(ctx context.Context, results []*types.SearchResult) {
	if p.kbService == nil || len(results) == 0 {
		return
	}
	ids := types.SearchResultKnowledgeBaseIDs(results)
	if len(ids) == 0 {
		return
	}
	kbs, err := p.kbService.GetKnowledgeBasesByIDsOnly(ctx, ids)
	if err != nil {
		pipelineWarn(ctx, "Rerank", "question_generation_lookup", map[string]interface{}{
			"error": err.Error(),
		})
		return
	}
	types.ApplySkipGeneratedQuestions(results, types.QuestionGenerationOffIDs(kbs))
}

func logRerankInputScoreSample(ctx context.Context, results []*types.SearchResult) {
	const maxLogRows = 8
	limit := min(maxLogRows, len(results))
	for i := 0; i < limit; i++ {
		sr := results[i]
		pipelineInfo(ctx, "Rerank", "input_score", map[string]interface{}{
			"index":      i,
			"chunk_id":   sr.ID,
			"score":      fmt.Sprintf("%.4f", sr.Score),
			"match_type": sr.MatchType,
		})
	}
	if len(results) > limit {
		pipelineInfo(ctx, "Rerank", "input_score_summary", map[string]interface{}{
			"total":     len(results),
			"logged":    limit,
			"truncated": len(results) - limit,
		})
	}
}
