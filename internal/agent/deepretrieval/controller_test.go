package deepretrieval

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func newTestController(cfg types.DeepRetrievalConfig) *Controller {
	ctrl := NewController(cfg, true)
	base := time.Unix(1000, 0)
	ctrl.now = func() time.Time { return base }
	return ctrl
}

func TestControllerHoldsOnlyWhileEvidenceIsWeak(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	require.True(t, ctrl.ShouldHoldAnswer())

	ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q"))
	require.False(t, ctrl.ShouldHoldAnswer())
}

func TestControllerZeroThenStop(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	first := ctrl.AfterRound(searchStep(nil, 0, "q1"))
	require.Equal(t, ActionNudge, first.Kind)
	require.Contains(t, first.Nudge, "0")

	second := ctrl.AfterRound(searchStep(nil, 0, "q1"))
	require.Equal(t, ActionStopRetrieval, second.Kind)
	require.True(t, ctrl.Halted())
}

func TestControllerFailedThenStop(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	failed := types.AgentStep{ToolCalls: []types.ToolCall{{
		Name: "search_knowledge", Result: &types.ToolResult{Success: false},
	}}}
	require.Equal(t, ActionNudge, ctrl.AfterRound(failed).Kind)
	require.Equal(t, ActionStopRetrieval, ctrl.AfterRound(failed).Kind)
}

func TestControllerBudgetStopsRetrieval(t *testing.T) {
	cfg := types.DefaultDeepRetrievalConfig()
	cfg.MaxRetrievalRounds = 1
	ctrl := newTestController(cfg)
	action := ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q"))
	require.Equal(t, ActionStopRetrieval, action.Kind)
}

func TestControllerStaleStopsAfterTwoRoundsWithoutNewEvidence(t *testing.T) {
	cfg := types.DefaultDeepRetrievalConfig()
	cfg.MaxRetrievalRounds = 10
	ctrl := newTestController(cfg)
	require.Equal(t, ActionNone, ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q")).Kind)
	require.Equal(t, ActionNone, ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q")).Kind)
	action := ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q"))
	require.Equal(t, ActionStopRetrieval, action.Kind)
}

func TestControllerLowScoreNudgeOnlyWhenNotSufficient(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	action := ctrl.AfterRound(searchStep([]string{"c1"}, 0.1, "q"))
	require.Equal(t, ActionNudge, action.Kind)
	require.Contains(t, action.Nudge, "0.10")

	ctrl = newTestController(types.DefaultDeepRetrievalConfig())
	action = ctrl.AfterRound(readStep("read_page", []string{"c1"}, "doc-1"))
	require.Equal(t, ActionNone, action.Kind, "direct evidence must suppress the low-score nudge")
}

func TestControllerNudgesAreSentAtMostOnce(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	require.Equal(t, ActionNudge, ctrl.AfterRound(searchStep(nil, 0, "q")).Kind)
	require.Equal(t, ActionStopRetrieval, ctrl.AfterRound(searchStep(nil, 0, "q")).Kind,
		"the second consecutive zero round stops instead of repeating the nudge")

	// Low-score dedupe: the second low-score round must not repeat the nudge.
	// StaleRounds is raised so the stale stop does not mask the nudge decision.
	cfg := types.DefaultDeepRetrievalConfig()
	cfg.StaleRounds = 10
	ctrl = newTestController(cfg)
	require.Equal(t, ActionNudge, ctrl.AfterRound(searchStep([]string{"c1"}, 0.1, "q")).Kind)
	require.Equal(t, ActionNone, ctrl.AfterRound(searchStep([]string{"c2"}, 0.1, "q")).Kind)
}

func TestControllerLowScoreStopsAsStaleOnSecondRoundWithDefaultConfig(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	require.Equal(t, ActionNudge, ctrl.AfterRound(searchStep([]string{"c1"}, 0.1, "q")).Kind)
	action := ctrl.AfterRound(searchStep([]string{"c2"}, 0.1, "q"))
	require.Equal(t, ActionStopRetrieval, action.Kind)
	require.Equal(t, "stale", action.Reason)
}
