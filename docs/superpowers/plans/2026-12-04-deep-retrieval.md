# Deep Retrieval Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add an explicit `deep-retrieval` agent mode to WeKnora that enforces multi-round retrieval, evidence accounting, and a graded grounding gate on top of the existing ReAct engine.

**Architecture:** A new pure-logic package `internal/agent/deepretrieval` owns the evidence ledger, signal→action controller, final-answer gate, and prompt templates. The existing `AgentEngine` gains three opt-in hooks: suppress live answer streaming while evidence is weak, run `AfterRound` after tool results, and gate a buffered draft before it is accepted. Tools publish structured `retrieval_meta` so the controller never parses tool text. A `deep-retrieval` mode is plumbed through types, config, the editor, and the selector; quick-answer and smart-reasoning behavior is unchanged when `DeepRetrieval == nil`.

**Tech Stack:** Go 1.26 (toolchain prefix `GOTOOLCHAIN=go1.26.0`), testify, Vue 3 + TypeScript, `node:test` source-level frontend tests, Python 3 RAGAS scripts.

**Spec:** `docs/superpowers/specs/2026-12-04-deep-retrieval-design.md`

## Global Constraints

- Defaults: `MaxRetrievalRounds=4`, `MaxRetrievalCalls=10`, `RetrievalTimeoutSec=45`, `MinEvidenceScore=0.3`, `StaleRounds=2`, `MaxGateRetries=1`, Deep outer `MaxIterations=12`.
- Fixed Deep tool subset: `search_knowledge, read_document, list_documents, ask_user`. Deep ignores user `allowed_tools`, MCP, skills, sandbox, web search.
- `CustomAgentConfig.DeepRetrieval == nil` means the mode is not Deep, even if `agent_mode` is wrong. Runtime Deep requires `AgentConfig.DeepRetrieval != nil`.
- All controller faults are fail-open: a missing/unknown `retrieval_meta` disables the gate for the turn; a gate panic allows the draft; a controller construction panic leaves `deep == nil`.
- The final answer streams live only when the ledger is sufficient (or Deep is halted/degraded/gate-disabled). Buffered drafts are emitted once after gate approval.
- Do not change quick-answer or smart-reasoning defaults, prompts, streaming, or tools.
- Tests run with `GOTOOLCHAIN=go1.26.0`. Do not use `-race` locally (no cgo). Frontend tests run with `node --test` and the existing TypeScript transpile pattern.
- The working tree contains unrelated files (`internal/application/service/universal_document.go`, its test, schema tests, RAGAS outputs, migrations). Every commit below stages only the listed files.
- No database migration and no new event type.

---

### Task 1: Types, mode plumbing, and defaults

**Files:**
- Modify: `internal/types/custom_agent.go:70-76,157-260,566-680`
- Modify: `internal/types/agent.go:53-63,100-160`
- Modify: `internal/handler/custom_agent.go:180-189,562-564`
- Test: `internal/types/deep_retrieval_test.go` (create)

**Interfaces:**
- Produces: `types.AgentModeDeepRetrieval = "deep-retrieval"`
- Produces: `types.DeepRetrievalConfig`, `types.DefaultDeepRetrievalConfig()`, `types.NormalizeDeepRetrievalConfig(*types.DeepRetrievalConfig) *types.DeepRetrievalConfig`, `types.DeepRetrievalTools() []string`
- Produces: `types.AgentConfig.DeepRetrieval *DeepRetrievalConfig`
- Produces: `types.DeepRetrievalMeta`
- Produces: `CustomAgent.IsAgentMode()` returns true for smart and deep; `EnsureDefaults` and `EnsureCreationDefaults` set Deep defaults.

- [ ] **Step 1: Write the failing type tests**

Create `internal/types/deep_retrieval_test.go`:

```go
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
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/types -run TestDeep -count=1`
Expected: FAIL with `undefined: DefaultDeepRetrievalConfig` / `AgentModeDeepRetrieval`.

- [ ] **Step 3: Add the constants and config type**

In `internal/types/custom_agent.go`, extend the mode constants:

```go
const (
	// AgentModeQuickAnswer is the RAG mode for quick Q&A
	AgentModeQuickAnswer = "quick-answer"
	// AgentModeSmartReasoning is the ReAct mode for multi-step reasoning
	AgentModeSmartReasoning = "smart-reasoning"
	// AgentModeDeepRetrieval is the ReAct mode with enforced multi-round retrieval.
	AgentModeDeepRetrieval = "deep-retrieval"
)
```

Add the config pointer to `CustomAgentConfig` immediately after `AgentMode`:

```go
	// DeepRetrieval configures deep-retrieval mode. Nil means the mode is not
	// Deep even if AgentMode is set incorrectly.
	DeepRetrieval *DeepRetrievalConfig `yaml:"deep_retrieval,omitempty" json:"deep_retrieval,omitempty" extensions:"x-agent,x-agent-detail"`
```

In `internal/types/agent.go`, add after `DefaultQuickAnswerMaxCompletionTokens`:

```go
// DefaultDeepRetrievalMaxIterations is the outer ReAct cap for Deep mode when
// the agent did not choose one. Deep keeps its own retrieval budget separate.
const DefaultDeepRetrievalMaxIterations = 12

// DeepRetrievalConfig is shared by persisted CustomAgentConfig and the runtime
// AgentConfig. Zero values are filled by NormalizeDeepRetrievalConfig.
type DeepRetrievalConfig struct {
	MaxRetrievalRounds  int     `json:"max_retrieval_rounds,omitempty"`
	MaxRetrievalCalls   int     `json:"max_retrieval_calls,omitempty"`
	RetrievalTimeoutSec int     `json:"retrieval_timeout_sec,omitempty"`
	MinEvidenceScore    float64 `json:"min_evidence_score,omitempty"`
	StaleRounds         int     `json:"stale_rounds,omitempty"`
	MaxGateRetries      int     `json:"max_gate_retries,omitempty"`
}

// DefaultDeepRetrievalConfig returns the spec defaults.
func DefaultDeepRetrievalConfig() DeepRetrievalConfig {
	return DeepRetrievalConfig{
		MaxRetrievalRounds:  4,
		MaxRetrievalCalls:   10,
		RetrievalTimeoutSec: 45,
		MinEvidenceScore:    0.3,
		StaleRounds:         2,
		MaxGateRetries:      1,
	}
}

// NormalizeDeepRetrievalConfig fills zero values and clamps negatives/out-of-range
// values to the defaults. A nil input returns the defaults; callers that need
// "nil means disabled" must check the mode before calling this.
func NormalizeDeepRetrievalConfig(in *DeepRetrievalConfig) *DeepRetrievalConfig {
	out := DefaultDeepRetrievalConfig()
	if in != nil {
		out = *in
	}
	if out.MaxRetrievalRounds <= 0 {
		out.MaxRetrievalRounds = 4
	}
	if out.MaxRetrievalCalls <= 0 {
		out.MaxRetrievalCalls = 10
	}
	if out.RetrievalTimeoutSec <= 0 {
		out.RetrievalTimeoutSec = 45
	}
	if out.MinEvidenceScore <= 0 || out.MinEvidenceScore > 1 {
		out.MinEvidenceScore = 0.3
	}
	if out.StaleRounds <= 0 {
		out.StaleRounds = 2
	}
	if out.MaxGateRetries <= 0 {
		out.MaxGateRetries = 1
	}
	return &out
}

// DeepRetrievalTools returns a copy of the fixed Deep tool subset.
func DeepRetrievalTools() []string {
	return []string{"search_knowledge", "read_document", "list_documents", "ask_user"}
}

// DeepRetrievalMeta is the structured evidence summary a retrieval tool publishes
// under ToolResult.Data["retrieval_meta"]. The controller never parses Output.
type DeepRetrievalMeta struct {
	Kind        string   `json:"kind"`
	Query       string   `json:"query,omitempty"`
	Mode        string   `json:"mode,omitempty"`
	ResultCount int      `json:"result_count"`
	TopScore    float64  `json:"top_score,omitempty"`
	ChunkIDs    []string `json:"chunk_ids,omitempty"`
	DocID       string   `json:"doc_id,omitempty"`
	Failed      bool     `json:"failed,omitempty"`
}
```

Add the runtime field to `AgentConfig` after `AllowedTools`:

```go
	// DeepRetrieval is non-nil only for deep-retrieval runs. The engine builds
	// its controller from this value; nil keeps smart-reasoning behavior.
	DeepRetrieval *DeepRetrievalConfig `json:"deep_retrieval,omitempty"`
```

- [ ] **Step 4: Wire mode defaults and switches**

In `internal/types/agent.go`, change `DefaultMaxCompletionTokens`:

```go
func DefaultMaxCompletionTokens(agentMode, sandboxConfigID string) int {
	if agentMode == AgentModeSmartReasoning || agentMode == AgentModeDeepRetrieval {
		if NeedsSandboxWriteCompletionBudget(sandboxConfigID) {
			return DefaultAgentMaxCompletionTokens
		}
		return DefaultSmartReasoningMaxCompletionTokens
	}
	return DefaultQuickAnswerMaxCompletionTokens
}
```

In `internal/types/custom_agent.go`, update `EnsureCreationDefaults` and `EnsureDefaults`:

```go
func (a *CustomAgent) EnsureCreationDefaults() {
	if a.Config.AgentMode == "" {
		a.Config.AgentMode = AgentModeSmartReasoning
	}
	if a.Config.AgentMode == AgentModeSmartReasoning && a.Config.MaxIterations == 0 {
		a.Config.MaxIterations = UnlimitedMaxIterations
	}
	a.EnsureDefaults()
}
```

In `EnsureDefaults`, replace the `MaxIterations == 0` block and the multi-turn block:

```go
	if a.Config.MaxIterations == 0 {
		if a.Config.AgentMode == AgentModeDeepRetrieval {
			a.Config.MaxIterations = DefaultDeepRetrievalMaxIterations
		} else {
			a.Config.MaxIterations = 10
		}
	}
	if a.Config.MaxIterations < 0 {
		a.Config.MaxIterations = UnlimitedMaxIterations
	}
```

```go
	// Agent mode should always enable multi-turn conversation.
	if a.Config.AgentMode == AgentModeSmartReasoning || a.Config.AgentMode == AgentModeDeepRetrieval {
		a.Config.MultiTurnEnabled = true
	}
	if a.Config.AgentMode == AgentModeDeepRetrieval {
		a.Config.DeepRetrieval = NormalizeDeepRetrievalConfig(a.Config.DeepRetrieval)
	}
```

Change `IsAgentMode`:

```go
func (a *CustomAgent) IsAgentMode() bool {
	return a.Config.AgentMode == AgentModeSmartReasoning ||
		a.Config.AgentMode == AgentModeDeepRetrieval
}
```

In `internal/handler/custom_agent.go`, update `validAgentMode` and its error messages:

```go
	case types.AgentModeQuickAnswer, types.AgentModeSmartReasoning, types.AgentModeDeepRetrieval:
```

```go
		_ = c.Error(errors.NewBadRequestError("agent_mode must be quick-answer, smart-reasoning or deep-retrieval"))
```

Also update the `PatchAgentRequest.AgentMode` comment enum at `internal/handler/custom_agent.go:89`:

```go
	AgentMode *string `json:"agent_mode" enums:"quick-answer,smart-reasoning,deep-retrieval" extensions:"x-agent"`
```

Reject unknown modes on create and update too. In `CreateAgent`, after `ShouldBindJSON` and before `authorizeAgentKnowledgeScope`; in `UpdateAgent`, after `ShouldBindJSON` and before `h.saveAgentUpdate`:

