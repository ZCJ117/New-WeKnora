# 共享空间 · 文件级上传人标识 + 通用文档跨空间联动 · 设计文档

> 面向需求（用户原话归纳）：
> 1. 共享空间（organization）里，成员上传文档或文件夹时，要标注**是谁上传的**，标识颗粒度细化到**每个文件**。
> 2. 管理员把自己的知识库共享到共享空间后，管理员的「通用」区里**绑定到该知识库**的文件/文件夹，要**自动**出现在其他成员工作空间的「通用」区，并显示上传人。
>
> 基线：WeKnora（Go + Gin + GORM，前端 Vue3 + Pinia + TDesign），通用文档设计基线见
> `docs/superpowers/specs/2026-12-02-universal-documents-design.md`。
> 日期：2026-12-03

---

## 1. 背景与现状

| 概念 | 现状 |
|---|---|
| 共享空间 | `organizations`，成员是工作空间（tenant）粒度，角色 `admin/editor/viewer` |
| 知识库共享 | `kb_shares` 记录「KB ↔ 空间」，权限按 `min(共享权限, 空间角色, 租户角色)` 计算 |
| 共享 KB 写入 | 上传/编辑接口已要求 admin/editor（`validateKnowledgeBaseAccess` + 显式权限判断）；viewer 403 |
| 通用文档 | 每租户一个隐藏库 `__universal_docs__`（`is_temporary=true`）+ `universal_doc_batches`（含 `creator_id`，未展示名字）+ `universal_doc_bindings`（批次 ↔ 目标 KB，仅允许本租户 KB） |
| 文档上传人 | **不存在**：`knowledges` 表没有任何 creator/uploader 字段 |
| 通用文档可见性 | 严格按 `tenant_id` 隔离；检索注入只解析调用者本租户的绑定 |
| 跨租户预览 | KB 文档可通过 `access.ResolveKB` 走共享权限；隐藏通用库没有共享记录，成员访问会被拒 |

因此需要三块改动：**文件级上传人**、**通用批次 ↔ 共享 KB 的对称可见性**、**跨租户检索/预览/下载的访问解析**。

---

## 2. 关键决策（已与用户确认）

| # | 决策 | 结论 |
|---|---|---|
| D1 | 上传人展示范围 | **所有文档**都记录上传人；读接口有记录就展示，历史/同步渠道为空不展示 |
| D2 | 通用文档出现在成员「通用」区后的能力 | **展示 + 参与检索 + 可预览下载** |
| D3 | 共享空间内「通用批次 ↔ 共享 KB」可见性 | **对称（双向可见）**：批次绑定到某 KB 后，所有能访问该 KB 的人（含共享空间成员）都能在自己的「通用」区看到并被检索；editor+ 成员也可以把自己的通用文档绑定到共享 KB |
| D4 | 实现方式 | **查询时联动**（不复制文档/向量），可见性 = 批次绑定的目标 KB 是否对调用者可访问 |

---

## 3. 数据模型与迁移

### 3.1 `knowledges` 新增 `uploader_id`

```go
// types.Knowledge
// UploaderID is the user id of the authenticated account that created this
// entry; empty for sync/IM ingestion and rows created before this column.
UploaderID string `json:"uploader_id" gorm:"column:uploader_id;type:varchar(36);index"`
// UploaderName is the resolved display name; populated by read endpoints,
// never persisted.
UploaderName string `json:"uploader_name,omitempty" gorm:"-"`
```

- 迁移（双库）：
  - `migrations/versioned/000141_knowledge_uploader.up.sql` / `.down.sql`（PG）
    `ALTER TABLE knowledges ADD COLUMN IF NOT EXISTS uploader_id VARCHAR(36) NOT NULL DEFAULT '';`
    `CREATE INDEX IF NOT EXISTS idx_knowledges_uploader_id ON knowledges(uploader_id);`
  - `migrations/sqlite/000057_knowledge_uploader.up.sql` / `.down.sql`
    （沿用现有惯例：up 用 `ALTER TABLE knowledges ADD COLUMN uploader_id VARCHAR(36) NOT NULL DEFAULT '';`
    + `CREATE INDEX IF NOT EXISTS`；down 用 `ALTER TABLE knowledges DROP COLUMN uploader_id;`，
    与 `000054_knowledge_lifecycle` / `000055_projects` 一致）。
  - `internal/database/migration_sqlite_versioned_schema_test.go`：
    `expectedSQLiteMigrationVersion` 56 → 57。
