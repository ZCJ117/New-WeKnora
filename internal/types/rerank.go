package types

import (
	"errors"
	"fmt"
)

// RerankOptions is the per-request rerank control shared by the retrieval
// APIs (knowledge-search and hybrid-search).
//
// On hybrid-search, an absent object means "no rerank" (the endpoint is a raw
// recall primitive). On knowledge-search, an absent object means "rerank with
// the tenant configuration", which is what the endpoint has always done.
type RerankOptions struct {
	// Enabled turns the rerank stage off when explicitly false. Nil means on.
	Enabled *bool `json:"enabled,omitempty"`
	// ModelID selects the rerank model. Empty falls back to the tenant
	// RetrievalConfig, then to the first rerank model of the tenant.
	ModelID string `json:"model_id,omitempty"`
	// TopK caps the reranked results. Zero uses the endpoint's result count.
	TopK int `json:"top_k,omitempty"`
	// Threshold is the minimum rerank model score. Nil uses the tenant
	// RetrievalConfig. A pointer because 0 and negative scores are valid.
	Threshold *float64 `json:"threshold,omitempty"`
}

// IsEnabled reports whether the options ask for a rerank stage. A nil
// receiver is not enabled; callers decide what an absent object means.
func (o *RerankOptions) IsEnabled() bool {
	return o != nil && (o.Enabled == nil || *o.Enabled)
}

// Validate rejects option values no request can mean. A nil receiver is valid.
func (o *RerankOptions) Validate() error {
	if o != nil && o.TopK < 0 {
		return errors.New("rerank.top_k must not be negative")
	}
	if o != nil && o.TopK > MaxRequestedResults {
		return fmt.Errorf("rerank.top_k must not exceed %d", MaxRequestedResults)
	}
	return nil
}

// RerankOutcome says what the rerank stage did with a request.
type RerankOutcome string

const (
	// RerankOutcomeOK means results passed the threshold and were reranked.
	RerankOutcomeOK RerankOutcome = "ok"
	// RerankOutcomeThresholdDegraded means nothing passed the requested
	// threshold, so a lower one was applied.
	RerankOutcomeThresholdDegraded RerankOutcome = "threshold_degraded"
	// RerankOutcomeFallbackTop1 means nothing passed any threshold and only the
	// best candidate was kept.
	RerankOutcomeFallbackTop1 RerankOutcome = "fallback_top1"
	// RerankOutcomeAllBelowThreshold means the model rejected every candidate
	// and the result is empty.
	RerankOutcomeAllBelowThreshold RerankOutcome = "all_below_threshold"
	// RerankOutcomeAllBelowThresholdKept means the model rejected every
	// candidate, so the strongest positive-scoring candidates were kept as a
	// weak-relevance subset instead of returning nothing.
	RerankOutcomeAllBelowThresholdKept RerankOutcome = "all_below_threshold_kept"
	// RerankOutcomeModelError means the rerank call failed and the retrieval
	// order was returned instead.
	RerankOutcomeModelError RerankOutcome = "model_error"
	// RerankOutcomeModelUnavailable means the configured model could not be
	// loaded and the retrieval order was returned instead.
	RerankOutcomeModelUnavailable RerankOutcome = "model_unavailable"
	// RerankOutcomeNoModel means rerank was wanted but the tenant has no rerank
	// model, so the retrieval order was returned.
	RerankOutcomeNoModel RerankOutcome = "no_model"
	// RerankOutcomeDisabled means the request turned rerank off.
	RerankOutcomeDisabled RerankOutcome = "disabled"
	// RerankOutcomeNoCandidates means retrieval returned nothing to rerank.
	RerankOutcomeNoCandidates RerankOutcome = "no_candidates"
	// RerankOutcomeScoreFallback means no rerank model scored the candidates;
	// the selector ranked them with retrieval evidence (VectorScore / relative
	// RRF score) and still applied elbow + MMR.
	RerankOutcomeScoreFallback RerankOutcome = "score_fallback"
	// RerankOutcomeLLMFallback means a chat model produced listwise relevance
	// scores because no cross-encoder was available.
	RerankOutcomeLLMFallback RerankOutcome = "llm_fallback"
)

// Rerank model ID sources reported in RerankDiagnostics.ModelSource.
const (
	RerankModelSourceRequest = "request"
	RerankModelSourceTenant  = "tenant"
	RerankModelSourceAuto    = "auto"
)