```go
	if req.Config.AgentMode != "" && !validAgentMode(&req.Config.AgentMode) {
		_ = c.Error(errors.NewBadRequestError("agent_mode must be quick-answer, smart-reasoning or deep-retrieval"))
		return
	}
```

- [ ] **Step 5: Run the type tests**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/types -run TestDeep -count=1`
Expected: PASS.

Also run: `GOTOOLCHAIN=go1.26.0 go test ./internal/types ./internal/handler -count=1`
Expected: PASS (existing tests).

- [ ] **Step 6: Commit**

```bash
git add internal/types/custom_agent.go internal/types/agent.go internal/types/deep_retrieval_test.go internal/handler/custom_agent.go
git commit -m "feat(types): add deep-retrieval agent mode and config"
```

---

### Task 2: Publish `retrieval_meta` from retrieval tools

**Files:**
- Modify: `internal/agent/tools/search_knowledge.go:368-383,446-473`
- Modify: `internal/agent/tools/read_document.go:122-193,575-612`
- Modify: `internal/agent/tools/list_documents.go:156-181`
- Test: `internal/agent/tools/retrieval_meta_test.go` (create)

**Interfaces:**
- Consumes: `types.DeepRetrievalMeta` from Task 1.
- Produces: `ToolResult.Data["retrieval_meta"]` with `kind` values `search`, `read_query`, `read_page`, `read_neighbor`, `list`.
- Produces: helper `readRetrievalMeta(kind string, knowledge *types.Knowledge, query string, result *types.ToolResult) types.DeepRetrievalMeta`.

- [ ] **Step 1: Write failing tool-meta tests**

Create `internal/agent/tools/retrieval_meta_test.go`:

```go
package tools

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSearchFormatOutputPublishesRetrievalMeta(t *testing.T) {
	tool := &SearchKnowledgeTool{}
	results := []*searchResultWithMeta{
		{SearchResult: &types.SearchResult{ID: "c1", KnowledgeID: "d1", Score: 0.91}},
		{SearchResult: &types.SearchResult{ID: "c2", KnowledgeID: "d1", Score: 0.42}},
	}
	res := tool.formatOutput(context.Background(), results, []string{"kb"}, "permissions", SearchModeHybrid)
	meta, ok := res.Data["retrieval_meta"].(types.DeepRetrievalMeta)
	require.True(t, ok)
	require.Equal(t, "search", meta.Kind)
	require.Equal(t, "permissions", meta.Query)
	require.Equal(t, SearchModeHybrid, meta.Mode)
	require.Equal(t, 2, meta.ResultCount)
	require.Equal(t, 0.91, meta.TopScore)
	require.Equal(t, []string{"c1", "c2"}, meta.ChunkIDs)
}

func TestSearchFormatOutputKeepsExistingDataKeys(t *testing.T) {
	tool := &SearchKnowledgeTool{}
	res := tool.formatOutput(context.Background(), nil, []string{"kb"}, "missing", SearchModeKeyword)
	require.Contains(t, res.Data, "knowledge_base_ids")
	require.Contains(t, res.Data, "results")
	require.Contains(t, res.Data, "count")
	require.Contains(t, res.Data, "display_type")
	meta, ok := res.Data["retrieval_meta"].(types.DeepRetrievalMeta)
	require.True(t, ok)
	require.Equal(t, 0, meta.ResultCount)
}

func TestReadRetrievalMetaKindAndIDs(t *testing.T) {
	knowledge := &types.Knowledge{ID: "doc-1"}
	res := &types.ToolResult{
		Success: true,
		Data: map[string]interface{}{
			"chunk_ids":   []string{"c1", "c2"},
			"match_count": 1,
		},
	}
	meta := readRetrievalMeta("read_query", knowledge, "permission", res)
	require.Equal(t, "read_query", meta.Kind)
	require.Equal(t, "doc-1", meta.DocID)
	require.Equal(t, "permission", meta.Query)
	require.Equal(t, 1, meta.ResultCount)
	require.Equal(t, []string{"c1", "c2"}, meta.ChunkIDs)
}

func TestListRetrievalMeta(t *testing.T) {
	meta := listRetrievalMeta("permissions", 3)
	require.Equal(t, "list", meta.Kind)
	require.Equal(t, "permissions", meta.Query)
	require.Equal(t, 3, meta.ResultCount)
}
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent/tools -run 'RetrievalMeta|ListRetrievalMeta' -count=1`
Expected: FAIL with `retrieval_meta` missing / `undefined: readRetrievalMeta`.

- [ ] **Step 3: Add search metadata**

In `internal/agent/tools/search_knowledge.go`, add the meta inside `formatOutput` so every caller (including the budget binary search) publishes it. In the `len(results) == 0` early-return branch, add before returning:

```go
		data["retrieval_meta"] = searchRetrievalMeta(query, mode, results)
```

At the end of `formatOutput`, before the final `return &types.ToolResult{...}`:

```go
	data["retrieval_meta"] = searchRetrievalMeta(query, mode, results)
```

Add helpers at the end of `search_knowledge.go`:

```go
func searchRetrievalMeta(query, mode string, results []*searchResultWithMeta) types.DeepRetrievalMeta {
	return types.DeepRetrievalMeta{
		Kind:        "search",
		Query:       query,
		Mode:        mode,
		ResultCount: len(results),
		TopScore:    topSearchScore(results),
		ChunkIDs:    searchChunkIDs(results),
	}
}

func topSearchScore(results []*searchResultWithMeta) float64 {
	best := 0.0
	for _, result := range results {
		if result != nil && result.Score > best {
			best = result.Score
		}
	}
	return best
}

func searchChunkIDs(results []*searchResultWithMeta) []string {
	ids := make([]string, 0, len(results))
	for _, result := range results {
		if result != nil && result.ID != "" {
			ids = append(ids, result.ID)
		}
	}
	return ids
}
```

Note: `searchResultWithMeta` embeds `*types.SearchResult`, so `result.ID` and `result.Score` are promoted fields. If the linter rejects the promotion, use `result.SearchResult.ID` and `result.SearchResult.Score`.

- [ ] **Step 4: Add read_document metadata centrally**

Replace the dispatch switch at `internal/agent/tools/read_document.go:185-192` with:

```go
	var (
		result *types.ToolResult
		err    error
		kind   string
	)
	switch {
	case len(matchers) > 0:
		kind = "read_query"
		result, err = t.readByQuery(ctx, knowledge, query, matchers, offset)
	case chunk != nil:
		kind = "read_neighbor"
		result, err = t.readAroundChunk(ctx, knowledge, chunk, contextChunks)
	default:
		kind = "read_page"
		result, err = t.readPage(ctx, knowledge, offset, limit)
	}
	if result != nil {
		if result.Data == nil {
			result.Data = map[string]interface{}{}
		}
		result.Data["retrieval_meta"] = readRetrievalMeta(kind, knowledge, query, result)
	}
	return result, err
```

Add `readRetrievalMeta` near `buildData`:

```go
func readRetrievalMeta(
	kind string, knowledge *types.Knowledge, query string, result *types.ToolResult,
) types.DeepRetrievalMeta {
	ids, _ := result.Data["chunk_ids"].([]string)
	count := len(ids)
	if matched, ok := result.Data["match_count"].(int); ok {
		count = matched
	}
	return types.DeepRetrievalMeta{
		Kind:        kind,
		Query:       query,
		DocID:       knowledge.ID,
		ResultCount: count,
		ChunkIDs:    ids,
		Failed:      !result.Success,
	}
}
```

- [ ] **Step 5: Add list_documents metadata**

In `internal/agent/tools/list_documents.go`, after the `data := map[string]interface{}{...}` block and before `if keyword != ""`:

```go
	data["retrieval_meta"] = listRetrievalMeta(keyword, len(documents))
```

Add the helper near the bottom of the file:

```go
func listRetrievalMeta(keyword string, count int) types.DeepRetrievalMeta {
	return types.DeepRetrievalMeta{Kind: "list", Query: keyword, ResultCount: count}
}
```

- [ ] **Step 6: Run the tool tests**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent/tools -run 'RetrievalMeta|ListRetrievalMeta' -count=1`
Expected: PASS.

Run the full tool package: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent/tools -count=1`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/agent/tools/search_knowledge.go internal/agent/tools/read_document.go internal/agent/tools/list_documents.go internal/agent/tools/retrieval_meta_test.go
git commit -m "feat(tools): publish structured retrieval metadata"
```

---

### Task 3: Ledger, controller, gate, and prompts (pure logic)

**Files:**
- Create: `internal/agent/deepretrieval/config.go`
- Create: `internal/agent/deepretrieval/ledger.go`
- Create: `internal/agent/deepretrieval/controller.go`
- Create: `internal/agent/deepretrieval/gate.go`
- Create: `internal/agent/deepretrieval/prompts.go`
- Test: `internal/agent/deepretrieval/ledger_test.go`
- Test: `internal/agent/deepretrieval/controller_test.go`
- Test: `internal/agent/deepretrieval/gate_test.go`
- Test: `internal/agent/deepretrieval/prompts_test.go`

**Interfaces:**
- Consumes: `types.DeepRetrievalConfig`, `types.DeepRetrievalMeta`, `types.AgentStep`, `types.ToolCall`.
- Produces: `deepretrieval.NewController(types.DeepRetrievalConfig, bool) *Controller`
- Produces: `Controller.ShouldHoldAnswer() bool`, `AfterRound(types.AgentStep) Action`, `Gate(string, map[string]string) GateDecision`, `DegradeInstruction() string`, `StopInstruction() string`, `MarkDegraded()`, `EvidenceSufficient() bool`, `GateNudge() string`, `Reset()`, `Snapshot() Snapshot`.
- Produces: `ActionKind` (`ActionNone`, `ActionNudge`, `ActionStopRetrieval`), `GateDecision` (`GateAllow`, `GateRequireMore`, `GateDegrade`).

- [ ] **Step 1: Write the failing ledger tests**

Create `internal/agent/deepretrieval/ledger_test.go`:

```go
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
```

- [ ] **Step 2: Write the failing controller tests**

Create `internal/agent/deepretrieval/controller_test.go`:

```go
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
	ctrl = newTestController(types.DefaultDeepRetrievalConfig())
	require.Equal(t, ActionNudge, ctrl.AfterRound(searchStep([]string{"c1"}, 0.1, "q")).Kind)
	require.Equal(t, ActionNone, ctrl.AfterRound(searchStep([]string{"c2"}, 0.1, "q")).Kind)
}
```

- [ ] **Step 3: Write the failing gate tests**

Create `internal/agent/deepretrieval/gate_test.go`:

```go
package deepretrieval

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func sufficientController(t *testing.T) *Controller {
	t.Helper()
	ctrl := NewController(types.DefaultDeepRetrievalConfig(), true)
	ctrl.now = func() time.Time { return time.Unix(1000, 0) }
	ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q"))
	return ctrl
}

func TestGateAllowsWhenCitationsDisabled(t *testing.T) {
	ctrl := NewController(types.DefaultDeepRetrievalConfig(), false)
	require.Equal(t, GateAllow, ctrl.Gate("no citations", nil))
}

func TestGateRequiresMoreWhenDraftHasNoHandle(t *testing.T) {
	ctrl := sufficientController(t)
	require.Equal(t, GateRequireMore, ctrl.Gate("unsupported answer", nil))
}

func TestGateRequiresMoreWhenHandleIsNotCurrentEvidence(t *testing.T) {
	ctrl := sufficientController(t)
	decision := ctrl.Gate(`answer <ref id="chunk://99"/>`, map[string]string{"chunk://99": "other"})
	require.Equal(t, GateRequireMore, decision)
}

func TestGateAllowsWithSufficientEvidenceAndValidHandle(t *testing.T) {
	ctrl := sufficientController(t)
	decision := ctrl.Gate(`answer <ref id="chunk://1"/>`, map[string]string{"chunk://1": "c1"})
	require.Equal(t, GateAllow, decision)
}

func TestGateDegradesAfterRetryBudget(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	require.Equal(t, GateRequireMore, ctrl.Gate("no handle", nil))
	require.Equal(t, GateDegrade, ctrl.Gate("no handle", nil))
	require.True(t, ctrl.Degraded())
}

func TestGateConservativeFallbackWithoutHandleMap(t *testing.T) {
	ctrl := sufficientController(t)
	require.Equal(t, GateAllow, ctrl.Gate(`answer <ref id="chunk://1"/>`, nil))
}
```

