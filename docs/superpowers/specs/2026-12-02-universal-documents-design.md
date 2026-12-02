# 通用文档（Universal Documents） · 设计文档

> 面向需求：在知识库列表导航（全部/收藏/最近/本空间）右侧新增「通用」tab；用户在该 tab 上传「通用文档」或「通用文件夹」，上传后勾选要生效的目标知识库；后续 Agent 回答时，若 @ 了某知识库，要一并检索绑定到该知识库的通用文档/文件夹。
> 核心约束：**上传、解析、分块、向量化、检索器全部复用现有知识库代码，只在必要处加薄封装。**
> 基线：WeKnora v0.9.1（Go + Gin + GORM，前端 Vue3 + Pinia + TDesign）
> 日期：2026-12-02

---

## 1. 背景与目标

现有知识库把文档直接上传进某个 KB（`knowledges.knowledge_base_id` 单值），一个文档只能属于一个 KB。用户希望有一批「通用」文档，一次上传后可被**多个** KB 共享，且能被这些 KB 的检索一起召回，避免重复上传。

本设计在现有 KB 之上加一层**通用文档薄封装**：每个租户有一个隐藏的「通用库 KB」承载所有通用文档（上传/解析/向量化**零改动复用**），再用一张绑定表记录「上传批次 ↔ 目标 KB」，检索时把被 @ KB 所绑定的通用文档 id 注入 `SearchTargets`（检索器**零改动复用**，因为它已支持按 `knowledge_ids` 过滤）。

### 目标（本期范围）

1. 每个租户一个隐藏通用库 KB（`__universal_docs__`，`is_temporary=true`），懒创建。
2. 新增「上传批次」与「批次↔KB 绑定」两张表。
3. 上传通用文件 / 通用文件夹：复用现有上传 service，kbID 换成通用库。
4. 勾选绑定：上传后弹窗列出当前账号全部 KB，勾选后写绑定。
5. 通用列表每项可编辑绑定（重开弹窗、解绑、删除批次）。
6. 检索注入：被 @ 的 KB 自动附带其绑定的通用文档一起检索。
7. 前端「通用」tab + 绿色「添加通用文档」按钮 + 绑定弹窗。
8. 双库迁移（Postgres + SQLite）。

### 非目标（YAGNI，明确排除）

- **不做通用文档的项目作用域**：通用文档不属于任何 Project，靠「绑定到 KB」限定可见范围。
- **不做跨租户共享**：通用库严格按 `tenant_id` 隔离。
- **不修改任何 retriever 的底层 SQL**：复用现有 `knowledge_ids IN (...)` 过滤，注入在 service 层完成。
- **不改现有 KB 上传/列表接口**：全部新增独立路由。
- **不做文件夹自动同步**：文件夹批次靠「路径前缀」动态生效（新增文件自动纳入），但不监听文件系统。

---

## 2. 关键决策（已与用户确认）

| # | 决策 | 结论 |
|---|---|---|
| D1 | 通用文档作用范围 | **整个工作空间（租户）共享**，同租户成员都可见可复用 |
| D2 | 绑定粒度 | **按上传批次绑定**：一次上传（文件或文件夹）是一个绑定单元 |
| D3 | 后续管理入口 | **在通用列表里每项可编辑**：批次卡片上有「生效知识库」入口 |
| D4 | 检索范围 | **仅该 KB 绑定的通用文档**：@ 某 KB 只附带绑定到它的通用文档，不泄漏其它 |
| D5 | 承载方式 | **隐藏 KB 承载**（`is_temporary`），上传/解析/向量化零改动复用 |
| D6 | 检索注入方式 | **service 层注入 `knowledge_ids`**，检索器零改动 |
| D7 | 文件夹批次成员解析 | **按 folder_path 前缀动态解析**：成员 = 通用库内该前缀下的文档；删除/移动文档时自动反映，无需维护成员表 |

---

## 3. 复用清单（本设计的核心）

