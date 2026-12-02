# 知识三态生命周期模型 · 设计文档

> 面向赛题 05《为知识密集型、多项目并行团队构建知识问答 Agent Harness》
> 缺口 G1：知识三态生命周期模型（历史结论 / 当前生效 / 待确认变化 / 已过期 / 被取代）
> 当前问题：知识无状态字段，检索不区分新旧
> 基线：WeKnora v0.9.1（Go + Gin + GORM，前端 Vue3 + TDesign）
> 日期：2026-12-02

---

## 1. 背景与目标

WeKnora 的 `Knowledge`（文档）实体已有 `CustomMetadata`、`ParseStatus`、`EnableStatus` 等字段，但**没有任何“生命周期状态”**，检索时也不区分新旧——一份已过期的旧策略和当前生效策略会以相同权重被召回。

本设计给每份文档增加一条**生命周期状态**与**有效期**，并让检索默认只召回“当前生效”的知识，从而解决“沿用过期信息 / 误用被取代结论”的核心痛点。

### 目标（本期范围）

1. 文档级状态字段：`historical / active / pending / expired / superseded`（五态）。
2. 有效期：`valid_from` / `valid_to`；`active` 且 `valid_to` 已过时，**读时虚拟判为 `expired`**（不落库改写）。
3. 检索默认只召回 `active` 且未过期的文档；显式请求可放宽以查看历史/待确认。
4. 列表筛选、编辑表单、状态徽标（前端）。
5. 双库迁移（Postgres + SQLite）。

### 非目标（YAGNI，明确排除）

- 自动取代关系推理 / 基于相似度推荐“取代”。
- 后台定时把 `expired` 落库（本期用读时计算）。
- `pending` 的 confirm/reject 专用接口（`pending` 仅作状态值，用户手动改成 `active` 即可）。
- 独立“生命周期管理”页面。
- 向量库 schema 改动或索引重建。

---

## 2. 数据模型

### 2.1 新增字段（`internal/types/knowledge.go` 的 `Knowledge` 结构体）

| 字段 | Go 类型 | DB 列 | 说明 |
|---|---|---|---|
| `LifecycleStatus` | `string` | `lifecycle_status varchar(16) NOT NULL DEFAULT 'active'` | 五态之一 |
| `ValidFrom` | `*time.Time` | `valid_from TIMESTAMPTZ/DATETIME` | 生效起点，可空=立即 |
| `ValidTo` | `*time.Time` | `valid_to TIMESTAMPTZ/DATETIME` | 失效终点，可空=长期 |
| `SupersededBy` | `string` | `superseded_by varchar(36) NOT NULL DEFAULT ''` | 被哪份文档取代（血缘，手动填） |
| `LifecycleNote` | `string` | `lifecycle_note varchar(500) NOT NULL DEFAULT ''` | 状态备注/变更说明 |

序列化字段（不入库）：

| 字段 | 类型 | 说明 |
|---|---|---|
| `EffectiveStatus` | `string`，`gorm:"-" json:"effective_lifecycle_status"` | 服务层组装时用 `EffectiveLifecycleStatus(now)` 填充，前端直接读，无需自己算过期 |

### 2.2 状态常量与纯函数

```go
const (
    LifecycleStatusHistorical = "historical" // 历史结论
    LifecycleStatusActive     = "active"     // 当前生效
    LifecycleStatusPending    = "pending"    // 待确认变化
    LifecycleStatusExpired    = "expired"    // 已过期
    LifecycleStatusSuperseded = "superseded" // 被取代
)

// LifecycleStatuses 列出全部合法状态（供校验与前端枚举）。
var LifecycleStatuses = []string{...}

func IsValidLifecycleStatus(s string) bool

// EffectiveLifecycleStatus 读时虚拟计算：
//   - 显式 status != active → 原样返回（historical/pending/expired/superseded）
//   - status == active 且 ValidTo 非空且 now >= ValidTo → expired
//   - 否则 active
func (k *Knowledge) EffectiveLifecycleStatus(now time.Time) string

// IsSearchableAt 检索/列表判断是否可被“当前生效”召回：
//   EffectiveLifecycleStatus(now) == active &&
//   (ValidFrom == nil || now >= *ValidFrom)
func (k *Knowledge) IsSearchableAt(now time.Time) bool
```

