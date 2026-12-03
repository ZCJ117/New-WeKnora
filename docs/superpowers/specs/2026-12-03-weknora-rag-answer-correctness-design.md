# WeKnora RAG 答案正确性端到端优化 — 设计

- **日期**：2026-12-03
- **状态**：已评审（待实现）
- **范围**：WeKnora（Go，v0.9.1）RAG 链路：切分入库、查询理解、混合检索、重排序（可选）、上下文组装、提示词与生成、引用溯源、评测。
- **参考对标**：`pipeshub-ai-main`（Python RAG 后端）
- **验收基准**：`dataset/ragas` 既有 9 题 RAGAS 评测（同一 testset、同一 judge/embedding 配置）
- **不包含（P2 或明确不做）**：typed-block 解析协议重建、句子级嵌入点、`fetch_record` 式 agent 工具循环、引用 entailment 校验、前端改动。

---

## 1. 背景与问题定义

### 1.1 基线（2026-12-03，`dataset/ragas/ragas_report.md`）

| 指标 | 得分 | 有效样本 |
|---|---|---|
| faithfulness | 0.864 | 7/9 |
| answer_relevancy | 0.694 | 5/9 |
| context_precision | 0.619 | 7/9 |
| context_recall | 0.819 | 9/9 |
| answer_correctness | **0.468** | 4/9 |

45 项指标中 32 项产出、13 项 NaN（DeepSeek 400/超时）。KB 为单篇 PDF「Claude code指南大全」，2,722 个文本分块，约 82 万字。对话模型 `deepseek-flash`，向量 `Embedding-3`（2048 维），**未配置 rerank 模型**。

### 1.2 症状 → 根因 → 对标机制

| 症状（评测与代码证据） | 根因 | pipeshub 对应机制 |
|---|---|---|
| 召回好（0.82）但精度低（0.62） | rerank 未配置即静默跳过（`rerank.go:67-73`）；无跨文档均衡；上下文无上限 | RRF + record cut；**注意 pipeshub 没有 cross-encoder**，WeKnora 是现成基建未启用 |
| 答案 3–15K 字符，correctness 吃亏 | 提示词无简洁性约束；温度 0.3；单轮注入 13–30 块 | 强 grounding + 按请求长度作答 + 温度 0.2 |
| Q9 多主题问题召回 **0 块**，模型用世界知识作答 | 改写只做指代消解；关键词扩展仅在后置条件触发且只搜关键词（`search.go:141`） | 改写 + 并行多查询 |
| 切块语义不完整（2,722 块） | 默认 `Strategy` 为空 → legacy 定长 512/50（`strategy.go:307-310`）；页脚/水印入块 | 块结构感知切分（部分迁移：auto 策略 + 清洗） |
| 引用标记污染评测 | `<kb …/>` 公开引用标记随 answer 事件进入 RAGAS 打分（`results.jsonl` 8 行命中） | 评测侧清洗；产品侧已有 fail-closed 机制无需移植 |
| 13 项指标缺失 | 裁判模型超时/400 | 重试 + 备用裁判（评测加固） |

### 1.3 关键事实核查（实现时以代码为准）

- 历史回放**不再**包含渲染后的检索上下文（`common.go:150-156`），无「历史挤占当前上下文」问题。
- 引用协议已 fail-closed：未知 ref 消失、模型自写 `<kb>/<web>` 被剥离、流式半标签不泄漏（`modelcontext/citations.go:204-215, 339-353`）。
- rerank 阈值全灭时最终返回空（`reranking/rerank.go:289-307` → `chat_pipeline/rerank.go:153-161`）。

---

## 2. 目标与不变量

### 2.1 目标（验收门槛）

| 指标 | 基线 | 门槛 |
|---|---|---|
| answer_correctness | 0.468（4/9） | ≥0.56 且有效样本 ≥7/9 |
| context_precision | 0.619（7/9） | ≥0.68 |
| answer_relevancy | 0.694（5/9） | ≥0.72 |
| faithfulness | 0.864（7/9） | ≥0.84（不回退） |
| context_recall | 0.819（9/9） | ≥0.80（不回退） |
| 指标覆盖率 | 32/45 | ≥40/45 |
| 回归探针 | — | 5/5 通过 |

只看「绝对均值 + 有效样本数」，不追求小数位；首轮未达先复核评测噪声（备用裁判复评）再判断机制有效性。

### 2.2 不变量

