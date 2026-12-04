package chatpipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func TestPluginRerankPassesPrecisionConfig(t *testing.T) {
	cm := rerankChatManage(0.3)
	cm.RerankTopK = 10
	cm.RerankMinKeep = 2
	cm.RerankElbowFloor = 0.5
	cm.PipelineState.SearchResult = []*types.SearchResult{
		{ID: "c1", Content: "one", Score: 0.5},
		{ID: "c2", Content: "two", Score: 0.5},
		{ID: "c3", Content: "three", Score: 0.5},
		{ID: "c4", Content: "four", Score: 0.5},
		{ID: "c5", Content: "five", Score: 0.5},
	}
	plugin := &PluginRerank{modelService: &rerankOnlyModelService{
		reranker: &fixedReranker{scores: []float64{0.9, 0.8, 0.7, 0.2, 0.1}},
	}}
	if err := plugin.OnEvent(context.Background(), types.CHUNK_RERANK, cm, func() *PluginError { return nil }); err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	if cm.RerankDiagnostics.ElbowK != 3 {
		t.Fatalf("elbow_k = %d, want 3", cm.RerankDiagnostics.ElbowK)
	}
	if cm.RerankDiagnostics.MinKeep != 2 || cm.RerankDiagnostics.ElbowFloor != 0.5 {
		t.Fatalf("diagnostics = %+v", cm.RerankDiagnostics)
	}
	if len(cm.RerankResult) != 3 {
		t.Fatalf("results = %d, want 3", len(cm.RerankResult))
	}
}

type stubChatModel struct {
	content string
	err     error
	calls   int
}

func (s *stubChatModel) Chat(context.Context, []chat.Message, *chat.ChatOptions) (*types.ChatResponse, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &types.ChatResponse{Content: s.content}, nil
}
func (s *stubChatModel) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not used")
}
func (s *stubChatModel) GetModelName() string { return "stub-chat" }
func (s *stubChatModel) GetModelID() string   { return "chat-1" }

type rerankChatModelService struct {
	interfaces.ModelService
	reranker  rerank.Reranker
	rerankErr error
	chatModel chat.Chat
	chatErr   error
}

func (s *rerankChatModelService) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return s.reranker, s.rerankErr
}
func (s *rerankChatModelService) GetChatModel(context.Context, string) (chat.Chat, error) {
	return s.chatModel, s.chatErr
}

func TestPluginRerankUsesLLMFallbackWithoutRerankModel(t *testing.T) {
	llm := &stubChatModel{content: `{"scores":[{"index":0,"score":0.9},{"index":1,"score":0.05}]}`}
	plugin := &PluginRerank{modelService: &rerankChatModelService{chatModel: llm}}
	cm := rerankChatManage(0.3)
	cm.RerankModelID = ""
	cm.RerankLLMFallback = true
	cm.ChatModelID = "chat-1"
	cm.RerankLLMKeepTop = -1 // disable keep-top so the threshold is observable

	if err := plugin.OnEvent(context.Background(), types.CHUNK_RERANK, cm, func() *PluginError { return nil }); err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	if cm.RerankDiagnostics.SelectionMode != "llm_fallback" ||
		cm.RerankDiagnostics.Outcome != types.RerankOutcomeLLMFallback {
		t.Fatalf("diagnostics = %+v", cm.RerankDiagnostics)
	}
	if cm.RerankDiagnostics.LLMModelID != "chat-1" || llm.calls != 1 {
		t.Fatalf("llm diagnostics = %+v calls=%d", cm.RerankDiagnostics, llm.calls)
	}
	if len(cm.RerankResult) != 1 || cm.RerankResult[0].ID != "c1" {
		t.Fatalf("results = %+v", cm.RerankResult)
	}
}

func TestPluginRerankLLMFailureUsesScoreFallback(t *testing.T) {
	plugin := &PluginRerank{modelService: &rerankChatModelService{
		chatModel: &stubChatModel{err: errors.New("timeout")},
	}}
	cm := rerankChatManage(0.3)
	cm.RerankModelID = ""
	cm.RerankLLMFallback = true
	cm.ChatModelID = "chat-1"

	if err := plugin.OnEvent(context.Background(), types.CHUNK_RERANK, cm, func() *PluginError { return nil }); err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	if cm.RerankDiagnostics.SelectionMode != "score_fallback" ||
		cm.RerankDiagnostics.Outcome != types.RerankOutcomeScoreFallback ||
		cm.RerankDiagnostics.LLMError == "" {
		t.Fatalf("diagnostics = %+v", cm.RerankDiagnostics)
	}
	if len(cm.RerankResult) == 0 {
		t.Fatal("LLM failure must not empty the context")
	}
}

func TestPluginRerankModelUnavailableFallsBackToLLM(t *testing.T) {
	llm := &stubChatModel{content: `{"scores":[{"index":0,"score":0.9},{"index":1,"score":0.1}]}`}
	plugin := &PluginRerank{modelService: &rerankChatModelService{
		rerankErr: errors.New("deleted"),
		chatModel: llm,
	}}
	cm := rerankChatManage(0.3)
	cm.RerankLLMFallback = true
	cm.ChatModelID = "chat-1"

	if err := plugin.OnEvent(context.Background(), types.CHUNK_RERANK, cm, func() *PluginError { return nil }); err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	if cm.RerankDiagnostics.SelectionMode != "llm_fallback" ||
		cm.RerankDiagnostics.ModelID != "rr-1" {
		t.Fatalf("diagnostics = %+v", cm.RerankDiagnostics)
	}
}