**边界约定**：`now == *ValidTo` 视为已过期（半开区间 `[ValidFrom, ValidTo)`）。`ValidFrom` 在未来视为尚未生效，`IsSearchableAt` 返回 false。

### 2.3 默认值（`BeforeCreate`）

新增行 `LifecycleStatus` 为空时置 `active`；`SupersededBy` / `LifecycleNote` 保持零值。迁移对存量行 `DEFAULT 'active'`，因此存量文档升级后自动为“当前生效”。

---

## 3. 检索过滤

### 3.1 方案 A：后置过滤（主路径）

在 `internal/application/service/knowledgebase_search_results.go` 的 `processSearchResultsAtRevisions` 中，候选筛选循环已经批量加载了 `knowledgeMap[chunk.KnowledgeID]`。在此处加一次状态判断：

```go
// includeStates 是本函数新增的入参（来自 SearchParams.IncludeLifecycleStates）。
now := time.Now()
// includeStates 为空 → 只召回当前生效；非空 → 只召回这些（读时计算后的）状态。
allowed := lifecycleAllowFilter(includeStates)
...
for _, chunk := range chunks {
    knowledge := knowledgeMap[chunk.KnowledgeID]
    if knowledge == nil || knowledge.ParseStatus == types.ParseStatusCancelled {
        continue
    }
    if !allowed(knowledge, now) {
        continue
    }
    candidates = append(candidates, chunk)
    chunkIDs = append(chunkIDs, chunk.ChunkID)
}
```

其中 `lifecycleAllowFilter` 返回一个判定闭包：

- 参数为空：`func(k, now) bool { return k.IsSearchableAt(now) }`
- 参数非空：`func(k, now) bool { return slices.Contains(states, k.EffectiveLifecycleStatus(now)) }`

> `IncludeLifecycleStates` 需要从 `SearchParams` 一路传到 `processSearchResultsAtRevisions`。`processSearchResults` / `processSearchResultsAtRevisions` 各增加一个 `includeStates []string` 参数，并从 `params.IncludeLifecycleStates` 透传。**两个入口都要改**：
> - `knowledgebase_search.go:199`（`HybridSearch` 常规路径）
> - `knowledgebase_search_rerank.go:131`（`HybridSearchWithRerank` 路径，否则带 rerank 的检索会绕过状态过滤）
>
> `knowledgebase_search_rerank.go:228` 的 `processSearchResultsAtRevisions` 调用是 rerank 后按 revision 重建 primary 行，同样透传该参数。

被过滤的 chunk 不进 `candidates`，**自然不占用 `primaryLimit` 名额**，也不会成为上下文扩展的种子。

**优点**：单点改动，对全部向量/关键词引擎（pg / es / milvus / qdrant / weaviate / tencentvectordb …）统一生效，**零 retriever 改动**。

### 3.2 方案 B：`ExcludeKnowledgeIDs` 预排除（可选优化）

`RetrieveParams.ExcludeKnowledgeIDs` 已被多数引擎支持（postgres/es/milvus/qdrant/weaviate/tencentvectordb/doris 均有实现）。在 `knowledgebase_search_service.go` 的 `buildRetrievalParams` 前，用一次轻量查询取出该 KB 下所有“非当前生效”的 `knowledge_id`，填入 `ExcludeKnowledgeIDs`，减少召回池名额浪费。

- 该查询失败时**静默降级**为纯方案 A（不阻断检索）。
- 若某引擎未实现 `ExcludeKnowledgeIDs`，行为退化为方案 A，正确性不受影响。

**两方案叠加**：A 保证正确性，B 只做召回效率优化。

### 3.3 显式放宽

`types.SearchParams` 新增：

```go
// IncludeLifecycleStates 非空时，检索只召回这些状态的文档
// （含 expired 的读时计算值）。空 = 默认只召回当前生效。
IncludeLifecycleStates []string `json:"include_lifecycle_states,omitempty"`
```

- 空值：`includeAllStates=false`，只回 `active` 且未过期。
- 非空：只回 `EffectiveLifecycleStatus ∈ IncludeLifecycleStates` 的文档（例如 `["historical","pending"]` 查看历史与待确认）。

