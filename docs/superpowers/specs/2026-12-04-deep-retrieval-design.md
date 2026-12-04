# WeKnora 深检索（Deep Retrieval）— 设计

- **日期**：2026-12-04
- **状态**：待评审
- **范围**：WeKnora（Go）agent 对话链路 + 最小前端；新增可显式选择的 Deep Retrieval 模式
- **参考对标**：`pipeshub-ai-main` 的 agentic deep retrieval、短缺陷自动重查、轮次预算、饱和停止、grounding gate
- **前序设计**：`docs/superpowers/specs/2026-12-03-weknora-rag-answer-correctness-design.md`（该设计将「`fetch_record` 式 agent 工具循环」列为 P2；本设计实现该 P2 项）
- **验收基准**：现有 9 题 RAGAS 回归 + 新增 12 题多跳/对比/模糊 probe 集
- **不包含**：自动 quick/react/deep 路由、Deep 模式开放 Web/MCP/sandbox、完整 Deep Research 编排（plan/critique/子代理/verify）、跨 turn 证据账本、向量库/reranker 改造、引用 entailment 校验、高级检索可视化面板

---

## 1. 背景与问题定义

### 1.1 现状：两套检索路径

WeKnora 已有两条共用一个检索底座的路径：

| 路径 | 入口 | 机制 | 特点 |
|---|---|---|---|
| quick-answer | `KnowledgeQA`，`chat_pipeline` | 单轮 `QUERY_UNDERSTAND → CHUNK_SEARCH_PARALLEL → CHUNK_RERANK → CHUNK_MERGE → FILTER_TOP_K → CONTEXT_BUDGET → CHAT_COMPLETION_STREAM` | 快、确定性高；多主题问题容易一次检索失败（RAGAS Q9 检索到 0 块） |
| smart-reasoning | `AgentQA`，`internal/agent` | ReAct 循环：Think → Analyze → Act → Observe；工具含 `search_knowledge`（hybrid/semantic/keyword、rerank、MMR、去重）、`read_document`（分页、邻块、文档内 grep）、`list_documents` | 已具备多轮工具调用能力；但**是否重查、何时停止、是否拒答完全由模型自觉** |

两条路径最终都调用 `knowledgeBaseService.HybridSearch`，共享同一套召回与 rerank 能力。

### 1.2 与 PipeHub 的差距

| 能力 | WeKnora 现状 | PipeHub 对应机制 | 本设计补齐方式 |
|---|---|---|---|
| quick / react / deep 路由 | 只有 quick-answer 与 smart-reasoning 两档 | `agents/agent_loop/intent.py` 的 quick/react/deep 分类 | 本期新增**显式**第三档，不做自动路由 |
| LLM 自主写查询 | 已有（smart-reasoning 的 `search_knowledge`） | agent 工具调用 | 复用，不改 |
| 结果短缺自动重查 | 只有工具提示词劝导（`emptySearchStatement`），无引擎强制 | `retrieval_service._should_requery`、短缺陷补搜 | 新增引擎侧控制器：零结果/低分 → 定向重查提示 |
| 邻块 / 全文 / 精确串 | 已有（`read_document` 的 `context=k`、分页、`query`/`regex`） | `knowledgegraph__navigate`、`fetch`、grep 层 | 复用；由 Deep 提示词与控制器引导使用 |
| 轮次 / 调用预算 | 只有全局 `MaxIterations` | react 15 轮、deep 30 轮 | 新增独立的检索轮次/调用/墙钟预算 |
| 饱和停止 | 只有重复内容、连续失败工具调用等通用 guard | `stale_rounds` | 新增「连续 N 轮无新增达标证据」停止 |
| grounding 硬门禁 | 仅提示词（`grounding_prompt.go` 自述「不是执行门禁」） | `harness/assembly/grounding_gate.py`、confidence reconcile | 新增答案放行前的分级硬门禁 + 自适应答案缓冲 |
| 深研究编排 | 无 | plan → critique → 子代理 → verify | 明确列为后续阶段，不在本期 |

### 1.3 为什么现在做

- 现有 RAGAS 基线 `context_precision 0.619`、`answer_correctness 0.468`；Q9 多主题问题检索到 0 块，说明单轮检索对多跳/对比/模糊问题不够。
- WeKnora 已有完整的 ReAct 引擎、工具注册、流式、压缩、审批、并行只读工具调用，**缺的不是循环，而是循环的纪律**。
- 前序答案正确性设计已把生成侧与上下文侧修到基线以上；本设计承接其 P2 的工具循环项，属于同一分支的后续增量。

---

## 2. 目标、不变量与非目标

### 2.1 目标