| 现有代码 | 位置 | 复用方式 |
|---|---|---|
| `CreateKnowledgeFromFile(ctx, kbID, file, metadata, enableMultimodel, customFileName, tagIDs, channel, processOverrides)` | `internal/application/service/knowledge_create.go:27` | **原样调用**，kbID 传隐藏通用库 id；folder 上传靠 `customFileName` 传 `a/b/c.md`，后端 `SplitKnowledgeRelativePath` 自动拆 folder_path |
| `CreateKnowledgeBase(ctx, kb)` | `internal/application/service/knowledgebase.go:153` | 懒创建隐藏通用库时原样调用 |
| `DeleteKnowledge(ctx, id)` / `BatchDeleteKnowledge` | `internal/application/service/knowledge_delete.go:174` | 删除批次内文档时复用 |
| `ListKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID)` | `internal/application/repository/knowledge.go:92` | 列通用库全部文档（用于列表与文件夹前缀解析） |
| folder 前缀 SQL 范式 `folder_path = ? OR folder_path LIKE ?/%` | `internal/application/repository/knowledge.go:211` | 新增仓储方法时照抄该范式 |
| `HybridSearch(ctx, kbID, SearchParams{KnowledgeIDs: ...})` | `internal/application/service/knowledgebase_search.go:183` | 检索器已支持 `knowledge_ids` 过滤，**无需改动** |
| `SearchTargetTypeKnowledge + KnowledgeIDs` target | `internal/application/service/session_knowledge_qa.go:567-580` | 注入通用文档 id 时沿用该 target 类型 |
| `buildSearchTargets` | `internal/application/service/session_knowledge_qa.go:449` | 在此追加通用文档注入 |
| `KbUploadSourceDropdown.vue` | `frontend/src/views/knowledge/components/KbUploadSourceDropdown.vue` | 复用组件，加 `includeUrl` prop 控制「导入网页」显隐 |
| `uploadTasksStore.enqueue` | `frontend/src/stores/uploadTasks.ts` | 复用上传队列/进度面板；通用上传新增独立 API 适配层 |

---

## 4. 数据模型

### 4.1 隐藏通用库 KB（复用 `KnowledgeBase`，无新表）

- `name = '__universal_docs__'`，`type = document`，`is_temporary = true`，`project_id = NULL`。
- 由 `ensureUniversalDocsKB(ctx, tenantID)` 懒创建：先查 `(tenant_id, name='__universal_docs__', is_temporary=true)`，无则 `CreateKnowledgeBase`。
- 因 `is_temporary=true`，现有 `ListKnowledgeBasesByTenantID` / `ListKnowledgeBasesByProject` 会**自动排除**它，不会污染用户的 KB 列表（已核实 `knowledgebase.go:83-135`）。
- 它需要 embedding 模型才能检索。**决策**：创建时通过 `modelService.ListModels` + `types.PickDefaultModel(models, ModelTypeEmbedding)` 解析租户默认 embedding 模型（工作区默认 → 部署默认 → 首个可用模型，与 `evaluation.go` 同一范式），写入隐藏库的 `EmbeddingModelID`；若租户没有任何可用 embedding 模型，隐藏库仍会创建（上传成功入库），但文档无法向量化、检索时该库不参与召回（不特判）。

### 4.2 新增表 `universal_doc_batches`（上传批次）

```go
type UniversalDocBatch struct {
    ID          string    `json:"id" gorm:"type:varchar(36);primaryKey"`
    TenantID    uint64    `json:"tenant_id" gorm:"index;not null"`
    BatchKind   string    `json:"batch_kind" gorm:"type:varchar(16);not null"` // "file" | "folder"
    DisplayName string    `json:"display_name" gorm:"type:varchar(512);not null"` // 文件原名 / 文件夹名
    FolderPath  string    `json:"folder_path" gorm:"type:varchar(1024);not null;default:''"` // folder 批次的相对根路径；file 批次为空
    CreatorID   string    `json:"creator_id" gorm:"type:varchar(36);index"`
    CreatedAt   time.Time `json:"created_at"`
}
func (UniversalDocBatch) TableName() string { return "universal_doc_batches" }
```

### 4.3 新增表 `universal_doc_batch_items`（file 批次成员）

```go
type UniversalDocBatchItem struct {
    BatchID     string `json:"batch_id" gorm:"type:varchar(36);primaryKey;index"`
    KnowledgeID string `json:"knowledge_id" gorm:"type:varchar(36);primaryKey"`
    TenantID    uint64 `json:"tenant_id" gorm:"index;not null"`
}
func (UniversalDocBatchItem) TableName() string { return "universal_doc_batch_items" }
```

