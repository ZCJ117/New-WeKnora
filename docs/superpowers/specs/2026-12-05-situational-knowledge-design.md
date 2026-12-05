# WeKnora 情境判断知识提取 — 设计

- **日期**：2026-12-05
- **状态**：待用户审阅（五节设计已在对话中逐节认可）
- **范围**：WeKnora（Go + Gin + GORM，前端 Vue3 + TDesign）上传后置流程、会话式 AI 追问、知识落库、后端接口与前端交互
- **目标问题**：企业知识库"交接即失忆、经验随人走"——老员工的隐性经验散落在口口相传中，新人面对大量不完整文档无从下手，老员工又无时间系统带教
- **前序设计**：`docs/superpowers/specs/2026-12-04-document-quality-governance-design.md`（同为"上传后置 AI 处理 + 旁路状态表 + 抽屉/弹窗呈现"的形态，本设计复用其模式）

---

## 1. 背景与目标

### 1.1 现状

WeKnora 上传文件后走 `ProcessDocument → convert → processChunks → 后处理 fan-out` 的流水线：文档被解析成 Markdown、切块、入库、生成摘要。文档里**显性**的信息进了知识库，但**隐性**的操作判断、边界条件、踩坑经验（"这一步为什么这么配""什么情况下不要用""出问题先查哪里"）从未被捕获。用户上传完文件后，系统不会追问任何东西。

### 1.2 目标（本期范围）

上传文档后，AI 基于文档内容做"少而准"的追问（3~5 个高价值问题），把隐性经验问出来，并生成一份"情境判断知识"Markdown 作为新知识条目，并入**同一知识库、同一目录**，命名 `原文件名 + "情境判断知识"`，立即可检索。

1. **上传触发**：文件上传并解析完成后，弹窗询问"是否加入情境判断知识文件？"（是/否，是标绿）。
2. **会话式追问**：点"是"后，AI 用**对话模型**（KB `SummaryModelID`）基于文档内容生成第 1 个高价值问题；用户回答后 AI 再决定下一问，最多 5 问，信息足够即止。
3. **完成与生成**：AI 判定完成后发"情境判断知识提取完成"；此时弹窗"确定"按钮亮起，点击即生成 Markdown 条目并入库；"取消"/叉则不生成。
4. **落库复用**：生成物走现有 manual 文本条目路径（同目录、可检索、可在线编辑），零新增解析成本。
5. **会话持久化**：新建轻量表存会话与问答，支持刷新/重进恢复。

### 1.3 非目标（YAGNI，明确排除）

- 流式打字机输出（问答是短文本，非流式 `Chat` 足够）。
- 多文档批量会话（一次只针对一个文档）。
- 知识提取质量评分/门禁（区别于 quality governance，本期只生成不评估）。
- 独立 cron 定时全量提取。
- 改动现有检索/门禁/生命周期逻辑（旁路能力，零侵入）。
- 会话历史版本管理（一文档可多次发起，旧会话软删）。

### 1.4 设计原则

1. **服务端掌控流程**：出题、计数、5 问上限、终止判定全部在服务端，前端只展示与转发——上限不可被前端篡改绕过。
2. **复用而非另造**：模型调用沿用 `GetChatModel + Chat` 单轮模式；落库沿用 `CreateKnowledgeFromManual`；前端弹窗沿用 `UploadConfirmDialog` 的 Teleport 模态模式；DI/测试沿用 quality 模块模式。
3. **旁路零侵入**：会话状态独立成表，不向 `knowledges` 加列，不碰既有查询。
4. **优雅降级**：模型 JSON 输出不稳定时降级为"取首个问句"；服务端硬上限兜底，不依赖模型自觉。

---

## 2. 架构总览

### 2.1 系统分层

