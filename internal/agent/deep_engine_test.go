package agent

import (
	"context"
	"errors"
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

// A held Deep draft is not streamed, so a completion-cap ending must not
// publish it before the citation gate has seen it. The truncation path keeps
// its no-retry rule, but a rejected draft becomes the no-citation template
// instead of the final answer.
func TestDeepLengthTruncatedHeldDraftIsGatedBeforePublishing(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.deepHoldAnswer = true
	recorder := &truncationRecorder{}
	recorder.attach(engine.eventBus)

	verdict := engine.analyzeResponse(
		context.Background(),
		&types.ChatResponse{Content: "unsupported truncated draft", FinishReason: "length"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)

	require.True(t, verdict.isDone)
	require.True(t, verdict.truncated)
	require.Equal(t, engine.deep.TemplateDegrade(), verdict.finalAnswer)
	require.NotContains(t, verdict.finalAnswer, "unsupported truncated draft")
	require.True(t, engine.retrievalHalted)
	require.True(t, engine.deepDegraded)
	require.False(t, engine.deepHoldAnswer)

	emitted := recorder.snapshot()
	require.Len(t, emitted, 1, "the template is emitted once; Done belongs to the caller")
	require.Equal(t, engine.deep.TemplateDegrade(), emitted[0].Content)
	require.True(t, emitted[0].Truncated)
}

// When the held truncated draft does cite current-turn evidence, the same
// terminal check must let it through unchanged: the cap affects delivery, not
// the evidence gate.
func TestDeepLengthTruncatedHeldDraftAllowedWithEvidence(t *testing.T) {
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
		&types.ChatResponse{Content: draft, FinishReason: "length"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)

	require.True(t, verdict.isDone)
	require.True(t, verdict.truncated)
	require.Equal(t, draft, verdict.finalAnswer)
	require.False(t, engine.deepHoldAnswer)
	require.False(t, engine.deepDegraded)
	require.False(t, engine.retrievalHalted)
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

// A held Deep draft was never streamed, so a guard that ends the turn must
// not publish it. The stalled-turn path gates it; a weak draft is replaced by
// the no-citation template exactly once, and the run is marked degraded.
func TestFinishStalledTurn_GatesHeldDraftBeforePublishing(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.deepHoldAnswer = true
	recorder := &truncationRecorder{}
	recorder.attach(engine.eventBus)
	state := &types.AgentState{}

	engine.finishStalledTurn(context.Background(), state, "sess-1", &types.ChatResponse{
		Content:      "unsupported draft with no citation",
		FinishReason: "stop",
	}, false)

	want := engine.deep.TemplateDegrade()
	require.Equal(t, want, state.FinalAnswer)
	require.NotContains(t, state.FinalAnswer, "unsupported draft")
	require.True(t, engine.retrievalHalted)
	require.True(t, engine.deepDegraded)
	require.False(t, engine.deepHoldAnswer)

	emitted := recorder.snapshot()
	require.Len(t, emitted, 2, "the template, then the Done marker")
	require.Equal(t, want, emitted[0].Content)
	require.False(t, emitted[0].Done)
	require.True(t, emitted[1].Done)
}

// A weak draft that was already streamed live is still replaced: the live
// answer event id is cleared so the template is the only visible answer.
func TestFinishStalledTurn_ReplacesStreamedWeakDraft(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.deepHoldAnswer = true
	recorder := &truncationRecorder{}
	recorder.attach(engine.eventBus)
	state := &types.AgentState{}

	engine.finishStalledTurn(context.Background(), state, "sess-1", &types.ChatResponse{
		Content:        "unsupported draft with no citation",
		AnswerStreamed: true,
		AnswerEventID:  "answer-live",
	}, true)

	require.Equal(t, engine.deep.TemplateDegrade(), state.FinalAnswer)
	emitted := recorder.snapshot()
	require.NotEmpty(t, emitted)
	last := emitted[len(emitted)-1]
	require.True(t, last.Done)
	for _, evt := range emitted {
		require.NotContains(t, evt.Content, "unsupported draft")
	}
}

// When max iterations end a Deep run without sufficient evidence, the
// synthesis is told to degrade; if it comes back empty the no-citation
// template is published instead of the generic apology.
func TestHandleMaxIterations_DeepDegradesToTemplateOnEmptySynthesis(t *testing.T) {
	model := &oversizedSynthesisChat{err: errors.New("synthetic final-synthesis failure")}
	engine := newTestEngine(t, model, withCitationsEnabled(true), withMaxIterations(1))
	engine.SetDeepRetrieval(deepretrieval.NewController(types.DefaultDeepRetrievalConfig(), true))
	recorder := &truncationRecorder{}
	recorder.attach(engine.eventBus)
	state := &types.AgentState{CurrentRound: 1}

	require.NoError(t, engine.handleMaxIterations(
		context.Background(), "q", state, "sess-1", emptyMessages()))

	want := engine.deep.TemplateDegrade()
	require.True(t, state.IsComplete)
	require.Equal(t, want, state.FinalAnswer)
	require.True(t, engine.deepDegraded)
	require.True(t, engine.retrievalHalted)

	emitted := recorder.snapshot()
	require.Len(t, emitted, 2)
	require.Equal(t, want, emitted[0].Content)
	require.True(t, emitted[1].Done)
}
