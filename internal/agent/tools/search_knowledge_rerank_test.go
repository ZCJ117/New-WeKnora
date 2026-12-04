package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/types"
)

// stubReranker returns canned scores (or an error) without any network call.
type stubReranker struct {
	scores    []float64
	err       error
	calls     int
	documents []string
}

func (s *stubReranker) Rerank(
	_ context.Context, _ string, documents []string,
) ([]rerank.RankResult, error) {
	s.calls++
	s.documents = documents
	if s.err != nil {
		return nil, s.err
	}
	out := make([]rerank.RankResult, 0, len(documents))
	for i := range documents {
		score := 0.0
		if i < len(s.scores) {
			score = s.scores[i]
		}
		out = append(out, rerank.RankResult{Index: i, RelevanceScore: score})
	}
	return out, nil
}

func (s *stubReranker) GetModelName() string { return "stub-rerank" }
func (s *stubReranker) GetModelID() string   { return "stub-rerank-id" }

func newRerankTestTool(model rerank.Reranker) *SearchKnowledgeTool {
	return &SearchKnowledgeTool{
		rerankModel: model,
		config: &config.Config{
			Conversation: &config.ConversationConfig{RerankThreshold: 0.3},
		},
	}
}

func newRerankTestResults() []*searchResultWithMeta {
	return []*searchResultWithMeta{
		{SearchResult: &types.SearchResult{ID: "c1", Content: "alpha", Score: 0.02}},
		{SearchResult: &types.SearchResult{ID: "c2", Content: "beta", Score: 0.01}},
	}
}