1. 新增可显式选择的 `deep-retrieval` agent 模式；quick-answer 与 smart-reasoning 行为不变。
2. 在现有 ReAct 引擎上增加**引擎强制**的深检索控制：零结果/低分重查、独立预算、饱和停止、答案 grounding 门禁、降级回答。
3. 全部复用现有工具、流式、压缩、审批与检索底座；不重建循环、不改向量库与 reranker。
4. 交付后端能力 + 最小前端（模式选择、进度复用），普通用户可在界面上选到 Deep 模式。
5. 用现有 RAGAS 回归 + 新增多跳 probe 集做量化验收。

### 2.2 不变量

- `quick-answer` 与 `smart-reasoning` 的代码路径、输出、延迟不变；控制器为 nil 时引擎行为与今天完全一致。
- SSE 事件类型不变；Deep 只复用 `EventAgentProgress` / `EventAgentFinalAnswer`，不新增事件类型。
- 引用协议不变：继续使用 `chunk://` / `doc://` / `res://` 句柄与现有 modelcontext 解析。
- 无数据库 schema 迁移；新配置只进 `CustomAgentConfig` / `AgentConfig` 的 JSON 字段。
- Deep 模式固定工具子集，不允许 Web/MCP/sandbox 工具消耗检索预算。
- 控制器任何内部错误必须 fail-open：本 turn 仍能产出终稿。

### 2.3 非目标

- 不做 quick/react/deep 自动路由（二期）。
- 不做 plan / critique / 子代理 / verify 的完整 Deep Research 编排（二期）。
- 不做跨 turn 证据账本或检索记忆。
- 不改 chunking、embedding、混合检索权重、rerank 模型或上下文预算算法。
- 不做引用 entailment 校验；门禁只检查「是否有可解析引用」与「证据账本是否达标」，不判断每句是否被证据支撑。
- 不做高级前端面板（每轮查询、结果数、停止原因的可视化面板）。

---

## 3. 决策记录

| 编号 | 决策 | 理由 |
|---|---|---|
| D1 | 新增 `AgentModeDeepRetrieval = "deep-retrieval"`，显式选择，不做自动路由 | 可预测、零误判、实现最小；自动路由独立于深检索能力，可二期加 |
| D2 | 复用现有 ReAct 引擎，而不是新写确定性检索循环 | 引擎已具备工具、流式、压缩、审批、并行调用；新写会重复并丢失能力 |
| D3 | 采用「分级硬门禁」：只对客观硬信号强制动作，其余软提示 | 避免每轮跑 LLM 判官的成本与误拒；同时保证多轮检索真的发生 |
| D4 | 答案门禁只在「证据不足」时启用自适应缓冲；证据充足时维持逐 token 直播 | 最终答案当前是边生成边下发（`AnswerStreamed`），事后无法撤回；缓冲是唯一能拦截无引用/弱证据答案的方式，但不能牺牲常见好路径的流式体验 |
| D5 | 预算默认 4 个检索轮 / 10 次检索调用 / 45s 墙钟；外层 `MaxIterations=12` | 标准档兼顾深度与交互；三项均可按 agent 覆盖 |
| D6 | Deep 模式固定工具子集：`search_knowledge`、`read_document`、`list_documents`、`ask_user` | 预算全部用于知识库深检索；权限最小、行为可预测 |
| D7 | 降级不是直接拒答：先关工具做一次「只答有证据部分 + 列出资料不足」的合成，失败才用模板兜底 | 保留部分可用信息，同时诚实标注缺口 |
| D8 | 交付含最小前端（模式下拉 + 进度复用），不做新面板 | 让功能可被普通用户使用，同时控制前端改动面 |

---

## 4. 总体架构

### 4.1 模式接入

```
用户提问（agent mode = deep-retrieval）
  → Handler/QARequest（现有 IsAgentMode 分发，Deep 归入 agent 路径）
  → sessionService.AgentQA
  → buildAgentConfig：复制 DeepRetrieval 配置、固定工具子集、填入默认预算
  → agentService.CreateAgentEngine：DeepRetrieval != nil 时构造控制器
  → Engine.Execute：每 turn 重置账本
  → ReAct 循环（Think → Analyze → Act → Observe）× 预算内
  → 终稿门禁 → 流式 answer + references
```

Deep 模式与 smart-reasoning 共用 `AgentQA`、`AgentEngine`、工具注册、历史加载、审批与流式通道；差异只在：

1. `AgentConfig.DeepRetrieval` 非空；
2. 工具子集被强制收敛；
3. 引擎每轮多两个控制器调用点；
4. 终稿可能走缓冲/门禁/降级路径；
5. 默认系统提示词不同（自定义 prompt 仍可覆盖）。

### 4.2 运行时配置类型

新增：