> **folder 批次不写 items**：成员 = 通用库内 `folder_path` 等于或位于该前缀之下的所有文档（动态解析，D7）。删除/移动文档时自动反映，无需维护成员表。
> **file 批次写 items**：成员 = 显式文档 id 集合。
>
> **folder 批次根路径必须唯一**：若两个 folder 批次都用原文件夹名作 `folder_path`，前缀会重叠导致串味。因此 folder 上传时，在通用库内使用唯一根目录 `<批次ID>/<原相对路径>`（批次 ID 先于文档生成），`UniversalDocBatch.FolderPath` 存该唯一根。这样各批次文档在通用库内物理隔离，前缀匹配不会跨批次。

### 4.4 新增表 `universal_doc_bindings`（批次 ↔ 目标 KB）

```go
type UniversalDocBinding struct {
    ID         string    `json:"id" gorm:"type:varchar(36);primaryKey"`
    TenantID   uint64    `json:"tenant_id" gorm:"index;not null"`
    BatchID    string    `json:"batch_id" gorm:"type:varchar(36);not null;uniqueIndex:uq_batch_kb"`
    TargetKBID string    `json:"target_kb_id" gorm:"type:varchar(36);not null;uniqueIndex:uq_batch_kb"`
    CreatedAt  time.Time `json:"created_at"`
}
func (UniversalDocBinding) TableName() string { return "universal_doc_bindings" }
```

唯一索引 `(batch_id, target_kb_id)` 防重复绑定。

### 4.5 迁移（双库）

- `migrations/versioned/000140_universal_documents.up.sql` / `.down.sql`（PG，当前最大 `000139`）
- `migrations/sqlite/000056_universal_documents.up.sql` / `.down.sql`（SQLite，当前最大 `000055`）
- 同步 bump `internal/database/migration_sqlite_versioned_schema_test.go` 的 `expectedSQLiteMigrationVersion`（常量当前 `54`，已落后于现有最大 `000055`；本次一并改到 `56`，使测试与最新迁移对齐）。

---

## 5. 后端接口（全部新增，薄封装复用现有 service）

路由前缀 `/api/v1/universal-docs`，JWT + 租户作用域（复用现有 `rbacGuards` 的租户/角色守卫）。

| 方法 | 路径 | 作用 | 复用点 |
|---|---|---|---|
| `GET` | `/universal-docs` | 列当前租户所有通用批次（含绑定 KB 列表、文档数） | `ListKnowledgeByKnowledgeBaseID` + 两张新表 |
| `POST` | `/universal-docs/file` | 上传单个通用文件（multipart：`file`, 可选 `fileName`） | **`CreateKnowledgeFromFile`（kbID=通用库）** |
| `POST` | `/universal-docs/folder` | 上传通用文件夹（multipart：多个 `file`，各带相对路径 `fileName`） | **`CreateKnowledgeFromFile` 逐文件（kbID=通用库，customFileName=相对路径）** |
| `PUT` | `/universal-docs/:batchId/bindings` | 全量设置该批次绑定的目标 KB 列表 | 校验目标 KB 属本租户 + 重建 bindings |
| `DELETE` | `/universal-docs/:batchId` | 删除批次（含通用库内文档） | `BatchDeleteKnowledge` / `DeleteKnowledge` |

### 5.1 Service：`UniversalDocService`（新增，薄封装）

```go
type UniversalDocService interface {
    ListBatches(ctx context.Context) ([]*UniversalDocBatchView, error)
    CreateFileBatch(ctx context.Context, file *multipart.FileHeader, customFileName string) (*UniversalDocBatch, error)
    CreateFolderBatch(ctx context.Context, files []*multipart.FileHeader, relativePaths []string) (*UniversalDocBatch, error)
    SetBindings(ctx context.Context, batchID string, targetKBIDs []string) error
    DeleteBatch(ctx context.Context, batchID string) error
    // 供检索注入：返回隐藏通用库 id + 每个目标 KB 的绑定文档 ids。
    ResolveBoundKnowledgeIDs(ctx context.Context, tenantID uint64, targetKBIDs []string) (*types.UniversalDocResolve, error)
}
```

实现要点：