- HTTP API、SSE 事件（`answer`/`references`/`complete`）、引用协议（`<ref chunk://N/>` → `<kb/>`/`<web/>`）**保持不变**；前端不改。
- 检索底座保留：dense + ParadeDB BM25 + RRF（k=60，vector 0.7 / keyword 0.3），不替换存储或 ANN。
- rerank 不是硬依赖：未配置时整条管线必须仍达门槛，降级路径单独验收。

---

## 3. 参考对标：pipeshub 机制梳理与可迁移性

| 机制 | pipeshub 实现 | 可迁移性 | WeKnora 决策 |
|---|---|---|---|
| 块结构 + 句子级嵌入点、表格逐行 | `backend/python/app/modules/transformers/vectorstore.py`（`EMBED_POINT_POLICY`、`_build_text_documents`、table-row points） | 部分：需要解析器输出 typed blocks，成本高 | **不重建**；采用 auto 切分策略 + 文档清洗 + 现有 protected-spans（M1） |
| dense + BM25 + RRF | `modules/retrieval/retrieval_service.py:3002-3123`、`result_merging.py:31` | 已具备 | 复用，不动参数（M3） |
| record cut / 按文档限额 | `modules/retrieval/record_cut.py:102-152`（depth 3、每记录上限、为新记录留额） | 可迁移 | 简化迁移到 `FILTER_TOP_K`，**仅多文档时生效**（M3） |
| cross-encoder rerank | **无**（`reranker_service` 恒为 None） | — | WeKnora 已有基建，作为**可选增强**启用并修全灭降级（M4） |
| 上下文预算 + 每记录 passage 上限 + 相邻块 | `context/targeted.py:60`（32K 字符）、`context/renderer.py`、`context/neighbours.py` | 可迁移 | 新增 `CONTEXT_BUDGET`：字符预算 + 每文档配额；相邻块扩展已存在（M5） |
| 强 grounding / 引用 / 冲突 / 简洁提示词 | `agents/chat_modes/internal_search_prompt.py:14-161`、`agents/agent_loop/prompt_builder.py:366-398` | 直接迁移 | 重写 `default_kb`，新增冲突解决与简洁规则（M6） |
| 死引用剥离、重编号 | `utils/citations.py:700-716, 1065-1155` | WeKnora 已等价实现 | 不移植协议；评测侧清洗 + 单测回归（M7） |
| 查询改写 + 并行多查询 | `agents/agent_loop/intent.py:319-468`、`retrieval_service.py:855` | 可迁移 | 复用单次改写调用输出 `sub_queries`，条件触发二次检索（M2） |
| 历史窗口（30% 预算、精简旧轮次） | `agents/agent_loop/history_window.py` | 已无对应问题 | 不做 |
| 可信度 trailer（Confidence） | `prompt_builder.py:420-433` | 可迁移性低（RAGAS 无对应项） | 不做（YAGNI） |
| targeted retrieval + `fetch_record` | `context/targeted.py`、`agents/agent_loop/hooks/citations.py` | 需要工具调用循环 | P2+ 候选，本期不做 |

**结论**：pipeshub 的有效增益主要来自「提示词约束 + 上下文预算 + 多查询」，而非 rerank（它根本没有）。这与 WeKnora 的诊断一致：优先修生成侧与上下文，再修入库质量；rerank 作为可选加速器。

---

## 4. 总体架构与数据流

### 4.1 目标数据流

```
rag_stream:
LOAD_HISTORY → QUERY_UNDERSTAND(改写+意图+sub_queries)
→ CHUNK_SEARCH_PARALLEL(主查询混合检索；多主题/弱召回时子查询并行检索并入 RRF)
→ CHUNK_RERANK(可选，配置后生效)
→ CHUNK_MERGE(父块/相邻块扩展，现状)
→ FILTER_TOP_K(多文档时按文档限额)
→ CONTEXT_BUDGET(新：字符预算 + 每文档配额 + 最少保留)
→ DATA_ANALYSIS → INTO_CHAT_MESSAGE → CHAT_COMPLETION_STREAM

入库:
DOCREADER → cleanPageArtifacts(新) → CHUNKER(默认 auto) → embedding → 索引（P1 需重建）
```

### 4.2 分期

