# WeKnora 文档质量治理 — 设计

- **日期**：2026-12-04
- **状态**：待用户审阅（六节设计已在对话中逐节认可）
- **范围**：WeKnora（Go + Gin + GORM，前端 Vue3 + TDesign）文档入库流水线、数据模型、规则引擎、门禁、后端接口与前端呈现
- **目标问题**：企业知识库中的文档质量差、结构缺失
- **方法论来源**：`企业知识库文档质量治理-GitHub开源方案调研.md`（2026-12-04）——把 Diátaxis 内容架构、OKF 元数据约束、markdownlint 结构校验、lychee 链接检查从"文档即代码流水线"产品化为"入库即校验 + 质量报告 + 可配置门禁 + 治理面板"
- **基线**：WeKnora v0.9.1，迁移版本 Postgres 142 / SQLite 58
- **前序设计**：`docs/superpowers/specs/2026-12-02-knowledge-lifecycle-design.md`（生命周期三态模型，本设计复用其读时过滤与子任务模式）

---

## 1. 背景与目标

### 1.1 现状

WeKnora 的 `Knowledge`（文档）已有 `CustomMetadata`、`ParseStatus`、`Profile`（含 `DocType`）、`LifecycleStatus` 等字段，但**没有任何文档级质量治理能力**：

- 入库时 docreader 把文件解析成 Markdown，切 chunk 后**全文被丢弃**（`knowledges` 表不存全文；仅手工录入文档把 Markdown 存在 `Metadata.content`）。结构校验的唯一全文在手点，是 `ProcessDocument → convert() → processChunks` 的内存时刻。
- 现有校验只有 chunk 级 `chunker.ValidateChunks`（查碎块/无块），以及 wiki 子系统的 lint（只查 wiki 合成页的 `[[slug]]` 死链、孤儿页，且**默认关闭**、粒度是 wiki page 而非 knowledge）。
- 用户上传的文档结构缺失、元数据不全、内部锚点失效，系统无从发现，也无人整改。

### 1.2 目标（本期范围）

1. **文档级质量报告**：入库自动评估，产出结构化 issue 列表（正文结构、元数据完整性、内部链接），带行号定位与修复建议。
2. **Diátaxis 四类模板**：教程 / 操作指南 / 技术参考 / 概念解释，各定义必需章节；类型自动推断（模型 + 启发式）且允许用户覆盖；无法判定时退化为通用规则。
3. **可配置门禁**：默认"报告优先"（只警告不阻断）；KB 可开"确定性硬门禁"，`fail` 文档被过滤出检索结果，但仍在列表可见、可查看报告。
4. **KB 治理面板**：通过率、状态分布、Top 问题、待整改清单、批量重检。
5. **前端呈现**：文档卡片/列表质量徽标、质量报告抽屉、KB 治理抽屉、KB 设置质量区块。
6. **存量治理**：有快照的文档快速重评估；无快照的存量文档复用批量重解析生成快照。

### 1.3 非目标（YAGNI，明确排除）

- 外链可达性探测（lychee 类，需 SSRF 防护/超时/缓存，成本高）。
- 术语与写作风格检查（Vale 类，中文需自建词库）。
- 操作步骤/API 的自动化测试（Doc Detective，AGPL 且需真实环境）。
- AI 自动改写正文后直接发布（调研明确反对）。
- 图形化规则编辑器（KB 覆盖走 JSON 字段）。
- 独立的定时全量质量扫描服务（复用 housekeeping 模式，留后续）。
- 报告历史版本（一文档一份"当前报告"，重检覆盖）。

### 1.4 设计原则（承接调研文档）

1. **确定性规则判硬门禁，AI 只做提示**：结构/元数据/内链是确定性检查，可阻断；"内容不完整/可能过时"这类模型判断只进报告、不进硬门禁。
2. **不用单一"AI 质量分"代替具体问题**：报告永远是"逐条 issue + 定位 + 修复建议"，分数只是派生聚合，不作门禁依据。
3. **先定义类型，再定义结构**：不做一刀切模板，按 Diátaxis 四类分别定义必需章节。
4. **不误伤存量**：无法判定类型时退化为通用规则；门禁默认关闭；`''`/`unknown` 状态永不阻断。

---

## 2. 架构总览

### 2.1 系统分层

```
┌─────────────────────────────────────────────────────────────┐
│ 前端：文档徽标 · 质量报告抽屉 · KB 治理面板 · KB设置-质量区块   │
├─────────────────────────────────────────────────────────────┤
│ 后端接口：GET 报告 / POST 重检 / GET KB治理概览 / 批量重检      │
├─────────────────────────────────────────────────────────────┤
│ 质量服务层 (service/knowledge_quality.go)                     │
│   ├ 快照同步采集（入库内存时刻）                              │
│   ├ 异步评估子任务（等 DocType 就绪后跑规则）                 │
│   ├ 门禁判定（QualityConfig → 检索过滤）                      │
│   └ 聚合查询（KB 通过率/分布）                                │
├─────────────────────────────────────────────────────────────┤
│ 纯规则引擎 (internal/quality, 无 IO)                          │
│   ├ Outline 解析（goldmark AST → 标题树/章节/链接/占位）      │
│   ├ Diátaxis 模板 + 规则清单                                  │
│   └ Evaluate(outline, docType, meta) → Report                │
├─────────────────────────────────────────────────────────────┤
│ 存储：knowledge_quality_reports 表 + Knowledge 冗余状态字段    │
│       + KnowledgeBase.QualityConfig(JSON)                    │
└─────────────────────────────────────────────────────────────┘
```

### 2.2 核心数据流（两阶段）

全文 Markdown 只在入库 `processChunks` 时刻在手；规则判定依赖 `Profile.DocType`（异步晚于切块生成）。故拆成两阶段：

```
入库 ProcessDocument → convert() → MarkdownContent（全文唯一在手时刻）
   │
   ├─► [同步·无网络·纯CPU] quality.ParseOutline(md)
   │     产出：Outline（标题树、章节起止、链接清单、占位文本、代码块闭合）
   │     写入 knowledge_quality_reports.snapshot（先落"事实"，status=unknown）
   │
   └─► processChunks → 切块入库 → finalizeIndexed → 后处理 fan-out
            → 新增 best-effort 子任务 quality:assess（不计入 expectedSubtasks）
                   │
                   └─► [异步·等 Profile.DocType 就绪] quality.Evaluate(snapshot, docType, meta, kb.QualityConfig)
                         产出：Report{status, issues[]} 写回报告行 + Knowledge.QualityStatus
                         （若 enforce 且 fail → 检索后置过滤排除）
```

