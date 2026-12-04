// Package deepretrieval implements the Deep Retrieval policy: an evidence
// ledger, a signal-to-action controller, and a graded final-answer gate.
// It is pure logic: no LLM calls, no I/O, no event emission.
package deepretrieval

import "github.com/Tencent/WeKnora/internal/types"

const consecutiveStopStreak = 2

// DefaultConfig exposes the spec defaults to callers that do not need types.
func DefaultConfig() types.DeepRetrievalConfig {
	return types.DefaultDeepRetrievalConfig()
}