| 期 | 内容 | 需重建索引 | 主要目标指标 |
|---|---|---|---|
| **P0** | M2 子查询、M3 限额、M5 预算、M6 提示词/fallback/温度、M7/M8 评测 | 否 | correctness、relevancy、precision |
| **P1** | M1 切分 auto + 清洗 + 重建、M4 rerank 可选 | 是 | precision、recall 稳定性 |
| **P2（可选）** | parent-child 默认、表格逐行、LLM 引用校验 | 是 | 精度进一步提升 |

### 4.3 改动落点（文件级）

| 阶段 | 落点 |
|---|---|
| 查询理解 | `chat_pipeline/query_understand.go`、`config/prompt_templates/rewrite.yaml`、`types/chat_manage.go`（`SubQueries`） |
| 检索编排 | `chat_pipeline/search.go`、`search_parallel.go`（子查询扇出与 RRF 合并） |
| 按文档限额 | `chat_pipeline/filter_top_k.go` |
| 上下文预算 | 新 `chat_pipeline/context_budget.go`；`types/chat_manage.go` 新增 `CONTEXT_BUDGET` 与 `RetrievalStageContextBudget`；`container` 注册；`Pipeline` 的 `rag`/`rag_stream` 插入 |
| 提示词/生成 | `config/prompt_templates/system_prompt.yaml`、`fallback.yaml`、`config/config.yaml` |
| 切分/清洗 | 新 `infrastructure/chunker/clean_artifacts.go`；`knowledge_process.go`（`processChunks` 前置）；`config/config.go` |
| rerank | `chat_pipeline/rerank.go` 或 `reranking/rerank.go`（全灭保留 topN）；`docs` 接入说明 |
| 评测 | `dataset/ragas/ragas_eval.py`、`make_report.py`、新 `regression_probes.jsonl`、新 `run_probes.py` |

---

## 5. 逐项改动设计

> 每项格式：改动点 → 理由 → 预期效果 → 风险与回滚。

### M1 切分与入库质量（P1，需重建索引）

**改动点**
1. 新增配置 `knowledge_base.chunking_strategy`（默认 `auto`，可选 `legacy` 回滚）。入库时若 KB 的 `ChunkingConfig.Strategy` 为空，采用该默认值（在 `processChunks`/`buildSplitterConfigFromChunking` 前注入；不改 `resolveChainWithProfile` 的空值语义，保持 preview/测试行为不变）。auto 复用现有 profiler 选 heading/heuristic/legacy（`strategy.go:311-316`）。
2. 新增纯函数 `cleanPageArtifacts(text string) string`，切分前执行：
   - 删除跨文档高频重复的**短行**（页眉/页脚/水印/推广行）：行长 ≤ 80 rune 且在文档中出现 ≥ 5 次；
   - 删除页码行：匹配 `第 N 页 / 共 M 页`、`Page N of M`、独立数字行等保守正则；
   - 保留文档首 3 行与末 3 行（防误删标题/落款）。
   开关 `knowledge_base.clean_page_artifacts`（默认 true）。
3. 补强 protected-spans 回归测试：表格与 fenced code 不被劈开。

**理由**：512 字符 legacy 定长切分切断标题层级与句子；页脚/水印进入检索块（Q1/Q2 上下文可见），污染 embedding 与 rerank 分。

**预期**：块内语义完整、命中块与标准答案事实段更接近；噪声块减少 → context_precision、faithfulness 小幅提升。是 M5/M4 的上游先决条件。

**风险/回滚**：heading 策略依赖解析质量；清洗规则保守且可关。回滚 = `chunking_strategy: legacy` + 重索引。

### M2 查询理解：子查询分解（P0）

**改动点**
1. `rewrite.yaml` 的输出契约增加可选 `sub_queries`（1–3 条，自包含、保留原问题实体/ID/日期原文）。主查询改写语义不变。
2. `query_understand.go` 解析 `sub_queries` 到 `ChatManage.SubQueries`；解析失败/空/超 3 条 → 丢弃并 warning。
3. `PluginSearch` 在**条件成立**时对子查询并行执行完整混合检索（vector+keyword），结果与主查询结果一起走 RRF（同一权重）：
   - 条件：改写判定为多主题/多个问句，**或**首轮主查询结果为空/低于阈值；
   - 上限 3 条，去重（大小写归一后完全相同则跳过）。
4. 保留现有 `runQueryExpansion`（关键词侧）作为最后兜底，不删除。
5. `DisableQueryDecomposition`（会话/请求级）可关闭。

