package agent

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// A degraded run whose synthesis comes back empty must still answer: the
// no-LLM template replaces the ordinary empty-content retry.
func TestDeepDegradedEmptyAnswerUsesTemplate(t *testing.T) {
	engine := newDeepTestEngine(t)
	engine.deepDegraded = true
	engine.deep.MarkDegraded()

	verdict := engine.analyzeResponse(
		context.Background(),
		&types.ChatResponse{Content: "", FinishReason: "stop"},
		types.AgentStep{Iteration: 0}, 0, "session", time.Now(),
	)
	require.True(t, verdict.isDone)
	require.False(t, verdict.emptyContent)
	require.NotEmpty(t, verdict.finalAnswer)
	require.NotEmpty(t, verdict.answerID)
}

func TestSystemPromptIncludesDeepPolicyOnlyWhenEnabled(t *testing.T) {
	engine := newTestEngine(t, &mockChat{}, withCitationsEnabled(true))
	require.NotContains(t, engine.buildSystemPrompt(context.Background()), "<deep_retrieval_policy>")

	engine.SetDeepRetrieval(newDeepTestEngine(t).deep)
	require.Contains(t, engine.buildSystemPrompt(context.Background()), "<deep_retrieval_policy>")
}
