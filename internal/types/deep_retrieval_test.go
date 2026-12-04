package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeepRetrievalConfigDefaults(t *testing.T) {
	cfg := DefaultDeepRetrievalConfig()
	require.Equal(t, 4, cfg.MaxRetrievalRounds)
	require.Equal(t, 10, cfg.MaxRetrievalCalls)
	require.Equal(t, 45, cfg.RetrievalTimeoutSec)
	require.Equal(t, 0.3, cfg.MinEvidenceScore)
	require.Equal(t, 2, cfg.StaleRounds)
	require.Equal(t, 1, cfg.MaxGateRetries)
}

func TestNormalizeDeepRetrievalConfigReplacesInvalidValues(t *testing.T) {
	cfg := NormalizeDeepRetrievalConfig(&DeepRetrievalConfig{
		MaxRetrievalRounds:  -1,
		MaxRetrievalCalls:   0,
		RetrievalTimeoutSec: -5,
		MinEvidenceScore:    2,
		StaleRounds:         0,
		MaxGateRetries:      -1,
	})
	require.Equal(t, 4, cfg.MaxRetrievalRounds)
	require.Equal(t, 10, cfg.MaxRetrievalCalls)
	require.Equal(t, 45, cfg.RetrievalTimeoutSec)
	require.Equal(t, 0.3, cfg.MinEvidenceScore)
	require.Equal(t, 2, cfg.StaleRounds)
	require.Equal(t, 1, cfg.MaxGateRetries)
}

func TestDeepRetrievalToolsAreFixed(t *testing.T) {
	require.Equal(t,
		[]string{"search_knowledge", "read_document", "list_documents", "ask_user"},
		DeepRetrievalTools())
}

func TestDeepAgentDefaults(t *testing.T) {
	agent := &CustomAgent{Config: CustomAgentConfig{AgentMode: AgentModeDeepRetrieval}}
	agent.EnsureDefaults()
	require.True(t, agent.Config.MultiTurnEnabled)
	require.Equal(t, 12, agent.Config.MaxIterations)
	require.NotNil(t, agent.Config.DeepRetrieval)
	require.True(t, agent.IsAgentMode())
}

func TestDeepAgentCreationKeepsExplicitIterations(t *testing.T) {
	agent := &CustomAgent{Config: CustomAgentConfig{
		AgentMode:     AgentModeDeepRetrieval,
		MaxIterations: 20,
	}}
	agent.EnsureCreationDefaults()
	require.Equal(t, 20, agent.Config.MaxIterations)
	require.Equal(t, 20, agent.Config.MaxIterations)
}