```go
// CustomAgentConfig 与运行时 AgentConfig 共用该结构（JSON 持久化）
type DeepRetrievalConfig struct {
    MaxRetrievalRounds  int     `json:"max_retrieval_rounds,omitempty"`   // 默认 4
    MaxRetrievalCalls   int     `json:"max_retrieval_calls,omitempty"`    // 默认 10
    RetrievalTimeoutSec int     `json:"retrieval_timeout_sec,omitempty"`  // 默认 45
    MinEvidenceScore    float64 `json:"min_evidence_score,omitempty"`     // 默认 0.3
    StaleRounds         int     `json:"stale_rounds,omitempty"`           // 默认 2
    MaxGateRetries      int     `json:"max_gate_retries,omitempty"`       // 默认 1
}
```

- `CustomAgentConfig.DeepRetrieval *DeepRetrievalConfig`：nil 表示非 Deep 模式（即使 AgentMode 写错也不会启用）。
- 运行时 `types.AgentConfig.DeepRetrieval *DeepRetrievalConfig`：由 `buildAgentConfig` 从持久化配置复制并填默认。
- 零值字段在复制时填默认；负值视为非法，回落到默认并记警告。

### 4.3 模式相关 switch 的完整清单

实现时必须同步更新所有按 `AgentMode` 分支的位置，避免「模式存在但某处按 smart-reasoning 处理」：

- `types.CustomAgent.IsAgentMode()`：`quick-answer` 返回 false；`smart-reasoning` 与 `deep-retrieval` 返回 true。
- `types.CustomAgent.EnsureDefaults()` / `EnsureCreationDefaults()`：Deep 也打开 `MultiTurnEnabled`；`MaxIterations` 未设置时 Deep 默认 12（smart-reasoning 的无限语义不适用于 Deep）。
- `types.DefaultMaxCompletionTokens(mode, sandbox)`：Deep 与 smart-reasoning 同档。
- Agent 创建/更新的校验入口：允许三种模式；未知值拒绝并返回明确错误。
- 前端 agent 类型联合与模式下拉。

---

## 5. 组件规格

### 5.1 证据账本（`deepretrieval.Ledger`）

每个用户 turn 重置，不跨 turn。字段：

| 字段 | 类型 | 含义 |
|---|---|---|
| `roundsWithRetrieval` | int | 含至少一次检索工具调用的轮次数 |
| `retrievalCalls` | int | `search_knowledge` / `read_document` 调用总数（并行逐个计） |
| `wallStart` | time.Time | 首次检索调用时间；零值表示尚未开始 |
| `evidence` | map[string]Evidence | key 为 chunk ID；记录最高分、首次出现轮次、来源 |
| `directReads` | map[string]bool | 成功的 `read_document` 目标（doc ID 或 chunk ID）；整篇/邻块阅读算「直接证据」 |
| `bestScore` | float64 | 所有 scored 证据的最高分 |
| `lastNewEvidenceRound` | int | 最近一次新增达标证据的轮次 |
| `zeroStreak` | int | 连续「本轮所有检索返回 0」的轮次 |
| `failedStreak` | int | 连续「本轮所有检索报错」的轮次 |
| `nudgeCount` | map[NudgeKind]int | 每种提示已发次数 |
| `gateRetries` | int | 终稿被门禁打回的次数 |

`Evidence`：

```go
type Evidence struct {
    ChunkID string
    Score   float64 // search_knowledge 的 rerank/检索分；direct read 记为 MinEvidenceScore
    Source  EvidenceSource // search | read_query | read_page | read_neighbor
    Round   int
}
```

**证据判定**：

- `scoredEvidence`：来自 `search_knowledge` 且 `Score >= MinEvidenceScore` 的 chunk。
- `directEvidence`：`read_document` 成功返回内容（整篇分页、邻块、文档内查询命中）。
- `Sufficient()` = `bestScore >= MinEvidenceScore || len(directReads) > 0`。
- `Strong()` = `bestScore >= MinEvidenceScore && len(scoredEvidence) >= 2`（仅用于日志/诊断，不作为门禁必要条件）。

### 5.2 控制器（`deepretrieval.Controller`）

纯决策：输入账本 + 本轮 `types.AgentStep`，输出动作枚举；不调 LLM、不写事件、不做 I/O。

```go
type ActionKind int
const (
    ActionNone ActionKind = iota
    ActionNudge
    ActionStopRetrieval
)

type Action struct {
    Kind   ActionKind
    Nudge  string // ActionNudge 时注入的 user 角色提示
    Reason string // 日志/诊断
}
```

接口：

```go
type Controller interface {
    // 每个 LLM 轮次开始前调用；决定答案是否暂存（不直播）
    ShouldHoldAnswer() bool
    // 每个工具轮次结束后调用；更新账本并给出动作
    AfterRound(step types.AgentStep) Action
    // 暂存答案的自然停止时调用；validHandles 为「句柄 → 本 turn 证据 key（chunk/doc ID）」
    Gate(draft string, validHandles map[string]string) GateDecision
    // 进入降级合成前调用；返回给模型的最终指令
    DegradeInstruction() string
}
```