```
┌─────────────────────────────────────────────────────────────┐
│ 前端：上传完成监听 → 弹窗①(是/否) → 弹窗②(问答) → 成功提示    │
├─────────────────────────────────────────────────────────────┤
│ 后端接口：start / answer / finalize / cancel / get(恢复)      │
├─────────────────────────────────────────────────────────────┤
│ 服务层 (service/situational_knowledge.go)                     │
│   ├ Start    ：拼文档上下文 → 出第 1 问                       │
│   ├ Answer   ：带历史续问 / 判完成，硬上限 5 问                │
│   ├ Finalize ：Q&A 汇总 Markdown → manual 落库（同目录）       │
│   ├ Cancel   ：软删会话，不生成                               │
│   └ Get      ：恢复会话                                       │
├─────────────────────────────────────────────────────────────┤
│ 模型层：复用 KB.SummaryModelID（即"对话模型"）单轮 Chat 调用   │
├─────────────────────────────────────────────────────────────┤
│ 存储：situational_knowledge_sessions 表 + 落库复用 manual 路径 │
└─────────────────────────────────────────────────────────────┘
```

### 2.2 核心数据流

```
文件上传 → 解析(parse_status: pending→processing→completed)
   │
   └─► [前端轮询检测 completed] → 弹窗①"是否加入情境判断知识文件？"
            │ 点"是"
            ▼
   POST .../start ──► ListChunksByKnowledgeID 重建文档上下文
                      → 模型出第 1 问 → 建会话行(status=active)
            │
            ▼
   POST .../answer(多轮) ──► 文档上下文 + 历史 Q&A → 模型输出 {done, question}
                      ├ done=false → 追加下一问，turn_count++（≤5）
                      └ done=true  → 追加"提取完成"，status=completed
            │
            ▼
   POST .../finalize ──► Q&A 汇总为结构化 Markdown
                      → CreateKnowledgeFromManual(同 FolderPath, 标题=原文件名+情境判断知识)
                      → 回写 generated_knowledge_id
```

### 2.3 与既有机制的关系（复用而非另造）

| 能力 | 复用的既有机制 | 位置 |
|---|---|---|
| 全文上下文重建 | `ListChunksByKnowledgeID`（全文切块后丢弃，只能从 chunks 重建） | `repository/chunk.go:191` |
| 对话模型选择 | `kb.SummaryModelID`（QA 选模型正是用它） | `session_knowledge_qa.go:289` |
| 单轮模型调用 | `GetChatModel + chat.Chat.Chat(ctx, msgs, opts)` | `knowledge_process.go:1842/1536` |
| 文本条目落库 | `CreateKnowledgeFromManual`（manual 类型、chunk+embedding） | `knowledge_create.go:774` |
| 目录规范化 | `NormalizeKnowledgeFolderPath` | `knowledge_create.go:169` |
| 前端模态弹窗 | `UploadConfirmDialog` 的 Teleport + Transition 模式 | `UploadConfirmDialog.vue:2-5` |
| 上传完成触发 | `updateStatus` 解析轮询循环（能拿到 id + parse_status） | `KnowledgeBase.vue:1526` |
| 全局弹窗 host | `UploadConfirmHost` + `App.vue` 挂载 | `App.vue:284` |
| DI/测试 | `container.Provide` + `setupQualityTestDB` 内存 SQLite | `container.go:317` |

---

## 3. 数据模型与迁移

### 3.1 新表 `situational_knowledge_sessions`

**Postgres（`migrations/versioned/000144_situational_knowledge.up.sql`）**：

```sql
CREATE TABLE IF NOT EXISTS situational_knowledge_sessions (
    id                     VARCHAR(36) PRIMARY KEY,
    tenant_id              BIGINT      NOT NULL,
    knowledge_id           VARCHAR(36) NOT NULL,
    knowledge_base_id      VARCHAR(36) NOT NULL,
    status                 VARCHAR(16) NOT NULL DEFAULT 'active',  -- active|extracting|completed|cancelled|failed
    turn_count             INTEGER     NOT NULL DEFAULT 0,
    max_turns              INTEGER     NOT NULL DEFAULT 5,
    messages               JSONB       NOT NULL DEFAULT '[]',
    generated_knowledge_id VARCHAR(36),
    created_by             BIGINT,
    error_message          TEXT,
    created_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at             TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_sks_knowledge ON situational_knowledge_sessions(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_sks_tenant    ON situational_knowledge_sessions(tenant_id);
CREATE INDEX IF NOT EXISTS idx_sks_kb_status ON situational_knowledge_sessions(knowledge_base_id, status);
```