**为什么两阶段**：快照必须在 `processChunks` 的内存时刻做（之后全文没了）；规则判定依赖 `DocType`（来自 summary 子任务，异步晚于切块）。快照是"事实"、可被多次评估复用——用户改类型/规则只需重跑 `Evaluate`，不必重解析。

### 2.3 与既有机制的关系（复用而非另造）

| 能力 | 复用的既有机制 | 位置 |
|---|---|---|
| 异步 fan-out / 计数 / 终态 | `KnowledgePostProcessService` + `pending_subtasks_count` | `knowledge_post_process.go:255` |
| 子任务幂等/重试/取消 | asynq 任务 + `FinalizeSubtask` + `attemptSuperseded` | `repository/knowledge.go:701`、`service/knowledge.go:208` |
| 检索过滤门禁 | `lifecycleAllowFilter` 同构的 `qualityAllowFilter` | `knowledgebase_search_results.go:76` |
| KB 可选 JSON 配置 | `KnowledgeBaseProfileConfig` 的 Value/Scan 模式 | `knowledgebase_profile.go:61` |
| 周期扫描（存量重检） | `HousekeepingService` 的 cron 模式 | `knowledge_housekeeping.go:110` |
| 批量重解析 | `TypeKnowledgeListReparse` 任务 | `knowledge_process.go:5140` |
| 徽标+抽屉 UI | wiki 的 issue 徽标+抽屉模式 | `WikiBrowser.vue` |
| 双库迁移 | versioned/sqlite 两套 + 对齐测试 | `migrations/` |

### 2.4 文档类型（Diátaxis）推断策略

三档，优先级从高到低：

1. **用户显式指定**：`CustomMetadata.type`，取值映射到 `tutorial/how-to/reference/explanation`（也接受中文别名：教程/操作指南/技术参考/概念解释）。
2. **模型判定**：`Profile.DocType`（自由文本，如 "user manual"）经映射表归一到四类；映射不上则落到"通用"。
3. **启发式兜底**：按标题/结构特征猜（含"步骤/Step/安装/配置"→how-to；含"参数/字段/API/返回/错误码"→reference；含"目标/学习/入门"→tutorial；含"概念/原理/背景/为什么"→explanation）；都不命中 → `generic`。

> `generic` 只跑通用结构 + 元数据 + 链接，**不查必需章节**——避免把概念文档误判成"缺操作步骤"而误报（呼应调研 §4.2 避免误报）。

---

## 3. 数据模型与迁移

### 3.1 新表 `knowledge_quality_reports`

**Postgres（`migrations/versioned/000143_knowledge_quality.up.sql`）**：

```sql
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT      NOT NULL,
    knowledge_id      VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status            VARCHAR(16) NOT NULL DEFAULT 'unknown',  -- pass|warn|fail|unknown
    score             INTEGER     NOT NULL DEFAULT 0,          -- 0-100 派生聚合，仅展示
    doc_type          VARCHAR(32) NOT NULL DEFAULT '',         -- tutorial|how-to|reference|explanation|generic
    doc_type_source   VARCHAR(16) NOT NULL DEFAULT '',         -- user|model|heuristic|default
    error_count       INTEGER     NOT NULL DEFAULT 0,
    warning_count     INTEGER     NOT NULL DEFAULT 0,
    issues            JSONB       NOT NULL DEFAULT '[]',       -- []Issue（见 4.2）
    snapshot          JSONB       NOT NULL DEFAULT '{}',       -- Outline（见 4.1）
    snapshot_version  INTEGER     NOT NULL DEFAULT 1,
    ruleset_version   INTEGER     NOT NULL DEFAULT 1,
    checked_at        TIMESTAMPTZ NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_kb      ON knowledge_quality_reports(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_status  ON knowledge_quality_reports(knowledge_base_id, status);
CREATE INDEX IF NOT EXISTS idx_quality_reports_tenant  ON knowledge_quality_reports(tenant_id);
```

**SQLite（`migrations/sqlite/000059_knowledge_quality.up.sql`）**：同上，`JSONB→TEXT`、`TIMESTAMPTZ→DATETIME`、`now()→CURRENT_TIMESTAMP`、`BIGINT→INTEGER`。down 脚本先 drop 索引再 `DROP TABLE IF EXISTS`。

**设计要点**：
- `UNIQUE(knowledge_id)`：一文档一份"当前报告"，重检即覆盖（快照是事实、规则可重跑；历史审计不在本期）。
- `issues`/`snapshot` 用 JSONB：报告整体替换语义，不需行级查询；KB 聚合只需标量列。
- `snapshot_version`/`ruleset_version`：快照结构或规则集升级后可判断"报告是否过期、需重评估"（不重解析）。
- `score` 派生值（`clamp(100 - 15*error - 3*warning, 0, 100)`），仅展示，不作门禁依据。
- 软删 `deleted_at`：与仓库惯例一致，聚合查询过滤 `deleted_at IS NULL`。

### 3.2 `knowledges` 加 2 列

```sql
ALTER TABLE knowledges ADD COLUMN quality_status     VARCHAR(16) NOT NULL DEFAULT '';  -- ''=未检查
ALTER TABLE knowledges ADD COLUMN quality_checked_at DATETIME;                        -- PG: TIMESTAMPTZ
CREATE INDEX IF NOT EXISTS idx_knowledges_quality_status ON knowledges(quality_status);
```

- 空串 = 未检查（区分"没跑过"与"pass"）。存量行迁移后都是空串，天然表示"待检查"，不会误显示为"通过"。
- 列表查询本就查 `knowledges`，加两列即可在卡片/列表直接读徽标、按状态筛选，零 join。

### 3.3 `knowledge_bases` 加 `quality_config` JSON

**Go 类型（`internal/types/knowledgebase.go`）**，仿 `KnowledgeBaseProfileConfig` 的 Value/Scan 模式：

```go
// KnowledgeQualityConfig controls per-KB document quality governance.
type KnowledgeQualityConfig struct {
    // Enabled turns automatic quality evaluation on ingest. nil = inherit
    // the global default (on). Stored as *bool so "unset" differs from "off".
    Enabled *bool `json:"enabled,omitempty"`
    // GateMode is "advisory" (default, report only) or "enforce" (fail docs
    // are filtered out of retrieval). Only deterministic error-level issues
    // count toward fail; advisory warnings never block.
    GateMode string `json:"gate_mode,omitempty"` // advisory|enforce
    // RequiredMetadata overrides the default required frontmatter keys
    // (type/title/owner/status). Empty = use defaults.
    RequiredMetadata []string `json:"required_metadata,omitempty"`
    // RequiredSections overrides the built-in Diátaxis section templates,
    // keyed by doc type ("how-to"→["目标","前置条件",...]). Empty = built-in.
    RequiredSections map[string][]string `json:"required_sections,omitempty"`
}

func (c *KnowledgeQualityConfig) IsEnabled() bool { return c == nil || c.Enabled == nil || *c.Enabled }
func (c *KnowledgeQualityConfig) EffectiveGateMode() string { /* ""|advisory → advisory; enforce → enforce */ }
func (c KnowledgeQualityConfig) Value() (driver.Value, error) { return json.Marshal(c) }
func (c *KnowledgeQualityConfig) Scan(value interface{}) error { return scanJSONColumn(value, c, "knowledge quality config") }
```