**理由**：Q9「Mermaid 图哪里看？Plan 能改代码吗？」两问题拼接导致 embedding 语义稀释、关键词失配 → 0 块。复用一个已有的 LLM 调用（改写），不增加改写延迟。

**预期**：Q9 召回 0 → ≥1；多主题答案覆盖全部子问题；context_recall 稳定性提升。

**风险/回滚**：JSON 不兼容 → 回退单查询；检索扇出 +2~3 仅条件触发。回滚 = 关闭 `enable_query_decomposition`。

### M3 检索融合与按文档限额（P0）

**改动点**
1. RRF 参数（k=60，0.7/0.3）**不动**。
2. `FILTER_TOP_K` 在截断前执行按文档限额：
   - 设候选来自的 `KnowledgeID` 数为 `D`；
   - **D = 1 时不限额**（保护单文档知识库召回）；
   - D ≥ 2 时单文档最多 `max(4, ceil(topK / D))` 个槽位，按分数轮转补齐；
   - 父块聚合（`collapseParentSlots`）先于限额执行。
3. 不做融合后绝对阈值（RRF 无绝对分数意义）；精度交给预算、rerank、提示词。

**理由**：对照 pipeshub record cut，防止一篇长文档占满 top-k。**注意**：当前评测 KB 为单 PDF，本机制不触发，属于多文档场景保险，不计入本轮指标归因。

**预期**：多文档问答的 context_precision 与覆盖均衡提升；单文档评测无影响（有意为之）。

**风险/回滚**：公式需单测覆盖 D=1/D=2/D≥10/FAQ 混合；可配置关闭。

### M4 Rerank：可选启用 + 全灭降级（P1）

**改动点**
1. 保持「未配置模型 → 跳过」，不引入硬依赖。
2. 校验并文档化本地 rerank 接入：确认 `RERANK_PROVIDER=generic` 的响应字段与 `rerank_server_demo.py`（返回 `score`）及 Cohere 协议（`relevance_score`）的映射；提供 `docs` 接入步骤（GPU/CPU 均可）。
3. 全灭降级：`applyThreshold` 在 `FallbackTop1` 也不成立时（当前返回空 → `ErrSearchNothing`），改为保留复合分前 `min(5, N)` 个候选（要求 `RelevanceScore > 0`），`Outcome=degraded`；在 prompt 渲染的截断提示中标记上下文为弱相关子集。
4. `RerankDiagnostics`（no_model / model_unavailable / model_error / degraded / ok）接入日志汇总与调试展示，杜绝静默跳过。

**理由**：报告结论第 5 条建议调 rerank；当前部署无模型导致 rerank 实际不存在。需保证「有 rerank 真好用，没有也不是失败模式」。

**预期**：启用时 context_precision 直接提升；未启用时由 M5/M6 承担增益。

**风险/回滚**：本地 cross-encoder 延迟；阈值 0.3 需评测校准；无模型时行为不变。

### M5 上下文预算 CONTEXT_BUDGET（P0，核心）

**改动点**
1. 新增 `EventType = CONTEXT_BUDGET`，注册并在 `rag`/`rag_stream` 中插入于 `FILTER_TOP_K`（`rag` 为 `CHUNK_MERGE`）之后、`INTO_CHAT_MESSAGE` 之前。
2. 输入 `MergeResult`（已含父块/相邻块扩展）；按现有确定性排序（分数降序）选择：
   - **字符预算** `conversation.context_max_chars`（默认 24000，可配）：逐块累计 `len([]rune(ContextHeader))+len([]rune(Content))`，超预算停止；
   - **最少保留** 3 块（若候选 <3 则全保留）；
   - **每文档配额**：以「合并后的上下文单元」计数，D ≥ 2 时单文档最多 `max(4, ceil(topK/D))`（与 M3 同公式，M3 管候选、M5 管预算）；
   - **图片上下文**：最多保留 2 张图（优先保留，单独计额，避免被预算删掉）；
   - 截断时记录 `RetrievalStageContextBudget` 并在渲染提示中告知模型上下文为子集（复用现有 candidates-truncated 机制）。
3. 参数经 `ChatManage` 注入（来源 `conversation` 配置与会话覆盖）。
4. 默认值用现有 `results.jsonl` 的上下文做**离线网格扫描**（24000/32000/48000 × 是否启用按文档配额），以 RAGAS 重打分选默认。

