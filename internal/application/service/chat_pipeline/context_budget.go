package chatpipeline

import (
	"context"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// defaultContextMinKeep keeps the best passages even when a very small
	// budget cannot fit them: three passages are the smallest context that can
	// still support a grounded answer.
	defaultContextMinKeep = 3
	// maxBudgetImages caps image contexts, which are prioritized and counted
	// separately from the text slots.
	maxBudgetImages = 2
)

// PluginContextBudget caps the passages handed to the model.
type PluginContextBudget struct{}

// NewPluginContextBudget registers the budget stage.
func NewPluginContextBudget(eventManager *EventManager) *PluginContextBudget {
	p := &PluginContextBudget{}
	eventManager.Register(p)
	return p
}

// ActivationEvents returns the event type this plugin handles.
func (p *PluginContextBudget) ActivationEvents() []types.EventType {
	return []types.EventType{types.CONTEXT_BUDGET}
}

// OnEvent trims the active result list to the configured character budget.
func (p *PluginContextBudget) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	if !chatManage.NeedsRetrieval() {
		return next()
	}
	var active []*types.SearchResult
	switch {
	case len(chatManage.MergeResult) > 0:
		active = chatManage.MergeResult
	case len(chatManage.RerankResult) > 0:
		active = chatManage.RerankResult
	default:
		active = chatManage.SearchResult
	}
	if len(active) == 0 || chatManage.ContextMaxChars <= 0 {
		pipelineInfo(ctx, "ContextBudget", "skip", map[string]interface{}{
			"reason":          "disabled_or_empty",
			"max_chars":       chatManage.ContextMaxChars,
			"candidate_count": len(active),
		})
		return next()
	}

	kept := selectBudgetedResults(active, chatManage.ContextMaxChars,
		defaultContextMinKeep, chatManage.ContextMaxPerDocument, chatManage.RerankTopK)
	if len(kept) < len(active) {
		chatManage.RecordRetrievalCut(types.RetrievalStageContextBudget, len(active))
	}
	switch {
	case len(chatManage.MergeResult) > 0:
		chatManage.MergeResult = kept
	case len(chatManage.RerankResult) > 0:
		chatManage.RerankResult = kept
	default:
		chatManage.SearchResult = kept
	}

	pipelineInfo(ctx, "ContextBudget", "output", map[string]interface{}{
		"before":    len(active),
		"after":     len(kept),
		"max_chars": chatManage.ContextMaxChars,
	})
	return next()
}

func isBudgetImage(r *types.SearchResult) bool {
	return r != nil && (r.ImageInfo != "" || searchutil.IsImageEvidence(r))
}

// selectBudgetedResults keeps the leading results within maxChars. Image
// contexts (at most maxBudgetImages) are kept first and are exempt from the
// per-document quota; text results are admitted in ranked order until the
// budget is exhausted, with at least minKeep survivors. A non-positive
// maxChars disables the stage. The returned slice preserves input order.
func selectBudgetedResults(results []*types.SearchResult, maxChars, minKeep, maxPerDoc, topK int) []*types.SearchResult {
	if len(results) == 0 || maxChars <= 0 {
		return results
	}
	if minKeep <= 0 {
		minKeep = defaultContextMinKeep
	}

	docs := make(map[string]struct{}, len(results))
	for _, r := range results {
		if r != nil {
			docs[r.KnowledgeID] = struct{}{}
		}
	}
	docCount := len(docs)
	cap := documentQuotaCap(results, topK, maxPerDoc)

	kept := make(map[int]bool, len(results))
	used := 0
	images := 0
	for i, r := range results {
		if r == nil || !isBudgetImage(r) || images >= maxBudgetImages {
			continue
		}
		kept[i] = true
		images++
		used += runeLen(r.ContextHeader) + runeLen(r.Content)
	}

	perDoc := make(map[string]int, docCount)
	for i := range kept {
		r := results[i]
		if r != nil && !isBudgetImage(r) {
			perDoc[r.KnowledgeID]++
		}
	}

	for i, r := range results {
		if r == nil || kept[i] {
			continue
		}
		if isBudgetImage(r) {
			// Images beyond the priority cap are dropped, never re-admitted as
			// text: the cap is on image contexts, not on how they were ranked.
			continue
		}
		if cap > 0 && docCount >= 2 && perDoc[r.KnowledgeID] >= cap {
			continue
		}
		cost := runeLen(r.ContextHeader) + runeLen(r.Content)
		if used+cost > maxChars && len(kept) >= minKeep {
			break
		}
		kept[i] = true
		used += cost
		perDoc[r.KnowledgeID]++
	}

	// A per-document quota can stop the loop below minKeep (for example three
	// documents with cap 4 and minKeep 3 is fine, but a fixed cap of 1 is not).
	// The minimum always wins: add the next ranked rows ignoring the quota.
	if len(kept) < minKeep {
		for i, r := range results {
			if r == nil || kept[i] || isBudgetImage(r) {
				continue
			}
			kept[i] = true
			if len(kept) >= minKeep {
				break
			}
		}
	}

	out := make([]*types.SearchResult, 0, len(kept))
	for i, r := range results {
		if kept[i] {
			out = append(out, r)
		}
	}
	return out
}