**KB 结构体 + DTO**：
- `KnowledgeBase.QualityConfig *KnowledgeQualityConfig`（`gorm:"column:quality_config;type:json"`）。
- `KnowledgeBaseConfig`（更新 DTO）加 `QualityConfig *KnowledgeQualityConfig`（nil=不修改，遵循既有 section 契约）。

> 保留 `RequiredSections` KB 覆盖能力（低成本高价值）：不同企业术语不同，内置模板给默认值、KB 可覆盖；不做图形化规则编辑器，高级用户经 API/设置 JSON 编辑。

### 3.4 迁移对齐（必须同步改，否则测试红）

| 文件 | 改动 |
|---|---|
| `migrations/versioned/000143_knowledge_quality.{up,down}.sql` | 新建 |
| `migrations/sqlite/000059_knowledge_quality.{up,down}.sql` | 新建 |
| `internal/database/migration_sqlite_versioned_schema_test.go` | `expectedSQLiteMigrationVersion` 58→**59**；`versionedSQLiteTables` 加 `"knowledge_quality_reports"`；`versionedSQLiteColumns["knowledges"]` 加 `quality_status,quality_checked_at`；`versionedSQLiteColumns["knowledge_bases"]` 加 `quality_config` |

**回滚**：down 脚本 drop 索引→drop 列（knowledges/knowledge_bases）→drop 表。可逆。

### 3.5 数据一致性

- 报告行与 `Knowledge.QualityStatus` 冗余列在**同一事务**里写（评估子任务末尾一次更新），避免列表与详情不一致。
- 文档删除：报告行随文档软删（`DeleteByKnowledgeID` 挂现有删除路径）；聚合查询过滤 `deleted_at IS NULL`。

---

## 4. 规则引擎 `internal/quality`

### 4.1 Outline：从 Markdown 提取"结构事实"

类型定义放 `internal/types/quality.go`（需落库 + 过 API），逻辑放 `internal/quality`（纯函数，零 IO，只依赖 goldmark）。

```go
type Outline struct {
    HeadingCount   int           `json:"heading_count"`
    MaxDepth       int           `json:"max_depth"`
    Headings       []Heading     `json:"headings"`      // 平铺：level/text/line/parent
    Sections       []Section     `json:"sections"`      // 每标题到下一同级或更高级标题之间的正文
    Links          []Link        `json:"links"`         // 全部 [text](target)
    CodeFences     []CodeFence   `json:"code_fences"`   // info/闭合/起止行
    Placeholders   []Placeholder `json:"placeholders"`  // TODO/TBD/待补充 命中
    CharCount      int           `json:"char_count"`
    HasFrontmatter bool          `json:"has_frontmatter"`
    Frontmatter    map[string]any `json:"frontmatter,omitempty"`
}
type Heading   struct { Level int; Text string; Line int; Parent int }
type Section   struct { HeadingIndex int; Title string; Level int; Line int; CharCount int; IsEmpty bool }
type Link      struct { Text string; Target string; Line int; Kind string } // internal|anchor|external|mailto|image
type CodeFence struct { Info string; Line int; Closed bool }
type Placeholder struct { Text string; Line int; Kind string } // todo|tbd|fill-in|dummy
```

**`ParseOutline(md string) *Outline` 实现要点**：
- 用 `goldmark.DefaultParser()` + `ast.Walk` 一次遍历（参考 `wiki_links_markdown.go:61`）。
- 标题：`*ast.Heading`，取 Level/文本/行号；栈算 Parent。
- 章节正文：按标题行切分，统计到下一 `level<=当前` 标题前的非空字符数；去空白后 < 20 rune 视为空（可调）。
- 链接：`*ast.Link`（Destination）+ `*ast.Image`；Kind：`#…`→anchor、`http(s)://`→external、`mailto:`→mailto、其它相对路径→internal。
- 代码块：`*ast.FencedCodeBlock` 记录 info；goldmark 不报未闭合，需按行扫描 fence 配对判 `Closed`。
- 占位文本：在**非代码块**正文正则扫 `\bTODO\b|\bTBD\b|待补充|待完善|xxx+|lorem ipsum`（排除代码块与行内 code span，复用 `wiki_links_markdown.go` 的 code-span 排除逻辑）。
- Frontmatter：首行 `---` 到下一个 `---` 之间按 YAML 解析（`gopkg.in/yaml.v3`，已是 goldmark 生态常见依赖；若未引入则用轻量 `key: value` 行解析，本期够用）。

**关键取舍**：Outline 只记录事实、不判断好坏。同一份 Outline 可被不同规则集/类型反复评估。

### 4.2 Issue / Report 结构

```go
type Issue struct {
    Code       string `json:"code"`       // 稳定机器码，前端据此做 i18n/图标
    Severity   string `json:"severity"`   // error|warning
    Category   string `json:"category"`   // structure|metadata|link
    Message    string `json:"message"`    // 人类可读（服务端按 locale 渲染）
    Detail     string `json:"detail,omitempty"`
    Line       int    `json:"line,omitempty"`
    Suggestion string `json:"suggestion,omitempty"` // 可操作修复建议
    Fixable    bool   `json:"fixable,omitempty"`    // 预留自动修复标记（本期不实现）
}
type Report struct {
    Status         string  `json:"status"`      // pass|warn|fail
    Score          int     `json:"score"`       // 0-100 派生
    DocType        string  `json:"doc_type"`
    DocTypeSource  string  `json:"doc_type_source"`
    Issues         []Issue `json:"issues"`
    ErrorCount     int     `json:"error_count"`
    WarningCount   int     `json:"warning_count"`
    RulesetVersion int     `json:"ruleset_version"`
}
```

**Status**：`error_count>0 → fail`；否则 `warning_count>0 → warn`；否则 `pass`。
**Score**（仅展示）：`clamp(100 - 15*error - 3*warning, 0, 100)`。
**排序**：issues 按 severity(error 先)→category→line 排序。

### 4.3 Diátaxis 四类模板（内置默认）