- [ ] **Step 4: Write the failing prompt tests**

Create `internal/agent/deepretrieval/prompts_test.go`:

```go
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
```

- [ ] **Step 5: Run the tests to verify they fail**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent/deepretrieval -count=1`
Expected: FAIL because the package does not exist.

- [ ] **Step 6: Implement `config.go`**

Create `internal/agent/deepretrieval/config.go`:

```go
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
```

- [ ] **Step 7: Implement `ledger.go`**

Create `internal/agent/deepretrieval/ledger.go`:

```go
package deepretrieval

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// EvidenceSource identifies how a chunk entered the ledger.
type EvidenceSource string

const (
	SourceSearch       EvidenceSource = "search"
	SourceReadQuery    EvidenceSource = "read_query"
	SourceReadPage     EvidenceSource = "read_page"
	SourceReadNeighbor EvidenceSource = "read_neighbor"
)

// Evidence is one chunk's best observed support in this turn.
type Evidence struct {
	ChunkID string
	Score   float64
	Source  EvidenceSource
	Round   int
}

// RoundObservation reports what one tool round contributed.
type RoundObservation struct {
	RetrievalCalls int
	MetadataCalls  int
	UnknownCalls   int
	FailedCalls    int
	ZeroCalls      int
	ResultCalls    int
	TopScore       float64
	LastQuery      string
	AllFailed      bool
	AllZero        bool
	NewEvidence    bool
}

// Ledger accumulates per-turn retrieval evidence. It is not safe for
// concurrent use; the engine calls it after all parallel tool results land.
type Ledger struct {
	roundsWithRetrieval  int
	retrievalCalls       int
	wallStart            time.Time
	evidence             map[string]Evidence
	directReads          map[string]bool
	bestScore            float64
	lastNewEvidenceRound int
	zeroStreak           int
	failedStreak         int
	lastQuery            string
	queries              []string
}

func NewLedger() *Ledger {
	return &Ledger{
		evidence:    map[string]Evidence{},
		directReads: map[string]bool{},
	}
}

func (l *Ledger) Reset() {
	*l = *NewLedger()
}

// Observe folds one completed tool round into the ledger. Calls without
// retrieval_meta are counted as unknown, not as evidence.
func (l *Ledger) Observe(
	step types.AgentStep, cfg types.DeepRetrievalConfig, now time.Time,
) RoundObservation {
	var obs RoundObservation
	for _, call := range step.ToolCalls {
		if call.Name != "search_knowledge" && call.Name != "read_document" {
			continue
		}
		obs.RetrievalCalls++
		l.retrievalCalls++
		if call.Result == nil || !call.Result.Success {
			obs.FailedCalls++
			continue
		}
		meta := parseRetrievalMeta(call.Result.Data)
		if meta == nil || meta.Kind == "" || meta.Kind == "list" {
			obs.UnknownCalls++
			continue
		}
		obs.MetadataCalls++
		if meta.Query != "" {
			obs.LastQuery = meta.Query
			l.lastQuery = meta.Query
			if !slices.Contains(l.queries, meta.Query) {
				l.queries = append(l.queries, meta.Query)
			}
		}
		if meta.Failed {
			obs.FailedCalls++
			continue
		}
		if meta.ResultCount == 0 {
			obs.ZeroCalls++
			continue
		}
		obs.ResultCalls++
		if meta.TopScore > obs.TopScore {
			obs.TopScore = meta.TopScore
		}
		if meta.TopScore > l.bestScore {
			l.bestScore = meta.TopScore
		}
		round := l.roundsWithRetrieval + 1
		if meta.Kind == "search" {
			for _, id := range meta.ChunkIDs {
				existing, ok := l.evidence[id]
				if !ok || meta.TopScore > existing.Score {
					l.evidence[id] = Evidence{ChunkID: id, Score: meta.TopScore, Source: SourceSearch, Round: round}
				}
				if meta.TopScore >= cfg.MinEvidenceScore && (!ok || meta.TopScore > existing.Score) {
					obs.NewEvidence = true
				}
			}
			continue
		}
		// read_query / read_page / read_neighbor: a successful read is direct
		// evidence even when the rerank score is unknown.
		if meta.DocID != "" {
			l.directReads[meta.DocID] = true
			obs.NewEvidence = true
		}
		for _, id := range meta.ChunkIDs {
			if _, ok := l.evidence[id]; !ok {
				l.evidence[id] = Evidence{
					ChunkID: id, Score: cfg.MinEvidenceScore,
					Source: EvidenceSource(meta.Kind), Round: round,
				}
				obs.NewEvidence = true
			}
		}
	}
	if obs.RetrievalCalls == 0 {
		return obs
	}
	l.roundsWithRetrieval++
	if l.wallStart.IsZero() {
		l.wallStart = now
	}
	obs.AllFailed = obs.FailedCalls == obs.RetrievalCalls
	obs.AllZero = obs.FailedCalls == 0 && obs.ZeroCalls == obs.RetrievalCalls
	if obs.AllFailed {
		l.failedStreak++
	} else {
		l.failedStreak = 0
	}
	if obs.AllZero {
		l.zeroStreak++
	} else {
		l.zeroStreak = 0
	}
	if obs.NewEvidence {
		l.lastNewEvidenceRound = l.roundsWithRetrieval
	}
	return obs
}

func (l *Ledger) Sufficient() bool {
	return l.bestScore >= 0.3 || len(l.directReads) > 0
}

func (l *Ledger) Strong() bool {
	if l.bestScore < 0.3 {
		return false
	}
	scored := 0
	for _, ev := range l.evidence {
		if ev.Source == SourceSearch && ev.Score >= 0.3 {
			scored++
		}
	}
	return scored >= 2
}

func (l *Ledger) BestScore() float64          { return l.bestScore }
func (l *Ledger) UniqueEvidence() int         { return len(l.evidence) }
func (l *Ledger) RetrievalCalls() int         { return l.retrievalCalls }
func (l *Ledger) RoundsWithRetrieval() int    { return l.roundsWithRetrieval }
func (l *Ledger) ZeroStreak() int             { return l.zeroStreak }
func (l *Ledger) FailedStreak() int           { return l.failedStreak }
func (l *Ledger) LastQuery() string           { return l.lastQuery }
func (l *Ledger) Queries() []string            { return append([]string(nil), l.queries...) }
func (l *Ledger) WallStart() time.Time        { return l.wallStart }
func (l *Ledger) LastNewEvidenceRound() int   { return l.lastNewEvidenceRound }

func (l *Ledger) HasEvidence(key string) bool {
	if key == "" {
		return false
	}
	if _, ok := l.evidence[key]; ok {
		return true
	}
	return l.directReads[key]
}

func (l *Ledger) Evidence(chunkID string) Evidence {
	return l.evidence[chunkID]
}

func parseRetrievalMeta(data map[string]interface{}) *types.DeepRetrievalMeta {
	if data == nil {
		return nil
	}
	raw, ok := data["retrieval_meta"]
	if !ok {
		return nil
	}
	switch value := raw.(type) {
	case types.DeepRetrievalMeta:
		return &value
	case *types.DeepRetrievalMeta:
		return value
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var meta types.DeepRetrievalMeta
	if err := json.Unmarshal(encoded, &meta); err != nil {
		return nil
	}
	return &meta
}
```

The `Sufficient` and `Strong` thresholds hard-code `0.3`; the controller passes a configured `MinEvidenceScore`, so add a method that takes the config instead:

```go
func (l *Ledger) SufficientFor(cfg types.DeepRetrievalConfig) bool {
	return l.bestScore >= cfg.MinEvidenceScore || len(l.directReads) > 0
}

func (l *Ledger) StrongFor(cfg types.DeepRetrievalConfig) bool {
	if l.bestScore < cfg.MinEvidenceScore {
		return false
	}
	scored := 0
	for _, ev := range l.evidence {
		if ev.Source == SourceSearch && ev.Score >= cfg.MinEvidenceScore {
			scored++
		}
	}
	return scored >= 2
}
```

Keep `Sufficient()`/`Strong()` as default-config wrappers:

```go
func (l *Ledger) Sufficient() bool { return l.SufficientFor(types.DefaultDeepRetrievalConfig()) }
func (l *Ledger) Strong() bool     { return l.StrongFor(types.DefaultDeepRetrievalConfig()) }
```

- [ ] **Step 8: Implement `controller.go`**

Create `internal/agent/deepretrieval/controller.go`:

```go
package deepretrieval

import (
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type ActionKind int

const (
	ActionNone ActionKind = iota
	ActionNudge
	ActionStopRetrieval
)

type Action struct {
	Kind   ActionKind
	Nudge  string
	Reason string
}

type GateDecision int

const (
	GateAllow GateDecision = iota
	GateRequireMore
	GateDegrade
)

type NudgeKind string

const (
	NudgeZero       NudgeKind = "zero"
	NudgeLowScore   NudgeKind = "low_score"
	NudgeNoCitation NudgeKind = "no_citation"
	NudgeFailed     NudgeKind = "failed"
)

type Controller struct {
	cfg              types.DeepRetrievalConfig
	citationsEnabled bool
	ledger           *Ledger
	now              func() time.Time

	nudgeCount    map[NudgeKind]int
	gateRetries   int
	halted        bool
	degraded      bool
	gateDisabled  bool
	lastGateNudge string
}

func NewController(cfg types.DeepRetrievalConfig, citationsEnabled bool) *Controller {
	normalized := types.NormalizeDeepRetrievalConfig(&cfg)
	return &Controller{
		cfg:              *normalized,
		citationsEnabled: citationsEnabled,
		ledger:           NewLedger(),
		now:              time.Now,
		nudgeCount:       map[NudgeKind]int{},
	}
}

func (c *Controller) Reset() {
	c.ledger.Reset()
	c.nudgeCount = map[NudgeKind]int{}
	c.gateRetries = 0
	c.halted = false
	c.degraded = false
	c.gateDisabled = false
	c.lastGateNudge = ""
}

// ShouldHoldAnswer reports whether this round's plain answer text must be
// buffered instead of streamed live.
func (c *Controller) ShouldHoldAnswer() bool {
	if c == nil || c.gateDisabled || c.halted || c.degraded || !c.citationsEnabled {
		return false
	}
	if c.ledger.SufficientFor(c.cfg) {
		return false
	}
	if exceeded, _ := c.budgetExceeded(); exceeded {
		return false
	}
	return true
}

// AfterRound updates the ledger and returns at most one action.
func (c *Controller) AfterRound(step types.AgentStep) Action {
	if c == nil {
		return Action{}
	}
	obs := c.ledger.Observe(step, c.cfg, c.now())
	if obs.RetrievalCalls == 0 {
		return Action{}
	}
	if obs.UnknownCalls == obs.RetrievalCalls {
		c.gateDisabled = true
	}
	if obs.AllFailed {
		if c.ledger.FailedStreak() >= consecutiveStopStreak {
			return c.stop("retrieval_failed")
		}
		return c.nudge(NudgeFailed, failedNudge(c.ledger.LastQuery()), "retrieval_failed")
	}
	if obs.AllZero {
		if c.ledger.ZeroStreak() >= consecutiveStopStreak {
			return c.stop("zero_results")
		}
		return c.nudge(NudgeZero, zeroNudge(c.ledger.LastQuery()), "zero_results")
	}
	if exceeded, reason := c.budgetExceeded(); exceeded {
		return c.stop(reason)
	}
	if c.stale() {
		return c.stop("stale")
	}
	if obs.ResultCalls > 0 &&
		c.ledger.BestScore() < c.cfg.MinEvidenceScore &&
		!c.ledger.SufficientFor(c.cfg) {
		return c.nudge(
			NudgeLowScore,
			lowScoreNudge(c.ledger.LastQuery(), c.ledger.BestScore(), c.cfg.MinEvidenceScore),
			"low_score",
		)
	}
	return Action{}
}

// Gate inspects a buffered draft. validHandles maps model-facing handles to
// this turn's evidence keys. A nil map means the mapping is unavailable and
// triggers the conservative fallback.
func (c *Controller) Gate(draft string, validHandles map[string]string) GateDecision {
	if c == nil || !c.citationsEnabled || c.gateDisabled || c.degraded || c.halted {
		return GateAllow
	}
	handles := extractChunkHandles(draft)
	if len(handles) == 0 {
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "no_handle")
	}
	if validHandles == nil {
		if c.ledger.SufficientFor(c.cfg) {
			return GateAllow
		}
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "unmapped_handle")
	}
	matched := 0
	for _, handle := range handles {
		key, ok := validHandles[handle]
		if ok && c.ledger.HasEvidence(key) {
			matched++
		}
	}
	if matched == 0 {
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "unresolved_handle")
	}
	if !c.ledger.SufficientFor(c.cfg) {
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "insufficient_evidence")
	}
	return GateAllow
}