**SQLite（`migrations/sqlite/000060_situational_knowledge.up.sql`）**：同上，`JSONB→TEXT`、`TIMESTAMPTZ→DATETIME`、`now()→CURRENT_TIMESTAMP`、`BIGINT→INTEGER`。down 脚本先 drop 索引再 `DROP TABLE IF EXISTS`。

**设计要点**：
- 无 unique 约束：一文档可多次发起会话（软删旧会话），允许"重来"。
- `messages` 用 JSONB：会话是短生命周期、整体读写，不需行级查询，与 quality 报告表同构。
- `max_turns` 落库：便于将来调参而不改代码；服务端读该值作为硬上限。
- 软删 `deleted_at`：与仓库惯例一致，查询过滤 `deleted_at IS NULL`。

### 3.2 `messages` JSON 结构

类型定义放 `internal/types/situational_knowledge.go`：

```go
// SessionMessage is one turn item in a situational-knowledge conversation.
type SessionMessage struct {
    Role    string `json:"role"`    // assistant|user
    Content string `json:"content"`
    Kind    string `json:"kind"`    // question|answer|notice
    Turn    int    `json:"turn"`
}

// SituationalKnowledgeSession is the persisted state of one extraction run.
type SituationalKnowledgeSession struct {
    ID                   string           `gorm:"primaryKey;type:varchar(36)"`
    TenantID             uint64           `gorm:"column:tenant_id;not null"`
    KnowledgeID          string           `gorm:"column:knowledge_id;not null"`
    KnowledgeBaseID      string           `gorm:"column:knowledge_base_id;not null"`
    Status               string           `gorm:"column:status;not null;default:'active'"`
    TurnCount            int              `gorm:"column:turn_count;not null;default:0"`
    MaxTurns             int              `gorm:"column:max_turns;not null;default:5"`
    Messages             JSON             `gorm:"column:messages;type:json"`
    GeneratedKnowledgeID string           `gorm:"column:generated_knowledge_id"`
    CreatedBy            uint64           `gorm:"column:created_by"`
    ErrorMessage         string           `gorm:"column:error_message"`
    CreatedAt            time.Time        `gorm:"column:created_at"`
    UpdatedAt            time.Time        `gorm:"column:updated_at"`
    DeletedAt            gorm.DeletedAt   `gorm:"column:deleted_at;index"`
}

// 状态常量
const (
    SKSStatusActive     = "active"
    SKSStatusExtracting = "extracting"  // finalize 进行中（防并发重复落库）
    SKSStatusCompleted  = "completed"
    SKSStatusCancelled  = "cancelled"
    SKSStatusFailed     = "failed"
)
// 消息 kind
const (
    SKSKindQuestion = "question"
    SKSKindAnswer   = "answer"
    SKSKindNotice   = "notice"
)
```

### 3.3 迁移对齐（必须同步改，否则测试红）

| 文件 | 改动 |
|---|---|
| `migrations/versioned/000144_situational_knowledge.{up,down}.sql` | 新建 |
| `migrations/sqlite/000060_situational_knowledge.{up,down}.sql` | 新建 |
| `internal/database/migration_sqlite_versioned_schema_test.go` | `expectedSQLiteMigrationVersion` 59→**60**；`versionedSQLiteTables` 加 `"situational_knowledge_sessions"` |

**回滚**：down 脚本 drop 索引→drop 表。可逆。

### 3.4 不新增列到 `knowledges`

会话是旁路状态，文档表零改动，避免污染既有列表/检索查询。生成物是普通 manual 文档，天然继承现有能力。

---

## 4. 后端 API 与服务

### 4.1 路由（`internal/router/routes_knowledge.go`）

