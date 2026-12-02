# 项目实体与作用域隔离（防串项目） · 设计文档

> 面向需求：作用域隔离与项目实体——通用 vs 项目专属，防串项目
> 当前问题：无 Project 实体，"项目"靠多 KB + Tag 硬拼；检索不强制 scope 过滤
> 基线：WeKnora v0.9.1（Go + Gin + GORM，前端 Vue3 + Pinia + TDesign）
> 日期：2026-12-02

---

## 1. 背景与目标

WeKnora 的知识组织只有两层：`Tenant`（工作空间）→ `KnowledgeBase`（知识库）→ `Knowledge`（文档）/`KnowledgeTag`。用户想表达"某个项目专属的知识"时，只能新建多个 KB 再加 Tag 手工拼凑，系统里**没有"项目"这个一等实体**，检索也不区分"这个 KB 属于哪个项目"——任何被前端选中的 KB 都会被召回，容易"串项目"。

本设计引入 **Project 实体**，让每个知识库可归属 0 或 1 个项目，并在检索链路上**强制按项目作用域过滤**：在某项目上下文中，只召回"该项目的 KB + 通用 KB"，越界的 KB 即使被误传也被服务端丢弃并记审计。

### 目标（本期范围）

1. 新增 `Project` 实体（属租户，软删除）。
2. `KnowledgeBase` 增加 `project_id`（可空 = 通用/租户级）。
3. `Session` 增加 `project_id`（新建会话绑定当前项目，可复现）。
4. 检索强制过滤：`allowed = 项目 KB ∪ 通用 KB`，服务层取交集；越界丢弃 + 审计。
5. 前端：项目 CRUD 页、侧栏"当前项目"切换器、KB 编辑器"所属项目"字段、KB 列表按项目筛选与徽章。
6. 双库迁移（Postgres + SQLite）。

### 非目标（YAGNI，明确排除）

- **不做项目级成员/角色权限**：项目归属沿用现有租户 RBAC（Owner/Admin/Contributor/Viewer），不引入项目内角色。
- **不做 KB 多项目归属**：一对一（一个 KB 至多属于一个项目）。
- **不做项目级向量库分区/独立索引**：复用现有按 KB 的存储分组，project 只是逻辑边界。
- **不做项目归档 / 模板 / 项目间继承**。
- **不修改任何 retriever 的底层 SQL**：过滤在 service 层对 KB ID 集合做，不下推到向量库查询。

---

## 2. 关键决策（已与用户确认）

| # | 决策 | 结论 |
|---|---|---|
| D1 | Project 与 KB 关系 | **Project 拥有 KB**：KB 至多属于一个项目，`project_id` 可空=通用 |
| D2 | 项目上下文的召回范围 | **项目 KB + 通用 KB**（通用知识始终可用，项目知识严格隔离） |
| D3 | 强制过滤落点 | **服务层取交集**：`searchKBIDs ∩ allowed`，越界丢弃并审计 |
| D4 | 无项目上下文时 | **仅召回通用 KB**（`project_id IS NULL`） |
| D5 | 前端形态 | **全局项目切换器 + 项目管理页** + KB 编辑器归属字段 + 列表筛选 |
| D6 | 存量 KB | **迁移置 NULL = 通用**（不自动归属，用户可手动迁移到项目） |
| D7 | 上下文传递 | **会话绑定 + 请求可覆盖**（方案 A）：session 存 project_id，请求体可覆盖 |
| D8 | 交集 vs 自动纳入 | **交集语义**：项目只做安全边界，不自动扩大召回；前端保证只传合法 KB，后端兜底 |
| D9 | agent-chat 链路 | **同样受 project scope 约束**（agent 配置的越界 KB 也被丢弃） |

---

## 3. 数据模型

### 3.1 新增 `Project`（`internal/types/project.go`）

