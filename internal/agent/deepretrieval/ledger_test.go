package deepretrieval

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func searchStep(ids []string, score float64, query string) types.AgentStep {
	return types.AgentStep{
		Iteration: 0,
		ToolCalls: []types.ToolCall{{
			Name: "search_knowledge",
			Result: &types.ToolResult{
				Success: true,
				Data: map[string]interface{}{
					"retrieval_meta": types.DeepRetrievalMeta{
						Kind:        "search",
						Query:       query,
						ResultCount: len(ids),
						TopScore:    score,
						ChunkIDs:    ids,
					},
				},
			},
		}},
	}
}

func readStep(kind string, chunkIDs []string, docID string) types.AgentStep {
	return types.AgentStep{
		Iteration: 0,
		ToolCalls: []types.ToolCall{{
			Name: "read_document",
			Result: &types.ToolResult{
				Success: true,
				Data: map[string]interface{}{
					"retrieval_meta": types.DeepRetrievalMeta{
						Kind:        kind,
						DocID:       docID,
						ResultCount: len(chunkIDs),
						ChunkIDs:    chunkIDs,
					},
				},
			},
		}},
	}
}

func TestLedgerDedupesAndKeepsHighestScore(t *testing.T) {
	cfg := types.DefaultDeepRetrievalConfig()
	ledger := NewLedger()
	now := time.Unix(100, 0)

	obs := ledger.Observe(searchStep([]string{"c1", "c2"}, 0.8, "q1"), cfg, now)
	require.True(t, obs.NewEvidence)
	require.Equal(t, 1, ledger.RoundsWithRetrieval())
	require.Equal(t, 2, ledger.UniqueEvidence())
	require.Equal(t, 0.8, ledger.BestScore())
	require.True(t, ledger.Sufficient())

	obs = ledger.Observe(searchStep([]string{"c2"}, 0.9, "q2"), cfg, now.Add(time.Second))
	require.True(t, obs.NewEvidence)
	require.Equal(t, 2, ledger.UniqueEvidence())
	require.Equal(t, 0.9, ledger.Evidence("c2").Score)
}

func TestLedgerDirectReadMakesEvidenceSufficient(t *testing.T) {
	cfg := types.DefaultDeepRetrievalConfig()
	ledger := NewLedger()
	obs := ledger.Observe(readStep("read_page", []string{"c1", "c2"}, "doc-1"), cfg, time.Now())
	require.True(t, obs.NewEvidence)
	require.True(t, ledger.Sufficient())
	require.True(t, ledger.HasEvidence("doc-1"))
	require.True(t, ledger.HasEvidence("c1"))
	require.False(t, ledger.Strong())
}

func TestLedgerZeroAndFailedStreaks(t *testing.T) {
	cfg := types.DefaultDeepRetrievalConfig()
	ledger := NewLedger()
	zero := searchStep(nil, 0, "q")
	failed := types.AgentStep{ToolCalls: []types.ToolCall{{
		Name:   "search_knowledge",
		Result: &types.ToolResult{Success: false},
	}}}

	require.False(t, ledger.Observe(zero, cfg, time.Now()).AllFailed)
	require.True(t, ledger.Observe(zero, cfg, time.Now()).AllZero)
	require.Equal(t, 2, ledger.ZeroStreak())

	require.True(t, ledger.Observe(failed, cfg, time.Now()).AllFailed)
	require.Equal(t, 1, ledger.FailedStreak())
	require.Equal(t, 0, ledger.ZeroStreak(), "a failed round breaks the zero streak")
}

func TestLedgerUnknownMetadataIsObservable(t *testing.T) {
	cfg := types.DefaultDeepRetrievalConfig()
	ledger := NewLedger()
	step := types.AgentStep{ToolCalls: []types.ToolCall{{
		Name:   "search_knowledge",
		Result: &types.ToolResult{Success: true, Data: map[string]interface{}{}},
	}}}
	obs := ledger.Observe(step, cfg, time.Now())
	require.Equal(t, 1, obs.RetrievalCalls)
	require.Equal(t, 1, obs.UnknownCalls)
	require.False(t, obs.AllFailed)
	require.False(t, obs.AllZero)
}