- 选择文件行级别的理由：满足「细化到每个文件」；文件夹上传的每个成员文件天然各有一行；
  通用文件夹批次内的文件同样带各自的上传人。

### 3.2 `UniversalDocBatchView` / `UniversalDocDocumentView` 扩展

```go
type UniversalDocBatchView struct {
    // 既有字段...
    CreatorID       string `json:"creator_id,omitempty"`
    CreatorName     string `json:"creator_name,omitempty"`
    OwnerTenantID   uint64 `json:"owner_tenant_id"`
    OwnerTenantName string `json:"owner_tenant_name,omitempty"`
    FromShared      bool   `json:"from_shared,omitempty"` // 批次属于其他工作空间
}

type UniversalDocDocumentView struct {
    // 既有字段...
    UploaderID   string `json:"uploader_id,omitempty"`
    UploaderName string `json:"uploader_name,omitempty"`
}
```

- `CreatorName` / `OwnerTenantName` / `UploaderName` 均由 **handler 层批量补全**
  （`UserService.GetUsersByIDs`、`TenantService.GetTenantsByIDs`），service 保持纯数据逻辑。
- 外来批次的 `BoundKBIDs` = 该批次 bindings ∩ 调用者可访问 KB 集合（不泄漏未授权 KB id）。

---

## 4. 上传人写入

- 新增 helper（service 层）：`uploaderIDFromContext(ctx) string`，读取
  `types.UserIDContextKey`，无则空串。
- 在 `knowledge_create.go` 所有构造 `types.Knowledge` 的创建路径（file / file-url /
  URL / manual / passage 内部路径）写入 `UploaderID`。数据源同步、IM、MCP 端点等无登录
  用户上下文的调用自然为空。
- 通用文档上传复用同一机制（`UniversalDocHandler` 的 ctx 已带用户 id）。
- **孤儿收养**（`adoptOrphanKnowledge`）：收养时把 `uploader_id` 更新为当前上传人，保证
  「批次 → 文件」上传人一致。
- 重复文件返回 409 的路径不修改既有行（除非收养成功）。

---

## 5. 读取与展示

### 5.1 后端补名

| 接口 | 补全内容 | 方式 |
|---|---|---|
| `GET /knowledge-bases/:id/knowledge`（`ListKnowledge`） | 每行 `uploader_name` | `PageResult.Data` 是 `interface{}`（实际为 `[]*types.Knowledge`），handler 做类型断言后收集本页非空 `uploader_id`，`GetUsersByIDs` 一次批量解析；只填空，不报错 |
| `GET /universal-docs`（`ListBatches`） | `creator_name`、`owner_tenant_name` | 同上 + `GetTenantsByIDs` |
| `GET /universal-docs/:batchId/documents` | 每行 `uploader_name` | 同上 |

用户/租户解析失败时静默留空（不影响列表可用性）。

### 5.2 前端展示

- **知识库文档卡片**（`DocumentCardView.vue`）：hover 卡片弹层（已有 `created_at` /
  `file_size` 的 `.card-popover-meta`）增加「上传者：{name}」。
- **知识库文档列表**（`DocumentListView.vue`）：`.row-file-meta` 行增加
  「上传者：{name}」（分隔符沿用 `·`）。
- **通用面板**（`UniversalDocPanel.vue`）：
  - 批次卡片增加上传人行（`creator_name`）；文件夹内文件卡片展示各自 `uploader_name`；
  - `from_shared` 批次增加「来自共享空间 · {owner_tenant_name}」徽标，并隐藏「编辑绑定 /
    删除」菜单项，保留「预览 / 下载」；
  - 面板按「我的通用文档 / 来自共享空间」两段展示（简单分组，不改卡片结构）。
- i18n：6 个语言文件新增
  `universalDocs.uploadedBy`、`universalDocs.fromShared`、
  `knowledgeBase.uploadedBy`、`knowledgeBase.unknownUploader`（备用）。

---

## 6. 共享空间联动：可见性与绑定

### 6.1 可访问 KB 集合（调用者视角）

```
accessibleKBIDs(caller) = ListKnowledgeBasesByTenantID(caller.TenantID)  // 排除临时库
                        ∪ { kb.id | kb ∈ ListSharedKnowledgeBases(caller.TenantID, caller.Role)
                                且 Permission 有效 }
```

说明：经共享智能体（shared agent）可见的 KB 不在本期范围内（通用批次不随智能体传播）。