// A rerank API failure must degrade to the deterministic score fallback
// rather than the raw retrieval order or a chat-model rescoring.
func TestRerankResults_modelErrorUsesScoreFallback(t *testing.T) {
	t.Parallel()
	model := &stubReranker{err: errors.New("upstream 500")}
	tool := newRerankTestTool(model)
	results := newRerankTestResults()

	out, err := tool.rerankResults(context.Background(), "query", results, false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 2 || out[0].ID != "c1" || out[1].ID != "c2" {
		t.Fatalf("score fallback = %#v", out)
	}
	if model.calls != 1 {
		t.Fatalf("expected exactly one rerank call, got %d", model.calls)
	}
}

// Scores below agentRerankFallbackMinScore mean nothing is relevant; the tool
// must return empty instead of resurrecting the candidates.
func TestRerankResults_allBelowFallbackFloorReturnsEmpty(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(&stubReranker{scores: []float64{0.10, 0.04}})

	out, err := tool.rerankResults(context.Background(), "query", newRerankTestResults(), false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("expected no results, got %#v", out)
	}
}

func TestRerankResults_keepsCandidatesAboveThreshold(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(&stubReranker{scores: []float64{0.9, 0.05}})

	out, err := tool.rerankResults(context.Background(), "query", newRerankTestResults(), false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 1 || out[0].ID != "c1" {
		t.Fatalf("expected only the strong candidate, got %#v", out)
	}
}

func TestRerankResults_withoutModelUsesDeterministicSelection(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(nil)
	results := newRerankTestResults()

	out, err := tool.rerankResults(context.Background(), "query", results, false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 2 || out[0].ID != "c1" || out[1].ID != "c2" {
		t.Fatalf("deterministic selection = %#v", out)
	}
}

func TestRerankResults_withoutModelDropsRelativeTail(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(nil)
	results := []*searchResultWithMeta{
		{SearchResult: &types.SearchResult{ID: "c1", Content: "alpha", Score: 0.9}},
		{SearchResult: &types.SearchResult{ID: "c2", Content: "beta", Score: 0.8}},
		{SearchResult: &types.SearchResult{ID: "c3", Content: "gamma", Score: 0.7}},
		{SearchResult: &types.SearchResult{ID: "c4", Content: "delta", Score: 0.2}},
		{SearchResult: &types.SearchResult{ID: "c5", Content: "epsilon", Score: 0.1}},
		{SearchResult: &types.SearchResult{ID: "c6", Content: "zeta", Score: 0.05}},
	}
	out, err := tool.rerankResults(context.Background(), "query", results, false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 4 {
		t.Fatalf("kept %d results, want 4 (MinKeep)", len(out))
	}
}

func TestRerankResults_keywordModeWithoutModelIsPassthrough(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(nil)
	results := newRerankTestResults()
	out, err := tool.rerankResults(context.Background(), "ERR_4012", results, true)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != len(results) || out[0] != results[0] {
		t.Fatalf("keyword passthrough changed results: %#v", out)
	}
}

// Execute must surface rerank_rejected through Data and the empty statement
// when the model scores every retrieved candidate below the fallback floor.
func TestExecuteReportsRerankRejection(t *testing.T) {
	t.Parallel()
	model := &stubReranker{scores: []float64{0.10, 0.04}}
	svc := &stubKnowledgeBaseService{
		results: []*types.SearchResult{
			{
				ID: "c1", Content: "comments section", KnowledgeID: "d1", KnowledgeBaseID: "kb-1",
				KnowledgeTitle: "Show HN: Echo", Score: 0.8,
			},
			{
				ID: "c2", Content: "unrelated notes", KnowledgeID: "d2", KnowledgeBaseID: "kb-1",
				KnowledgeTitle: "Other", Score: 0.7,
			},
		},
	}
	tool := NewSearchKnowledgeTool(
		svc, nil, nil,
		types.SearchTargets{{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1,
		}},
		model,
		&config.Config{Conversation: &config.ConversationConfig{RerankThreshold: 0.3}},
	)
	res, err := tool.Execute(context.Background(), json.RawMessage(
		`{"query":"Why does Echo use open-weight models to cut cost?"}`,
	))
	if err != nil || res == nil || !res.Success {
		t.Fatalf("Execute: res=%+v err=%v", res, err)
	}
	if got, _ := res.Data["rerank_rejected"].(int); got != 2 {
		t.Fatalf("rerank_rejected = %v, want 2; data=%+v", res.Data["rerank_rejected"], res.Data)
	}
	if !strings.Contains(res.Output, "found 2 candidate chunks") ||
		!strings.Contains(res.Output, "Repeating the same query") ||
		!strings.Contains(res.Output, "mode=keyword") {
		t.Fatalf("empty statement = %q", res.Output)
	}
	if strings.Contains(res.Output, "switching mode will not help") {
		t.Fatalf("statement must not forbid a keyword retry: %q", res.Output)
	}
}

func TestRerankThreshold_default(t *testing.T) {
	t.Parallel()
	tool := &SearchKnowledgeTool{}
	if got := tool.rerankThreshold(); got != reranking.DefaultThreshold {
		t.Fatalf("default threshold = %v, want %v", got, reranking.DefaultThreshold)
	}
}

type failingSearchKBService struct {
	stubKnowledgeBaseService
	err error
}

func (s *failingSearchKBService) HybridSearch(
	context.Context, string, types.SearchParams,
) ([]*types.SearchResult, error) {
	return nil, s.err
}

// A search that failed is not an empty search: the model must not read a
// vector-store outage as "the knowledge base has no answer".
func TestExecuteReportsSearchFailure(t *testing.T) {
	t.Parallel()
	tool := NewSearchKnowledgeTool(
		&failingSearchKBService{err: errors.New("vector store unavailable")}, nil, nil,
		types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1}},
		nil, &config.Config{Conversation: &config.ConversationConfig{}},
	)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"refund policy"}`))
	if err != nil || res == nil {
		t.Fatalf("Execute: res=%+v err=%v", res, err)
	}
	if res.Success || !strings.Contains(res.Error, "vector store unavailable") ||
		!strings.Contains(res.Error, "not evidence") {
		t.Fatalf("failure not reported: %+v", res)
	}
}

// Without a model the agent search still runs the deterministic selection:
// the relevance tail is cut and graph hits survive.
func TestExecuteWithoutModelUsesDeterministicSelection(t *testing.T) {
	t.Parallel()
	svc := &stubKnowledgeBaseService{
		results: []*types.SearchResult{
			{ID: "c1", Content: "alpha", KnowledgeID: "d1", KnowledgeBaseID: "kb-1", Score: 0.9},
			{ID: "c2", Content: "beta", KnowledgeID: "d2", KnowledgeBaseID: "kb-1", Score: 0.8},
			{ID: "c3", Content: "gamma", KnowledgeID: "d3", KnowledgeBaseID: "kb-1", Score: 0.7},
			{ID: "c4", Content: "delta", KnowledgeID: "d4", KnowledgeBaseID: "kb-1", Score: 0.6},
			{ID: "c5", Content: "epsilon", KnowledgeID: "d5", KnowledgeBaseID: "kb-1", Score: 0.2},
			{ID: "c6", Content: "zeta", KnowledgeID: "d6", KnowledgeBaseID: "kb-1", Score: 0.1},
			{ID: "g1", Content: "graph link", KnowledgeID: "d7", KnowledgeBaseID: "kb-1", Score: 0.1,
				MatchType: types.MatchTypeGraph},
		},
	}
	tool := NewSearchKnowledgeTool(
		svc, nil, nil,
		types.SearchTargets{{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1,
		}},
		nil,
		&config.Config{Conversation: &config.ConversationConfig{RerankThreshold: 0.3}},
	)
	res, err := tool.Execute(context.Background(), json.RawMessage(
		`{"query":"Why does Echo use open-weight models to cut cost?","limit":30}`,
	))
	if err != nil || res == nil || !res.Success {
		t.Fatalf("Execute: res=%+v err=%v", res, err)
	}
	ids := map[string]bool{}
	for _, r := range res.Data["results"].([]map[string]interface{}) {
		ids[r["chunk_id"].(string)] = true
	}
	if !ids["c1"] || !ids["g1"] {
		t.Fatalf("best hit or graph hit dropped: %v", ids)
	}
	if ids["c5"] || ids["c6"] {
		t.Fatalf("relative tail was not cut: %v", ids)
	}
	if got, _ := res.Data["rerank_rejected"].(int); got != 0 {
		t.Fatalf("rerank_rejected = %d, want 0", got)
	}
}

// In keyword mode without a model the hits are not filtered or truncated.
func TestExecuteKeywordWithoutModelIsPassthrough(t *testing.T) {
	t.Parallel()
	svc := &stubKnowledgeBaseService{
		results: []*types.SearchResult{
			{ID: "c1", Content: "ERR_4012 alpha", KnowledgeID: "d1", KnowledgeBaseID: "kb-1", Score: 0.9},
			{ID: "c2", Content: "beta", KnowledgeID: "d2", KnowledgeBaseID: "kb-1", Score: 0.8},
			{ID: "c3", Content: "gamma", KnowledgeID: "d3", KnowledgeBaseID: "kb-1", Score: 0.7},
			{ID: "c4", Content: "ERR_4012 delta", KnowledgeID: "d4", KnowledgeBaseID: "kb-1", Score: 0.1},
			{ID: "c5", Content: "epsilon", KnowledgeID: "d5", KnowledgeBaseID: "kb-1", Score: 0.05},
		},
	}
	tool := NewSearchKnowledgeTool(
		svc, nil, nil,
		types.SearchTargets{{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1,
		}},
		nil,
		&config.Config{Conversation: &config.ConversationConfig{RerankThreshold: 0.3}},
	)
	res, err := tool.Execute(context.Background(), json.RawMessage(
		`{"query":"ERR_4012","mode":"keyword","limit":30}`,
	))
	if err != nil || res == nil || !res.Success {
		t.Fatalf("Execute: res=%+v err=%v", res, err)
	}
	ids := map[string]bool{}
	for _, r := range res.Data["results"].([]map[string]interface{}) {
		ids[r["chunk_id"].(string)] = true
	}
	for _, want := range []string{"c1", "c2", "c3", "c4", "c5"} {
		if !ids[want] {
			t.Fatalf("keyword passthrough dropped %s: %v", want, ids)
		}
	}
}

// In keyword mode the rerank model orders exact-term hits but does not reject
// them: identifiers score low with rerank models.
func TestRerankResults_keywordModeOrdersWithoutFiltering(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(&stubReranker{scores: []float64{0.01, 0.05}})

	out, err := tool.rerankResults(context.Background(), "ERR_4012", newRerankTestResults(), true)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 2 || out[0].ID != "c2" {
		t.Fatalf("expected both hits ordered by model score, got %#v", out)
	}
}

func TestEmptySearchStatementDoesNotSendKeywordModeBackToKeyword(t *testing.T) {
	t.Parallel()
	msg := emptySearchStatement("ERR_4012", map[string]interface{}{"mode": SearchModeKeyword}, 1)
	if strings.Contains(msg, "retry with mode=keyword") {
		t.Fatalf("keyword-mode statement suggests keyword mode: %q", msg)
	}
}