实现内部方法（非导出，便于单测）：

- `observe(step)`：从 `step.ToolCalls[].Result.Data["retrieval_meta"]` 更新账本；忽略无元数据或字段不完整的调用。
- `budgetExceeded() (bool, string)`：轮次 / 调用 / 墙钟任一超限。
- `stale() bool`：`roundsWithRetrieval - lastNewEvidenceRound >= StaleRounds`，且至少已有一次检索。
- `pickNudge(kind)`：每种提示最多发一次；总提示数不超过 `MaxRetrievalRounds`。

**动作优先级**（每轮只返回一个）：

1. 检索全失败 → `failedStreak >= 2` 时 `StopRetrieval`，否则 `Nudge(failed)`。
2. 本轮全部零结果 → `zeroStreak >= 2` 时 `StopRetrieval`，否则 `Nudge(zero)`。
3. 预算超限 → `StopRetrieval`。
4. 饱和 → `StopRetrieval`。
5. 有结果但 `bestScore < MinEvidenceScore` 且账本 `!Sufficient()` → `Nudge(low_score)`（每种最多一次）。
6. 否则 `ActionNone`。

`StopRetrieval` 不立刻决定「正常收尾还是降级」；由引擎在下一轮开始时按 `Ledger.Sufficient()` 选择：足够 → 正常合成（无降级提示），不足 → 降级合成。

### 5.3 终稿门禁（`deepretrieval.Gate`）

```go
type GateDecision int
const (
    GateAllow GateDecision = iota
    GateRequireMore
    GateDegrade
)
```

判定顺序：

1. 引用功能关闭（`AgentConfig.CitationsEnabled() == false`）→ `GateAllow`。
2. 从草稿提取 `chunk://` / `doc://` / `res://` 句柄；没有任何句柄出现在 `validHandles` 中 → 若 `gateRetries < MaxGateRetries` 且预算未尽 → `GateRequireMore`；否则 `GateDegrade`。
3. 句柄解析出的证据 key 不在本 turn 账本（`evidence` 或 `directReads`）→ 同上：能再查则 `GateRequireMore`，否则 `GateDegrade`。
4. 有本 turn 引用但账本 `!Sufficient()` → 能再查则 `GateRequireMore`，否则 `GateDegrade`。
5. 否则 `GateAllow`。

`validHandles` 由引擎从 `modelcontext` 注册表解析而来（句柄 → chunk ID / doc ID），只包含本 turn 可解析的句柄。拿不到映射时退化为正则匹配，且只在账本 `Sufficient()` 时允许放行（保守）。

门禁只检查「有没有可解析引用 + 账本是否达标」，不检查每句是否被证据支撑；后者留给后续 entailment 阶段。

### 5.4 工具元数据（`retrieval_meta`）

不解析工具文本。给 `ToolResult.Data` 增加统一键：

```json
{
  "retrieval_meta": {
    "kind": "search|read_query|read_page|read_neighbor|list",
    "query": "…",
    "mode": "hybrid|semantic|keyword",
    "result_count": 8,
    "top_score": 0.72,
    "chunk_ids": ["…"],
    "doc_id": "…",
    "failed": false
  }
}
```

- `search_knowledge`：填充 `kind=search`、`mode`、`result_count`、`top_score`、`chunk_ids`。
- `read_document`：`query`/`regex` 路径填 `kind=read_query` 与命中 `chunk_ids`；分页填 `kind=read_page` 与 `doc_id`；邻块填 `kind=read_neighbor` 与 `chunk_ids`。
- `list_documents`：填 `kind=list`、`result_count`；账本忽略。
- 现有 `Data` 键（`omitted_for_budget`、`partial_failures`、`rerank_rejected`、`context_images` 等）全部保留，不重命名。
- 元数据缺失时，控制器把该调用记为「未知」；若整轮全部缺失，本 turn 关闭门禁（fail-open），只保留预算与停止逻辑。

### 5.5 引擎接入

改动点全部以「控制器非 nil」为条件：

1. **构造**：`agentService.CreateAgentEngine` 在 `config.DeepRetrieval != nil` 时创建控制器并注入 `AgentEngine` 新字段 `deep *deepretrieval.Controller`。构造失败 → 置空 + 警告，Deep 退化为 smart-reasoning 行为。
2. **每轮开始**：`runReActIteration` 在调用 LLM 前读取 `ShouldHoldAnswer()`，将 `suppressAnswerStream` 传入 `streamThinkingToEventBus`。暂存时：
   - `ResponseTypeAnswer` 的 chunk 只累积到结果，不发射 `EventAgentFinalAnswer`；
   - `ResponseTypeThinking` 与进度事件照常发射；
   - 结果标记 `AnswerStreamed=false`、`AnswerEventID=""`。