### 6.2 `ListBatches` 扩展（对称可见性）

签名改为 `ListBatches(ctx, caller types.Caller)`：

1. 本租户批次：现有 `ListBatchesByTenant`，`FromShared=false`。
2. 外来批次：新增仓储方法
   `ListBindingsByTargetKBsAllTenants(ctx, accessibleKBIDs)`（无 tenant 过滤），过滤
   `binding.TenantID != caller.TenantID` → 按 batch 去重 → 每个批次校验其所属租户存在；
   `FromShared=true`，`OwnerTenantID=batch.TenantID`。
3. 绑定即发布：绑定关系视为**批次所有者对该 KB 受众的主动发布**。撤销 KB 共享/退出空间后，
   该 KB 从 `accessibleKBIDs` 消失，外来批次随之不可见；不额外校验「批次所有者当前是否仍有
   权访问该 KB」（否则会导致内容因所有者被移出而静默消失）。
4. 排序：本租户在前、外来在后；段内沿用 `created_at DESC`。

### 6.3 `SetBindings` 允许共享 KB

- 目标 KB 校验改为：
  - `kb.IsTemporary` → 拒绝（400）；
  - `kb.TenantID == caller.TenantID` → 允许；
  - 否则 `CheckTenantKBPermission(ctx, kbID, caller.TenantID, caller.Role)` 必须返回
    `shared && permission ≥ editor`，否则拒绝（400）。
- 调用者身份通过 `types.CallerFromContext(ctx)` 获取（middleware 已注入）。
- 删除/修改批次的接口保持租户内（`GetBatchByIDAndTenant` → 外来批次 404），外来批次只读。

### 6.4 绑定弹窗（前端）

- 数据源 = `listKnowledgeBases()` ∪ `orgStore.sharedKnowledgeBases`（按 `permission ≥ editor`
  过滤），去重；共享 KB 行显示「空间名」后缀。
- 保存仍调 `PUT /universal-docs/:batchId/bindings`。

---

## 7. 检索注入（成员 @ 共享 KB 时召回所有绑定通用文档）

### 7.1 解析结果结构

```go
// types.UniversalDocResolve 语义升级为按来源租户分组
type UniversalDocResolve struct {
    ByTenant map[uint64]*UniversalDocTenantResolve
}
type UniversalDocTenantResolve struct {
    UniversalKBID string
    ByTargetKB    map[string][]string // targetKB -> doc ids（该来源租户的绑定）
}
```

### 7.2 解析逻辑

`ResolveBoundKnowledgeIDs`（无 tenant 过滤版）：

1. `ListBindingsByTargetKBsAllTenants(ctx, targetKBIDs)`（targetKBIDs 已由
   `buildSearchTargets` 完成 viewer+ 权限校验，越界 KB 不会进入）。
2. 按 `binding.TenantID` 分组 → 每租户找隐藏通用库（带缓存）→ file 批次取 items、
   folder 批次按 `folder_path` 前缀查文档 id（沿用现有逻辑）。
3. 无绑定 / 无隐藏库 → 短路返回空。

### 7.3 注入（`buildSearchTargets`）

- 每个来源租户生成 **一个** `SearchTarget{Type: knowledge, KnowledgeBaseID: 该租户隐藏库,
  TenantID: 来源租户, KnowledgeIDs: 合并去重后的文档 ids, DisableRecallThresholds: true,
  UniversalDocsByKB: tenantResolve.ByTargetKB}`。
- `UniversalDocsByKB` 的合并语义不变：`search_knowledge` 工具按用户选中的 KB 收窄
  `KnowledgeIDs` 时仍能正确匹配（每个 target 持有自己租户的映射）。
- 保留原约束：仅对完整检索（fullKBIDs）注入；file/folder 成员解析、去重、短路逻辑不变。

### 7.4 检索目标租户正确性

隐藏库的向量空间由批次所属租户的 embedding 模型生成，`SearchTarget.TenantID` 必须是
**批次所属租户**（与现有共享 KB 跨租户检索一致）。多个来源租户 → 多个 target，
下游 `searchByTargets` 逐 target 检索，不改检索器。

---

## 8. 跨租户预览 / 下载

### 8.1 统一访问解析（`internal/application/access/universal_docs.go` 新增）