- **`ensureUniversalDocsKB`**：查/建隐藏库，带进程内 singleflight 防并发重复创建。
- **`CreateFileBatch`**：`kb := ensureUniversalDocsKB`；`k := CreateKnowledgeFromFile(ctx, kb.ID, file, nil, nil, customFileName, nil, "", nil)`；插 `batch` + 1 条 `item`。
- **`CreateFolderBatch`**：先生成批次 ID → `rootPath := batchID`；`kb := ensureUniversalDocsKB`；对每个文件调用 `CreateKnowledgeFromFile(ctx, kb.ID, f, nil, nil, rootPath+"/"+relPath, ...)`；插 1 条 folder 批次（`FolderPath = rootPath`，`DisplayName` = 原文件夹名）。逐文件失败时聚合错误并清理已建文档（复用 `DeleteKnowledge`）。
- **`SetBindings`**：校验每个 `targetKBID` 属于本租户且非临时库（`GetKnowledgeBaseByIDAndTenant`）；删除该批次旧 bindings，插入新集合；唯一索引兜底。
- **`DeleteBatch`**：folder 批次按前缀解析文档 ids，file 批次取 items 的 ids → `BatchDeleteKnowledge`；删 bindings + items + batch 行。
- **`ResolveBoundKnowledgeIDs`**：给定目标 KB 集合，查 bindings 找批次；file 批次查 items，folder 批次按 `folder_path` 前缀查通用库文档；返回 `UniversalDocResolve{ UniversalKBID, ByTargetKB map[targetKB][]knowledgeID }`。**folder 前缀匹配照抄 `knowledge.go:211` 的 SQL 范式。**

### 5.2 检索注入（唯一改动的既有链路）

在 `buildSearchTargets`（`session_knowledge_qa.go:449`）末尾，对已解析出的 `SearchTargetTypeKnowledgeBase` 目标：

1. 收集这些 KB 的 id；
2. 调 `UniversalDocService.ResolveBoundKnowledgeIDs(ctx, tenantID, kbIDs)`，得到 `UniversalKBID` 与 `ByTargetKB`；
3. 把 `ByTargetKB` 里所有绑定文档 id 合并去重，追加**一个** `SearchTarget{Type: SearchTargetTypeKnowledge, KnowledgeBaseID: UniversalKBID（隐藏库）, TenantID: tenantID, KnowledgeIDs: 合并后的文档 ids, DisableRecallThresholds: true}`；
4. **必须用隐藏库 id 作为 target 的 `KnowledgeBaseID`**：通用文档的向量是用隐藏库的 embedding 模型生成的，用用户 KB id 会搜错向量空间、召回为空。

> 一个隐藏库 target 合并所有被 @ KB 的绑定文档（同库同 embedding 模型，一次检索即可）；D4「仅检索该 KB 绑定的通用文档」仍成立——进入合并集合的只有被 @ KB 所绑定的文档。
> 这样 `searchByTargets` 走既有 `searchSingleTarget` → `HybridSearch(KnowledgeIDs=...)` 路径，**检索器零改动**。
> 通用文档不属于任何 Project，注入不受 project scope 过滤影响（绑定关系已限定作用域）；但提取绑定文档的 KB 集合来自已通过 project scope 过滤的目标，越界 KB 连同其绑定文档一起被丢弃。
> 非 agent 的 `knowledge-chat` 与 agent 的 `agent-chat` 共用 `buildSearchTargets`，两条链路同时生效。

---

## 6. 前端

### 6.1 「通用」tab

- `ResourceListToolbar.vue:52-61` 的 `scopes` 数组新增 `{ value: 'universal', label: t('listSpaceSidebar.universal'), count: props.countUniversal }`，新增 `countUniversal` prop。
- `KnowledgeBaseList.vue`：`RESERVED_SCOPES`（:894）加入 `'universal'`；新增 `spaceSelection === 'universal'` 渲染分支（复用 `mine` 分支的卡片结构），数据源改为 `GET /universal-docs`。
- i18n：`listSpaceSidebar.universal`（zh `通用` / en `Universal`）。

### 6.2 绿色「添加通用文档」按钮

- 复用 `KbUploadSourceDropdown.vue`，传入 `triggerLabel="添加通用文档"`、`triggerIcon="add"`、`include-url=false`（新增 prop，默认 `true` 保持原行为）。这样下拉只剩「上传通用文档」「上传通用文件夹」。
- 绿色样式复用 `KnowledgeBase.vue:3121` 的 `.doc-filter-actions :deep(.content-bar-icon-btn)` 规则（复制到通用 tab 的工具栏）。
- 上传事件 → 调新增 API（见 6.4），成功后弹绑定弹窗。