`SearchParams` 在 `chat_pipeline/search.go` 的两个构造点（combined / singleTarget）透传，默认零值即当前行为。

---

## 4. 后端 CRUD

### 4.1 迁移

新增两份（版本号紧接现有最大号）：

- `migrations/versioned/000138_knowledge_lifecycle.up.sql` / `.down.sql`（Postgres）
- `migrations/sqlite/000054_knowledge_lifecycle.up.sql` / `.down.sql`（SQLite）

up 内容（Postgres 示例；SQLite 把 `TIMESTAMPTZ`→`DATETIME`，`BOOLEAN` 风格不涉及）：

```sql
ALTER TABLE knowledges ADD COLUMN lifecycle_status VARCHAR(16) NOT NULL DEFAULT 'active';
ALTER TABLE knowledges ADD COLUMN valid_from TIMESTAMPTZ;
ALTER TABLE knowledges ADD COLUMN valid_to TIMESTAMPTZ;
ALTER TABLE knowledges ADD COLUMN superseded_by VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN lifecycle_note VARCHAR(500) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_lifecycle_status ON knowledges(lifecycle_status);
CREATE INDEX IF NOT EXISTS idx_knowledges_superseded_by ON knowledges(superseded_by);
```

down 为对应 `DROP COLUMN` / `DROP INDEX`。

> 实际表名以 `types.Knowledge` 的 `TableName()` 为准（默认 `knowledges`），实现时以仓库现状核对。

### 4.2 列表筛选（`internal/types/knowledge.go` + `internal/application/repository/knowledge.go`）

`KnowledgeListFilter` 新增：

```go
// LifecycleStatus 非空时只保留这些（读时计算后的）状态的文档。
LifecycleStatus []string
```

`applyKnowledgeListFilter` 追加。注意“过期”是**读时虚拟值**，所以按状态筛选时必须把 `active + valid_to<=now` 的行算作 `expired`，SQL 要显式展开：

```go
if len(filter.LifecycleStatus) > 0 {
    now := time.Now()
    var clauses []string
    var args []any
    for _, s := range filter.LifecycleStatus {
        switch s {
        case types.LifecycleStatusActive:
            // 当前生效：status=active 且未到期
            clauses = append(clauses, "(lifecycle_status = ? AND (valid_to IS NULL OR valid_to > ?))")
            args = append(args, types.LifecycleStatusActive, now)
        case types.LifecycleStatusExpired:
            // 已过期：显式 expired，或 active 但已到期
            clauses = append(clauses,
                "(lifecycle_status = ? OR (lifecycle_status = ? AND valid_to IS NOT NULL AND valid_to <= ?))")
            args = append(args, types.LifecycleStatusExpired, types.LifecycleStatusActive, now)
        default: // historical / pending / superseded：显式状态匹配
            clauses = append(clauses, "lifecycle_status = ?")
            args = append(args, s)
        }
    }
    query = query.Where("("+strings.Join(clauses, " OR ")+")", args...)
}
```

- 若 `LifecycleStatus` 为空：**不改变现有默认行为**（列表默认展示全部状态，便于管理），但每行带出 `EffectiveStatus` 供前端显示徽标。

> 这条“虚拟过期”展开规则同样适用于检索后置过滤（§3.1）——`IsSearchableAt` 内部就是 `status==active && 未到期`，逻辑一致。

> 设计取舍：**列表默认不隐藏非 active 文档**（管理视角需要看到历史/过期），只有“检索”默认只回 active。这与“检索不区分新旧”的问题诉求一致——问题在检索，不在管理列表。

### 4.3 更新接口（`internal/handler/knowledge.go` + `internal/application/service/knowledge.go`）

`UpdateKnowledgeRequest` 新增（全部指针，省略=不改）：

```go
LifecycleStatus *string    `json:"lifecycle_status"`
ValidFrom       *time.Time `json:"valid_from"`
ValidTo         *time.Time `json:"valid_to"`
SupersededBy    *string    `json:"superseded_by"`
LifecycleNote   *string    `json:"lifecycle_note"`
```

service `UpdateKnowledge` 增加校验：