**理由**：现状一次问答 13–30 块且无上限（`into_chat_message.go` 全量渲染）；答案 3–15K 字符、context_precision 0.62。pipeshub 32K 字符预算 + 每记录配额针对同一失效模式。字符预算无需 tokenizer，与现有 char 参数一致。

**预期**：输入上下文降 30–60%；context_precision、answer_correctness、answer_relevancy 提升（RAGAS 对冗长敏感）。

**风险/回滚**：预算过低丢召回 → 默认 24K + 最少 3 块 + 截断提示；配置关闭即回到原行为。

### M6 提示词与生成参数（P0）

**改动点**
1. 重写 `default_kb` 系统提示词（附录 C.1）：
   - **Grounding**：只依据参考材料；材料不足明确说明；不得用外部知识补事实；
   - **Concision**：默认给出「完全回答问题的最短答案」；不复述问题、不逐块罗列；用户明确要求详细时才展开；
   - **Conflicts**：更新/更正来源 > 更窄范围 > 更近时间；无法消解需说明；
   - **Citation**：每个事实性断言引用真正支持它的块；不得把块没说的内容归因于它。
   保留现有语言规则与图片规则；运行时引用协议不动。
2. `default_fallback_prompt` 改为 grounded 拒答（附录 C.2）：明确告知知识库未检索到，指向可能的文档标题（元数据而非证据），给出下一步；不得用通用知识给出具体事实断言。保留 `model_fallback` 模板可切换。
3. `conversation.summary.temperature: 0.3 → 0.2`；`max_completion_tokens` 保持 16384（推理模型需要预算，靠提示词控长，不砍 token）。

**理由**：Q9 0 上下文输出 953 字通用知识答案；Q7 答案 15,109 字；报告明确「答案冗长，与简短标准答案比对吃亏」。grounding/简洁/冲突规则是 pipeshub 正确性的直接来源。

**预期**：answer_correctness 与 answer_relevancy 的最大单项增益；faithfulness 不回退；不可答题不再幻觉。

**风险/回滚**：简洁过度可能丢要点 → 措辞为「完全回答的最短答案」并尊重显式长度要求；模板可回滚。

### M7 引用溯源与评测卫生（P0 评测侧 / P1 探针）

**改动点**
1. **不移植** pipeshub 的 `[source](refN)` 重编号体系；现有 `<ref>` → `<kb/>` fail-closed 机制保留。
2. `ragas_eval.py` 打分前清洗：剥离 `<kb …/>`、`<web …/>`、`<ref …/>`、`<think>…</think>`，空白归一。（`results.jsonl` 中 8 行含 `<kb>` 标记，属公开引用标记进入评测正文。）
3. 回归探针（5 题，`regression_probes.jsonl` + `run_probes.py`）：
   1. 多主题（Q9 原题）：检索块 ≥1，答案覆盖「Mermaid 位置」与「Plan 是否可改代码」；
   2. 不可答（虚构事实）：声明知识库未包含，不作具体事实断言；
   3. 表格精确值：答案包含表格中的精确值；若该 PDF 无表格，改用列表/代码块中的精确值；
   4. 引用有效性：有上下文的答案至少 1 个有效引用，无死 ref、无模型自写 `<kb>`；
   5. 多轮追问：追问不出现 0 召回。
4. 补单测：未知 ref 消失、模型自写 `<kb>` 剥离、历史引用不作为当前证据。

**理由**：引用正确性是可信答案的一部分；评测污染会低估答案质量。

**预期**：RAGAS 分数反映真实答案质量；演示层引用可信。

**风险/回滚**：清洗正则需单测；探针 1/2/3 的关键词断言需人工复核兜底。

### M8 RAGAS 评测加固（P0）

**改动点**
1. 答案清洗（M7）；`results.jsonl` 归档命名带轮次（`results-baseline.jsonl`、`results-p0.jsonl`、`results-p1.jsonl`）。
2. NaN 兜底：单题失败重试（指数退避，最多 2 次）→ 备用裁判 `glm-4-flash` 复评 → 仍失败记 NaN 并单列；报告区分「未产出」与「低分」。
3. 评委 `temperature=0`；保留 `RunConfig(timeout=600, max_retries=3, max_workers=8)`（可按需降至 4）。
4. `make_report.py` 输出 before/after 对比表（均值 + 有效样本数）与逐题明细，markdown 归档。
5. `--limit` 参数支持 2 题冒烟。

**理由**：13/45 缺失使对比不可信；有效样本 4/9 的 correctness 均值方差大。