```go
// Project 是一个工作空间内的知识组织单元，用于隔离"项目专属"知识。
type Project struct {
    ID          string         `json:"id" gorm:"type:varchar(36);primaryKey"`
    TenantID    uint64         `json:"tenant_id" gorm:"index;not null"`
    Name        string         `json:"name" gorm:"type:varchar(255);not null"`
    Description string         `json:"description" gorm:"type:text"`
    Color       string         `json:"color" gorm:"type:varchar(32)"`
    CreatedBy   string         `json:"created_by" gorm:"type:varchar(36);index"`
    CreatedAt   time.Time      `json:"created_at"`
    UpdatedAt   time.Time      `json:"updated_at"`
    DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

func (Project) TableName() string { return "projects" }
```

约束：同一租户内 `name` 不重复（部分唯一索引，排除软删行）。

### 3.2 `KnowledgeBase` 新增字段（`internal/types/knowledgebase.go`）

```go
// ProjectID 绑定该项目；nil 表示通用/租户级知识库（所有项目上下文可见）。
ProjectID *string `yaml:"project_id" json:"project_id,omitempty" gorm:"column:project_id;type:varchar(36);index;default:null"`
```

### 3.3 `Session` 新增字段（`internal/types/session.go`）

```go
// ProjectID 是会话绑定的项目；nil 表示"仅通用"上下文。
ProjectID *string `json:"project_id,omitempty" gorm:"column:project_id;type:varchar(36);index;default:null"`
```

### 3.4 迁移（双库，up + down）

- Postgres：`migrations/versioned/000139_projects.up.sql` / `.down.sql`
- SQLite：`migrations/sqlite/000055_projects.up.sql` / `.down.sql`

up 内容（两库方言略有差异，但结构一致）：

```sql
CREATE TABLE IF NOT EXISTS projects (
    id          VARCHAR(36) PRIMARY KEY,
    tenant_id   BIGINT NOT NULL,
    name        VARCHAR(255) NOT NULL,
    description TEXT,
    color       VARCHAR(32),
    created_by  VARCHAR(36),
    created_at  TIMESTAMP,
    updated_at  TIMESTAMP,
    deleted_at  TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_projects_tenant_id ON projects(tenant_id);
CREATE INDEX IF NOT EXISTS idx_projects_deleted_at ON projects(deleted_at);
-- 同租户内未删除项目名唯一（Postgres 用 partial index；SQLite 同样支持 WHERE）
CREATE UNIQUE INDEX IF NOT EXISTS ux_projects_tenant_name
    ON projects(tenant_id, name) WHERE deleted_at IS NULL;

ALTER TABLE knowledge_bases ADD COLUMN project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_knowledge_bases_project_id ON knowledge_bases(project_id);

ALTER TABLE sessions ADD COLUMN project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_project_id ON sessions(project_id);
```

down：删列 + 删索引 + 删表（顺序：先删两个 ALTER 的列与索引，再 DROP TABLE projects）。

**存量数据**：不执行任何 UPDATE。存量 KB 的 `project_id` 默认为 `NULL`，天然满足 D6（=通用）。存量 Session 同理为 `NULL`（=仅通用）。

> 注：项目表名 `projects`；KB 表名 `knowledge_bases`、Session 表名 `sessions`（沿用现有 GORM 表名约定，实现时以实际 `TableName()` 为准）。

### 3.5 删除策略

删除项目**不级联删 KB**。service 层在事务内：

```sql
UPDATE knowledge_bases SET project_id = NULL WHERE project_id = :pid;  -- 回落为通用
DELETE FROM projects WHERE id = :pid;                                   -- 软删
```

理由：知识比组织关系更贵，误删项目不应连带丢失知识；回落通用后仍可被检索，用户可再手动归入其它项目。

---

## 4. 后端设计

### 4.1 分层文件