3. **每轮结束**：`appendToolResults` 之后调用 `AfterRound(step)`：
   - `ActionNudge` → 追加一条 user 角色提示（复用现有 failed-tool nudge 的消息注入方式；同一轮已有 failed-tool nudge 时跳过，避免双重指令）；
   - `ActionStopRetrieval` → 置本 turn `retrievalHalted=true`，下一轮 `tools=nil`（复用 `childAnswerRevised` 的现成机制），并注入正常合成或降级指令；
   - `ActionNone` → 不干预。
4. **自然停止**：`analyzeResponse` 的自然停止分支增加 Deep 分支：
   - `AnswerStreamed=true`（未暂存）→ 维持现状，直接接受；
   - 已暂存 → `Gate(draft, validHandles)`：
     - `GateAllow` → 走现有非流式发射路径（`Emit(content)` + `Done`），返回终稿；
     - `GateRequireMore` → 丢弃草稿（不写入消息历史），追加无引用/证据不足提示，返回「继续 loop」裁决；
     - `GateDegrade` → 置 `degraded=true`，注入 `DegradeInstruction()`，`tools=nil`，下一轮接受降级答案。
5. **降级合成**：正常直播（不暂存）；接受后若内容为空或 LLM 失败，走模板兜底，列出已检索 query、命中 chunk、停止原因。
6. **每 turn 重置**：`Engine.Execute` 入口调用 `deep.Reset()`；Deep 引擎按请求创建（`session_agent_qa` 现有行为），重置是防御性的。

**与现有 guard 的优先级**：

- `content_filter`、长度截断、空回答重试优先于 Deep 门禁的重试循环；长度截断不重试。若截断时答案仍处于暂存状态，终稿路径只做一次门禁：放行则发出截断草稿，拒绝则立即改用降级模板，不重新进入 loop。
- 同一轮 failed-tool nudge 优先；控制器只更新账本，不叠加提示。
- mid-run steer、background 注入、审批暂停/恢复不受影响；恢复后账本继续。
- 外层 `MaxIterations` 仍是硬上限；Deep 默认 12。

**并发**：并行只读工具由引擎并发执行，控制器在全部结果落盘后单线程读取；无需加锁。预算按轮后检查，允许一轮小幅超预算，下一轮立即停止。

### 5.6 提示词

默认 Deep 系统提示词放 `internal/agent/prompts.go`（与现有 agent prompt 组合方式一致），包含：

1. **检索策略**：先宽后窄；精确标识符/错误码/人名用 keyword 模式；多子问题在一轮内并行发起多个 `search_knowledge`；结果少或语义不完整时用 `read_document(context=k)` 取邻块、`read_document(query=...)` 做文档内精确查找、整篇问题用分页读全文。
2. **证据纪律**：只根据检索到的内容作答；每个事实性断言用 `chunk://` / `doc://` 句柄引用；没有证据就明说，不用世界知识补。
3. **停止纪律**：不要重复相同 query；连续两轮没有新增证据就停止检索，只答有证据部分并列出缺口；系统提示你补检时必须换策略，而不是复述原查询。
4. **澄清边界**：问题歧义且检索无法消解时才用 `ask_user`。

控制器提示与降级模板放 `internal/agent/deepretrieval/prompts.go`（Go 常量），每种提示带具体下一步：

| 提示 | 内容要点 |
|---|---|
| `NudgeZero` | 查询 X 返回 0 条。换 keyword/精确词；拆成子问题；试同义词；或用 `list_documents` 先定位文档 |
| `NudgeLowScore` | 最高分 X 低于 Y。用实体原名/更具体的词；`read_document(context=k)` 读邻块；换 hybrid/keyword |
| `NudgeNoCitation` | 草稿没有引用任何已检索片段。只保留有证据的断言并为它们补 `chunk://`/`doc://` 引用，或继续检索 |
| `NudgeFailed` | 检索连续失败。换检索模式或缩小范围；不要重复相同调用 |
| `DegradeInstruction` | 关闭工具。只回答证据支持的断言并逐条引用；单列「资料不足/未找到」说明还缺什么；列出已检索的 query 与命中的来源；禁止编造来源 |
| `TemplateDegrade` | 无可用证据时的模板：说明知识库中未找到足够信息、已检索的 query、停止原因 |

自定义 agent 的系统提示仍可覆盖默认 Deep prompt；强制行为由控制器保证，不依赖提示词自觉。

### 5.7 前端（最小改动）