挂在 `kb`/`kbRead` 组下（URL `:id` 是 KB id，`knowledge_id` 定位源文档）：

```go
// 读会话/恢复（Viewer+）
kbRead.GET("/situational-knowledge/:knowledge_id", g.Viewer(), g.KBAccessRead("id"), handler.GetSituationalSession)
// 发起（写，OwnedKBOrAdmin）
kb.POST("/situational-knowledge/:knowledge_id/start", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.StartSituationalSession)
// 回答一轮（写）
kb.POST("/situational-knowledge/:knowledge_id/:session_id/answer", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.AnswerSituationalQuestion)
// 结束并生成（写）
kb.POST("/situational-knowledge/:knowledge_id/:session_id/finalize", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.FinalizeSituationalSession)
// 取消（写）
kb.DELETE("/situational-knowledge/:knowledge_id/:session_id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.CancelSituationalSession)
```

完整路径示例：`POST /api/v1/knowledge-bases/:id/knowledge/situational-knowledge/:knowledge_id/start`。

### 4.2 服务接口（`internal/application/service/situational_knowledge.go`）

```go
type SituationalKnowledgeService struct { ... }  // repo, knowledgeRepo, chunkRepo, kbService, modelService, task

func (s *SituationalKnowledgeService) Start(ctx, kbID, knowledgeID string) (*types.SituationalSessionDTO, error)
func (s *SituationalKnowledgeService) Answer(ctx, kbID, knowledgeID, sessionID, answer string) (*types.SituationalSessionDTO, error)
func (s *SituationalKnowledgeService) Finalize(ctx, kbID, knowledgeID, sessionID string) (*types.SituationalFinalizeResult, error)
func (s *SituationalKnowledgeService) Cancel(ctx, kbID, knowledgeID, sessionID string) error
func (s *SituationalKnowledgeService) Get(ctx, kbID, knowledgeID, sessionID string) (*types.SituationalSessionDTO, error)
```

### 4.3 核心流程

**Start**
1. 校验 KB/文档归属；`parse_status != completed` → 409 `"文档尚未解析完成"`。
2. `chunkRepo.ListChunksByKnowledgeID` 取文本 chunks（`ChunkTypeText`），按 `SeqID` 拼成文档上下文，截断到 ~6000 字符（防超长）。
3. chunks 为空 → 409 `"文档无可提取内容"`。
4. `kb.SummaryModelID` → `GetChatModel`（继承对话模型）。
5. 调模型：system = "你是资深老员工。基于以下文档内容，只问 1 个最能挖出隐性经验的问题；不要问文档里已有的信息"；user = 文档上下文。
6. 建会话行（status=active, turn_count=1, messages=[question]）。
7. 返回 `SessionDTO`。

**Answer**
1. 校验会话 `active` 且 `turn_count < max_turns`（已满则直接强制完成）。
2. 追加 user 消息（kind=answer）。
3. 以"文档上下文 + 全部历史 Q&A"调模型，要求输出 JSON `{"done":bool,"question":"..."}`：
   - 解析失败降级：按换行取首个问句，`done=false`（除非已满 5 问）。
4. `done=false` 且 `turn_count < max_turns` → 追加新 question，`turn_count++`，status=active。
5. `done=true` 或 `turn_count >= max_turns`（硬上限）→ 追加 notice `"情境判断知识提取完成"`，status=completed。
6. 返回 `SessionDTO`（含 `can_finalize`）。

**Finalize**
1. 校验 status ∈ {active, completed}（active 允许提前结束）；status=extracting → 幂等返回已有结果。
2. 置 status=extracting（防并发重复落库）。
3. 调模型把全部 Q&A 整理为结构化 Markdown（模板：`## 情境背景 / ## 关键判断 / ## 操作要点 / ## 隐性经验`）；模型失败降级为服务端拼接模板。
4. 读源文档 `FolderPath`、`FileName` → 标题 = `去扩展名的文件名 + "情境判断知识"`。
5. 调 `CreateKnowledgeFromManual(kbID, {Title, Content, Status:"publish", FolderPath}, channel)`——**需扩展 `ManualKnowledgePayload` 加 `FolderPath` 字段**，并在 `CreateKnowledgeFromManual` 内赋值 `knowledge.FolderPath`（走 `NormalizeKnowledgeFolderPath`）。
6. 回写 `generated_knowledge_id`、status=completed。
7. 返回 `{knowledge_id, title}`。