| 层 | 文件 | 内容 |
|---|---|---|
| 类型 | `internal/types/project.go` | `Project` 实体 + `FilterKnowledgeBaseIDsByProject` 纯函数 + 校验辅助 |
| 接口 | `internal/types/interfaces/project.go` | `ProjectService`、`ProjectRepository` 接口 |
| 仓库 | `internal/application/repository/project.go` | CRUD + 按租户列表 + 名称查重 |
| 服务 | `internal/application/service/project.go` | 业务校验（租户归属、重名、删除回落） |
| Handler | `internal/handler/project.go` | HTTP 绑定 + 错误映射 |
| 路由 | `internal/router/routes_project.go` | 路由注册 + RBAC 守卫 |
| 容器 | `internal/container/*` | 依赖注入注册 |

### 4.2 Project CRUD API

| 方法 | 路由 | 权限 | 说明 |
|---|---|---|---|
| POST | `/api/v1/projects` | Contributor+ | 创建；同租户重名→400；`CreatedBy=caller` |
| GET | `/api/v1/projects` | Viewer+ | 列本租户未删除项目，按 `created_at DESC` |
| GET | `/api/v1/projects/:id` | Viewer+ | 详情；跨租户→404 |
| PUT | `/api/v1/projects/:id` | 创建者 或 Admin+ | 改 name/description/color；重名校验 |
| DELETE | `/api/v1/projects/:id` | 创建者 或 Admin+ | 事务内回落 KB + 软删项目 |

所有 handler 校验 `project.TenantID == caller.TenantID`（跨租户一律 404，不泄露存在性）。

响应统一 `{"success": true, "data": ...}`，与现有 handler 风格一致。

### 4.3 KB 集成 project_id

