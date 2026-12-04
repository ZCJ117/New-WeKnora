package deepretrieval

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPromptsContainActionableDetails(t *testing.T) {
	require.Contains(t, zeroNudge("permissions"), "permissions")
	require.Contains(t, zeroNudge("permissions"), "keyword")
	require.Contains(t, lowScoreNudge("plan", 0.12, 0.3), "0.12")
	require.Contains(t, lowScoreNudge("plan", 0.12, 0.3), "0.30")
	require.Contains(t, noCitationNudge(), "chunk://")
	require.Contains(t, failedNudge("q"), "different")
	require.Contains(t, degradeInstruction, "资料不足")
	require.Contains(t, degradeInstruction, "Do not invent")
	require.Contains(t, stopInstruction, "evidence")
	require.Contains(t, templateDegrade([]string{"q1", "q2"}), "q1")
	require.Contains(t, templateDegrade(nil), "未找到足够信息")
}