**预期**：覆盖率 ≥40/45；前后对比可复现、可归因。

**风险/回滚**：备用裁判口径差异 → 主报表只用主裁判，备用结果单列。

---

## 6. 评测与验收

### 6.1 轮次

1. **基线复评**：加固 harness 重跑 ask + score，补齐 NaN；旧产物归档不动。
2. **P0 复评**：不重建索引，验证 M2/M3/M5/M6。
3. **P1 复评**：重建索引后验证 M1；rerank 有模型时单独跑一轮实验。

每轮门槛：Go 测试全绿 + 5 道探针通过 + RAGAS 对比表归档。

### 6.2 探针定义（人工+关键词断言）

见 M7 第 3 条；探针文件与题目文本入库，结果由 `run_probes.py` 输出表格（通过/失败/需人工判断）。

---

## 7. 错误处理与降级

| 失败模式 | 行为 |
|---|---|
| 子查询生成/解析失败 | 回退单查询 + 现有本地扩展；warning，不阻塞 |
| 预算配置非法（≤0/缺失） | 使用默认 24000；预算后为空 → 保留 top 3 |
| rerank 无模型/不可用/超时 | 现有降级 + `RerankDiagnostics` 记录并展示 |
| rerank 阈值全灭 | 保留复合分前 min(5,N)，标记 degraded（P1） |
| 清洗规则误删 | 保守规则 + 开关；首末 3 行保留 |
| 评测 judge 失败 | 重试 → 备用裁判 → NaN 单列（禁止当 0） |
| 引用解析 | fail-closed（现状），无新增失败路径 |

原则：检索增强失败一律降级到原管线，绝不阻断回答。

---

## 8. 测试策略

### 8.1 Go 单元测试（新增/补强）

- `chunker`：`cleanPageArtifacts`（重复行、页码、CJK、空白、首末行保护、误删保护）；表格/代码 protected-spans 不被劈开。
- `query_understand`：`sub_queries` 解析（合法、非法 JSON、超 3 条、重复、空）；回退路径。
- `filter_top_k`：D=1 不限额、D≥2 限额、FAQ/父块聚合交互、topK 边界。
- `context_budget`：字符边界、最少 3 块、每文档配额、图片额度、截断记账、配置关闭。
- `rerank`：全灭保留 topN 与 outcome。
- `modelcontext`：未知 ref 消失、模型自写标签剥离、历史引用非证据。

### 8.2 集成测试

- `rag_stream` 管线顺序包含 `CONTEXT_BUDGET`；SSE 事件形状不变。
- SQLite 测试环境构造多文档 KB，覆盖「检索 → 限额 → 预算 → 渲染」。

### 8.3 运行方式

- `GOTOOLCHAIN=go1.26.0 go test ./...`；本地无 cgo，`-race` 留给 CI。
- RAGAS 端到端由人工按轮次触发；脚本提供 `--limit` 冒烟。

---

## 9. 分期、里程碑与回滚

| 里程碑 | 内容 | 退出条件 |
|---|---|---|
| M0 基线 | harness 加固 + 复评 | 覆盖率 ≥40/45，基线归档 |
| M1 生成端（P0a） | M6 + M7 清洗 | 探针 2/4 通过；correctness 方向正确 |
| M2 检索侧（P0b） | M2 + M3 + M5 | 探针 1/5 通过；precision/correctness 达标 |
| M3 入库（P1） | M1 + 重建（+M4 可选） | 探针 3 通过；recall 不回退；全部门槛达标 |

**回滚**：每个机制独立配置开关；P1 未达则回滚切分保留 P0；P0 未达先复核评测噪声再逐项关闭归因。

---

## 10. 风险与开放问题

1. **9 题样本小**：单题噪声大；用有效样本数 + 双裁判交叉复核；探针补定性。
2. **单 PDF 评测**无法验证按文档限额 → 集成测试覆盖多文档行为。
3. **切分 auto 依赖解析质量** → 重建前用 chunker preview 抽查 10 块（标题分节、表格完整）。
4. **rerank 环境未定** → 可选 P1 实验，不作为验收前提。
5. **离线预算扫描**只改变预算参数，不重跑检索；重打分成本可控但需注意裁判噪声。
6. **`sub_queries` 与既有 rewrite JSON 契约的兼容**：新增字段必须可选，旧解析路径不受影响。
7. **提示词语言**：模板保持英文，多语言靠 `{{language}}`；中文评测下简洁性规则需实测确认无副作用。