```go
var defaultRequiredSections = map[string][]string{
    "tutorial":    {"学习目标", "适用读者", "环境准备", "示例步骤", "预期结果", "下一步"},
    "how-to":      {"目标", "适用范围", "前置条件", "操作步骤", "结果验证", "故障处理", "相关文档"},
    "reference":   {"定义", "参数", "约束", "示例", "错误码", "来源"},
    "explanation": {"背景", "核心概念", "工作原理", "使用场景", "限制", "相关概念"},
}
```

**章节匹配（务实，避免误报）**：
- **同义词 + 包含匹配**，不要求逐字一致。如 how-to 的"前置条件"接受 `前置条件|先决条件|准备工作|prerequisites`；"操作步骤"接受 `步骤|操作步骤|操作流程|steps`。
- 章节存在性 = 任一标题命中该类某必需章节的同义词集合（大小写不敏感、去空格）。
- 缺失即一条 error，但**仅当类型确定（非 generic）**才检查。
- 顺序检查（warning 级）：必需章节都在但相对顺序颠倒 → warning（不阻断）。

### 4.4 规则清单

分 **error（确定性，可进硬门禁）** 与 **warning（提示，永不阻断）**。

**结构类（category=structure）**

| Code | 级别 | 判定 | 建议 |
|---|---|---|---|
| `structure.no_headings` | error | `HeadingCount==0` 且 `CharCount>500`（短文档豁免） | 添加标题层级 |
| `structure.heading_skip` | error | 相邻标题 level 跳跃 > 1（如 H1→H3） | 修正标题层级 |
| `structure.empty_section` | error | 存在 `IsEmpty` 章节 | 补全或删除空章节 |
| `structure.placeholder_text` | error | `Placeholders` 非空 | 替换占位文本 |
| `structure.unclosed_code_fence` | error | 存在未闭合 fence | 补全代码块闭合 |
| `structure.missing_section` | error | 类型确定且缺必需章节（每条缺失一个） | 补充『X』章节 |
| `structure.section_order` | warning | 必需章节齐全但顺序异常 | 建议按模板顺序 |
| `structure.too_short` | warning | `CharCount < 200` | 内容过短 |

**元数据类（category=metadata）**

| Code | 级别 | 判定 | 建议 |
|---|---|---|---|
| `metadata.missing_required` | error | 缺 `type/title/owner/status`（或 KB `RequiredMetadata`）之一（每条一个） | 补充 X 元数据 |
| `metadata.invalid_type` | error | `type` 存在但不在合法枚举 | 改为 tutorial/how-to/reference/explanation |
| `metadata.no_source` | warning | 无 `sources` | 记录来源 |
| `metadata.stale` | warning | `stale_after` 存在且已过期 | 复审文档 |
| `metadata.no_owner` | warning | 无 `owner`（若 KB 未设为必需） | 指定责任人 |

> 元数据分级：`type/title` 缺失算 error（title 可用 `Knowledge.Title` 兜底，见 4.6）；`owner/sources/stale_after` 缺失默认 warning——避免"所有存量文档都 fail"。

**链接类（category=link）**

| Code | 级别 | 判定 | 建议 |
|---|---|---|---|
| `link.broken_anchor` | error | 内链 `#foo`/`doc.md#foo` 的锚点在本文/目标标题集合中不存在 | 修正锚点 |
| `link.empty_target` | error | `[](…)` 目标为空 | 补全链接 |
| 外链 | — | 本期不检查（不产出 issue） | — |

> 内链只检查锚点（`#xxx` 必须对应本文某标题 slug）；跨文档相对路径不校验存在性（知识库无文件系统概念）。外部链接本期完全跳过。锚点 slug 用 GitHub 风格：标题转小写、空格转 `-`、去标点、中文保留。

### 4.5 类型推断 `doctype.go`

```go
// InferDocType resolves the Diátaxis type from, in priority order:
// user override > model DocType > heuristic > "generic".
func InferDocType(outline *Outline, in InferInput) (docType, source string)
type InferInput struct { UserType, ModelType, Title string }
```
- 用户覆盖直接映射（四类英文/中文别名）。
- 模型文本归一：关键词表映射（manual/how-to/guide/操作→how-to；tutorial/教程/getting started→tutorial；reference/api/参数/手册→reference；concept/overview/概念/原理/说明→explanation）。
- 启发式：看标题与必需章节命中率猜四类；都不命中 → `generic`。

### 4.6 评估 `evaluate.go`

```go
func Evaluate(outline *Outline, in EvalInput) *Report
type EvalInput struct {
    DocType          string
    DocTypeSource    string
    RequiredSections map[string][]string // KB 覆盖，非空优先
    RequiredMetadata []string
    FallbackTitle    string              // Knowledge.Title，给 metadata.title 兜底
    RulesetVersion   int
}
```

**title 兜底**：文件类文档常无 frontmatter，但 `Knowledge.Title` 一定有。`metadata.title` 缺失判定时，若 `FallbackTitle` 非空则视为"有标题"——**只兜底 title，不兜底 owner/sources**。让"结构缺失"聚焦文档真实结构，而非"没写 YAML"。

### 4.7 测试（纯函数，高覆盖）

- `outline_test.go`：正常/无标题/跳级/空章节/未闭合 fence/中文标题锚点/代码块内 `#` 不误判/frontmatter/占位文本在代码块内不误报。
- `doctype_test.go`：用户覆盖优先、模型归一、启发式各分支、generic 兜底。
- `evaluate_test.go`：每条规则一个 case + 组合；三态；KB 覆盖；title 兜底；generic 不查章节。

---

## 5. 入库集成与门禁

### 5.1 全文传入：`ProcessChunksOptions.DocumentMarkdown`

`processChunks` 签名不动（4 处调用），只扩 `ProcessChunksOptions`：

```go
type ProcessChunksOptions struct {
    // ... 现有字段
    // DocumentMarkdown is the full source Markdown at the moment of chunking.
    // It is the ONLY place the full text exists for file/url docs (dropped
    // after chunking), so quality snapshotting must read it here. Empty for
    // passage imports, which have no document structure to assess.
    DocumentMarkdown string
}
```

**4 个调用点**：

| 调用点 | 文件:行 | 填什么 |
|---|---|---|
| 文件/URL 主路径 | `knowledge_process.go:4569` | `convertResult.MarkdownContent`（已在手，含 `CleanPageArtifacts` 后最终值） |
| passage 路径 | `knowledge_process.go:4326` | **留空**（无结构） |
| manual 重解析 | `knowledge_create.go:1505/1510` | `clean`（`meta.Content` 清洗后） |
| 其他内部 | `knowledge_process.go:206` | 看上下文（通常重解析），填对应 md |

> 快照应基于最终入块的 md（`convertResult.MarkdownContent` 此刻值），保证"评估的就是入库的"。