- 自定义 agent 编辑器：模式下拉新增 `Deep Retrieval`（值 `deep-retrieval`），与 quick-answer / smart-reasoning 并列。
- Deep 模式下隐藏工具勾选（固定子集），显示一句说明「使用核心检索工具，自动多轮补检」。
- Agent 选择器/对话页显示模式徽标；复用现有工具调用与进度渲染，不新增面板。
- 后端每轮发一条 `EventAgentProgress`：`深检索 2/4 · 命中 8 条 · 继续补检` / `深检索 3/4 · 新增 0 条 · 停止补检` / `资料不足，整理已检索证据`。
- i18n：en / zh-CN / ko / ja 四套 key；沿用现有 agent 模式的命名与文案风格。
- 改动文件：`frontend/src/api/agent/index.ts` 类型联合、agent 创建/编辑组件、`AgentSelector`、i18n locale 文件；沿用 `Input-field.agentMode.test.mjs` 的测试方式。

### 5.8 可观测性

每轮日志字段（`logger` + `common.PipelineInfo`）：

```text
deep.round, deep.action, deep.reason, retrieval_calls, unique_evidence,
best_score, zero_streak, failed_streak, wall_ms, hold_answer, gate_decision
```

Langfuse：在 `agent.round.N` span 的 metadata 增加同名字段，不新增 span 层级。不新增数据库表或事件类型。

---

## 6. 行为规格汇总

### 6.1 信号 → 动作

| 信号 | 条件 | 动作 |
|---|---|---|
| 零结果 | 本轮所有检索调用 `result_count == 0` 且无失败 | 连续 1 次：`Nudge(zero)`；连续 ≥2：`StopRetrieval` |
| 低分 | 本轮有结果但 `top_score < MinEvidenceScore` 且账本 `!Sufficient()` | `Nudge(low_score)`（每种一次）；后续无改善由饱和/预算停止 |
| 检索失败 | 本轮所有检索调用 `failed=true` | 连续 1 次：`Nudge(failed)`；连续 ≥2：`StopRetrieval` |
| 饱和 | 连续 `StaleRounds` 轮无新增达标证据 | `StopRetrieval` |
| 预算 | 轮次 / 调用 / 墙钟任一超限 | `StopRetrieval` |
| 无引用 | 暂存草稿没有可解析到本 turn 证据的句柄 | `GateRequireMore`（≤ `MaxGateRetries`）否则 `GateDegrade` |
| 证据不足 | 有本 turn 句柄但账本 `!Sufficient()` | 同上 |

`StopRetrieval` 之后：`Sufficient()` → 正常合成；否则 → 降级合成。

### 6.2 答案缓冲与流式

- `ShouldHoldAnswer()` 在每轮 LLM 调用前计算：`!Ledger.Sufficient() && !retrievalHalted && !degraded && 预算未尽`。
- 暂存时答案不直播；放行时一次性发射完整内容 + `Done`。这样门禁可以拦截「无引用/弱证据」的终稿，而不会出现「先给用户看再撤回」。
- 证据充足时不暂存，维持逐 token 直播；此时不做引用门禁（流式答案无法撤回），这是明确的取舍。
- 降级合成不暂存，正常直播。

### 6.3 降级回答

- 有证据：模型只答有证据支持的部分，逐条引用；必须单列「资料不足/未找到」段，说明还缺什么、已检索哪些 query、命中哪些来源。
- 无证据：模板兜底，不调用 LLM；内容包含「知识库中未找到足够信息」、已检索 query、停止原因。
- 降级答案仍走现有引用与 references 链路；不得编造句柄。

### 6.4 预算

- 轮次：含至少一次检索调用的 LLM 轮次；默认 4。
- 调用：`search_knowledge` + `read_document` 的调用总数；默认 10。
- 墙钟：首次检索调用起算；默认 45s。
- 外层 `MaxIterations`：默认 12；用户显式设置时尊重（包括负值，但控制器预算仍会停止检索）。
- 轮中不取消已发出的并行工具调用；轮后检查并停止下一轮。

### 6.5 错误处理（全部 fail-open）

| 故障 | 行为 |
|---|---|
| 控制器构造失败 / panic | 记日志，关闭门禁，按 smart-reasoning 正常出答案 |
| `retrieval_meta` 缺失 | 计为未知；整轮全缺失 → 本 turn 关闭门禁，仅保留预算/停止 |
| Gate 内部错误 | 放行草稿，记日志 |
| 降级合成失败/为空 | 模板兜底 |
| 墙钟超限 | 停止检索；有证据正常收尾，无证据降级 |
| 控制器 Reset 缺失 | 每 turn 幂等重置；不依赖跨 turn 状态 |

---

## 7. 配置默认值

| 配置 | 默认 | 说明 |
|---|---|---|
| `MaxRetrievalRounds` | 4 | 检索轮次上限 |
| `MaxRetrievalCalls` | 10 | 检索调用上限 |
| `RetrievalTimeoutSec` | 45 | 检索墙钟 |
| `MinEvidenceScore` | 0.3 | 与现有 rerank 阈值默认对齐 |
| `StaleRounds` | 2 | 连续无新增达标证据即停 |
| `MaxGateRetries` | 1 | 终稿被打回后最多再给一次机会 |
| `MaxIterations`（外层） | 12 | Deep 未显式设置时的默认；smart-reasoning 的无限语义不适用 |
| 工具子集 | `search_knowledge, read_document, list_documents, ask_user` | 固定，前端不可勾选 |