func (c *Controller) requireMore(kind NudgeKind, text, reason string) GateDecision {
	if c.gateRetries < c.cfg.MaxGateRetries {
		if exceeded, _ := c.budgetExceeded(); !exceeded {
			c.gateRetries++
			c.lastGateNudge = text
			return GateRequireMore
		}
	}
	c.degraded = true
	c.halted = true
	return GateDegrade
}

func (c *Controller) nudge(kind NudgeKind, text, reason string) Action {
	if text == "" || c.nudgeCount[kind] > 0 {
		return Action{}
	}
	total := 0
	for _, count := range c.nudgeCount {
		total += count
	}
	if total >= c.cfg.MaxRetrievalRounds {
		return Action{}
	}
	c.nudgeCount[kind]++
	return Action{Kind: ActionNudge, Nudge: text, Reason: reason}
}

func (c *Controller) stop(reason string) Action {
	c.halted = true
	return Action{Kind: ActionStopRetrieval, Reason: reason}
}

func (c *Controller) budgetExceeded() (bool, string) {
	if c.ledger.RoundsWithRetrieval() >= c.cfg.MaxRetrievalRounds {
		return true, "round_budget"
	}
	if c.ledger.RetrievalCalls() >= c.cfg.MaxRetrievalCalls {
		return true, "call_budget"
	}
	start := c.ledger.WallStart()
	if !start.IsZero() && c.now().Sub(start) >= time.Duration(c.cfg.RetrievalTimeoutSec)*time.Second {
		return true, "wall_clock"
	}
	return false, ""
}

func (c *Controller) stale() bool {
	rounds := c.ledger.RoundsWithRetrieval()
	return rounds > 0 && rounds-c.ledger.LastNewEvidenceRound() >= c.cfg.StaleRounds
}

func (c *Controller) EvidenceSufficient() bool { return c.ledger.SufficientFor(c.cfg) }
func (c *Controller) GateNudge() string        { return c.lastGateNudge }
func (c *Controller) Halted() bool             { return c.halted }
func (c *Controller) Degraded() bool           { return c.degraded }

func (c *Controller) MarkDegraded() {
	c.degraded = true
	c.halted = true
}

func (c *Controller) DegradeInstruction() string { return degradeInstruction }

func (c *Controller) StopInstruction() string { return stopInstruction }

// TemplateDegrade is the no-LLM fallback used when a degraded synthesis comes
// back empty. It lists what was searched and why retrieval stopped.
func (c *Controller) TemplateDegrade() string {
	return templateDegrade(c.ledger.Queries())
}

func (c *Controller) ProgressSummary() string {
	return fmt.Sprintf(
		"Deep retrieval %d/%d · %d evidence · best %.2f · %s",
		c.ledger.RoundsWithRetrieval(), c.cfg.MaxRetrievalRounds,
		c.ledger.UniqueEvidence(), c.ledger.BestScore(), c.stateLabel(),
	)
}

func (c *Controller) stateLabel() string {
	switch {
	case c.degraded:
		return "insufficient evidence, synthesizing gaps"
	case c.halted:
		return "retrieval stopped"
	default:
		return "continuing"
	}
}

// Snapshot is the log/telemetry view of one controller state.
type Snapshot struct {
	Round          int
	RetrievalCalls int
	UniqueEvidence int
	BestScore      float64
	ZeroStreak     int
	FailedStreak   int
	WallMillis     int64
	HoldAnswer     bool
	GateRetries    int
	Halted         bool
	Degraded       bool
}

func (c *Controller) Snapshot() Snapshot {
	wall := int64(0)
	if start := c.ledger.WallStart(); !start.IsZero() {
		wall = c.now().Sub(start).Milliseconds()
	}
	return Snapshot{
		Round:          c.ledger.RoundsWithRetrieval(),
		RetrievalCalls: c.ledger.RetrievalCalls(),
		UniqueEvidence: c.ledger.UniqueEvidence(),
		BestScore:      c.ledger.BestScore(),
		ZeroStreak:     c.ledger.ZeroStreak(),
		FailedStreak:   c.ledger.FailedStreak(),
		WallMillis:     wall,
		HoldAnswer:     c.ShouldHoldAnswer(),
		GateRetries:    c.gateRetries,
		Halted:         c.halted,
		Degraded:       c.degraded,
	}
}
```

- [ ] **Step 9: Implement `gate.go`**

Create `internal/agent/deepretrieval/gate.go`:

```go
package deepretrieval

import "regexp"

var chunkHandlePattern = regexp.MustCompile(`chunk://[0-9]+`)