### 5.2 快照同步采集（processChunks 内）

在 `processChunks` 切块之前（`knowledge_process.go:603` 附近清理完、解析 embedder 之后）插入：

```go
if opts.DocumentMarkdown != "" && qualityEnabled(kb) {
    outline := quality.ParseOutline(opts.DocumentMarkdown)
    if err := s.qualityRepo.UpsertSnapshot(ctx, knowledge.TenantID, knowledge.ID,
        knowledge.KnowledgeBaseID, outline, quality.SnapshotVersion); err != nil {
        // Non-fatal: quality is advisory. Missing snapshot only means the
        // report shows "unknown" until re-check.
        logger.Warnf(ctx, "quality snapshot upsert failed for %s: %v", knowledge.ID, err)
    }
}
```

**为何在 processChunks 直接落库**：已依赖 `s.repo`/`s.tenantRepo`，注入 `qualityRepo` 顺理成章；失败不阻断入库（advisory 原则）；重试幂等（`UpsertSnapshot` 按 `knowledge_id` 覆盖）。

### 5.3 质量评估子任务

**任务类型（`internal/types/task.go`）**：
```go
TypeKnowledgeQuality = "knowledge:quality"
```
挂 `QueueSummary`（enrichment 池，与 summary/autotag 同池——都依赖 Profile/模型且非紧急）：
```go
{Name: QueueSummary, Pool: WorkerPoolEnrichment, Weight: 2, SharedWeight: 2, TaskTypes: []string{
    TypeSummaryGeneration, TypeDataTableSummary, TypeKnowledgeAutoTag,
    TypeKnowledgeBaseProfile, TypeKnowledgeQuality,
}},
```

**payload**（仿 `KnowledgeAutoTagPayload`）：
```go
type KnowledgeQualityPayload struct {
    TracingContext
    TenantID        uint64 `json:"tenant_id"`
    KnowledgeID     string `json:"knowledge_id"`
    KnowledgeBaseID string `json:"knowledge_base_id"`
    Attempt         int    `json:"attempt,omitempty"`
    Reason          string `json:"reason,omitempty"` // ingest|recheck|retry
}
```

**fan-out 位置**（`knowledge_post_process.go:383` 附近，紧跟 autotag 之后）：
```go
willSpawnQuality := qualityEnabled(kb) && len(textChunks) > 0
if willSpawnQuality {
    if !s.enqueueQualityTask(ctx, payload, attempt) {
        logger.Warnf(ctx, "[KnowledgePostProcess] Failed to enqueue quality assess for %s", payload.KnowledgeID)
    }
}
```

**关键：不计入 `expectedSubtasks`、不占 finalizing 槽**。理由：质量是 advisory，不该让文档停在 `finalizing` 等它；像 autotag 一样 best-effort。一个卡住的质量任务不会拖累文档可用性。

**评估执行 `ProcessKnowledgeQuality`**（新增 `service/knowledge_quality.go`）：
1. unmarshal payload、设 tenant ctx。
2. `attemptSuperseded` 守卫（避免旧 attempt 覆盖新文档报告）。
3. 读 knowledge + kb（拿 `Profile.DocType`、`CustomMetadata.type`、`Title`、`QualityConfig`）。
4. 读 report 行 snapshot（缺失 → 写 `unknown` 返回）。
5. `docType, source := quality.InferDocType(...)`。
6. `report := quality.Evaluate(outline, EvalInput{...})`。
7. **一个事务**：写 report 行 + `UpdateKnowledgeColumns(quality_status, quality_checked_at)`。
8. 若 `kb.QualityConfig.EffectiveGateMode()=="enforce"` 且 `report.Status=="fail"` → 依赖读时过滤（见 5.5），不在此处改 enable_status。
9. 失败：非最终尝试返回 err 重试；最终尝试记 `unknown` 后 return nil。
10. **不注册 FinalizeSubtask defer**（不占槽），但仍用 `attemptSuperseded` 守卫。

**DocType 未就绪**：`profile==nil` 或 `DocType==""` → 启发式，`doc_type_source="heuristic"`。summary 完成后若类型从 heuristic 变 model，可重入队 `quality:assess`（可选优化，本期可先不做——启发式报告同样有效）。

### 5.4 幂等与重试

- 报告写 `Upsert`（按 `knowledge_id`），重试幂等。
- `UpsertSnapshot`（入库同步）与 `UpsertReport`（异步）分开：重试评估只覆盖 report，不动 snapshot。
- snapshot 缺失（入库时质量关闭、后开）→ 用户点"重检"触发重解析（见 7.1）。

### 5.5 门禁：`qualityAllowFilter`

**默认 advisory**：评估只出报告，检索/发布不受影响；存量 `quality_status=''` 照常可检索。

**enforce 模式**：`kb.QualityConfig.EffectiveGateMode()=="enforce"` 且文档 `QualityStatus=="fail"` → 该文档不可被检索。与 lifecycle 同构的后置过滤（`knowledgebase_search_results.go:76`）：

```go
allow := lifecycleAllowFilter(includeStates)
qualityOK := qualityAllowFilter(kbQualityEnforced)  // 新增
for _, chunk := range chunks {
    knowledge := knowledgeMap[chunk.KnowledgeID]
    if knowledge == nil || knowledge.ParseStatus == types.ParseStatusCancelled { continue }
    if !allow(knowledge, now) { continue }
    if !qualityOK(knowledge) { continue }   // ← 新增
    ...
}

// 门禁未开启恒 true；开启时 quality_status != "fail"。
func qualityAllowFilter(enforced bool) func(*types.Knowledge) bool {
    if !enforced {
        return func(*types.Knowledge) bool { return true }
    }
    return func(k *types.Knowledge) bool { return k.QualityStatus != types.QualityStatusFail }
}
```

**为何读时过滤而非入库时 disable**：KB 改门禁模式立即生效、无需重扫；与 lifecycle 读时计算哲学一致；文档仍 `enable_status=enabled`、仍可见于列表（用户能看到、看报告、去整改），只是不出现在检索结果。

**门禁开关传递**：`processSearchResultsAtRevisions` 批量取涉及 KB 的 `quality_config`（一次查询），构造 `map[kbID]enforced`，过滤时按 `knowledge.KnowledgeBaseID` 查。避免每文档查库。跨租户共享 KB 同样生效（读文档所属 KB 配置）。

### 5.6 状态语义

| quality_status | 含义 | 检索（enforce 下） | 徽标 |
|---|---|---|---|
| `''` | 未检查（存量/质量关闭入库） | **允许** | 灰"未检查"（或隐藏） |
| `pass` | 通过 | 允许 | 绿"通过" |
| `warn` | 有警告 | 允许 | 黄"警告" |
| `fail` | 有确定性错误 | **阻止** | 红"失败" |
| `unknown` | 评估失败（snapshot 缺失等） | 允许 | 灰"未知" |