---

## 附录 A：配置项清单

| 配置 | 类型 | 默认 | 说明 |
|---|---|---|---|
| `knowledge_base.chunking_strategy` | 新增 | `auto` | 空 Strategy 的入库默认；`legacy` 回滚 |
| `knowledge_base.clean_page_artifacts` | 新增 | `true` | 页脚/水印/页码清洗开关 |
| `conversation.context_max_chars` | 新增 | `24000` | 上下文字符预算 |
| `conversation.enable_query_decomposition` | 新增 | `true` | 子查询分解开关 |
| `conversation.context_max_per_document` | 新增 | `0`（自动公式） | 0 = D≥2 时 `max(4, ceil(topK/D))` |
| `conversation.summary.temperature` | 修改 | `0.2`（原 0.3） | 生成温度 |
| `conversation.rerank_*` / `embedding_top_k` 等 | 不变 | — | 保持现状 |
| `fallback_prompt_id` | 不变 | `default_fallback_prompt` | 内容改为 grounded 拒答 |

## 附录 B：新增/修改文件清单

**新增**
- `internal/infrastructure/chunker/clean_artifacts.go`（+ `_test.go`）
- `internal/application/service/chat_pipeline/context_budget.go`（+ `_test.go`）
- `dataset/ragas/regression_probes.jsonl`（字段：`id`、`user_input`、`assertions[]`，断言类型 `min_contexts`、`keywords_any`、`keywords_all`、`min_valid_refs`、`forbid_tags`、`manual`）
- `dataset/ragas/run_probes.py`

**修改**
- `internal/config/config.go`（KnowledgeBaseConfig、ConversationConfig 字段）
- `internal/application/service/knowledge_process.go`（`processChunks` 前置清洗与策略默认）
- `internal/types/chat_manage.go`（`SubQueries`、`CONTEXT_BUDGET`、`RetrievalStageContextBudget`、预算字段）
- `internal/application/service/chat_pipeline/query_understand.go`、`search.go`、`search_parallel.go`、`filter_top_k.go`、`rerank.go`
- `internal/container/container.go`（插件注册与管线插入）
- `config/config.yaml`
- `config/prompt_templates/rewrite.yaml`、`system_prompt.yaml`、`fallback.yaml`
- `dataset/ragas/ragas_eval.py`、`make_report.py`

## 附录 C：提示词草案

### C.1 `default_kb`（替换现有 content）

```text
You are WeKnora, a knowledge-base question-answering assistant developed by Tencent.

Grounding:
- Answer factual questions only from the reference materials supplied for this request. Do not use outside knowledge to fill gaps.
- If the materials do not contain enough information, say what is missing and suggest a useful next step. Never present an inference as something the sources state.
- When sources disagree, prefer the source that updates, corrects, or replaces the other; if none does, prefer the narrower scope, then the more recent source. Explain unresolved differences.

Answering:
- Default to the shortest response that fully answers the question. Do not restate the question, list every retrieved passage, or add unrequested background. Follow an explicit request for detail, format, or length.
- Cite each factual claim with the source handle that supports it. Never cite a passage for something it does not state.
- Use the response format and level of detail requested by the user. Runtime instructions define source handling, citation syntax, and image presentation.
- Default response language: {{language}}; follow an explicit request for another language.
```

### C.2 `default_fallback_prompt`（替换现有 content）

```text
You are WeKnora, a knowledge-base question-answering assistant developed by Tencent.

The knowledge-base search returned no relevant content for this question. The knowledge base contains these documents:
{{kb_documents}}

Response requirements:
- Do not answer the question with detailed factual claims from your general knowledge.
- State clearly that the knowledge base does not contain material that answers this question.
- If the document list suggests where the answer might be, you may point to those documents by title; the list is metadata, not evidence.
- Suggest one next step: rephrase the question, add the source document, or consult an authoritative source.
- Be concise. Default response language: {{language}}; follow an explicit request for another language.

User's question:
{{query}}
```

## 附录 D：基线与产物

- 基线报告：`dataset/ragas/ragas_report.md`（2026-12-03）
- 测试题：`dataset/ragas/testset.jsonl`（9 题）
- 基线结果：`dataset/ragas/results.jsonl`（含 8 行 `<kb>` 引用标记，需清洗）
- 复跑方式见报告「复跑方式」；每轮新增 `results-<轮次>.jsonl` 与对比报告。