```go
type UniversalDocBatchLookup interface {
    ListBatchesByKnowledge(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) ([]*types.UniversalDocBatch, error)
    ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error)
}

// KBGetter 转交目标 KB 的元数据（tenant 归属），实现由 KB service 提供。
type KBGetter interface {
    GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error)
}

// ResolveUniversalKnowledge 判定：knowledge 是否位于隐藏通用库，且其所属批次
// 绑定的任一目标 KB 对调用者可访问；返回最高有效权限与批次所属租户。
func ResolveUniversalKnowledge(
    ctx context.Context,
    request KBRequest,
    knowledge *types.Knowledge,
    kb *types.KnowledgeBase,
    required types.OrgMemberRole,
    batches UniversalDocBatchLookup,
    kbLookup KBGetter,
    shares KBShareLookup,
) (*KBAccess, error)
```

新增仓储方法（`UniversalDocRepository`）：

```go
// ListBatchesByKnowledge 返回「该文件所属」的活跃批次：file 批次按 items 命中，
// folder 批次按 batch id == folderRoot（folder_path 首段）命中。
ListBatchesByKnowledge(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) ([]*types.UniversalDocBatch, error)
// ListBindingsByTargetKBsAllTenants 不做租户过滤，供共享场景解析所有来源租户的绑定。
ListBindingsByTargetKBsAllTenants(ctx context.Context, targetKBIDs []string) ([]*types.UniversalDocBinding, error)
```

判定步骤：

1. 校验 `kb.ID == knowledge.KnowledgeBaseID && kb.TenantID == knowledge.TenantID &&
   kb.IsTemporary && kb.Name == types.UniversalDocsKBName`；不满足 → `ErrForbidden`。
2. `folderRoot = strings.SplitN(knowledge.FolderPath, "/", 2)[0]`；查所属批次
   （file 批次 = items 命中；folder 批次 = batch id 等于 folderRoot）。
3. 对每个批次的每条 binding：加载目标 KB：
   - 目标 KB 属于调用者租户 → `admin`；
   - 否则 `shares.CheckTenantKBPermission`（有效权限，含租户角色封顶）→ `viewer+` 有效。
4. 取最高有效权限；无 → `ErrForbidden`。
5. 返回 `KBAccess{KnowledgeBase: kb, Caller, EffectiveTenantID: kb.TenantID（批次租户）,
   Permission: 最高有效权限, operationPermission: required}`。

### 8.2 路由守卫（middleware）

`/knowledge/:id`、`/knowledge/:id/stages|spans`、`/knowledge/:id/preview`、
`/knowledge/:id/download`、`/chunks/:knowledge_id` 目前由
`KBAccessReadFromKnowledgeIDParam` / `...Write...` 守卫，在 handler 之前即拒绝隐藏库。
新增守卫变体（`RequireKBAccessFromKnowledgeID`）：

1. 先按 knowledge id 解析 knowledge → 父 KB；
2. 走现有 `access.ResolveKB`；成功即返回；
3. 失败为 `ErrForbidden` 时调用注入的回退接口（由 `universalDocService` 实现）：

   ```go
   // middleware 包内定义，避免依赖具体 service 类型
   type UniversalKnowledgeAccess interface {
       ResolveKnowledgeAccess(ctx context.Context, caller types.Caller, knowledge *types.Knowledge,
           kb *types.KnowledgeBase, required types.OrgMemberRole) (tenantID uint64, permission types.OrgMemberRole, err error)
   }
   ```

   成功则构造 `access.KBAccess{KnowledgeBase: kb, Caller, EffectiveTenantID: tenantID, Permission: permission}`
   并 stash（`KBAccessContextKey`）+ 重写执行租户；
4. 其余错误映射保持现状。

路由调整：**不**放宽既有 `KBAccessReadFromKnowledgeIDParam` / `...Write...` 工厂
（否则删除/编辑/重解析等写路由也会接受通用文档回退）。新增两个专用守卫变体，仅用于：

| 新守卫 | 路由 |
|---|---|
| `KBAccessReadFromKnowledgeIDParamWithUniversal`（viewer） | `GET /knowledge/:id`、`/:id/stages`、`/:id/spans`、`/:id/preview`、`GET /chunks/:knowledge_id` |
| `KBAccessWriteFromKnowledgeIDParamWithUniversal`（editor） | `GET /knowledge/:id/download` |

其余 knowledge/chunk 写路由保持原守卫（外来通用文档不可编辑/删除）。

`/knowledge/:id/download` 仍是 **editor** 门槛（与现有原文件下载策略一致，不借道放大权限）；
预览/元数据/分块为 viewer。