**enforce 只拦 `fail`**——`''`/`unknown` 不拦。系统不会因"没检查过"藏掉用户文档。

### 5.7 与其他路径一致性

- **重解析**：重走 `processChunks` → 重新快照 → 重评估，天然一致。
- **手动编辑正文**：现有逻辑已重解析 manual → 快照更新。
- **只改元数据/生命周期**：不影响结构快照；但改 `CustomMetadata.type` 触发轻量重评估（不重解析），见 6.1.4。

### 5.8 失败处理矩阵

| 失败点 | 行为 | 影响文档可用 |
|---|---|---|
| 快照 upsert 失败 | 记 warning，继续入库 | 否 |
| 质量任务入队失败 | 记 warning | 否（报告 unknown） |
| 评估时 snapshot 缺失 | 写 `unknown` 报告 | 否 |
| 评估（纯规则，无 LLM） | 不因模型失败 | — |
| 评估写库失败（非最终尝试） | 返回 err 重试 | 否 |
| 评估写库失败（最终尝试） | 记 unknown 后 return nil | 否 |

---

## 6. 后端接口与前端

### 6.1 后端接口

**路由（`internal/router/routes_knowledge.go`）**，权限对齐现有约定：

```go
// 文档级报告（读，Viewer+）
kRead.GET("/:id/quality", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("id"), handler.GetKnowledgeQuality)
// 文档级重检（写，OwnedKnowledgeKBOrAdmin）
k.POST("/:id/quality/recheck", g.OwnedKnowledgeKBOrAdmin(), g.KBAccessWriteFromKnowledgeIDParam("id"), handler.RecheckKnowledgeQuality)
// KB 级治理概览 + 问题清单（读，Viewer+）
kbQuality := g.apiKeyGroup(r.Group("/knowledge-bases/:id/quality"), apiKeyRetrieve(apiKeyFullAccess()))
kbQuality.GET("", g.Viewer(), g.KBAccessRead("id"), handler.GetKnowledgeBaseQualityOverview)
kbQuality.GET("/documents", g.Viewer(), g.KBAccessRead("id"), handler.ListKnowledgeQualityReports)
// KB 级批量重检（写，Contributor+，异步）
kbQualityWrite := g.apiKeyGroup(r.Group("/knowledge-bases/:id/quality"), apiKeyIngest(apiKeyFullAccess()))
kbQualityWrite.POST("/recheck", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.RecheckKnowledgeBaseQuality)
```

**文档报告 DTO** `GET /knowledge/:id/quality`：
```json
{
  "knowledge_id": "...", "status": "fail", "score": 62,
  "doc_type": "how-to", "doc_type_source": "model",
  "error_count": 2, "warning_count": 1, "checked_at": "2026-12-04T10:00:00Z",
  "issues": [
    {"code":"structure.missing_section","severity":"error","category":"structure",
     "message":"缺少必需章节：前置条件","suggestion":"补充『前置条件』章节","line":0},
    {"code":"structure.empty_section","severity":"error","category":"structure",
     "message":"章节『结果验证』为空","line":42,"suggestion":"补全或删除该章节"}
  ]
}
```
> `issues[].message`/`suggestion` 由服务端按请求 locale 渲染（handler 从 ctx 取 `LanguageContextKey`，与 summary 一致）。前端直接展示，不重复翻译。`code` 供前端选图标/分类。

**KB 治理概览** `GET /knowledge-bases/:id/quality`：
```json
{
  "total": 120, "checked": 100, "unchecked": 20,
  "pass": 70, "warn": 20, "fail": 10, "pass_rate": 0.70,
  "by_category": {"structure": 18, "metadata": 12, "link": 5},
  "top_issues": [{"code":"structure.missing_section","count":14}],
  "gate_mode": "advisory", "stale_count": 3
}
```
> 概览用聚合查询：`SELECT status,count(*) ... GROUP BY status`；`top_issues` 应用层聚合（报告行数 ≤ 文档数，可接受）。本期应用层聚合，简单可靠。

**列表筛选**：`ListKnowledge` 加 `quality_status` query 参数（仿 `lifecycle_status`，`parseCommaSeparatedQualityStatuses`），过滤 `knowledges.quality_status IN (...)`。这样"筛出所有 fail 文档去整改"直接用现有列表接口。

**批量重检** `POST /knowledge-bases/:id/quality/recheck`：body 可选 `{knowledge_ids?}`（空=全 KB）；入队（见 7.1），返回 `{enqueued: N}`。

**Service（`service/knowledge_quality.go`）**：
```go
GetKnowledgeQuality(ctx, knowledgeID) (*types.KnowledgeQualityReport, error)
RecheckKnowledgeQuality(ctx, knowledgeID) error
GetKnowledgeBaseQualityOverview(ctx, kbID) (*types.KnowledgeBaseQualityOverview, error)
ListQualityReports(ctx, kbID, filter) ([]*ReportSummary, error)
RecheckKnowledgeBaseQuality(ctx, kbID, ids) (int, error)
```

**Repository（`repository/knowledge_quality.go`）**：
```go
UpsertSnapshot(ctx, tenantID, knowledgeID, kbID, outline, version) error
UpsertReport(ctx, report *types.KnowledgeQualityReport) error   // 内部同事务写 Knowledge 列
GetByKnowledgeID(ctx, knowledgeID) (*Report, error)
ListByKB(ctx, kbID, filter) ([]*Report, error)
CountByStatus(ctx, kbID) (map[string]int, error)
DeleteByKnowledgeID(ctx, knowledgeID) error
```

### 6.2 前端

**API 层（`frontend/src/api/knowledge-base/index.ts`，类型紧邻 `LifecycleStatus` L563）**：
```ts
export type QualityStatus = '' | 'pass' | 'warn' | 'fail' | 'unknown'
export interface QualityIssue { code: string; severity: 'error'|'warning'; category: string; message: string; suggestion?: string; line?: number }
export interface KnowledgeQualityReport { knowledge_id: string; status: QualityStatus; score: number; doc_type: string; doc_type_source: string; error_count: number; warning_count: number; checked_at: string; issues: QualityIssue[] }
export interface KbQualityOverview { /* 见 6.1 */ }
export function getKnowledgeQuality(id: string): Promise<KnowledgeQualityReport>
export function recheckKnowledgeQuality(id: string): Promise<void>
export function getKbQualityOverview(kbId: string): Promise<KbQualityOverview>
export function listQualityReports(kbId: string, params): Promise<...>
export function recheckKbQuality(kbId: string, ids?: string[]): Promise<{enqueued:number}>
```