1. `LifecycleStatus` 非空时必须 ∈ 五态，否则 `BadRequest`。
2. 合并后的 `ValidFrom` 与 `ValidTo` 若都非空，必须 `ValidFrom < ValidTo`，否则 `BadRequest`。
3. `LifecycleNote` 长度 ≤ 500 runes。
4. `SupersededBy` 非空时不强制目标存在（血缘可指向任意 id），但长度 ≤ 36。

写库沿用现有 `repo.UpdateKnowledge`（整行 Save，`omitFieldsOnUpdate` 已排除 `DeletedAt`/`PendingSubtasksCount`，不冲突）。

### 4.4 读取与响应

- `ListKnowledge` / `GetKnowledge` 无需改 handler 结构；`Knowledge` 序列化已含新字段。
- 在 service 层组装返回前，为每个 `Knowledge` 填 `EffectiveStatus = EffectiveLifecycleStatus(time.Now())`（列表在 `ListPagedKnowledgeByKnowledgeBaseID` 循环里填；详情在 `GetKnowledgeByID` 返回前填）。前端直接读 `effective_lifecycle_status`。

### 4.5 路由

复用现有 `PUT /api/v1/knowledge/:id`（`UpdateKnowledge`），**不新增路由**。权限沿用现有 `OwnedKnowledgeKBOrAdmin + KBAccessWrite`。

---

## 5. 前端

### 5.1 API 层（`frontend/src/api/knowledge-base/`）

- `index.ts` `ListKnowledgeFilesParams` 新增 `lifecycle_status?: string`。
- `knowledgeFileListQuery.ts` 追加 `if (params.lifecycle_status) query.append('lifecycle_status', params.lifecycle_status);`。
- `index.ts` 新增：

```ts
export interface UpdateKnowledgeLifecycleParams {
  lifecycle_status?: LifecycleStatus;
  valid_from?: string | null;
  valid_to?: string | null;
  superseded_by?: string;
  lifecycle_note?: string;
}
export function updateKnowledgeLifecycle(id: string, data: UpdateKnowledgeLifecycleParams) {
  return put(`/api/v1/knowledge/${id}`, data);
}
```

- 新增 `export type LifecycleStatus = 'historical' | 'active' | 'pending' | 'expired' | 'superseded';`（可放 `index.ts` 或新建 `lifecycle.ts`）。

### 5.2 类型

`DocumentListView.vue` / `DocumentCardView.vue` 的 `KnowledgeItem` 接口新增：

```ts
lifecycle_status?: LifecycleStatus;
effective_lifecycle_status?: LifecycleStatus;
valid_from?: string | null;
valid_to?: string | null;
```

### 5.3 状态徽标

- 新增纯函数 `frontend/src/utils/knowledgeLifecycle.ts`：`lifecycleLabel(status, t)` 与 `lifecycleColor(status)`（active=green, pending=orange, expired=gray, historical=blue, superseded=purple）。
- `DocumentCardView.vue`：文件名旁渲染状态 chip，用 `effective_lifecycle_status`。
- `DocumentListView.vue`：表格增加“生命周期”列。
- 文案进 `frontend/src/i18n/locales/{zh-CN,zh-TW,en-US,ja-JP,ko-KR}/knowledge.ts` 的 `knowledgeBase.lifecycle.*` 命名空间。

### 5.4 筛选器

`KnowledgeBase.vue` 在现有 `parse_status` 筛选下拉旁增加“生命周期”下拉（复用同一 filter state 与 `listKnowledgeFiles` 调用），选项来自 `LifecycleStatuses`。

### 5.5 编辑表单

在现有文档编辑/元数据入口新增“生命周期”区块：

- 状态下拉（五态）。
- `valid_from` / `valid_to` 日期时间选择器（TDesign `DatePicker`）。
- `lifecycle_note` 文本输入。
- 保存调 `updateKnowledgeLifecycle`，成功后刷新列表项。

---

## 6. 测试策略

### 6.1 Go 单测