### 8.3 批量引用（`GetKnowledgeBatch` / 聊天来源）

`GetKnowledgeBatchWithSharedAccess` 的逐行判定增加回退：行的父 KB 为隐藏通用库时，
用 8.1 的判定（knowledgeService 注入 `UniversalDocRepository`，通过 access 包函数实现，
避免 service 依赖循环）。不通过的行继续丢弃。

### 8.4 通用面板自带接口

- `ListBatchDocuments(caller, batchID)`：本租户批次直接放行；外来批次校验
  「批次有任一绑定目标 KB ∈ 调用者可访问集合（viewer+）」；数据查询使用
  `batch.TenantID`。
- `DownloadBatch`：同一可见性判定；`GetKnowledgeFile` 用
  `WithExecutionTenant(ctx, batch.TenantID)` 读取原文件。
- 外来批次 ZIP 下载权限 = 调用者 **对该批次任一绑定 KB 的 editor+ 有效权限**
  （原文件下载边界，与 8.2 一致）；viewer 只可预览。
- `SetBindings` / `DeleteBatch` 对外来批次保持 404（只读）。

### 8.5 受限 API Key

路由守卫中的 `AuthorizeTenantAPIKeyKnowledgeBases` 与 handler 的
`requireTenantAPIKeyKnowledgeBase` 保持现状：受限 API key 不在白名单内时不能访问隐藏库，
即**不**通过通用文档回退放行（机器身份不默认获得该能力）。

### 8.6 组件与依赖注入（后端装配）

| 组件 | 改动 |
|---|---|
| `access` 包 | 新增 `universal_docs.go`（`ResolveUniversalKnowledge` + `UniversalDocBatchLookup` / `KBGetter`） |
| `middleware` 包 | 新增 `UniversalKnowledgeAccess` 接口与 `RequireKBAccessFromKnowledgeID`（knowledge id → knowledge → KB → 正常解析 → 回退） |
| `router/rbac.go` | `rbacGuards` 新增 `universalDocAccess middleware.UniversalKnowledgeAccess` 字段；knowledge-ID 守卫工厂透传 |
| `router/router.go` | `RouterParams` 新增 `UniversalDocService interfaces.UniversalDocService`；`newRBACGuards(...)` 增参 |
| `routes_knowledge.go` | 仅 `/knowledge/:id`、`/:id/stages|spans`、`/:id/preview`、`/:id/download` 及 `chunks` 的 `/:knowledge_id` 读路由改用新守卫；写路由不动 |
| `universalDocService` | 构造新增 `kbShareService interfaces.KBShareService`；新增方法见下 |
| `UniversalDocRepository` | 新增 `ListBatchesByKnowledge`、`ListBindingsByTargetKBsAllTenants` |
| `knowledgeService` | 注入 `UniversalDocRepository`（仅 repository，避免与 universalDocService 循环依赖），`GetKnowledgeBatchWithSharedAccess` 使用 `access.ResolveUniversalKnowledge` 回退 |
| `UniversalDocHandler` | 构造新增 `userSvc interfaces.UserService`、`tenantService interfaces.TenantService`，用于补名 |
| `container` | dig 自动注入；确认 `NewUniversalDocService` / `NewUniversalDocHandler` 新参数可解析 |

`universalDocService` 接口变化：

```go
type UniversalDocService interface {
    ListBatches(ctx context.Context, caller types.Caller) ([]*types.UniversalDocBatchView, error)
    ListBatchDocuments(ctx context.Context, caller types.Caller, batchID string) ([]*types.UniversalDocDocumentView, error)
    // 既有上传/绑定/删除方法保留（DeleteBatch / SetBindings 仍是租户内语义）
    SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error
    DeleteBatch(ctx context.Context, tenantID uint64, batchID string) error
    // 跨租户解析：targetKBIDs 已由调用方完成权限校验
    ResolveBoundKnowledgeIDs(ctx context.Context, targetKBIDs []string) (*types.UniversalDocResolve, error)
    // 通用文档访问回退（middleware / 浏览面板 / 下载共用）
    ResolveKnowledgeAccess(ctx context.Context, caller types.Caller, knowledge *types.Knowledge,
        kb *types.KnowledgeBase, required types.OrgMemberRole) (uint64, types.OrgMemberRole, error)
    GetBatch(ctx context.Context, tenantID uint64, batchID string) (*types.UniversalDocBatch, error)
}
```

---

## 9. 前端改动清单