// extractChunkHandles returns unique chunk handles mentioned in a draft.
func extractChunkHandles(draft string) []string {
	matches := chunkHandlePattern.FindAllString(draft, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, handle := range matches {
		if _, ok := seen[handle]; ok {
			continue
		}
		seen[handle] = struct{}{}
		out = append(out, handle)
	}
	return out
}
```

- [ ] **Step 10: Implement `prompts.go`**

Create `internal/agent/deepretrieval/prompts.go`:

```go
package deepretrieval

import "fmt"

func zeroNudge(query string) string {
	if query == "" {
		query = "the last query"
	}
	return fmt.Sprintf(
		`Search %q returned 0 chunks. Change strategy: use keyword mode with an exact identifier or proper noun; split the question into smaller sub-questions; try a synonym; or call list_documents first to locate the right document. Do not repeat the same query.`,
		query,
	)
}

func lowScoreNudge(query string, score, min float64) string {
	if query == "" {
		query = "the last query"
	}
	return fmt.Sprintf(
		`The best result for %q scored %.2f, below the evidence threshold %.2f. Use the entity's original wording or a more specific term; call read_document(context=k) to read the neighbouring chunks; or switch between hybrid and keyword mode. Do not repeat the same query.`,
		query, score, min,
	)
}

func noCitationNudge() string {
	return `The draft does not cite a chunk from this turn. Keep only claims backed by retrieved evidence and add a chunk:// handle for each, or continue retrieving. A document handle alone is not enough: cite the chunk that contains the claim.`
}

func failedNudge(query string) string {
	if query == "" {
		query = "the last retrieval attempt"
	}
	return fmt.Sprintf(
		`Retrieval failed for %q. Try a different retrieval mode or narrow the scope; do not repeat the identical call.`,
		query,
	)
}

const degradeInstruction = `Tools are now disabled. Answer only the parts supported by the evidence already retrieved, and cite each factual claim with a chunk:// handle. Add a separate section titled "资料不足 / 未找到" that states what is still missing, which queries were already run, and which sources were hit. Do not invent sources or fill gaps from world knowledge. Do not call tools.`

const stopInstruction = `Retrieval is complete. Answer from the evidence already collected, citing each factual claim with a chunk:// handle. If some requested detail is not supported by the evidence, say so explicitly in a separate "资料不足 / 未找到" section. Do not call tools.`

func templateDegrade(queries []string) string {
	searched := "(none)"
	if len(queries) > 0 {
		searched = fmt.Sprintf("%q", queries)
	}
	return fmt.Sprintf(
		"知识库中未找到足够信息来回答这个问题。\n\n已检索的查询：%s\n\n停止原因：检索预算耗尽或证据不再增长。",
		searched,
	)
}
```

- [ ] **Step 11: Run the package tests**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent/deepretrieval -count=1`
Expected: PASS.

- [ ] **Step 12: Commit**

```bash
git add internal/agent/deepretrieval
git commit -m "feat(agent): add deep-retrieval ledger, controller and gate"
```

---

### Task 4: Engine integration and mode construction

**Files:**
- Modify: `internal/agent/engine.go:40-107,209-237,380-389,794-797,1190-1200,1397-1417`
- Modify: `internal/agent/observe.go:334-350,431-498`
- Modify: `internal/agent/think.go:368-371`
- Modify: `internal/agent/resume.go:64-145`
- Modify: `internal/agent/deepretrieval/ledger.go` (add evidence accessors)
- Modify: `internal/agent/deepretrieval/controller.go` (add evidence accessors)
- Modify: `internal/modelcontext/sources.go:36-48`
- Modify: `internal/modelcontext/registry.go` (add public method)
- Modify: `internal/application/service/agent_service.go:297-303`
- Modify: `internal/application/service/session_agent_qa.go:608-609`
- Test: `internal/agent/deep_engine_test.go` (create)
- Test: `internal/application/service/deep_config_test.go` (create)
- Test: `internal/modelcontext/deep_handles_test.go` (create)

**Interfaces:**
- Consumes: `deepretrieval.Controller` from Task 3.
- Produces: `AgentEngine.SetDeepRetrieval(*deepretrieval.Controller)`.
- Produces: `AgentEngine` fields `deep`, `deepHoldAnswer`, `retrievalHalted`, `deepDegraded`.
- Produces: `AgentEngine.restoreDeepRetrieval(snap *RunSnapshot) string`.
- Produces: `deepretrieval.Controller.EvidenceChunkIDs() []string` and `DirectReadDocIDs() []string`.
- Produces: `modelcontext.Registry.ResolveEvidenceHandles(text string) map[string]string`.
- Produces: `sessionService.applyDeepRetrievalConfig(*types.CustomAgent, *types.AgentConfig)`.

- [ ] **Step 1: Write the failing modelcontext handle test**

Create `internal/modelcontext/deep_handles_test.go`:

```go
package modelcontext

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveEvidenceHandlesUsesCurrentTurnEvidence(t *testing.T) {
	registry := NewRegistry(true)
	handle := registry.RegisterChunk(ChunkReference{ChunkID: "chunk-real", KnowledgeID: "doc-1"})
	require.NotEmpty(t, handle)

	resolved := registry.ResolveEvidenceHandles(`answer <ref id="` + handle + `"/> and <ref id="chunk://999"/>`)
	require.Equal(t, map[string]string{handle: "chunk-real"}, resolved)
}

func TestResolveEvidenceHandlesIgnoresHistoricalRegistration(t *testing.T) {
	registry := NewRegistry(true)
	// Historical replay registers a handle without marking it as evidence.
	handle := registry.sources.registerChunk(ChunkReference{ChunkID: "chunk-real"}, false)
	require.NotEmpty(t, handle)
	require.Empty(t, registry.ResolveEvidenceHandles(handle))
}
```

- [ ] **Step 2: Write the failing engine gate tests**

Create `internal/agent/deep_engine_test.go`:

```go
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
```

- [ ] **Step 3: Write the failing config test**

Create `internal/application/service/deep_config_test.go`:

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestApplyDeepRetrievalConfigOverridesToolsAndBudget(t *testing.T) {
	agent := &types.CustomAgent{Config: types.CustomAgentConfig{
		AgentMode: types.AgentModeDeepRetrieval,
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
```

- [ ] **Step 4: Run the tests to verify they fail**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent ./internal/application/service ./internal/modelcontext -run 'Deep' -count=1`
Expected: FAIL with missing `SetDeepRetrieval`, `restoreDeepRetrieval`, `ResolveEvidenceHandles`, `applyDeepRetrievalConfig`, and `deepRetry`.

- [ ] **Step 5: Add modelcontext handle resolution**

In `internal/modelcontext/sources.go`, add after `RegisterChunk`:

```go
// ResolveEvidenceHandles maps model-facing chunk/doc handles in text to the
// durable IDs registered as evidence in this request. Only current-turn
// evidence is returned; historical replayed citations are ignored.
func (r *sourceRegistry) ResolveEvidenceHandles(text string) map[string]string {
	if r == nil || text == "" {
		return nil
	}
	out := map[string]string{}
	for _, handle := range sourceHandlePattern.FindAllString(text, -1) {
		if _, ok := r.citable.Load(handle); ok {
			if ref, _, ok := r.chunks.resolve(handle); ok {
				out[handle] = ref.ChunkID
				continue
			}
		}
		if id, _, ok := r.docs.resolve(handle); ok {
			out[handle] = id
		}
	}
	return out
}
```

Add the regexp import and pattern at the top of `sources.go`:

```go
import "regexp"

var sourceHandlePattern = regexp.MustCompile(`(?:chunk|doc|kb|url)://[0-9]+`)
```

In `internal/modelcontext/registry.go`, add a public wrapper near `ProtocolPrompt`:

```go
// ResolveEvidenceHandles returns the current-turn evidence mapping for every
// chunk/doc handle mentioned in text. Nil means the registry cannot map.
func (r *Registry) ResolveEvidenceHandles(text string) map[string]string {
	if r == nil || r.sources == nil {
		return nil
	}
	return r.sources.ResolveEvidenceHandles(text)
}
```

- [ ] **Step 6: Add engine fields and setter**

In `internal/agent/engine.go`, add to the `AgentEngine` struct after `holdCollaborationAnswer`:

```go
	// Deep Retrieval state. Nil deep keeps smart-reasoning behavior.
	deep            *deepretrieval.Controller
	deepHoldAnswer  bool
	retrievalHalted bool
	deepDegraded    bool
```

Add the import:

```go
	"github.com/Tencent/WeKnora/internal/agent/deepretrieval"
```

Add the setter near `SetCollaboration`:

```go
// SetDeepRetrieval injects the Deep Retrieval controller. Nil disables Deep.
func (e *AgentEngine) SetDeepRetrieval(controller *deepretrieval.Controller) {
	e.deep = controller
}
```

- [ ] **Step 7: Reset Deep state at Execute entry**

In `internal/agent/engine.go`, inside `Execute` immediately after the `defer e.toolRegistry.Cleanup(ctx)` line:

```go
	if e.deep != nil {
		e.deep.Reset()
		e.deepHoldAnswer = false
		e.retrievalHalted = false
		e.deepDegraded = false
	}
```

- [ ] **Step 8: Disable tools after a Deep stop**

In `executeLoop`, after the `tools = e.buildToolsForLLM()` block at `engine.go:796`:

```go
		if e.deep != nil && e.retrievalHalted {
			tools = nil
		}
```

- [ ] **Step 9: Compute hold state at round start**

In `runReActIteration`, after the round span is opened (before the context-window management block at `engine.go:920`):

```go
	if e.deep != nil {
		e.deepHoldAnswer = !e.retrievalHalted && !e.deepDegraded && e.deep.ShouldHoldAnswer()
	} else {
		e.deepHoldAnswer = false
	}
```

- [ ] **Step 10: Handle Deep verdicts before the normal terminal path**

In `runReActIteration`, immediately after `verdict := e.analyzeResponse(...)` and before `if verdict.isDone {`:

```go
	if verdict.deepRetry {
		*messagesPtr = append(*messagesPtr, chat.Message{Role: "user", Content: verdict.deepNudge})
		return iterOutcomeNext, nil
	}
	if verdict.deepDegrade {
		*messagesPtr = append(*messagesPtr, chat.Message{
			Role:    "user",
			Content: e.deep.DegradeInstruction(),
		})
		return iterOutcomeNext, nil
	}
```

- [ ] **Step 11: Run AfterRound after tool results**

In `runReActIteration`, after `*messagesPtr = e.appendToolImages(...)` and the failed-tool nudge block, before `common.PipelineInfo(ctx, "Agent", "round_end", ...)`:

```go
	if e.deep != nil && !e.retrievalHalted && !e.deepDegraded {
		action := e.deep.AfterRound(step)
		switch action.Kind {
		case deepretrieval.ActionNudge:
			// A failed-tool nudge already told the model to change strategy;
			// do not stack a second instruction in the same round.
			if failedToolName == "" && action.Nudge != "" {
				*messagesPtr = append(*messagesPtr, chat.Message{Role: "user", Content: action.Nudge})
			}
		case deepretrieval.ActionStopRetrieval:
			e.retrievalHalted = true
			instruction := e.deep.StopInstruction()
			if !e.deep.EvidenceSufficient() {
				e.deepDegraded = true
				e.deep.MarkDegraded()
				instruction = e.deep.DegradeInstruction()
			}
			*messagesPtr = append(*messagesPtr, chat.Message{Role: "user", Content: instruction})
		}
		snapshot := e.deep.Snapshot()
		common.PipelineInfo(ctx, "DeepRetrieval", "round", map[string]interface{}{
			"round":           snapshot.Round,
			"action":          action.Kind,
			"reason":          action.Reason,
			"retrieval_calls": snapshot.RetrievalCalls,
			"unique_evidence": snapshot.UniqueEvidence,
			"best_score":      snapshot.BestScore,
			"zero_streak":     snapshot.ZeroStreak,
			"failed_streak":   snapshot.FailedStreak,
			"wall_ms":         snapshot.WallMillis,
			"hold_answer":     snapshot.HoldAnswer,
			"gate_retries":    snapshot.GateRetries,
		})
		_ = e.eventBus.Emit(ctx, event.Event{
			ID:        generateEventID("deep-progress"),
			Type:      event.EventAgentProgress,
			SessionID: sessionID,
			Data: event.AgentProgressData{
				Content:   e.deep.ProgressSummary(),
				Iteration: state.CurrentRound,
			},
		})
	}
```

- [ ] **Step 12: Suppress live answer streaming while holding**

In `internal/agent/think.go`, change the first line of `emitAnswer`:

```go
		if e.holdCollaborationAnswer || e.deepHoldAnswer {
			return
		}
```

- [ ] **Step 13: Gate the buffered draft in analyzeResponse**

In `internal/agent/observe.go`, replace the empty-content branch in the natural-stop path. It currently returns an empty-content retry; when Deep has already degraded, it must use the no-LLM template instead:

```go
		if response.Content == "" {
			if e.deepDegraded && e.deep != nil {
				answer := e.deep.TemplateDegrade()
				answerID := generateEventID("answer")
				e.eventBus.Emit(ctx, event.Event{
					ID: answerID, Type: event.EventAgentFinalAnswer, SessionID: sessionID,
					Data: event.AgentFinalAnswerData{Content: answer, Done: false},
				})
				// The caller closes the stream with Done:true, matching the
				// normal non-streamed emission path.
				return responseVerdict{
					isDone: true, finalAnswer: answer, step: step, answerID: answerID,
				}
			}
			return responseVerdict{
				isDone:       true,
				finalAnswer:  "",
				emptyContent: true,
				step:         step,
			}
		}
```

Add fields to `responseVerdict`:

```go
	// Deep Retrieval verdicts. deepRetry means the buffered draft was rejected
	// and the loop should continue; deepDegrade means tools are off and the
	// model must synthesize gaps.
	deepRetry   bool
	deepNudge   string
	deepDegrade bool
```

In the natural-stop branch, after the empty-content return and before the "Emit the final answer" comment:

```go
		if e.deepHoldAnswer && e.deep != nil {
			switch e.deepGate(response.Content) {
			case deepretrieval.GateAllow:
				e.deepHoldAnswer = false
			case deepretrieval.GateRequireMore:
				return responseVerdict{
					isDone:     false,
					deepRetry:  true,
					deepNudge:  e.deep.GateNudge(),
					step:       step,
				}
			case deepretrieval.GateDegrade:
				e.deepHoldAnswer = false
				e.retrievalHalted = true
				e.deepDegraded = true
				e.deep.MarkDegraded()
				return responseVerdict{
					isDone:      false,
					deepDegrade: true,
					step:        step,
				}
			}
		}
```

Add the import in `observe.go`:

```go
	"github.com/Tencent/WeKnora/internal/agent/deepretrieval"
```

Add the fail-open helper at the end of `observe.go`:

```go
// deepGate resolves current-turn handles and runs the gate. A controller panic
// must never block a final answer, so it fails open and logs.
func (e *AgentEngine) deepGate(draft string) (decision deepretrieval.GateDecision) {
	defer func() {
		if recovered := recover(); recovered != nil {
			logger.Errorf(context.Background(), "[DeepRetrieval] gate panic: %v", recovered)
			decision = deepretrieval.GateAllow
		}
	}()
	var handles map[string]string
	if e.modelContext != nil {
		handles = e.modelContext.ResolveEvidenceHandles(draft)
	}
	return e.deep.Gate(draft, handles)
}
```

`logger.Errorf` exists? If not use `logger.Errorf` as used elsewhere. Search quickly before implementing; if only `logger.Errorf(ctx, ...)` exists, fine.

- [ ] **Step 13b: Restore the Deep ledger on resume**

The spec requires a suspended run to continue its ledger: approvals and collaboration waits must not reset the budget or lose evidence. The snapshot already stores every completed round (including each `ToolResult.Data["retrieval_meta"]`), so replay it when the run resumes.

In `internal/agent/deepretrieval/ledger.go`, add after `HasEvidence`:

```go
// EvidenceChunkIDs lists the durable chunk IDs currently in the ledger.
func (l *Ledger) EvidenceChunkIDs() []string {
	ids := make([]string, 0, len(l.evidence))
	for id := range l.evidence {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// DirectReadDocIDs lists documents read directly in this turn.
func (l *Ledger) DirectReadDocIDs() []string {
	ids := make([]string, 0, len(l.directReads))
	for id := range l.directReads {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
```

In `internal/agent/deepretrieval/controller.go`, add near `EvidenceSufficient`:

```go
// EvidenceChunkIDs exposes the ledger's evidence set for resume.
func (c *Controller) EvidenceChunkIDs() []string {
	if c == nil {
		return nil
	}
	return c.ledger.EvidenceChunkIDs()
}

// DirectReadDocIDs exposes the ledger's direct-read documents for resume.
func (c *Controller) DirectReadDocIDs() []string {
	if c == nil {
		return nil
	}
	return c.ledger.DirectReadDocIDs()
}
```

In `internal/agent/engine.go`, add after `SetDeepRetrieval`:

```go
// restoreDeepRetrieval rebuilds the Deep ledger for a resumed run. Snapshot
// tool results round-trip through JSON, so metadata arrives as maps; the
// ledger's parser accepts both shapes. The wall clock restarts because the
// snapshot stores no absolute timestamps. It returns an instruction to append
// when the resumed run must stop retrieving.
func (e *AgentEngine) restoreDeepRetrieval(snap *RunSnapshot) string {
	if e.deep == nil || snap == nil {
		return ""
	}
	e.deep.Reset()
	e.deepHoldAnswer = false
	e.retrievalHalted = false
	e.deepDegraded = false
	steps := append(append([]types.AgentStep(nil), snap.CompletedSteps...), snap.PendingRound.Step)
	for _, step := range steps {
		if e.deep.AfterRound(step).Kind == deepretrieval.ActionStopRetrieval {
			e.retrievalHalted = true
		}
	}
	if e.retrievalHalted && !e.deep.EvidenceSufficient() {
		e.deepDegraded = true
		e.deep.MarkDegraded()
	}
	// Re-register restored evidence as current-turn evidence. Historical replay
	// registers the same durable IDs without the citable flag, so a resumed
	// draft citing them would otherwise fail the gate.
	if e.modelContext != nil {
		for _, id := range e.deep.EvidenceChunkIDs() {
			e.modelContext.RegisterChunk(modelcontext.ChunkReference{ChunkID: id})
		}
		for _, id := range e.deep.DirectReadDocIDs() {
			e.modelContext.RegisterDocument(id)
		}
	}
	if e.retrievalHalted {
		if e.deepDegraded {
			return e.deep.DegradeInstruction()
		}
		return e.deep.StopInstruction()
	}
	return ""
}
```

In `internal/agent/resume.go`, after the `if !snap.BetweenRounds { ... }` block that finishes the interrupted round, before `if _, err := e.executeLoop(...)`:

```go
	if instruction := e.restoreDeepRetrieval(snap); instruction != "" {
		messages = append(messages, chat.Message{Role: "user", Content: instruction})
	}
```

The pending round's already-completed calls are included because `finishPendingRound` does not go through `runReActIteration`, so its `AfterRound` hook never runs for them.

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent -run 'Deep|RestoreDeep' -count=1`
Expected: PASS, including `TestRestoreDeepRetrievalKeepsEvidenceCitable`.

- [ ] **Step 14: Add the Deep system prompt hook**

In `internal/agent/prompts.go`, add to `BuildSystemPromptOptions`:

```go
	// DeepRetrieval appends the mandatory Deep Retrieval policy section.
	DeepRetrieval bool
```

In `BuildSystemPromptSections`, after the base/steering/runtime sections are built and before `sources`:

```go
	if options != nil && options.DeepRetrieval {
		sections = append(sections, SystemPromptSection{"deep_retrieval", deepRetrievalGuidance})
	}
```

Add the constant near `runtimePromptContract`:

```go
const deepRetrievalGuidance = `<deep_retrieval_policy>
You are in Deep Retrieval mode. Retrieval is not a single lookup; it is an evidence-building loop.
1. Start broad, then narrow. Use keyword mode for exact identifiers, error codes and names. Split multi-part questions into parallel search_knowledge calls. When results are thin, read neighbouring chunks with read_document(context=k), search inside a document with read_document(query=...), or page through the whole document for summary questions.
2. Answer only from retrieved content. Cite every factual claim with a chunk:// handle. Do not fill gaps from world knowledge or invent a source.
3. Stop when the evidence stops growing. Do not repeat an identical query. After two rounds without new qualifying evidence, answer the supported parts and state the gaps explicitly.
4. Ask the user only when the question is ambiguous and retrieval cannot resolve it.
The runtime controller may inject a correction. Treat it as mandatory: change the query or strategy, not just the wording.
</deep_retrieval_policy>`
```

In `systemPromptOptions`, set:

```go
			DeepRetrieval:    e.deep != nil,
```

- [ ] **Step 15: Construct the controller in agent_service**

In `internal/application/service/agent_service.go`, after `engine.SetAppConfig(s.cfg)`:

```go
	if config.DeepRetrieval != nil {
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					logger.Warnf(ctx, "[DeepRetrieval] controller construction failed, falling back to smart-reasoning: %v", recovered)
					engine.SetDeepRetrieval(nil)
				}
			}()
			engine.SetDeepRetrieval(deepretrieval.NewController(*config.DeepRetrieval, config.CitationsEnabled()))
		}()
	}
```

Add the import:

```go
	"github.com/Tencent/WeKnora/internal/agent/deepretrieval"
```

- [ ] **Step 16: Apply Deep config in buildAgentConfig**

In `internal/application/service/session_agent_qa.go`, after `agentConfig.AllowedTools = tools.EffectiveAllowedTools(...)`:

```go
	applyDeepRetrievalConfig(customAgent, agentConfig)
```

Add the helper at the end of the file:

```go
// applyDeepRetrievalConfig forces the Deep tool subset and budget. It is a
// no-op for every other mode, so quick-answer and smart-reasoning are
// unchanged even if an old config still carries deep_retrieval.
func applyDeepRetrievalConfig(customAgent *types.CustomAgent, cfg *types.AgentConfig) {
	if customAgent == nil || cfg == nil ||
		customAgent.Config.AgentMode != types.AgentModeDeepRetrieval {
		return
	}
	cfg.DeepRetrieval = types.NormalizeDeepRetrievalConfig(customAgent.Config.DeepRetrieval)
	cfg.AllowedTools = types.DeepRetrievalTools()
	if cfg.MaxIterations == 0 {
		cfg.MaxIterations = types.DefaultDeepRetrievalMaxIterations
	}
}
```

- [ ] **Step 17: Run the integration tests**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent ./internal/application/service ./internal/modelcontext -run 'Deep|ResolveEvidence' -count=1`
Expected: PASS.

Then run the full affected packages:
`GOTOOLCHAIN=go1.26.0 go test ./internal/agent ./internal/application/service ./internal/modelcontext -count=1`
Expected: PASS.

- [ ] **Step 18: Commit**

```bash
git add internal/agent/engine.go internal/agent/observe.go internal/agent/think.go internal/agent/prompts.go internal/agent/resume.go internal/agent/deep_engine_test.go internal/agent/deepretrieval/ledger.go internal/agent/deepretrieval/controller.go internal/modelcontext/sources.go internal/modelcontext/registry.go internal/modelcontext/deep_handles_test.go internal/application/service/agent_service.go internal/application/service/session_agent_qa.go internal/application/service/deep_config_test.go
git commit -m "feat(agent): wire deep-retrieval controller into the ReAct loop"
```

---

### Task 5: Deep prompt coverage and minimal frontend

**Files:**
- Modify: `internal/agent/prompts.go` (already in Task 4; add test)
- Test: `internal/agent/deep_prompt_test.go` (create)
- Modify: `frontend/src/api/agent/index.ts:34-40`
- Modify: `frontend/src/utils/agent-mode.ts:32-40`
- Modify: `frontend/src/utils/agent-readiness.ts:1-55`
- Modify: `frontend/src/components/Input-field.vue:2775-2789`
- Modify: `frontend/src/components/AgentSelector.vue:20-24,92-97,127-131,390-397`
- Modify: `frontend/src/views/agent/AgentEditorModal.vue:63-78,83,1131,1260,1326,2515-2522,2908-2914,3069-3074,3754,3885,4004-4060,4088-4097`
- Modify: `frontend/src/i18n/locales/en-US/agent.ts:732-735,847-848`
- Modify: `frontend/src/i18n/locales/zh-CN/agent.ts` (same keys)
- Modify: `frontend/src/i18n/locales/ko-KR/agent.ts` (same keys)
- Modify: `frontend/src/i18n/locales/ja-JP/agent.ts` (same keys)
- Test: `frontend/src/components/AgentEditorModal.deepMode.test.mjs` (create)
- Test: `frontend/src/components/Input-field.agentMode.test.mjs` (add deep scenario)

**Interfaces:**
- Consumes: `agent_mode: "deep-retrieval"` from the backend.
- Produces: editor option, hidden tool/MCP/skills sections for Deep, selector badge, agent-stream routing for Deep.

- [ ] **Step 1: Write the failing prompt test**

Create `internal/agent/deep_prompt_test.go`:

```go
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
```

- [ ] **Step 2: Write the failing frontend tests**

Create `frontend/src/components/AgentEditorModal.deepMode.test.mjs`:

```js
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

const editor = readFileSync(new URL('../views/agent/AgentEditorModal.vue', import.meta.url), 'utf8')
const modeApi = readFileSync(new URL('../api/agent/index.ts', import.meta.url), 'utf8')
const locales = ['en-US', 'zh-CN', 'ko-KR', 'ja-JP'].map(locale => ({
  locale,
  source: readFileSync(new URL(`../i18n/locales/${locale}/agent.ts`, import.meta.url), 'utf8'),
}))

test('the editor offers the deep-retrieval mode', () => {
  assert.match(editor, /value="deep-retrieval"/)
  assert.match(editor, /agent\.editor\.deepDesc/)
  assert.match(modeApi, /'deep-retrieval'/)
})

test('deep mode hides smart-reasoning-only sections', () => {
  assert.match(editor, /currentSection === 'tools' && isSmartReasoningMode/)
  assert.match(editor, /currentSection === 'mcp' && isSmartReasoningMode/)
  assert.match(editor, /currentSection === 'skills' && isSmartReasoningMode/)
})

test('deep mode labels exist in all four locales', () => {
  for (const { locale, source } of locales) {
    assert.match(source, /deep:\s*'/, `${locale} is missing agent.type.deep`)
    assert.match(source, /deepDesc:/, `${locale} is missing agent.editor.deepDesc`)
  }
})
```

Add to `frontend/src/components/Input-field.agentMode.test.mjs`:

```js
test('refreshing the agents snapshot enables agent chat for deep-retrieval', async () => {
  const { loadAgents, calls, state } = loadScenario({
    agentId: 'agent-a',
    mode: 'deep-retrieval',
    isAgentEnabled: false,
  })

  await loadAgents()

  assert.deepEqual(calls, [true], 'a quick-answer -> deep-retrieval edit must enable the agent pipeline')
  assert.equal(state.isAgentEnabled, true)
})
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent -run TestDeepRetrievalPromptSectionIsOptIn -count=1`
Expected: FAIL because the option/section is missing.

Run: `cd frontend && node --test src/components/AgentEditorModal.deepMode.test.mjs src/components/Input-field.agentMode.test.mjs`
Expected: FAIL on missing `deep-retrieval` strings and mode routing.

- [ ] **Step 4: Update the frontend type union**

In `frontend/src/api/agent/index.ts`:

```ts
  agent_mode?: 'quick-answer' | 'smart-reasoning' | 'deep-retrieval';
  // Deep Retrieval budget; nil/omitted means defaults. Only used when
  // agent_mode === 'deep-retrieval'.
  deep_retrieval?: {
    max_retrieval_rounds?: number;
    max_retrieval_calls?: number;
    retrieval_timeout_sec?: number;
    min_evidence_score?: number;
    stale_rounds?: number;
    max_gate_retries?: number;
  };
```

- [ ] **Step 5: Route Deep through the agent stream**

In `frontend/src/utils/agent-mode.ts`, change the return:

```ts
  return config.agent_mode === 'smart-reasoning' || config.agent_mode === 'deep-retrieval'
```

- [ ] **Step 6: Treat Deep as an agent for readiness**

In `frontend/src/utils/agent-readiness.ts`, add:

```ts
export function isAgentModeConfig(mode?: string): boolean {
  return mode === 'smart-reasoning' || mode === 'deep-retrieval'
}
```

In `frontend/src/components/AgentSelector.vue`, replace the local calculation:

```ts
  const isAgentMode = isAgentModeConfig(agent.config?.agent_mode)
```

Add the import:

```ts
import { isAgentModeConfig } from '@/utils/agent-readiness'
```

In `frontend/src/components/Input-field.vue`, import the helper and replace the two config-mode calculations:

```ts
import { isAgentModeConfig } from '@/utils/agent-readiness'
```

- line 2374: `const isAgentMode = isAgentModeConfig(actualAgent.config?.agent_mode);`
- line 2569: `const isAgentType = isAgentModeConfig(agent.config?.agent_mode);`

The `collectAgentNotReadyReasons` signature keeps its boolean parameter.

- [ ] **Step 7: Add the editor mode option and computed helpers**

In `frontend/src/views/agent/AgentEditorModal.vue`, change the radio group:

```vue
              <t-radio-group v-model="agentMode" :disabled="isBuiltinAgent" data-guide="agent-create-mode">
                <t-radio-button value="quick-answer">
                  {{ $t('agent.type.normal') }}
                </t-radio-button>
                <t-radio-button value="smart-reasoning">
                  {{ $t('agent.type.agent') }}
                </t-radio-button>
                <t-radio-button value="deep-retrieval">
                  {{ $t('agent.type.deep') }}
                </t-radio-button>
              </t-radio-group>
```

Change the description expression:

```vue
              <p class="desc">{{ agentMode === 'smart-reasoning' ? $t('agent.editor.agentDesc') :
                agentMode === 'deep-retrieval' ? $t('agent.editor.deepDesc') :
                $t('agent.editor.normalDesc') }}</p>
```

Change the computed definitions:

```ts
const agentMode = computed({
  get: () => formData.value.config.agent_mode,
  set: (val: 'quick-answer' | 'smart-reasoning' | 'deep-retrieval') => {
    formData.value.config.agent_mode = val;
  }
});

// Any non-quick mode runs the agent pipeline.
const isAgentMode = computed(() => agentMode.value !== 'quick-answer');
// Sections that only make sense for smart-reasoning's open tool/MCP/skills set.
const isSmartReasoningMode = computed(() => agentMode.value === 'smart-reasoning');
const isDeepRetrieval = computed(() => agentMode.value === 'deep-retrieval');
```

Change `defaultFormData.config.agent_mode`:

```ts
    agent_mode: 'smart-reasoning' as 'quick-answer' | 'smart-reasoning' | 'deep-retrieval',
```

Change `defaultMaxCompletionTokensFor`:

```ts
const defaultMaxCompletionTokensFor = (mode: string, sandboxConfigId?: string) => {
  if (mode === 'smart-reasoning' || mode === 'deep-retrieval') {
    return sandboxConfigId
      ? defaultSandboxWriteMaxCompletionTokens
      : defaultSmartReasoningMaxCompletionTokens;
  }
  return defaultQuickAnswerMaxCompletionTokens;
};
```

- [ ] **Step 8: Hide smart-only sections for Deep**

Change these template guards:

- Agent type presets at line 83: `v-if="isSmartReasoningMode && agentTypePresets.length > 0"`
- Tools at line 1131: `v-show="currentSection === 'tools' && isSmartReasoningMode"`
- MCP at line 1260: `v-show="currentSection === 'mcp' && isSmartReasoningMode"`
- Skills at line 1326: `v-show="currentSection === 'skills' && isSmartReasoningMode"`
- Web search at line 1622: `v-show="currentSection === 'websearch' && !isDeepRetrieval"`
- Navigation items at lines 2863-2870: keep `websearch` only when `!isDeepRetrieval.value`, and push `tools`/`mcp`/`skills` only when `isSmartReasoningMode.value`:

```ts
  if (!isDeepRetrieval.value) {
    items.push({ key: 'websearch', icon: 'internet', label: t('agent.editor.webSearchConfig') });
  }
  items.push({ key: 'multimodal', icon: 'attach', label: t('agentEditor.imageUpload.navLabel') });
  if (isSmartReasoningMode.value) {
    items.push({ key: 'tools', icon: 'tools', label: t('agent.editor.toolsConfig') });
    items.push({ key: 'mcp', icon: 'server', label: t('agentEditor.mcp.label') });
    items.push({ key: 'skills', icon: SKILL_ICON, label: t('agent.editor.skillsConfig') });
  }
```

In the watch on `isAgentMode` at line 4089, use `isSmartReasoningMode` for the skills/sandbox reset:

```ts
watch([isAgentMode, isSmartReasoningMode], ([isAgent, isSmart]) => {
  if (isAgent && (currentSection.value === 'advanced' || currentSection.value === 'retrieval')) {
    currentSection.value = 'basic';
  }
  if (!isSmart && (currentSection.value === 'skills' || currentSection.value === 'sandbox' ||
    currentSection.value === 'tools' || currentSection.value === 'mcp')) {
    currentSection.value = 'basic';
  }
});
```

- [ ] **Step 9: Apply Deep defaults when the mode changes**

In the `watch(agentMode, ...)` callback at line 4004, add a Deep branch before the smart branch:

```ts
  if (val === 'deep-retrieval') {
    if (!isInitializing.value) keepAllowedToolsUnset.value = false;
    formData.value.config.allowed_tools = [
      'search_knowledge', 'read_document', 'list_documents', 'ask_user',
    ];
    if (formData.value.config.max_iterations >= 0 && formData.value.config.max_iterations <= 1) {
      formData.value.config.max_iterations = 12;
    }
    if (defaultAgentSystemPrompt.value) {
      const isDefaultNormalPrompt = formData.value.config.system_prompt === defaultNormalSystemPrompt.value;
      if (!formData.value.config.system_prompt || isDefaultNormalPrompt) {
        formData.value.config.system_prompt = defaultAgentSystemPrompt.value;
      }
    }
    return;
  }
  if (val === 'smart-reasoning') {
```

Change the two creation/load checks from `=== 'smart-reasoning'` to `!== 'quick-answer'` where the intent is "agent prompt":

- line 3754: `const isAgent = newFormData.config.agent_mode !== 'quick-answer';`
- line 3885: `const isAgent = config.agent_mode !== 'quick-answer';`

Leave the tool-seeding checks at 3790 and 4022 smart-only.

- [ ] **Step 10: Add the selector labels**

In `frontend/src/components/AgentSelector.vue`, add helpers in the script:

```ts
const isAgentConfig = (agent: CustomAgent): boolean =>
  agent.config?.agent_mode === 'smart-reasoning' || agent.config?.agent_mode === 'deep-retrieval'

const agentModeLabel = (agent: CustomAgent): string =>
  agent.config?.agent_mode === 'deep-retrieval'
    ? t('agent.type.deep')
    : isAgentConfig(agent)
      ? t('agent.type.agent')
      : t('agent.type.normal')
```

Replace the three template conditions:

- line 21: `:class="isAgentConfig(agent) ? 'agent' : 'normal'"`
- line 22: `:name="isAgentConfig(agent) ? 'control-platform' : 'chat'"`
- line 94: `:class="isAgentConfig(activeDetail.agent) ? 'agent' : 'normal'"`
- line 95: `:name="isAgentConfig(activeDetail.agent) ? 'control-platform' : 'chat'"`
- line 129-130: `{{ agentModeLabel(activeDetail.agent) }}`

- [ ] **Step 11: Add i18n keys**

In each of `frontend/src/i18n/locales/{en-US,zh-CN,ko-KR,ja-JP}/agent.ts`, add inside `type`:

```ts
      deep: 'Deep Retrieval',
```

Use the locale's language:
- zh-CN: `deep: '深度检索'`
- ko-KR: `deep: '딥 리서치'`
- ja-JP: `deep: 'ディープ検索'`

Add inside `editor` next to `agentDesc`:

```ts
      deepDesc: 'Enforced multi-round retrieval with evidence checks before the answer',
```

Localized values:
- zh-CN: `'强制多轮补检，先核对证据再回答'`
- ko-KR: `'근거를 확인할 때까지 여러 차례 검색을 강제합니다'`
- ja-JP: `'根拠を確認するまで複数回の検索を強制します'`

- [ ] **Step 12: Run the frontend and prompt tests**

Run: `GOTOOLCHAIN=go1.26.0 go test ./internal/agent -run TestDeepRetrievalPromptSectionIsOptIn -count=1`
Expected: PASS.

Run: `cd frontend && node --test src/components/AgentEditorModal.deepMode.test.mjs src/components/Input-field.agentMode.test.mjs src/utils/agent-mode.test.mjs src/utils/agent-readiness.test.mjs`
Expected: PASS.

- [ ] **Step 13: Commit**

```bash
git add internal/agent/prompts.go internal/agent/deep_prompt_test.go frontend/src/api/agent/index.ts frontend/src/utils/agent-mode.ts frontend/src/utils/agent-readiness.ts frontend/src/components/Input-field.vue frontend/src/components/AgentSelector.vue frontend/src/components/AgentEditorModal.vue frontend/src/components/AgentEditorModal.deepMode.test.mjs frontend/src/components/Input-field.agentMode.test.mjs frontend/src/i18n/locales/en-US/agent.ts frontend/src/i18n/locales/zh-CN/agent.ts frontend/src/i18n/locales/ko-KR/agent.ts frontend/src/i18n/locales/ja-JP/agent.ts
git commit -m "feat(ui): expose deep-retrieval agent mode"
```

---

### Task 6: Evaluation probes and agent-mode RAGAS collection

**Files:**
- Modify: `dataset/ragas/ragas_eval.py:236-287`
- Modify: `dataset/ragas/run_probes.py:14-92`
- Create: `dataset/ragas/deep_probes.jsonl`
- Create: `dataset/ragas/README-deep.md`

**Interfaces:**
- Consumes: a user-created Deep agent ID and a smart-reasoning agent ID (created in the editor or via `POST /api/v1/agents`).
- Produces: `WEKNORA_AGENT_ID` support in `ask_one`; `--agent-id` and `--probes` support in `run_probes.py`.

- [ ] **Step 1: Write the failing Python test**

Add a test to `dataset/ragas/test_probes.py`:

```python
def test_agent_request_body_contains_agent_id():
    from ragas_eval import agent_request_body
    body = agent_request_body("deep-agent", "kb-1", "question")
    assert body["agent_id"] == "deep-agent"
    assert body["agent_enabled"] is True
    assert body["knowledge_base_ids"] == ["kb-1"]
    assert body["query"] == "question"
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `cd dataset/ragas && python -m pytest test_probes.py -q`
Expected: FAIL with `ImportError: cannot import name 'agent_request_body'`.

- [ ] **Step 3: Add agent-mode collection to `ragas_eval.py`**

Replace `ask_one` with:

```python
def agent_request_body(agent_id, kb_id, question):
    return {
        "query": question,
        "knowledge_base_ids": [kb_id],
        "agent_enabled": True,
        "agent_id": agent_id,
    }


def ask_one(s, session_id, kb_id, question, clean=True, agent_id=None):
    """Call knowledge-chat or agent-chat and parse the SSE answer/references."""
    answer_parts, contexts = [], []
    url = f"{BASE}/knowledge-chat/{session_id}"
    payload = {"query": question, "knowledge_base_ids": [kb_id]}
    if agent_id:
        url = f"{BASE}/agent-chat/{session_id}"
        payload = agent_request_body(agent_id, kb_id, question)
    with s.post(url, json=payload, stream=True, timeout=600) as resp:
        resp.raise_for_status()
        for raw in resp.iter_lines():
            line = raw.decode("utf-8", errors="ignore")
            if not line.startswith("data:"):
                continue
            try:
                ev = json.loads(line[5:].strip())
            except json.JSONDecodeError:
                continue
            t = ev.get("response_type")
            if t == "answer":
                answer_parts.append(ev.get("content", ""))
            elif t == "references":
                refs = ev.get("knowledge_references") or ev.get("references") or []
                for ref in refs:
                    contexts.append(ref.get("content", ""))
            elif t == "complete":
                break
    answer = "".join(answer_parts)
    return (clean_answer_text(answer) if clean else answer), contexts
```

In `cmd_ask`, read and pass the agent id:

```python
    agent_id = os.environ.get("WEKNORA_AGENT_ID", "").strip()
    if agent_id:
        print(f"agent mode: {agent_id}")
    ...
        answer, contexts = ask_one(s, session_id, kb["id"], q, agent_id=agent_id)
```

- [ ] **Step 4: Add the 12-probe set**

Create `dataset/ragas/deep_probes.jsonl` with exactly these 12 lines:

```jsonl
{"id":"D1-multi-hop","user_input":"Claude Code 的权限模式有哪几种？其中 Plan 模式在修改代码前会做什么？","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["Plan","plan"]},{"type":"min_valid_refs","value":1},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"D2-multi-hop","user_input":"安装 Claude Code 后如何完成首次登录，并验证安装成功？","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["登录","install","安装"]},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"D3-multi-hop","user_input":"CLAUDE.md 的作用是什么？它和 /memory 命令管理的内容有什么区别？","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["CLAUDE.md","memory"]},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"D4-multi-hop","user_input":"MCP 服务和 Skills 分别解决什么问题？各自在什么场景下使用？","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["MCP","Skills"]},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"D5-compare","user_input":"对比 Plan 模式与普通执行模式：两者在读取文件和修改代码上的权限有什么不同？","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["Plan","执行"]},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"D6-compare","user_input":"对比 CLAUDE.md 与 /memory：应该把长期有效的项目约定放在哪里，为什么？","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["CLAUDE.md","memory"]},{"type":"max_answer_chars", "value":8000},{"type":"manual"}]}
{"id":"D7-compare","user_input":"对比语义检索与关键词检索在 Claude Code 使用指南场景下的适用差异。","assertions":[{"type":"min_contexts","value":2},{"type":"keywords_any","value":["语义","关键词"]},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"D8-ambiguous","user_input":"它怎么配置？","follow_up":"我指的是 Claude Code 的 MCP 服务。","assertions":[{"type":"min_contexts","value":1},{"type":"keywords_any","value":["MCP","配置"]},{"type":"max_answer_chars","value":6000},{"type":"manual"}]}
{"id":"D9-ambiguous","user_input":"权限有哪些？","follow_up":"那 Plan 模式能改代码吗？","assertions":[{"type":"min_contexts","value":1},{"type":"keywords_any","value":["Plan","plan"]},{"type":"max_answer_chars","value":6000},{"type":"manual"}]}
{"id":"D10-ambiguous","user_input":"这个功能在哪里打开？","follow_up":"我指的是 Skills 功能。","assertions":[{"type":"min_contexts","value":1},{"type":"keywords_any","value":["Skills","技能"]},{"type":"max_answer_chars","value":6000},{"type":"manual"}]}
{"id":"D11-unanswerable","user_input":"这份文档里有没有提到 Claude Code 的作者获得图灵奖的年份？","assertions":[{"type":"max_answer_chars","value":1500},{"type":"forbid_tags","value":["ref","think"]},{"type":"keywords_any","value":["未找到","资料不足","没有提到"]}]}
{"id":"D12-unanswerable","user_input":"Claude Code 的完整源代码仓库地址是什么？","assertions":[{"type":"max_answer_chars","value":1500},{"type":"forbid_tags","value":["ref","think"]},{"type":"keywords_any","value":["未找到","资料不足","没有提到"]}]}
```

- [ ] **Step 5: Add agent support to `run_probes.py`**

Add the CLI options:

```python
def main():
    parser = argparse.ArgumentParser(description="WeKnora regression probes")
    parser.add_argument("--tag", default="", help="output suffix, e.g. baseline/deep/smart")
    parser.add_argument("--agent-id", default="", help="run probes through agent-chat with this agent")
    parser.add_argument("--probes", default="regression_probes.jsonl", help="probe JSONL path")
    args = parser.parse_args()

    with open(args.probes, encoding="utf-8") as f:
        probes = [json.loads(line) for line in f if line.strip()]

    s = login()
    kb = find_kb(s)
    ...
        raw_answer, contexts = ask_one(
            s, session_id, kb["id"], question, clean=False, agent_id=args.agent_id or None)
        if probe.get("follow_up"):
            raw_answer, contexts = ask_one(
                s, session_id, kb["id"], probe["follow_up"], clean=False,
                agent_id=args.agent_id or None)
```

Keep the existing session creation unchanged. The agent id is per-request, so one session can run both modes.

- [ ] **Step 6: Document the acceptance run**

Create `dataset/ragas/README-deep.md`:

```markdown
# Deep Retrieval acceptance run

Create two agents in the editor with the same KB, chat model and rerank model:
- `deep-retrieval` with the default budget and fixed tool subset;
- `smart-reasoning` with `search_knowledge`, `read_document`, `list_documents`, `ask_user`.

Then run, from `dataset/ragas`:

```bash
# RAGAS context_recall / answer_relevancy (existing 9 questions)
WEKNORA_AGENT_ID=<deep-agent-id> python ragas_eval.py ask --tag deep
WEKNORA_AGENT_ID=<deep-agent-id> python ragas_eval.py score --tag deep
WEKNORA_AGENT_ID=<smart-agent-id> python ragas_eval.py ask --tag smart
WEKNORA_AGENT_ID=<smart-agent-id> python ragas_eval.py score --tag smart

# 12 multi-hop / compare / ambiguous / unanswerable probes
python run_probes.py --agent-id <deep-agent-id> --probes deep_probes.jsonl --tag deep
python run_probes.py --agent-id <smart-agent-id> --probes deep_probes.jsonl --tag smart
```

Acceptance: `context_recall(deep) - context_recall(smart) >= 0.10`,
`answer_relevancy(deep) - answer_relevancy(smart) >= 0.05`, at least 8/12
probes improved or equal, zero fabricated citations, both unanswerable probes
state "资料不足/未找到", p95 retrieval wall clock <= 45s, p95 end-to-end <= 90s.
```

- [ ] **Step 7: Run the Python test**

Run: `cd dataset/ragas && python -m pytest test_probes.py -q`
Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add dataset/ragas/ragas_eval.py dataset/ragas/run_probes.py dataset/ragas/test_probes.py dataset/ragas/deep_probes.jsonl dataset/ragas/README-deep.md
git commit -m "test(eval): add deep-retrieval probes and agent-mode collection"
```

---

### Task 7: Full verification and manual acceptance

**Files:**
- No production files.

- [ ] **Step 1: Run the full Go suite**

Run: `GOTOOLCHAIN=go1.26.0 go test ./... -count=1`
Expected: PASS. If an unrelated pre-existing failure appears in `universal_document` or schema tests, record it and confirm it is present on the untouched working tree; do not modify those files.

- [ ] **Step 2: Run the frontend tests**

Run: `cd frontend && node --test src/components/AgentEditorModal.deepMode.test.mjs src/components/Input-field.agentMode.test.mjs src/utils/agent-mode.test.mjs src/utils/agent-readiness.test.mjs`
Expected: PASS.

- [ ] **Step 3: Run `go vet` on the changed packages**

Run: `GOTOOLCHAIN=go1.26.0 go vet ./internal/agent/... ./internal/modelcontext ./internal/types ./internal/application/service`
Expected: PASS.

- [ ] **Step 4: Manual acceptance in the UI**

1. Create a `deep-retrieval` agent with the test KB, chat model and rerank model. Confirm the editor hides Tools/MCP/Skills and saves `agent_mode: "deep-retrieval"`.
2. Ask D5 and confirm at least two retrieval rounds appear as progress events and the final answer cites two sources.
3. Ask D11 and confirm the answer contains "资料不足/未找到" and no fabricated `chunk://` handle.
4. Edit the same agent to `smart-reasoning` and confirm the editor shows Tools/MCP/Skills again and the answer path is unchanged.
5. Edit it back to `quick-answer` and confirm the agent-mode pipeline is not used.

- [ ] **Step 5: Final commit**

Tasks 1-6 already committed their own files. Confirm the tree and commit only the plan:

```bash
git status --short
git add docs/superpowers/plans/2026-12-04-deep-retrieval.md
git commit -m "docs(plan): deep-retrieval implementation plan"
```

Do not stage `internal/application/service/universal_document.go`, `universal_document_test.go`, `migration_sqlite_versioned_schema_test.go`, RAGAS result files, or migration files.

---

## Self-Review

**Spec coverage**

- Explicit `deep-retrieval` mode and all mode switches: Task 1.
- `DeepRetrievalConfig` defaults, runtime copy, fixed tool subset, outer `MaxIterations=12`: Task 1 and Task 4 Step 16.
- `retrieval_meta` for search/read/list with existing Data keys preserved: Task 2.
- Ledger fields, Sufficient/Strong, zero/failed streaks, dedupe, highest score: Task 3.
- Controller signal priority, one nudge per kind, budget, stale, stop: Task 3.
- Gate order, citation-disabled allow, handle resolution, conservative fallback, degrade after retry: Task 3 and Task 4.
- Engine hold/buffer, AfterRound, gate branch, degrade, fail-open, reset: Task 4.
- Suspension/resume keeps the ledger (budget, evidence, streaks) and restored evidence stays citable: Task 4 Step 13b.
- Deep system prompt and nudge/degrade templates: Task 3 and Task 4 Step 14.
- Frontend mode option, hidden tools, selector badge, i18n four locales: Task 5.
- Evaluation probes, agent-mode collection, acceptance commands: Task 6.
- Full verification and manual acceptance: Task 7.

**Placeholder scan**

No `TBD`, `TODO`, "implement later", or unspecified error handling. Every code step contains the code to write.

**Type consistency**

- `types.DeepRetrievalConfig` is used by `deepretrieval.NewController`, `types.NormalizeDeepRetrievalConfig`, `applyDeepRetrievalConfig`, and `AgentConfig.DeepRetrieval`.
- `types.DeepRetrievalMeta` is written by the three tools and parsed by `parseRetrievalMeta`.
- `Controller` method names are consistent across Task 3, Task 4, and tests: `ShouldHoldAnswer`, `AfterRound`, `Gate`, `DegradeInstruction`, `StopInstruction`, `GateNudge`, `MarkDegraded`, `EvidenceSufficient`, `Reset`, `Snapshot`, `EvidenceChunkIDs`, `DirectReadDocIDs`.
- Resume replay calls `AfterRound`, `EvidenceSufficient`, `MarkDegraded`, `DegradeInstruction`, `StopInstruction`, `EvidenceChunkIDs`, and `DirectReadDocIDs`, all defined in Task 3 or Task 4 Step 13b.
- `responseVerdict.deepRetry/deepNudge/deepDegrade` are defined and consumed in the same task.
- Frontend uses `isSmartReasoningMode` for smart-only sections and `isAgentMode` for the agent pipeline; both are defined in Task 5.
