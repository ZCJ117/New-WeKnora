package agent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeepRetrievalPromptSectionIsOptIn(t *testing.T) {
	without := BuildSystemPromptWithOptions(nil, false, &BuildSystemPromptOptions{})
	require.NotContains(t, without, "<deep_retrieval_policy>")

	with := BuildSystemPromptWithOptions(nil, false, &BuildSystemPromptOptions{DeepRetrieval: true})
	require.Contains(t, with, "<deep_retrieval_policy>")
	require.Contains(t, with, "chunk://")
	require.Contains(t, with, "Do not repeat an identical query")
}