**Cancel**：status=cancelled，软删会话行；不生成文件。

**Get**：按 knowledge_id（可带 session_id）取最近未删除会话；无则 404。

### 4.4 错误处理

| 场景 | 行为 |
|---|---|
| 文档未解析完成 | 409 `"文档尚未解析完成"` |
| chunks 为空 | 409 `"文档无可提取内容"` |
| 模型调用失败 | 502，保留会话可重试 |
| 模型 JSON 解析失败 | 降级取首个问句，不报错 |
| 重复 finalize | 幂等返回已有 `generated_knowledge_id` |
| 会话已完成后再 answer | 409 `"会话已结束"` |

### 4.5 DTO

```go
type SituationalSessionDTO struct {
    SessionID   string          `json:"session_id"`
    Status      string          `json:"status"`
    TurnCount   int             `json:"turn_count"`
    MaxTurns    int             `json:"max_turns"`
    CanFinalize bool            `json:"can_finalize"`
    Messages    []SessionMessage `json:"messages"`
}
type SituationalFinalizeResult struct {
    KnowledgeID string `json:"knowledge_id"`
    Title       string `json:"title"`
}
```

### 4.6 `ManualKnowledgePayload` 扩展

```go
type ManualKnowledgePayload struct {
    Title    string
    Content  string
    Status   string
    TagIDs   []string
    Channel  string
    // FolderPath places the entry in the sidebar tree; empty = root. Used by
    // situational-knowledge generation to mirror the source document's folder.
    FolderPath string `json:"folder_path,omitempty"`
    ProcessConfig *KnowledgeProcessOverrides `json:"process_config,omitempty"`
}
```

`CreateKnowledgeFromManual` 内：若 `payload.FolderPath != ""`，经 `secutils.ValidateInput` + `NormalizeKnowledgeFolderPath` 后赋给 `knowledge.FolderPath`（同 `knowledge_create.go:161-188` 的处理）。

---

## 5. 前端交互与触发

### 5.1 触发机制（复用现有轮询，零 store 改造）

上传任务队列**不保留 knowledge id**，但解析轮询循环（`KnowledgeBase.vue` 的 `updateStatus`，L1526）能拿到每个文档的 `id` 与 `parse_status`。方案：

1. `handleUploadConfirmResult` 里 enqueue 前记录 `uploadBaselineIds = new Set(cardList 当前所有 id)`。
2. `updateStatus` 检测到卡片 `parse_status` 变为 `completed` 且 `!uploadBaselineIds.has(card.id)` 且 `!situationalPrompted.has(card.id)` 时：
   ```ts
   situationalPrompted.add(card.id)
   situationalStore.prompt({ knowledgeId: card.id, kbId, title: card.title, folderPath: card.folder_path })
   ```
3. `situationalPrompted` 用 Set 去重，本批次只弹一次。

> 刷新页面后基线丢失：本期用 Set 足够；P4 可加 `GET` 恢复接口兜底（已有 completed 会话则不再提示）。

### 5.2 弹窗①（是否加入）

轻量 `t-dialog`（`SituationalPromptDialog.vue`），仿 `KbUploadSourceDropdown.vue:44` 的 confirm/cancel 模式：
- 标题："是否加入情境判断知识文件？"
- 按钮：`否`（默认）/ `是`（`theme="primary"` 即标绿）。
- 点"是" → 调 `startSituationalSession` → 打开弹窗②；点"否" → 关闭，无副作用。

### 5.3 弹窗②（AI 问答）