**文档徽标**：
- `KnowledgeCard`/`KnowledgeItem`（`DocumentCardView.vue:16`、`DocumentListView.vue:20`）加 `quality_status: QualityStatus`、`quality_error_count: number`。
- 卡片：lifecycle 徽标旁（`DocumentCardView.vue:395-402`）加质量徽标（pass 绿✓ / warn 黄! / fail 红✗ / `''`/unknown 不显示——未检查不打扰）。
- 列表：`DocumentListView.vue:336-350` 标题行加同款徽标；表格加"质量"列（可排序/筛选）。
- 工具函数 `frontend/src/utils/knowledgeQuality.ts`：`qualityColor/qualityI18nKey/qualityIcon`，配 `.test.ts`（仿 `knowledgeLifecycle.ts`）。

**质量报告抽屉 `QualityReportDrawer.vue`**：
- 仿 `KbTagManageDrawer.vue` + `SettingDrawer.vue`。
- 顶部：状态徽标 + 分数 + 文档类型（含来源标注"自动判定/手动指定"）+ 检查时间。
- 问题列表：按 severity 分组（error 先），每条 `message` + `suggestion` + 行号（可点击定位）。分类图标（结构/元数据/链接）。
- 底部："重新检查"（调 `recheckKnowledgeQuality`）。
- 入口：文档操作菜单加 `quality` action（仿 lifecycle 的 6 处改动链路：`DocumentActionMenu.vue` emit → `DocumentCardView`/`DocumentListView` handleAction → `KnowledgeBase.vue` handleCardAction/handleListAction → 打开抽屉）。
- issues 为空且 pass → "未发现问题"空状态。

**KB 治理面板 `QualityOverviewDrawer.vue`**：
- 入口：`KnowledgeBase.vue` 的 `kb-title-actions`（L2585 附近）加"质量"按钮（本期选按钮+抽屉，改动小）。
- 内容：通过率大数字 + 状态分布色块占比条；"待整改"清单（`fail` 文档列表，可查看报告/重检）；Top 问题横条（用 `t-progress` 或纯 CSS，无图表库）；门禁模式开关（advisory/enforce，经 KB 设置更新）；"全库重检"按钮。
- 参考 `WikiBrowser.vue` 的 stats + issues 抽屉布局。

**KB 设置区块（`KnowledgeBaseEditorModal.vue`）**：
- `navItems`（L829）加"质量治理"section。
- 表单：启用开关、门禁模式单选、必需元数据（标签输入）、必需章节（JSON 文本域，高级）。
- 保存走现有 `UpdateKnowledgeBase`（`Config.QualityConfig`）；service 层 `UpdateKnowledgeBase`（`knowledgebase.go:695` 附近）加 `if config.QualityConfig != nil { kb.QualityConfig = config.QualityConfig }`。

**i18n**：6 个 locale 的 `knowledge.ts` 加 `knowledgeBase.quality.*`（状态名、问题类别、按钮、抽屉标题、空状态、门禁说明）；`check-i18n` 要求 6 locale 全补齐，用 `regenerate-i18n-locales` 对齐。服务端已渲染 issue 正文，前端只翻译 UI 框架文案。

### 6.3 权限与可见性

| 功能 | 最低权限 |
|---|---|
| 看文档质量报告/徽标 | Viewer（KB 读） |
| 单文档重检 | Editor/Contributor（KB 写） |
| KB 治理概览 | Viewer |
| 批量重检 | Editor |
| 改门禁模式/质量设置 | Admin/Editor（KB 设置） |

### 6.4 更新路径触发重评估

`UpdateKnowledge`（`handler/knowledge.go:2444` 附近）检测 `CustomMetadata.type` 变化时，service 层比较新旧值，变化则入队 `quality:assess`（reason=recheck）。不改快照，只重跑 `Evaluate`。

---

## 7. 存量治理、测试、落地顺序

### 7.1 存量文档治理

存量文档 `quality_status=''` 且无快照（入库时全文已丢弃），分两路：

- **路径 A（有快照）→ 只重评估（快）**：新入库文档都有快照。规则集升级、改 `CustomMetadata.type`、改 KB 门禁 → 只跑 `Evaluate`，毫秒级。
- **路径 B（无快照的存量）→ 重解析生成快照（慢）**：复用**已有的批量重解析任务** `TypeKnowledgeListReparse`（`knowledge_process.go:5140`），它在 `processChunks` 里自动触发快照采集，之后质量子任务自动评估。**零新增任务类型**——这是把快照放 processChunks 的额外红利。

**批量重检智能分流**（`RecheckKnowledgeBaseQuality`）：
```go
for _, id := range ids {
    if hasSnapshot(id) {
        enqueue(quality:assess, reason=recheck)      // 快
    } else {
        enqueue(knowledge:list_reparse subset)        // 慢，复用现有
    }
}
```
分批入队（`TypeKnowledgeListReparsePayload.KnowledgeIDs` 每批 ~100），避免一次塞几万任务。

**治理清单**（调研 §六 五类）：无责任人→`metadata.no_owner`；结构缺失→`structure.missing_section`/`empty_section`；已过期→复用 lifecycle `expired`（面板联动）；链接失效→`link.broken_anchor`；语言问题→本期不做（Vale 类，留后续）。

### 7.2 周期扫描（本期最小实现）

调研 §六 第四阶段强调"持续检查复审期限"。本期**不引入新 cron 服务**（YAGNI）：过期文档由 lifecycle 读时计算 + 现有 `HousekeepingService` 覆盖；质量重检靠"规则集版本升级触发"（启动时若 `ruleset_version` 变化，后台标记存量报告"待重检"，用户在面板点"全库重检"）。真正需要定时全量重检时，再按 `HousekeepingService` 模式加 `QualityScanService`（已预留，本期不做）。

### 7.3 测试策略

**后端**：

| 层 | 测试 | 环境 |
|---|---|---|
| `internal/quality`（纯函数） | Outline 各边界、类型推断、每条规则、三态、KB 覆盖、title 兜底 | 无 DB，最快 |
| `internal/types/quality` | Value/Scan、`QualityConfig` 默认值、`EffectiveGateMode` | 无 DB |
| repository | `UpsertSnapshot`/`UpsertReport` 幂等、`CountByStatus`、软删过滤、同事务写 Knowledge 列 | 内存 SQLite + 内联 DDL（仿 `setupKBTestDB`） |
| service | `ProcessKnowledgeQuality` 全流程（有/无 snapshot、heuristic/model、enforce）、`qualityAllowFilter`、`RecheckKnowledgeBaseQuality` 分流 | 内存 SQLite |
| handler | 4 组端点参数/权限/错误、列表 `quality_status` 筛选 | gin httptest |
| 迁移 | 000143/000059 升降级、对齐测试 `expectedSQLiteMigrationVersion=59` | 真实迁移到 TempDir |

