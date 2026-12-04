package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestApplyDeepRetrievalConfigOverridesToolsAndBudget(t *testing.T) {
	agent := &types.CustomAgent{Config: types.CustomAgentConfig{
		AgentMode:     types.AgentModeDeepRetrieval,
		DeepRetrieval: &types.DeepRetrievalConfig{MaxRetrievalRounds: 3},
	}}
	cfg := &types.AgentConfig{MaxIterations: 0, AllowedTools: []string{"web_search"}}
	applyDeepRetrievalConfig(agent, cfg)
	require.Equal(t, []string{"search_knowledge", "read_document", "list_documents", "ask_user"}, cfg.AllowedTools)
	require.Equal(t, 12, cfg.MaxIterations)
	require.NotNil(t, cfg.DeepRetrieval)
	require.Equal(t, 3, cfg.DeepRetrieval.MaxRetrievalRounds)
	require.Equal(t, 10, cfg.DeepRetrieval.MaxRetrievalCalls)
}

func TestApplyDeepRetrievalConfigDoesNothingForSmartReasoning(t *testing.T) {
	agent := &types.CustomAgent{Config: types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning}}
	cfg := &types.AgentConfig{AllowedTools: []string{"web_search"}}
	applyDeepRetrievalConfig(agent, cfg)
	require.Nil(t, cfg.DeepRetrieval)
	require.Equal(t, []string{"web_search"}, cfg.AllowedTools)
}