新组件 `SituationalKnowledgeDialog.vue`，仿 `UploadConfirmDialog.vue` 的 Teleport + Transition 模态：
- 头部：标题 + **叉**（X，关闭=取消会话）。
- 主体：消息流（assistant 气泡=问题，user 气泡=回答），自动滚到底。
- 底部：`t-textarea`（对话框）+ **发送**按钮（`Enter` 发送，`Shift+Enter` 换行）。
- footer：`取消`（调 `cancelSituationalSession`）/ `确定`（调 `finalize`）——**"确定"在 `can_finalize=false` 时 disabled**，仅当 AI 发"情境判断知识提取完成"（status=completed）后亮起。
- 发送中 loading、发送按钮 disabled；模型失败显示内联错误 + 可重试。

### 5.4 状态管理与挂载

- `stores/situationalKnowledge.ts`（仿 `uploadConfirm.ts`）持 `visible/dialogStep/knowledgeId/session/messages/loading`。
- 全局 host `components/SituationalKnowledgeHost.vue` 挂到 `App.vue`（同 `UploadConfirmHost` 位置，L284），触发点只需 `store.prompt(...)`。

### 5.5 API 层（`frontend/src/api/knowledge-base/index.ts`，紧邻 manual 函数 L552）

```ts
startSituationalSession(kbId, knowledgeId)
answerSituationalQuestion(kbId, knowledgeId, sessionId, answer)
finalizeSituationalSession(kbId, knowledgeId, sessionId)
cancelSituationalSession(kbId, knowledgeId, sessionId)
getSituationalSession(kbId, knowledgeId, sessionId?)
```

### 5.6 成功后

`finalize` 返回新文档 → `MessagePlugin.success("情境判断知识已生成并加入知识库")` → 触发列表刷新（复用 `handleFileUploaded` / `fetchRows` 路径）。

### 5.7 i18n

6 个 locale 的 `knowledge.ts` 加 `knowledgeBase.situational.*`（弹窗①标题/是/否、弹窗②标题/输入占位/发送/取消/确定/完成提示/生成成功/错误文案）。服务端问题文案由模型生成（中文），无需 i18n。

### 5.8 权限

| 功能 | 最低权限 |
|---|---|
| 读会话/恢复 | Viewer（KB 读） |
| 发起/回答/生成/取消 | Editor/Contributor（KB 写） |

---

## 6. 测试、落地、验收与文件清单

### 6.1 测试策略

**后端**

| 层 | 测试 | 方式 |
|---|---|---|
| `internal/types/situational_knowledge` | SessionMessage JSON、状态常量 | 纯函数 |
| repository | `Create/Get/Update/SoftDelete`、按 knowledge 查询、幂等 finalize | 内存 SQLite（仿 `setupQualityTestDB`） |
| service | `Start`（chunks 拼接、模型 stub、未完成 409）、`Answer`（done 分支、**5 问硬上限**、模型失败保留会话）、`Finalize`（Markdown 汇总、同 FolderPath、标题后缀、幂等）、`Cancel` | 内存 SQLite + 假 `chat.Chat` 桩 |
| handler | 5 端点参数/权限/错误码、恢复接口 | gin httptest |
| 迁移 | 000144/000060 升降级、对齐 `expectedSQLiteMigrationVersion=60` | TempDir 真实迁移 |

> 模型调用用接口 `chat.Chat` 注入假实现，单测不触网。

**前端**

| 组件 | 测试 |
|---|---|
| `situationalKnowledge.ts`（store） | prompt/start/answer/finalize 状态流转 |
| `SituationalKnowledgeDialog.vue` | 消息渲染、发送、**确定按钮 disabled 直到 completed**、叉=取消 |
| `SituationalPromptDialog.vue` | 是→start、否→关闭 |
| 触发 | 轮询检测 completed 只弹一次、基线去重 |
| i18n | `check-i18n` 6 locale 全绿 |

**环境命令**：
```
CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/types/... ./internal/application/repository/... ./internal/application/service/... ./internal/handler/... ./internal/database/...
```
前端：`npm run test`、`npm run type-check`（`vue-tsc --build`）、`npm run check-i18n`。