**关键回归**：`processSearchResultsAtRevisions` 改动后，现有 Rerank/SearchResults/Reparse 测试必须仍通过（新增 `qualityOK` 未开 enforce 时恒 true，行为不变）。参照 lifecycle 的 P1 教训——签名/调用点全量核对。

**环境命令**（沿用既有静态链接方案）：
```
CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/quality/... ./internal/application/repository/... ./internal/application/service/...
```

**前端**：

| 组件 | 测试 |
|---|---|
| `knowledgeQuality.ts` | `qualityColor/qualityI18nKey/qualityIcon` 各状态（仿 `knowledgeLifecycle.test.ts`） |
| `QualityReportDrawer.vue` | issues 分组、空状态、重检按钮、loading/error |
| `QualityOverviewDrawer.vue` | 概览渲染、待整改列表、门禁开关 |
| 徽标 | `DocumentCardView`/`DocumentListView` 各 status、未检查不显示 |
| i18n | `check-i18n` 6 locale 全绿 |

命令：`npm run test`、`npm run type-check`（`vue-tsc --build`，比 `--noEmit` 严）、`npm run check-i18n`。

### 7.4 分阶段落地（对应调研 §六 四阶段）

| 阶段 | 内容 | 可独立交付 |
|---|---|---|
| **P1 地基** | 迁移 + `internal/types/quality` + `internal/quality` 纯引擎 + 单测 | 后端可单测，无 UI |
| **P2 入库与报告** | 快照/子任务/评估 + repository + 报告 API + 列表字段 | 文档能出报告（curl 可见） |
| **P3 前端呈现** | 徽标 + 报告抽屉 + KB 治理面板 + 设置区块 + i18n | 用户可见 |
| **P4 门禁与存量** | 门禁过滤 + 批量重检 + 筛选 | 治理闭环 |

每阶段内部走 TDD（先写规则/接口测试再实现），阶段间可 review。**P1+P2 核心，P3 体验，P4 治理闭环**——时间紧可先 P1-P3 交付"报告优先"，P4 增量。

### 7.5 风险与取舍

| 风险 | 缓解 |
|---|---|
| 元数据严格度误伤存量 | type/title 用 `Knowledge.Title` 兜底；owner/sources 默认 warning；enforce 只拦 fail，`''`/`unknown` 不拦 |
| 类型误判导致"缺章节"误报 | generic 退化通用规则不查章节；用户可手动覆盖 `CustomMetadata.type` |
| 快照体积 | 只存结构事实，不存全文；单文档 Outline 通常几 KB |
| 报告表膨胀 | 一文档一行 + 软删，规模 = 文档数 |
| 门禁后置过滤增加查询 | 批量取 KB 配置一次；未开 enforce 闭包恒 true，零开销 |
| 子任务拖慢入库 | 不计入 expectedSubtasks、best-effort，失败不影响文档可用 |
| 存量重解析成本 | 智能分流；分批入队；用户手动触发，不自动全量重解析 |

### 7.6 最终验收标准

1. 上传结构完整的 how-to → 徽标绿"通过"，报告无 error。
2. 上传缺"前置条件"章节的 how-to → 徽标红，报告列 `structure.missing_section` + 修复建议。
3. 上传无标题、含 TODO 的文档 → 报告 `structure.no_headings` + `structure.placeholder_text`。
4. KB 开 enforce + 文档 fail → 该文档不出现在检索结果，但列表可见、可看报告。
5. KB 治理面板显示通过率/分布/Top 问题/待整改清单，点"全库重检"异步执行。
6. 存量文档点"重检" → 无快照走重解析、有快照走快评估，最终出报告。
7. 所有 Go/前端测试通过；`check-i18n` 6 locale 全绿；双库迁移升降级可逆。

---

## 8. 文件清单（改动概览）

**新增**
- `migrations/versioned/000143_knowledge_quality.{up,down}.sql`
- `migrations/sqlite/000059_knowledge_quality.{up,down}.sql`
- `internal/types/quality.go`（Outline/Issue/Report/KnowledgeQualityReport/Overview + `KnowledgeQualityConfig`）
- `internal/quality/{outline,ruleset,evaluate,doctype}.go` + `_test.go`
- `internal/application/repository/knowledge_quality.go` + `_test.go`
- `internal/application/service/knowledge_quality.go` + `_test.go`
- `internal/handler/knowledge_quality.go` + `_test.go`
- `frontend/src/views/knowledge/components/QualityReportDrawer.vue`
- `frontend/src/views/knowledge/components/QualityOverviewDrawer.vue`
- `frontend/src/utils/knowledgeQuality.ts` + `_test.ts`

**修改**
- `internal/types/knowledge.go`（加 `QualityStatus`/`QualityCheckedAt` 字段 + 常量）
- `internal/types/knowledgebase.go`（加 `QualityConfig` + DTO）
- `internal/types/task.go`（加 `TypeKnowledgeQuality`、`KnowledgeQualityPayload`、队列定义）
- `internal/application/service/knowledge_process.go`（`ProcessChunksOptions.DocumentMarkdown` + 快照采集 + `ProcessKnowledgeQuality`）
- `internal/application/service/knowledge_post_process.go`（fan-out）
- `internal/application/service/knowledgebase_search_results.go`（`qualityAllowFilter` + KB 配置批量取）
- `internal/application/service/knowledgebase.go`（KB 配置更新合并）
- `internal/application/service/knowledge_create.go`（manual 路径填 DocumentMarkdown）
- `internal/handler/knowledge.go`（列表筛选 `quality_status`、更新触发重评估）
- `internal/handler/knowledgebase.go`（DTO 透传 QualityConfig）
- `internal/router/routes_knowledge.go`（4 组路由）
- `internal/database/migration_sqlite_versioned_schema_test.go`（对齐）
- `internal/container/container.go`（worker 注册 `ProcessKnowledgeQuality`、注入 qualityRepo）
- `frontend/src/api/knowledge-base/index.ts`（API + 类型）
- `frontend/src/views/knowledge/KnowledgeBase.vue`（治理按钮 + action 链路 + 抽屉挂载）
- `frontend/src/views/knowledge/components/{DocumentCardView,DocumentListView,DocumentActionMenu}.vue`（徽标 + quality action）
- `frontend/src/views/knowledge/components/KnowledgeBaseEditorModal.vue`（质量设置区块）
- 6 × `frontend/src/i18n/locales/*/knowledge.ts`（`knowledgeBase.quality.*`）
