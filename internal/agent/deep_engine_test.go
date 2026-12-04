package agent

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/deepretrieval"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func newDeepTestEngine(t *testing.T) *AgentEngine {
	t.Helper()
	engine := newTestEngine(t, &mockChat{}, withCitationsEnabled(true))
	engine.SetDeepRetrieval(deepretrieval.NewController(types.DefaultDeepRetrievalConfig(), true))
	return engine
}

func TestDeepGateRequiresMoreBeforeAnswer(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.deepHoldAnswer = true
	verdict := engine.analyzeResponse(
		context.Background(),
		&types.ChatResponse{Content: "unsupported draft", FinishReason: "stop"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)
	require.False(t, verdict.isDone)
	require.True(t, verdict.deepRetry)
	require.NotEmpty(t, verdict.deepNudge)
}

func TestDeepGateAllowsWithValidCurrentEvidence(t *testing.T) {
	engine := newDeepTestEngine(t)
	handle := engine.modelContext.RegisterChunk(modelcontext.ChunkReference{ChunkID: "chunk-real"})
	engine.deep.AfterRound(types.AgentStep{ToolCalls: []types.ToolCall{{
		Name: "search_knowledge",
		Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
			"retrieval_meta": types.DeepRetrievalMeta{
				Kind: "search", Query: "q", ResultCount: 1, TopScore: 0.9,
				ChunkIDs: []string{"chunk-real"},
			},
		}},
	}}})
	engine.deepHoldAnswer = true
	draft := `answer <ref id="` + handle + `"/>`
	verdict := engine.analyzeResponse(
		context.Background(),
		&types.ChatResponse{Content: draft, FinishReason: "stop"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)
	require.True(t, verdict.isDone)
	require.Equal(t, draft, verdict.finalAnswer)
}

func TestDeepGateDegradesAfterOneRetry(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.deepHoldAnswer = true
	first := engine.analyzeResponse(
		context.Background(),
		&types.ChatResponse{Content: "no citation", FinishReason: "stop"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)
	require.True(t, first.deepRetry)

	engine.deepHoldAnswer = true
	second := engine.analyzeResponse(
		context.Background(),
		&types.ChatResponse{Content: "still no citation", FinishReason: "stop"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)
	require.True(t, second.deepDegrade)
	require.True(t, engine.retrievalHalted)
	require.True(t, engine.deepDegraded)
}

func TestRestoreDeepRetrievalKeepsEvidenceCitable(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.restoreDeepRetrieval(&RunSnapshot{
		CompletedSteps: []types.AgentStep{{
			ToolCalls: []types.ToolCall{{
				Name: "search_knowledge",
				Result: &types.ToolResult{Success: true, Data: map[string]interface{}{
					// The snapshot round-trips through JSON, so this is a map,
					// not a types.DeepRetrievalMeta value.
					"retrieval_meta": map[string]interface{}{
						"kind": "search", "query": "q1", "result_count": 1,
						"top_score": 0.9, "chunk_ids": []interface{}{"chunk-a"},
					},
				}},
			}},
		}},
	})
	require.Equal(t, 1, engine.deep.Snapshot().Round)
	require.Equal(t, 1, engine.deep.Snapshot().RetrievalCalls)
	handle := engine.modelContext.ChunkHandle("chunk-a")
	require.NotEmpty(t, handle)
	require.Equal(t, map[string]string{handle: "chunk-a"}, engine.modelContext.ResolveEvidenceHandles(handle))
}