// RerankDiagnostics reports what the rerank stage did, so an empty or
// unexpectedly ordered result can be explained to API callers.
type RerankDiagnostics struct {
	// Applied is true when rerank scores decided the returned order.
	Applied bool          `json:"applied"`
	Outcome RerankOutcome `json:"outcome"`
	// ModelID and ModelSource (request / tenant / auto) identify the model.
	ModelID     string `json:"model_id,omitempty"`
	ModelSource string `json:"model_source,omitempty"`
	// Threshold is the requested minimum score; EffectiveThreshold is the one
	// applied after degradation.
	Threshold          float64 `json:"threshold"`
	EffectiveThreshold float64 `json:"effective_threshold"`
	// TopScore is the best rerank model score among the candidates.
	TopScore       float64 `json:"top_score"`
	CandidateCount int     `json:"candidate_count"`
	ResultCount    int     `json:"result_count"`
	// ImagesScored counts image hits a multimodal reranker scored by their
	// image; ImagesKept the pictorial image hits kept over a text reranker's
	// rejection on their vector's evidence.
	ImagesScored int `json:"images_scored,omitempty"`
	ImagesKept   int `json:"images_kept,omitempty"`
	// Error carries the reason for model_error / model_unavailable.
	Error string `json:"error,omitempty"`

	// SelectionMode is cross_encoder / llm_fallback / score_fallback / disabled.
	SelectionMode string `json:"selection_mode,omitempty"`
	// ElbowK is the number of rows kept after the score-cliff cut.
	ElbowK int `json:"elbow_k,omitempty"`
	// ElbowFloor is the coefficient applied to the top score.
	ElbowFloor float64 `json:"elbow_floor,omitempty"`
	// RelativeFloor is the fallback threshold used only by score_fallback.
	RelativeFloor float64 `json:"relative_floor,omitempty"`
	// MinKeep is the effective minimum number of rows kept before MMR.
	MinKeep int `json:"min_keep,omitempty"`
	// AlwaysKeepTop is the effective number of retrieval-top rows protected
	// from an LLM judge's rejection.
	AlwaysKeepTop int `json:"always_keep_top,omitempty"`
	// DroppedByElbow and DroppedByThreshold explain the cut for attribution.
	DroppedByElbow     int `json:"dropped_by_elbow,omitempty"`
	DroppedByThreshold int `json:"dropped_by_threshold,omitempty"`
	// LLMModelID / LLMCandidateCount / LLMLatencyMS / LLMError describe the
	// optional listwise fallback.
	LLMModelID        string `json:"llm_model_id,omitempty"`
	LLMCandidateCount int    `json:"llm_candidate_count,omitempty"`
	LLMLatencyMS      int64  `json:"llm_latency_ms,omitempty"`
	LLMError          string `json:"llm_error,omitempty"`
}

// RetrievalMeta is the diagnostic envelope returned beside retrieval API
// results.
type RetrievalMeta struct {
	Rerank *RerankDiagnostics `json:"rerank,omitempty"`
}

// RetrievalResult is a retrieval API result with its diagnostics.
type RetrievalResult struct {
	Results []*SearchResult
	Meta    RetrievalMeta
}

// KnowledgeSearchOptions are the caller overrides accepted by the
// knowledge-search API. Zero values keep the tenant RetrievalConfig.
type KnowledgeSearchOptions struct {
	// VectorThreshold and KeywordThreshold override the recall thresholds.
	VectorThreshold  *float64
	KeywordThreshold *float64
	// MatchCount is the number of results to return.
	MatchCount           int
	DisableKeywordsMatch bool
	DisableVectorMatch   bool
	// ParentSlotAggregation collapses same-parent child hits into one top-k
	// slot. Off by default.
	ParentSlotAggregation bool
	// Rerank overrides the rerank stage. Nil reranks with the tenant config.
	Rerank *RerankOptions
	// QueryImage, when set, is the raw bytes of an image used as the vector
	// query instead of Query text: recall runs in the same image vector space
	// the index stored image_vector chunks in, so a page can find similar
	// pages. Query text still feeds keyword recall and rerank. Empty keeps the
	// existing text-only behaviour.
	QueryImage []byte
	// QueryImageMediaType is the image's MIME type (e.g. "image/png"),
	// resolved from the request when QueryImage is set.
	QueryImageMediaType string
}