---

## 8. 测试与验收

### 8.1 单元测试

- `Ledger`：chunk 去重、分数取最高、`Sufficient/Strong`、`zeroStreak/failedStreak`、`nudgeCount` 上限。
- `Controller`：六类信号到动作的映射；动作优先级；每种提示最多一次；`StopRetrieval` 后不再重查；nil/空元数据 fail-open。
- `Gate`：引用关闭放行；无句柄 → RequireMore/Degrade；有句柄但账本不足 → RequireMore/Degrade；账本达标+有效句柄 → Allow；`validHandles` 缺失时的保守分支。
- 提示词渲染：每条模板包含 query/分数/下一步；降级模板包含「资料不足」与已检索 query。
- 配置：零值填默认、负值回落、Deep 默认 `MaxIterations=12`、模式 switch 全覆盖。

### 8.2 引擎集成测试

用 fake chat model + fake 工具结果（带 `retrieval_meta`）覆盖：

1. 第二轮工具返回 0 条 → 消息里出现 `NudgeZero`，循环继续。
2. 连续两轮零新增 → `tools=nil`，进入降级合成，终稿包含「资料不足」。
3. 账本不足且模型直接给答案 → 答案不发射；Gate 打回后继续检索；放行后完整发射 + `Done`。
4. 账本充足 → 答案逐 token 直播，控制器不干预。
5. 预算耗尽 + 证据充足 → 正常收尾，不出现降级文案。
6. 控制器为 nil → quick/smart-reasoning 现有测试全部通过，行为不变。
7. 同一轮 failed-tool nudge 与控制器提示不叠加。
8. 内容过滤/长度截断/空回答重试仍优先；但暂存的截断草稿必须过一次终稿门禁，拒绝时发布降级模板且不发出草稿。

### 8.3 工具测试

- `search_knowledge`：`retrieval_meta` 含 `kind/mode/result_count/top_score/chunk_ids`；现有 `Data` 键不丢。
- `read_document`：分页/邻块/文档内查询三种路径各自填对 `kind` 与 `chunk_ids/doc_id`。
- `list_documents`：`kind=list`，账本忽略。

### 8.4 前端测试

- 模式下拉渲染 Deep 选项；提交 payload `agent_mode: "deep-retrieval"`；Deep 下工具选择隐藏；i18n key 四语齐全。

### 8.5 效果验收

**基线**：现有 `dataset/ragas` 9 题、同一 KB、同一对话模型、同一 rerank 配置；quick-answer 与 smart-reasoning 回归不得退化。

**新增 probe 集**：12 题，构成：

- 4 题多跳（答案需要 ≥2 个 chunk 或 ≥2 篇文档）；
- 3 题对比（两个实体/两种模式）；
- 3 题模糊/指代（必须依赖对话历史或追问）；
- 2 题不可回答（知识库无答案，必须明确拒答）。

**对比方式**：同一 KB、同一模型、同一 rerank 配置下，Deep 模式 vs smart-reasoning 模式各跑一遍；采集 references（检索上下文）、答案、引用、检索调用次数、墙钟。

**门槛**：

| 指标 | 门槛 |
|---|---|
| `context_recall` | Deep 相对 smart-reasoning **+≥0.10** |
| `answer_relevancy` | Deep 相对 smart-reasoning **+≥0.05** |
| 逐题 | 12 题中 **≥8 题提升或持平** |
| 伪造引用 | **0 条**（引用句柄必须能解析到本次检索到的 chunk/doc） |
| 不可回答题 | **2/2** 出现明确「资料不足/未找到」，不得编造 |
| 检索墙钟 | p95 **≤45s** |
| 端到端延迟 | p95 **≤90s**（含 LLM 生成） |
| 回归 | quick-answer / smart-reasoning 现有单测与 RAGAS 基线不退化 |

评测脚本扩展：现有 `dataset/ragas/ragas_eval.py` 的 `ask` 步骤增加 agent 模式调用（Deep 与 smart-reasoning 各一档），references 从 agent 工具结果/引用事件采集；沿用 `RunConfig(timeout=600, max_retries=3, max_workers=8)` 与 `AnswerRelevancy(strictness=1)`；缺失指标按现有报告方式标注有效样本。

### 8.6 手工验收

- 创建一个 Deep agent，问一个需要跨两篇文档对比的问题：观察进度事件出现 ≥2 轮、最终答案引用两个来源。
- 问一个知识库没有的问题：观察明确「资料不足」、无伪造引用。
- 把同一 agent 改回 smart-reasoning：行为与改造前一致。

---

## 9. 兼容性与回滚