### 6.3 绑定弹窗 `UniversalDocBindDialog.vue`（新增）

- 打开时 `listKnowledgeBases()` 拉当前账号全部 KB，逐行 `<t-checkbox>` 列出（行内显示 KB 名称/类型）。
- 已绑定的 KB 预勾选（编辑场景）。
- 确认 → `PUT /universal-docs/:batchId/bindings`。
- 上传完成后自动打开（绑定新批次）；列表卡片「生效知识库」按钮重开（编辑）。

### 6.4 API 模块 `frontend/src/api/universal-docs/index.ts`（新增）

- `listUniversalBatches()`
- `uploadUniversalFile(file, fileName?, onProgress, signal)` → `POST /universal-docs/file`
- `uploadUniversalFolder(files: {file, fileName}[], onProgress)` → 逐文件 `POST /universal-docs/folder`
- `setUniversalBindings(batchId, kbIds)` → `PUT /universal-docs/:batchId/bindings`
- `deleteUniversalBatch(batchId)` → `DELETE /universal-docs/:batchId`

### 6.5 上传队列复用

- **明确方案**：通用上传不走 `uploadTasksStore`（其 `batch.kbId` 语义是真实 KB，且会触发 `knowledgeFileUploaded` 按 KB 刷新，语义不符）。改为通用 tab 内自建的轻量上传进度：文件级 `XMLHttpRequest` 进度 → 一个 `t-progress` 列表，完成后自动弹绑定弹窗。**复用点**是 `uploadSources.ts` 的 `filterUploadFiles` 过滤与 `folderTree.ts` 的 `buildUploadFileName` 路径拼接，而非上传队列 store。

### 6.6 列表卡片

- 复用 KB 卡片样式；显示批次名、类型徽章（文件/文件夹）、文档数、已绑定 KB 数；操作：编辑绑定、删除。

---

## 7. 错误处理与边界

- **隐藏库未配置 embedding**：上传成功入库；检索时该库不参与向量召回（与现有 KB 一致）。
- **folder 批次前缀匹配**：`folder_path` 以 `/` 结尾语义统一（照抄现有 `escapeLikeKeyword` 范式）；空路径批次 = 整个通用库（禁止，folder 上传必带根目录）。
- **绑定到临时/不存在/跨租户 KB**：`SetBindings` 校验拒绝。
- **删除批次**：先解绑再删文档；部分失败回滚 bindings 不动（幂等重试）。
- **并发懒创建隐藏库**：singleflight + 唯一约束兜底。
- **检索注入去重**：KB 自身文档与通用文档 id 取并集去重。

---

## 8. 测试

- **后端单测**：
  - `ensureUniversalDocsKB` 幂等 + 并发安全。
  - `CreateFileBatch` / `CreateFolderBatch` 落库（复用真实 sqlite 内存库，参照现有 repo 测试）。
  - `SetBindings` 校验拒绝跨租户/临时库。
  - `ResolveBoundKnowledgeIDs`：file 批次取 items、folder 批次前缀匹配、返回 `UniversalKBID` + `ByTargetKB`。
  - `buildSearchTargets` 注入：@ KB 时出现以隐藏库为 `KnowledgeBaseID` 的 knowledge target，携带绑定文档 id；无绑定时不注入。
  - `DeleteBatch` 清理 items/bindings/文档。
- **迁移**：双库迁移可跑通；bump `expectedSQLiteMigrationVersion`。
- **前端单测**：绑定弹窗勾选/预勾选逻辑；通用 tab 渲染；上传事件→API 调用参数。

---

## 9. 影响面与风险

- **改动既有链路仅一处**：`buildSearchTargets` 追加注入（有单测覆盖，越界与去重逻辑明确）。
- **新表 3 张 + 双库迁移**：与现有 project 迁移同批次风格。
- **隐藏库出现在后台管理**：`is_temporary` 已被多数列表排除；需确认后台 KB 管理页也过滤临时库（已有 `handler/knowledgebase.go:1903` 对 `IsTemporary` 的处理，复核即可）。
- **性能**：`ResolveBoundKnowledgeIDs` 每次检索一次查询（bindings + items/前缀），可用 `targetKB -> batch` 的索引优化；对无绑定的 KB 直接短路。