### 6.2 分阶段落地

| 阶段 | 内容 | 可独立交付 |
|---|---|---|
| **P1 地基** | 迁移 + types + repository + 单测 | 后端可测，无 API |
| **P2 服务与 API** | `SituationalKnowledgeService`（start/answer/finalize/cancel/get）+ handler + 路由 + `ManualKnowledgePayload.FolderPath` 扩展 + DI | curl 可跑通全流程 |
| **P3 前端** | store + 两弹窗 + 触发链路 + API 层 + i18n + 刷新 | 用户可见可用 |
| **P4 打磨** | 恢复接口兜底、错误重试、空 chunks/未解析边界、幂等 | 健壮 |

每阶段内走 TDD。

### 6.3 最终验收标准

1. 上传文件 → 解析完成 → 弹"是否加入情境判断知识文件？"，"是"标绿。
2. 点"是" → 弹问答窗，AI 基于该文档内容问第 1 个高价值问题。
3. 逐轮回答，AI 追问 ≤5 问；到第 5 问或信息足够 → 发"情境判断知识提取完成"，"确定"按钮亮起。
4. 点"确定" → 生成 Markdown 条目，标题=`原文件名+情境判断知识`，**同 FolderPath**，立即可检索。
5. 点"取消"/叉 → 不生成，会话标记 cancelled。
6. 刷新/重进可经 `GET` 恢复未完成会话（P4）。
7. 模型失败 → 提示可重试，不丢会话。
8. 后端/前端测试全绿；`check-i18n` 6 locale 全绿；双库迁移升降级可逆。

### 6.4 风险与取舍

| 风险 | 缓解 |
|---|---|
| 模型 JSON 输出不稳定 | 解析失败降级"取首个问句"；服务端硬上限兜底 |
| chunks 过长超上下文 | 截断 ~6000 字符；只取文本 chunk |
| 一文档多次发起 | 软删旧会话，不设 unique |
| 重复 finalize 并发 | status=extracting 占位 + 幂等返回 |
| 生成物落库失败 | 返回错误、会话保留可重试；不阻塞源文档 |
| 触发时机误判 | 只对"本批次新增且 completed"的文档弹一次；Set 去重 |

### 6.5 文件清单（改动概览）

**新增**
- `migrations/versioned/000144_situational_knowledge.{up,down}.sql`
- `migrations/sqlite/000060_situational_knowledge.{up,down}.sql`
- `internal/types/situational_knowledge.go`（Session/SessionMessage/状态常量/DTO）
- `internal/application/repository/situational_knowledge.go` + `_test.go`
- `internal/application/service/situational_knowledge.go` + `_test.go`
- `internal/handler/situational_knowledge.go` + `_test.go`
- `frontend/src/stores/situationalKnowledge.ts`
- `frontend/src/components/SituationalKnowledgeHost.vue`
- `frontend/src/views/knowledge/components/SituationalPromptDialog.vue`（弹窗①）
- `frontend/src/views/knowledge/components/SituationalKnowledgeDialog.vue`（弹窗②）

**修改**
- `internal/types/knowledge.go`（`ManualKnowledgePayload` 加 `FolderPath`）
- `internal/application/service/knowledge_create.go`（`CreateKnowledgeFromManual` 赋值 `FolderPath` + 规范化）
- `internal/router/routes_knowledge.go`（5 路由）
- `internal/container/container.go`（注册 repo/service/handler）
- `internal/database/migration_sqlite_versioned_schema_test.go`（对齐 60 + 表名）
- `frontend/src/api/knowledge-base/index.ts`（5 API + 类型）
- `frontend/src/views/knowledge/KnowledgeBase.vue`（基线记录 + 轮询触发 + 刷新）
- `frontend/src/App.vue`（挂 `SituationalKnowledgeHost`）
- 6 × `frontend/src/i18n/locales/*/knowledge.ts`（`knowledgeBase.situational.*`）