- 无数据库迁移；`deep_retrieval` 字段为 nil 时旧 agent 完全不受影响。
- 旧客户端/旧前端不传新模式 → 后端按原模式处理。
- 未知 `agent_mode` → 保存/更新时拒绝，返回可读错误；不静默降级。
- 回滚：把 agent 模式改回 `smart-reasoning` 或 `quick-answer` 即完全回到现状；无需回滚数据库或配置。
- Deep 模式默认值可在 agent 配置中覆盖；前端本期只暴露模式选择，不暴露高级预算项（API 可直接设置）。

---

## 10. 风险与缓解

| 风险 | 缓解 |
|---|---|
| 模型忽略重查提示，继续给弱答案 | 预算与饱和停止兜底；门禁只在证据不足时启用；probe 集验证 |
| 缓冲导致弱证据 turn 首 token 变慢 | 只在 `!Sufficient()` 时缓冲；进度事件持续反馈；45s 检索墙钟 |
| `MinEvidenceScore=0.3` 不适配所有 rerank 模型/无 rerank 部署 | 配置可覆盖；probe 集校准；无 rerank 时以 direct read 与检索分为准 |
| 整篇/摘要类问题被误判为「证据不足」 | `read_document` 分页/邻块计入 `directEvidence`；`Sufficient()` 接受 direct evidence |
| 并行工具调用小幅超预算 | 轮后检查，下一轮停止；不接受轮中取消带来的半完成调用 |
| 无自动路由，用户不知道何时选 Deep | 前端模式说明 + 默认 smart-reasoning；自动路由列为二期 |
| 门禁只看「有无引用」，不保证每句被支撑 | 明确为分级门禁而非 entailment；后续可加 LLM 审核 |

---

## 11. 文件清单（预计）

**新增**

```text
internal/agent/deepretrieval/
  config.go        // 默认值、归一化、校验
  ledger.go        // 证据账本
  controller.go    // 信号→动作、预算、饱和
  gate.go          // 终稿门禁
  prompts.go       // nudge / degrade 模板
  ledger_test.go
  controller_test.go
  gate_test.go
  prompts_test.go
```

**修改（后端）**

```text
internal/types/custom_agent.go          // AgentModeDeepRetrieval、IsAgentMode、EnsureDefaults、校验
internal/types/agent.go                 // DeepRetrievalConfig、AgentConfig.DeepRetrieval、RetrievalMeta
internal/application/service/agent_service.go      // 构造控制器
internal/application/service/session_agent_qa.go   // buildAgentConfig 复制配置、固定工具子集
internal/agent/engine.go                // 控制器字段、ShouldHoldAnswer、AfterRound、Reset、tools=nil
internal/agent/observe.go               // 自然停止的 Gate 分支、非流式发射
internal/agent/think.go                 // suppressAnswerStream
internal/agent/prompts.go               // Deep 默认系统提示词
internal/agent/tools/search_knowledge.go // retrieval_meta
internal/agent/tools/read_document.go    // retrieval_meta
internal/agent/tools/list_documents.go   // retrieval_meta（list）
```

**修改（前端）**

```text
frontend/src/api/agent/index.ts                  // agent_mode 联合类型
frontend/src/components/AgentCreateContextualGuide.vue // 模式下拉与 Deep 说明
frontend/src/components/AgentSelector.vue        // 模式徽标
frontend/src/i18n/locales/{en-US,zh-CN,ko-KR,ja-JP}/common.ts // 文案
frontend/src/components/Input-field.agentMode.test.mjs        // 模式渲染/提交测试
```

**评测**

```text
dataset/ragas/                                   // agent 模式 ask 脚本 + probe 集 + 报告
```

---

## 12. 建议实现顺序（供 plan 参考）

1. 类型与模式接入：`AgentModeDeepRetrieval`、配置结构、所有 switch、默认值。
2. 工具元数据：`retrieval_meta` + 工具测试。
3. 账本/控制器/门禁：纯逻辑 + 单元测试。
4. 引擎接入：两个调用点、缓冲、降级、fail-open + 集成测试。
5. 提示词与前端：Deep 默认 prompt、nudge 模板、模式下拉、i18n + 前端测试。
6. 评测：probe 集、agent ask 脚本、Deep vs smart 对比、报告。

---

## 13. 明确不做（本期）

- 自动 quick/react/deep 路由与复杂度分类器。
- Deep 模式开放 `web_search` / `web_fetch` / MCP / sandbox / data_analysis。
- 完整 Deep Research 编排（plan → critique → 子代理 → verify）。
- 跨 turn 证据账本、检索记忆、用户反馈学习。
- 引用 entailment / 逐句支撑度校验。
- 高级检索可视化面板（每轮查询、结果数、停止原因的独立 UI）。
- 向量库、embedding、混合检索权重、rerank 模型与上下文预算算法的改动。