| 文件 | 覆盖 |
|---|---|
| `internal/types/knowledge_lifecycle_test.go` | `EffectiveLifecycleStatus` / `IsSearchableAt` 边界：`valid_to` 恰好等于 now、nil、pending、superseded、`valid_from` 在未来 |
| `internal/application/repository/knowledge_list_filter_test.go`（追加） | `LifecycleStatus` 过滤 SQL、含 `expired` 时有效期条件叠加 |
| `internal/application/service/knowledgebase_search_results_test.go`（追加或新建） | 非 active chunk 被过滤且不占 primaryLimit；`IncludeLifecycleStates` 放宽生效 |
| `internal/database/migration_sqlite_versioned_schema_test.go`（追加） | 000054 后 `knowledges` 含 `lifecycle_status` 等列 |

### 6.2 前端单测

| 文件 | 覆盖 |
|---|---|
| `frontend/src/api/knowledge-base/knowledgeFileListQuery.test.ts`（追加） | `lifecycle_status` 进入 query string |
| `frontend/src/utils/knowledgeLifecycle.test.ts`（新建） | 状态→文案/颜色映射 |

### 6.3 端到端冒烟

上传两份同主题文档（A=active，B=historical）→ 提问 → 只召回 A 的 chunk；把 A 改 historical、B 改 active → 再问 → 只召回 B。列表徽标与筛选随状态正确变化。

---

## 7. 影响面与风险

| 风险 | 说明 | 缓解 |
|---|---|---|
| 存量数据 | 迁移后全部 `active` | `DEFAULT 'active'`，无需回填 |
| 列表默认行为 | 管理列表默认仍展示全部状态 | 明确取舍：问题在检索不在列表；徽标让状态可见 |
| 召回池浪费 | 被过滤 chunk 仍占向量 TopK 名额 | 方案 B 的 `ExcludeKnowledgeIDs` 预排除兜底；5× 过采样下影响可忽略 |
| 时区 | `valid_to` 比较 | 统一用 `time.Now()` 与 UTC 存储，比较在同一时区语义下进行 |
| 引擎差异 | 个别向量引擎未实现 `ExcludeKnowledgeIDs` | 正确性由方案 A 保证，B 仅为优化 |

---

## 8. 文件改动清单（预计）

**后端**
- `internal/types/knowledge.go`（字段 + 常量 + 纯函数 + `BeforeCreate`）
- `internal/types/search.go`（`SearchParams.IncludeLifecycleStates`）
- `internal/application/repository/knowledge.go`（`applyKnowledgeListFilter`）
- `internal/application/service/knowledge.go`（`UpdateKnowledge` 校验、列表/详情填 `EffectiveStatus`）
- `internal/application/service/knowledgebase_search_results.go`（后置过滤，新增参数）
- `internal/application/service/knowledgebase_search_rerank.go`（透传过滤参数）
- `internal/application/service/knowledgebase_search.go`（可选：`ExcludeKnowledgeIDs` 预排除）
- `internal/handler/knowledge.go`（`UpdateKnowledgeRequest` 字段）
- `internal/application/service/chat_pipeline/search.go`（透传 `IncludeLifecycleStates`）
- `migrations/versioned/000138_*`、`migrations/sqlite/000054_*`
- 对应 `_test.go`

**前端**
- `frontend/src/api/knowledge-base/index.ts`、`knowledgeFileListQuery.ts`
- `frontend/src/utils/knowledgeLifecycle.ts`（新建）
- `frontend/src/views/knowledge/KnowledgeBase.vue`
- `frontend/src/views/knowledge/components/DocumentListView.vue`、`DocumentCardView.vue`
- `frontend/src/i18n/locales/*/knowledge.ts`（5 语言）

---

## 9. 验收标准

1. 新上传文档默认 `active`，列表显示“当前生效”徽标。
2. 编辑文档为 `historical` / `pending` / `superseded` / 设置未来 `valid_to`，列表徽标随之变化。
3. 提问检索时，只有 `active` 且未过期的文档被召回；把一份文档改成 `historical` 后，同一问题不再召回它。
4. `valid_to` 到期后（模拟 now > valid_to），该文档在检索中自动被视为过期，无需人工改状态。
5. 列表可按生命周期状态筛选。
6. Postgres 与 SQLite 两套迁移均可正向执行并回滚。
7. 新增 Go 单测与前端单测通过。