| 文件 | 改动 |
|---|---|
| `frontend/src/views/knowledge/components/DocumentCardView.vue` | hover 弹层增加「上传者」 |
| `frontend/src/views/knowledge/components/DocumentListView.vue` | 行 meta 增加「上传者」 |
| `frontend/src/views/knowledge/components/UniversalDocPanel.vue` | 批次卡片上传人行 / 空间徽标 / 仅我的批次显示管理菜单 / 分「我的 / 来自共享空间」两段 |
| `frontend/src/views/knowledge/components/UniversalDocBindDialog.vue` | 合并本租户 KB + 可编辑共享 KB |
| `frontend/src/api/universal-docs/index.ts` | 类型补 `creator_name` / `owner_tenant_name` / `from_shared` / `uploader_name` |
| `frontend/src/i18n/locales/*/universalDocs.ts`、`knowledge.ts` | 新增 key（6 语言） |

---

## 10. 错误处理与边界

- 上传人解析失败 / 用户已删除 → 名字留空，不报错。
- 历史文档 `uploader_id=''` → 不展示上传人。
- 外来批次绑定的 KB 全部失去访问权 → 批次从列表消失（下次加载）。
- 跨租户预览：`knowledge` 所属 KB 不是隐藏通用库 → 不走回退（防止借道）。
- 回退判定以「批次」为原子单位，不做逐文件权限。
- 同名批次不同租户：按 `tenant_id` 隔离，展示时带来源空间名。
- 迁移执行顺序：列新增先于代码读取；老代码读新列无影响（默认空）。

---

## 11. 测试

### 后端单测

- `uploader`: 创建 file/url/manual 写 `uploader_id`；无用户上下文留空；孤儿收养改写。
- `ListKnowledge` 补名：批量解析、缺失用户留空、分页结果正确。
- `ListBatches` 可见性：
  - 本租户批次全量；
  - 外来批次绑定到可访问共享 KB → 可见且 `from_shared=true`、`bound_kb_ids` 只含可访问 KB；
  - 绑定到无权限 KB → 不可见；
  - 撤销共享后不可见。
- `SetBindings`：共享 KB editor 可绑、viewer 拒绝、临时库拒绝、跨租户越权 KB 拒绝。
- `ResolveBoundKnowledgeIDs`：多租户分组、folder 前缀解析、无绑定短路、去重。
- `buildSearchTargets`：多来源租户生成多个 target；`UniversalDocsByKB` 正确；
  `narrowUniversalTarget` 仍工作（现有测试回归）。
- 跨租户访问解析：viewer 预览通过 / editor 下载通过 / viewer 下载 403 /
  未绑定 KB 403 / 非通用库不触发回退。
- `GetKnowledgeBatchWithSharedAccess`：外来通用文档被包含；无绑定被排除。
- `ListBatchDocuments` / `DownloadBatch` 外来批次：可见性判定、租户切换正确。

### 迁移

- 双库迁移可跑通；`expectedSQLiteMigrationVersion` = 57。

### 前端

- 通用面板分组与外来批次菜单隐藏；绑定弹窗合并共享 KB；上传人渲染（有/无）。

---

## 12. 影响面与风险

- **核心表变更**：`knowledges` 加列 + 索引，双库迁移；读写路径均在 service/handler 薄层。
- **访问路径扩展**：守卫新增通用文档回退，必须只对「隐藏通用库 + 有绑定且可访问」放行；
  非通用库保持原逻辑（单测覆盖越权用例）。
- **跨租户检索**：每次完整 KB 检索多一次跨租户绑定查询（按 `target_kb_id` 索引）；
  无绑定短路。来源租户数量通常 ≤ 空间成员数。
- **N+1**：批次数小，`GetBatchByIDAndTenant` 逐条加载可接受；如后续变大再加批量查询。
- **权限水位**：预览 viewer / 下载 editor，与现有 KB 原文件下载策略一致。
- **隐私**：跨租户展示用户名（`users.username` 全局唯一）；仅限有该 KB 访问权的成员可见。

---

## 13. 非目标（YAGNI）

- 不做实时推送（面板/检索时按需解析即满足「自动更新」）。
- 不做逐文件级权限（批次是原子单位）。
- 不做共享智能体（shared agent）可见 KB 的通用文档传播。
- 不回填历史文档的上传人。
- 不修改 `kb_shares` 语义与知识库共享 UI 本身。
- 不做通用批次的物化镜像/同步任务。