- **创建** `CreateKnowledgeBase`（`service/knowledgebase.go:136`）：读取 `body.ProjectID`；非空时校验该 project 属同租户且未删除，否则 400 `bad_request`。
- **更新** `UpdateKnowledgeBase`（`:593`）/**补丁** `PatchKnowledgeBase`：允许修改 `project_id`；权限沿用现有 KB 编辑档（`OwnedKBOrAdmin` + `KBAccessWrite`）；同样做租户归属校验。
- **列表** `ListKnowledgeBases`（`handler/knowledgebase.go:620`）：新增 query 参数：
  - `project_id=<id>`：仅返回该项目的 KB。
  - `project_id=<id>&include_universal=true`：返回"该项目的 KB + 通用 KB"（驱动前端 KB 选择器）。
  - `universal_only=true`：仅返回通用 KB（`project_id IS NULL`），供前端"通用"筛选态使用（避免用魔法值 `project_id=__universal__`）。
  - 三者都不传：沿用现有行为（本租户全部 KB，管理视角）。
  - 过滤在 handler/service 层对结果集做，不改 `ListKnowledgeBasesByTenantID` 的 SQL 语义（新增一个可选仓储方法 `ListKnowledgeBasesByProject` 亦可，实现时择一）。

### 4.4 检索强制过滤（核心）

#### 4.4.1 上下文注入

新增 ctx key：

```go
// internal/types/context.go（与 TenantIDContextKey 同处）
const ProjectIDContextKey ContextKey = "project_id"

func WithProjectScope(ctx context.Context, projectID string) context.Context
func ProjectScopeFromContext(ctx context.Context) (string, bool)  // 空串表示"仅通用"
```

handler 在解析请求后、调用 service 前注入：

```go
pid := request.ProjectID            // 1) 请求体显式值优先
if pid == "" && session != nil {
    pid = derefOrEmpty(session.ProjectID)  // 2) 回落到会话绑定
}
ctx = types.WithProjectScope(ctx, pid)
```

> 显式传 `null` 与不传字段的区别：**本期统一按"空 = 仅通用"处理**，不区分二者（D4）。旧客户端不传 → 空 → 仅通用，行为收紧是**有意的**（见 §7 breaking change）。

#### 4.4.2 纯函数（`internal/types/project.go`）

```go
// FilterKnowledgeBaseIDsByProject 按项目作用域过滤请求的 KB 集合。
//   projectByKB: kb_id -> 该 KB 的 project_id（nil 表示通用 KB）
//   activeProjectID: 当前项目；"" 表示"仅通用"上下文
// 返回：
//   allowed: 通过过滤的 KB ID（保持 requested 原顺序）
//   dropped: 被丢弃的越界 KB ID
//
// 规则：
//   activeProjectID == ""  → 只保留 projectByKB[kb]==nil 的通用 KB
//   activeProjectID != ""  → 保留 projectByKB[kb]==nil 或 *projectByKB[kb]==activeProjectID
//   projectByKB 中查不到的 kb（未知/已删）→ 视为越界丢弃
func FilterKnowledgeBaseIDsByProject(
    requested []string,
    projectByKB map[string]*string,
    activeProjectID string,
) (allowed, dropped []string)
```

该函数是纯函数、无 I/O、便于表驱动单测。

#### 4.4.3 调用点（两处，覆盖全链路）

1. **`buildSearchTargets`**（`service/session_knowledge_qa.go:449`）：
   - 该函数被 knowledge-chat、agent-chat、`/search` 共用，是聊天/检索的统一入口。
   - 在拿到 `kbByID` 之后，构造 `projectByKB := map[kbID]*string{kb.ID: kb.ProjectID}`，读取 `ProjectScopeFromContext(ctx)`，对入参 `knowledgeBaseIDs` 调 `FilterKnowledgeBaseIDsByProject`，用 `allowed` 替换。
   - `dropped` 非空 → 记审计日志（见 4.4.4）。
   - **agent-chat**：`session_agent_qa.go:656` 调用同一 `buildSearchTargets`，agent 配置的 KB 自动受同一过滤（D9）。

2. **`hybridSearchCandidates`**（`service/knowledgebase_search.go`，`HybridSearch` 内部）：
   - 直接 `/hybrid-search` 端点走这里。
   - 在 `kbs, err := s.repo.GetKnowledgeBaseByIDs(ctx, searchKBIDs)` 之后，构造 `projectByKB`，读 ctx 的 project scope，对 `searchKBIDs` 过滤；若全部被丢弃 → 返回空结果（不报错，与"无可召回 KB"一致）。
   - `dropped` 非空 → 审计。

> 两处共用同一纯函数，保证语义一致。不修改 `retrieveFromStores` 与底层 retriever。

#### 4.4.4 审计

被丢弃的越界 KB 记一条审计（沿用现有 `audit_log` 基础设施，action = `project_scope.drop_kb`），字段：`project_id`、`dropped_kb_ids`、`requested_kb_ids`、`caller_tenant_id`。不静默丢弃。

### 4.5 请求体新增字段

- `internal/handler/session/types.go`：
  - `CreateKnowledgeQARequest` 增加 `ProjectID string \`json:"project_id,omitempty"\``。
  - `SearchKnowledgeRequest` 增加同名字段。
- `internal/types/search.go` 的 `SearchParams`（`/hybrid-search` 用）增加 `ProjectID string \`json:"project_id,omitempty"\``。
- 会话创建/恢复链路（`session` handler）：新建会话时把请求 `project_id` 写入 `Session.ProjectID`；重开会话时读出并回传前端（§5.7）。

---

## 5. 前端设计

### 5.1 API 层

- 新建 `frontend/src/api/projects.ts`：
  ```ts
  listProjects(): Promise<{ data: Project[] }>
  createProject(payload: { name; description?; color? }): Promise<{ data: Project }>
  getProject(id): Promise<{ data: Project }>
  updateProject(id, payload): Promise<{ data: Project }>
  deleteProject(id): Promise<void>
  ```
  统一走 `frontend/src/utils/request.ts` 的 `get/post/put/del`。
- `frontend/src/api/knowledge-base/index.ts`：`listKnowledgeBases` 增加可选 `project_id?`、`include_universal?`、`universal_only?` 参数；KB 创建/更新请求体透传 `project_id`。
- `frontend/src/types/project.ts`：`Project` 接口；`KnowledgeBase` 类型加 `project_id?: string | null`。

### 5.2 项目 store（`frontend/src/stores/project.ts`，Pinia）

```ts
state: { projects: Project[], currentProjectId: string | null, loading: boolean }
actions:
  fetchProjects()
  setCurrentProject(id: string | null)   // 同步写 localStorage（key: weknora_current_project）
  createProject / updateProject / deleteProject  // 成功后刷新列表
getters:
  currentProject(): Project | null
  projectNameById(id): string
```

`currentProjectId` 持久化到 `localStorage`，刷新不丢（仿现有 settings 持久化方式）。

### 5.3 侧栏「当前项目」切换器（`frontend/src/components/ProjectSelector.vue`）

- 位置：侧栏 `TenantSelector.vue` 下方（`components/menu.vue` 内）。
- 交互仿 `TenantSelector`：下拉项为 `通用（无项目）` + 各项目；选中调用 `projectStore.setCurrentProject(id)`。
- 折叠态显示图标 + tooltip。

### 5.4 新建会话带 project_id

- `frontend/src/views/chat/index.vue` 的 `startStream` 调用处（约 `:1747` 请求体构造处）：增加 `project_id: projectStore.currentProjectId`（`null` 则传 `null`，即"仅通用"）。

### 5.5 项目管理页（`frontend/src/views/project/ProjectList.vue`）

- 路由 `/platform/projects`，在 `components/menu.vue` 的菜单项新增"项目"入口（图标 + i18n 标题）。
- 列表（TDesign 卡片或表格）+ 新建/编辑弹窗（名称/描述/颜色）+ 删除确认。
- 删除确认文案明确提示："删除后该项目下的知识库将变为通用，不会被删除。"
- 空状态、loading 骨架沿用 `views/knowledge/KnowledgeBaseList.vue` 的写法。

### 5.6 KB 编辑器集成

- `frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue` 基本信息区新增「所属项目」下拉：选项 = `通用` + `projectStore.projects`；创建/编辑均可用；编辑时回填 `formData.project_id`。

### 5.7 KB 列表集成

- `frontend/src/views/knowledge/KnowledgeBaseList.vue`：`ResourceListToolbar` 旁增加「按项目筛选」下拉（`全部 / 通用 / 各项目`）。
  - 选具体项目 → `listKnowledgeBases({ project_id, include_universal: true })`（项目 + 通用）。
  - 选"通用" → `listKnowledgeBases({ universal_only: true })`（仅通用，对应 §4.3 的 `universal_only` 参数）。
  - 选"全部" → 不传参（现有行为）。
- KB 卡片在有 `project_id` 时显示项目徽章（复用现有卡片徽章位，展示 `projectNameById(project_id)`）。

### 5.8 会话项目回填

- 重开会话时，从 session 详情读 `project_id`，同步到 `projectStore.setCurrentProject`，保证"会话可复现"体验一致（D7）。

### 5.9 i18n

- `frontend/src/i18n` 的 zh/en 新增：`project.*`（标题、通用、所属项目、删除提示、新建/编辑、颜色等）。

---

## 6. 测试策略

### 6.1 后端

- **纯函数单测** `internal/types/project_scope_test.go`：`FilterKnowledgeBaseIDsByProject` 表驱动——`active=""` 只留通用；`active=X` 留通用+X；越界进 dropped；未知 kb 进 dropped；空输入；全部越界→allowed 为空。
- **service 层**：
  - `buildSearchTargets` 加用例：ctx 带 project scope，传入越界 KB → 被过滤，dropped 正确。
  - `hybridSearchCandidates` 加用例：同上，且全部越界 → 返回空而非报错。
- **Project CRUD**：创建重名→400；跨租户 GET/PUT/DELETE→404；删除后 KB 的 `project_id` 变 NULL。
- **KB project_id 校验**：创建/更新传入别的租户的 project_id → 400。
- 风格：`testify`；命令 `go test ./internal/... -run 'TestProject|TestFilterKnowledgeBase' -v`。

### 6.2 前端

- `projectStore` 单测（`tsx --test`）：`setCurrentProject` 写 localStorage、`fetchProjects` 更新 state。
- 项目页组件最小渲染测试（复用现有测试脚手架）。
- 命令：`cd frontend && npx tsx --test src/stores/project.test.ts`。

### 6.3 每个 Task 结束都要能独立编译/通过测试。

---

## 7. 边界与兼容性（写死）

1. **通用 KB 永远可召回**：`project_id IS NULL` 在任何 project 上下文（含空）都放行。
2. **无项目上下文 = 仅通用**：`active=""` 时只放行通用，项目 KB 一律丢弃（D4）。
3. **交集语义**：项目只做安全边界，不自动扩召回（D8）。
4. **删项目不删知识**：KB 回落通用（§3.5）。
5. **存量 KB = 通用**：迁移不改数据，默认 NULL（D6）。
6. **越界即审计**：被丢弃的 KB 记 `project_scope.drop_kb`，不静默。
7. **跨租户隔离**：Project 与 KB 的 project_id 校验都锁同租户，跨租户一律 404。
8. **向后兼容 / breaking change（显式标注）**：
   - 旧客户端不传 `project_id` → 视为空 → 仅通用 KB。
   - `/hybrid-search`、`/search` 的旧调用方若原本依赖"搜到本租户所有 KB"，升级后行为收紧为"仅通用"——**这是有意的安全收紧**。需要在 CHANGELOG / 迁移说明中显式告知；建议给一个迁移窗口提示（文档层面，不加运行时开关，见 D6/§1 排除项）。

---

## 8. 实现顺序建议（供 writing-plans 参考，非最终计划）

1. 迁移 + `Project` 实体 + KB/Session 加列（§3）。
2. `FilterKnowledgeBaseIDsByProject` 纯函数 + 单测（§4.4.2、§6.1）。
3. Project 仓储/服务/Handler/路由/容器（§4.1–4.2）。
4. KB 创建/更新/列表集成 project_id（§4.3）。
5. 检索强制过滤接入 `buildSearchTargets` + `hybridSearchCandidates` + 审计（§4.4.3–4.4.4）。
6. 请求体字段 + 会话写入/回填（§4.5、§5.8）。
7. 前端 API + store + 切换器（§5.1–5.3）。
8. 项目管理页 + KB 编辑器/列表集成 + i18n（§5.5–5.9）。
9. 前端测试（§6.2）。

---

## 9. 影响面速查

| 区域 | 文件（示例） |
|---|---|
| 类型 | `internal/types/project.go`(新)、`knowledgebase.go`、`session.go`、`context.go`、`search.go` |
| 接口 | `internal/types/interfaces/project.go`(新)、`knowledgebase.go` |
| 仓储 | `internal/application/repository/project.go`(新)、`knowledgebase.go` |
| 服务 | `internal/application/service/project.go`(新)、`knowledgebase.go`、`knowledgebase_search.go`、`session_knowledge_qa.go`、`session_agent_qa.go` |
| Handler | `internal/handler/project.go`(新)、`knowledgebase.go`、`session/types.go`、`session/qa.go` |
| 路由/容器 | `internal/router/routes_project.go`(新)、`container/*` |
| 迁移 | `migrations/versioned/000139_projects.*`、`migrations/sqlite/000055_projects.*` |
| 前端 | `api/projects.ts`(新)、`stores/project.ts`(新)、`components/ProjectSelector.vue`(新)、`views/project/ProjectList.vue`(新)、`components/menu.vue`、`views/knowledge/KnowledgeBaseList.vue`、`KnowledgeBaseEditorModal.vue`、`views/chat/index.vue`、`api/knowledge-base/index.ts`、`types/project.ts`(新)、`i18n/*` |
