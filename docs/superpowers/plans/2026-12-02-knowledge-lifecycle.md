# 知识三态生命周期（文档级） Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 WeKnora 的每份文档（`Knowledge`）增加生命周期状态与有效期，并让检索默认只召回“当前生效”的知识，解决“检索不区分新旧”的问题。

**Architecture:** 文档级状态字段（五态 + 有效期 + 血缘）挂在 `Knowledge` 表上；检索在 `processSearchResultsAtRevisions` 已批量加载 `knowledgeMap` 的位置做后置过滤（零向量库改动）；“已过期”由 `valid_to` 读时虚拟计算，不落库。前端在文档列表加徽标、筛选器与编辑表单。

**Tech Stack:** Go 1.26 + Gin + GORM；golang-migrate（Postgres + SQLite 双迁移）；Vue3 + Pinia + TDesign + vue-i18n；Go `testing`+`testify`；前端 `tsx --test`。

**Spec:** `docs/superpowers/specs/2026-12-02-knowledge-lifecycle-design.md`

## Global Constraints

- Go 模块路径：`github.com/Tencent/WeKnora`。
- 迁移双份：`migrations/versioned/`（Postgres，本计划编号 **000138**）与 `migrations/sqlite/`（SQLite，本计划编号 **000054**）。两份都要 up + down。
- 表名：`knowledges`（已确认）。
- 状态枚举值（verbatim）：`historical` / `active` / `pending` / `expired` / `superseded`。
- 有效期半开区间：`[valid_from, valid_to)`，`now == valid_to` 视为已过期。
- 列表接口默认**不隐藏**任何状态（管理视角），只有**检索**默认只回 `active` 且未过期。
- 不修改任何 `internal/application/repository/retriever/*` 的 SQL。
- Go 测试命令：`go test ./internal/<pkg>/ -run TestXxx -v`；全量：`go test ./...`。
- 前端测试命令：`cd frontend && npx tsx --test src/<path>/<file>.test.ts`。
- 每个 Task 结束都要能独立编译/通过测试。

---

### Task 1: 迁移文件（双库）

**Files:**
- Create: `migrations/versioned/000138_knowledge_lifecycle.up.sql`
- Create: `migrations/versioned/000138_knowledge_lifecycle.down.sql`
- Create: `migrations/sqlite/000054_knowledge_lifecycle.up.sql`
- Create: `migrations/sqlite/000054_knowledge_lifecycle.down.sql`

**Interfaces:**
- Produces: 数据库列 `knowledges.lifecycle_status / valid_from / valid_to / superseded_by / lifecycle_note`，索引 `idx_knowledges_lifecycle_status`、`idx_knowledges_superseded_by`。后续所有 Go 任务依赖这些列存在。

- [ ] **Step 1: 写 Postgres up 迁移**

`migrations/versioned/000138_knowledge_lifecycle.up.sql`：

```sql
ALTER TABLE knowledges ADD COLUMN lifecycle_status VARCHAR(16) NOT NULL DEFAULT 'active';
ALTER TABLE knowledges ADD COLUMN valid_from TIMESTAMPTZ;
ALTER TABLE knowledges ADD COLUMN valid_to TIMESTAMPTZ;
ALTER TABLE knowledges ADD COLUMN superseded_by VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN lifecycle_note VARCHAR(500) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_lifecycle_status ON knowledges(lifecycle_status);
CREATE INDEX IF NOT EXISTS idx_knowledges_superseded_by ON knowledges(superseded_by);
```

- [ ] **Step 2: 写 Postgres down 迁移**

`migrations/versioned/000138_knowledge_lifecycle.down.sql`：

```sql
DROP INDEX IF EXISTS idx_knowledges_superseded_by;
DROP INDEX IF EXISTS idx_knowledges_lifecycle_status;
ALTER TABLE knowledges DROP COLUMN IF EXISTS lifecycle_note;
ALTER TABLE knowledges DROP COLUMN IF EXISTS superseded_by;
ALTER TABLE knowledges DROP COLUMN IF EXISTS valid_to;
ALTER TABLE knowledges DROP COLUMN IF EXISTS valid_from;
ALTER TABLE knowledges DROP COLUMN IF EXISTS lifecycle_status;
```

- [ ] **Step 3: 写 SQLite up 迁移**

`migrations/sqlite/000054_knowledge_lifecycle.up.sql`（SQLite 用 `DATETIME`）：

```sql
ALTER TABLE knowledges ADD COLUMN lifecycle_status VARCHAR(16) NOT NULL DEFAULT 'active';
ALTER TABLE knowledges ADD COLUMN valid_from DATETIME;
ALTER TABLE knowledges ADD COLUMN valid_to DATETIME;
ALTER TABLE knowledges ADD COLUMN superseded_by VARCHAR(36) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN lifecycle_note VARCHAR(500) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_lifecycle_status ON knowledges(lifecycle_status);
CREATE INDEX IF NOT EXISTS idx_knowledges_superseded_by ON knowledges(superseded_by);
```

- [ ] **Step 4: 写 SQLite down 迁移**

`migrations/sqlite/000054_knowledge_lifecycle.down.sql`：

```sql
DROP INDEX IF EXISTS idx_knowledges_superseded_by;
DROP INDEX IF EXISTS idx_knowledges_lifecycle_status;
ALTER TABLE knowledges DROP COLUMN lifecycle_note;
ALTER TABLE knowledges DROP COLUMN superseded_by;
ALTER TABLE knowledges DROP COLUMN valid_to;
ALTER TABLE knowledges DROP COLUMN valid_from;
ALTER TABLE knowledges DROP COLUMN lifecycle_status;
```

- [ ] **Step 5: 更新迁移版本断言与列断言**

Modify: `internal/database/migration_sqlite_versioned_schema_test.go`

把 `const expectedSQLiteMigrationVersion = 53` 改为 `54`。

在 `versionedSQLiteColumns` 的 `"knowledges"` 条目追加新列（保留已有 `"pending_subtasks_count", "profile"`）：

```go
"knowledges": {"pending_subtasks_count", "profile", "lifecycle_status", "valid_from", "valid_to", "superseded_by", "lifecycle_note"}, // 000056, 000101, 000054
```

- [ ] **Step 6: 跑迁移测试确认通过**

Run: `go test ./internal/database/ -run TestSQLiteMigrationsCreateVersionedSchema -v`
Expected: PASS（迁移目录能加载、000054 后列存在、版本号=54）

- [ ] **Step 7: Commit**

```bash
git add migrations/versioned/000138_knowledge_lifecycle.up.sql migrations/versioned/000138_knowledge_lifecycle.down.sql migrations/sqlite/000054_knowledge_lifecycle.up.sql migrations/sqlite/000054_knowledge_lifecycle.down.sql internal/database/migration_sqlite_versioned_schema_test.go
git commit -m "feat(knowledge): add lifecycle columns migration (000138/000054)"
```

> 注：当前工作目录不是 git 仓库。若执行时仍非仓库，跳过所有 `git commit` 步骤，仅保留文件改动。

---

### Task 2: 状态类型、常量与纯函数

**Files:**
- Modify: `internal/types/knowledge.go`
- Test: `internal/types/knowledge_lifecycle_test.go`（新建）

**Interfaces:**
- Produces:
  - 常量 `LifecycleStatusHistorical/Active/Pending/Expired/Superseded`（值即字符串 verbatim）
  - `var LifecycleStatuses []string`
  - `func IsValidLifecycleStatus(s string) bool`
  - `func (k *Knowledge) EffectiveLifecycleStatus(now time.Time) string`
  - `func (k *Knowledge) IsSearchableAt(now time.Time) bool`
  - `Knowledge` 新增字段 `LifecycleStatus string`、`ValidFrom *time.Time`、`ValidTo *time.Time`、`SupersededBy string`、`LifecycleNote string`、`EffectiveStatus string`（`gorm:"-"`）

- [ ] **Step 1: 写失败测试**

`internal/types/knowledge_lifecycle_test.go`：

```go
package types

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func ts(t time.Time) *time.Time { return &t }

func TestEffectiveLifecycleStatus(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	past := now.Add(-24 * time.Hour)
	future := now.Add(24 * time.Hour)

	// 显式非 active 状态原样返回
	require.Equal(t, LifecycleStatusHistorical, (&Knowledge{LifecycleStatus: LifecycleStatusHistorical}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusPending, (&Knowledge{LifecycleStatus: LifecycleStatusPending}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusSuperseded, (&Knowledge{LifecycleStatus: LifecycleStatusSuperseded}).EffectiveLifecycleStatus(now))

	// active 且未到期 → active
	require.Equal(t, LifecycleStatusActive, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(future)}).EffectiveLifecycleStatus(now))
	// active 且无 valid_to → active
	require.Equal(t, LifecycleStatusActive, (&Knowledge{LifecycleStatus: LifecycleStatusActive}).EffectiveLifecycleStatus(now))
	// active 且 valid_to == now → expired（半开区间）
	require.Equal(t, LifecycleStatusExpired, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(now)}).EffectiveLifecycleStatus(now))
	// active 且 valid_to 已过 → expired
	require.Equal(t, LifecycleStatusExpired, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(past)}).EffectiveLifecycleStatus(now))
	// 空状态视为 active（存量/默认）
	require.Equal(t, LifecycleStatusActive, (&Knowledge{}).EffectiveLifecycleStatus(now))
}

func TestIsSearchableAt(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	past := now.Add(-24 * time.Hour)
	future := now.Add(24 * time.Hour)

	require.True(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive}).IsSearchableAt(now))
	require.True(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(future)}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(past)}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusHistorical}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusPending}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusSuperseded}).IsSearchableAt(now))
	// valid_from 在未来 → 尚未生效，不可检索
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidFrom: ts(future)}).IsSearchableAt(now))
	// valid_from 已过 → 可检索
	require.True(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidFrom: ts(past)}).IsSearchableAt(now))
}

func TestIsValidLifecycleStatus(t *testing.T) {
	for _, s := range LifecycleStatuses {
		require.True(t, IsValidLifecycleStatus(s))
	}
	require.False(t, IsValidLifecycleStatus(""))
	require.False(t, IsValidLifecycleStatus("bogus"))
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/types/ -run 'TestEffectiveLifecycleStatus|TestIsSearchableAt|TestIsValidLifecycleStatus' -v`
Expected: FAIL（未定义 `LifecycleStatusHistorical` 等）

- [ ] **Step 3: 实现常量、字段与纯函数**

在 `internal/types/knowledge.go` 顶部常量区（`KnowledgeTypeManual` 附近）加：

```go
// Knowledge lifecycle statuses. A document moves through these states; only
// active (and not yet expired) documents are recalled by default search.
const (
	LifecycleStatusHistorical = "historical" // 历史结论
	LifecycleStatusActive     = "active"     // 当前生效
	LifecycleStatusPending    = "pending"    // 待确认变化
	LifecycleStatusExpired    = "expired"    // 已过期
	LifecycleStatusSuperseded = "superseded" // 被取代
)

// LifecycleStatuses lists every valid lifecycle status in display order.
var LifecycleStatuses = []string{
	LifecycleStatusActive,
	LifecycleStatusPending,
	LifecycleStatusHistorical,
	LifecycleStatusExpired,
	LifecycleStatusSuperseded,
}

// IsValidLifecycleStatus reports whether s is one of the five lifecycle states.
func IsValidLifecycleStatus(s string) bool {
	for _, v := range LifecycleStatuses {
		if v == s {
			return true
		}
	}
	return false
}
```

在 `Knowledge` 结构体内、`CustomMetadata` 字段之后加：

```go
	// LifecycleStatus is one of the five lifecycle states; empty means active.
	LifecycleStatus string `json:"lifecycle_status" gorm:"type:varchar(16);not null;default:'active';index" extensions:"x-agent"`
	// ValidFrom is when the document starts being effective; nil means immediately.
	ValidFrom *time.Time `json:"valid_from"       gorm:"column:valid_from"`
	// ValidTo is when the document stops being effective; nil means indefinite.
	ValidTo *time.Time `json:"valid_to"         gorm:"column:valid_to"`
	// SupersededBy records the id of the document that replaced this one (lineage).
	SupersededBy string `json:"superseded_by"    gorm:"column:superseded_by;type:varchar(36);not null;default:''"`
	// LifecycleNote is a free-form note explaining the current lifecycle state.
	LifecycleNote string `json:"lifecycle_note"   gorm:"column:lifecycle_note;type:varchar(500);not null;default:''"`
	// EffectiveStatus is the read-time computed status (active may read as expired
	// once valid_to has passed). Populated by the service layer; never persisted.
	EffectiveStatus string `json:"effective_lifecycle_status" gorm:"-"`
```

在 `Knowledge` 方法区（`IsManual` 附近）加：

```go
// EffectiveLifecycleStatus computes the status as of now. An active document
// whose valid_to has passed reads as expired without rewriting the stored row.
func (k *Knowledge) EffectiveLifecycleStatus(now time.Time) string {
	if k == nil {
		return LifecycleStatusActive
	}
	status := k.LifecycleStatus
	if status == "" {
		status = LifecycleStatusActive
	}
	if status == LifecycleStatusActive && k.ValidTo != nil && !now.Before(*k.ValidTo) {
		return LifecycleStatusExpired
	}
	return status
}

// IsSearchableAt reports whether the document may be recalled by a default
// (current-only) search at now: it must read as active and be within its
// effective window [valid_from, valid_to).
func (k *Knowledge) IsSearchableAt(now time.Time) bool {
	if k.EffectiveLifecycleStatus(now) != LifecycleStatusActive {
		return false
	}
	if k.ValidFrom != nil && now.Before(*k.ValidFrom) {
		return false
	}
	return true
}
```

在 `BeforeCreate` 内、`CustomMetadata` 默认值之后加：

```go
	if k.LifecycleStatus == "" {
		k.LifecycleStatus = LifecycleStatusActive
	}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `go test ./internal/types/ -run 'TestEffectiveLifecycleStatus|TestIsSearchableAt|TestIsValidLifecycleStatus' -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add internal/types/knowledge.go internal/types/knowledge_lifecycle_test.go
git commit -m "feat(knowledge): add lifecycle status type, constants, and helpers"
```

---

### Task 3: 列表筛选（repository + filter 类型）

**Files:**
- Modify: `internal/types/knowledge.go`（`KnowledgeListFilter` 加字段）
- Modify: `internal/application/repository/knowledge.go`（`applyKnowledgeListFilter` 加过滤）
- Test: `internal/application/repository/knowledge_list_filter_test.go`（追加；若无则新建）

**Interfaces:**
- Consumes: Task 2 的 `LifecycleStatus*` 常量。
- Produces: `KnowledgeListFilter.LifecycleStatus []string`；`applyKnowledgeListFilter` 对“虚拟过期”的 SQL 展开（见 Spec §4.2）。

- [ ] **Step 1: 写失败测试**

若文件不存在则新建 `internal/application/repository/knowledge_list_filter_test.go`；若存在则在末尾追加以下测试。测试用内存 SQLite（仓库其它测试的既有模式）验证 `applyKnowledgeListFilter` 的 SQL 行为。

```go
package repository

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newLifecycleTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}))
	return db
}

func TestApplyKnowledgeListFilterLifecycleStatus(t *testing.T) {
	db := newLifecycleTestDB(t)
	now := time.Now()
	past := now.Add(-48 * time.Hour)
	future := now.Add(48 * time.Hour)

	rows := []*types.Knowledge{
		{ID: "a", TenantID: 1, KnowledgeBaseID: "kb", LifecycleStatus: types.LifecycleStatusActive},
		{ID: "b", TenantID: 1, KnowledgeBaseID: "kb", LifecycleStatus: types.LifecycleStatusHistorical},
		{ID: "c", TenantID: 1, KnowledgeBaseID: "kb", LifecycleStatus: types.LifecycleStatusActive, ValidTo: &past},
		{ID: "d", TenantID: 1, KnowledgeBaseID: "kb", LifecycleStatus: types.LifecycleStatusExpired},
		{ID: "e", TenantID: 1, KnowledgeBaseID: "kb", LifecycleStatus: types.LifecycleStatusActive, ValidTo: &future},
	}
	for _, r := range rows {
		require.NoError(t, db.Create(r).Error)
	}

	ids := func(filter types.KnowledgeListFilter) []string {
		var out []types.Knowledge
		q := applyKnowledgeListFilter(db.Model(&types.Knowledge{}).Where("tenant_id = ? AND knowledge_base_id = ?", 1, "kb"), filter)
		require.NoError(t, q.Find(&out).Error)
		var got []string
		for _, k := range out {
			got = append(got, k.ID)
		}
		return got
	}

	// 只筛 active：应含 a、e；不含已过期的 c、显式 expired 的 d、historical 的 b
	require.ElementsMatch(t, []string{"a", "e"}, ids(types.KnowledgeListFilter{LifecycleStatus: []string{types.LifecycleStatusActive}}))
	// 筛 expired：应含 c（虚拟过期）与 d（显式 expired）
	require.ElementsMatch(t, []string{"c", "d"}, ids(types.KnowledgeListFilter{LifecycleStatus: []string{types.LifecycleStatusExpired}}))
	// 筛 historical：只含 b
	require.ElementsMatch(t, []string{"b"}, ids(types.KnowledgeListFilter{LifecycleStatus: []string{types.LifecycleStatusHistorical}}))
	// 不传状态：全部返回
	require.Len(t, ids(types.KnowledgeListFilter{}), 5)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/application/repository/ -run TestApplyKnowledgeListFilterLifecycleStatus -v`
Expected: FAIL（`LifecycleStatus` 字段不存在 / 过滤未实现）

- [ ] **Step 3: 加 filter 字段**

`internal/types/knowledge.go` 的 `KnowledgeListFilter` 结构体内追加：

```go
	// LifecycleStatus, when non-empty, keeps only documents whose effective
	// (read-time computed) status is in this list. An empty list disables the
	// lifecycle dimension entirely.
	LifecycleStatus []string
```

- [ ] **Step 4: 实现 SQL 过滤**

`internal/application/repository/knowledge.go` 的 `applyKnowledgeListFilter` 函数末尾（`switch filter.FolderScope` 之前或之后均可）加：

```go
	if len(filter.LifecycleStatus) > 0 {
		now := time.Now()
		clauses := make([]string, 0, len(filter.LifecycleStatus))
		args := make([]interface{}, 0, len(filter.LifecycleStatus)*3)
		for _, s := range filter.LifecycleStatus {
			switch s {
			case types.LifecycleStatusActive:
				clauses = append(clauses, "(lifecycle_status = ? AND (valid_to IS NULL OR valid_to > ?))")
				args = append(args, types.LifecycleStatusActive, now)
			case types.LifecycleStatusExpired:
				clauses = append(clauses, "(lifecycle_status = ? OR (lifecycle_status = ? AND valid_to IS NOT NULL AND valid_to <= ?))")
				args = append(args, types.LifecycleStatusExpired, types.LifecycleStatusActive, now)
			default:
				clauses = append(clauses, "lifecycle_status = ?")
				args = append(args, s)
			}
		}
		query = query.Where("("+strings.Join(clauses, " OR ")+")", args...)
	}
```

（`strings` 与 `time` 若未导入需补；`knowledge.go` 已导入 `strings` 与 `time`。）

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/application/repository/ -run TestApplyKnowledgeListFilterLifecycleStatus -v`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/types/knowledge.go internal/application/repository/knowledge.go internal/application/repository/knowledge_list_filter_test.go
git commit -m "feat(knowledge): filter knowledge list by lifecycle status with virtual expiry"
```

---

### Task 4: 检索后置过滤（含 rerank 路径）

**Files:**
- Modify: `internal/types/search.go`（`SearchParams` 加 `IncludeLifecycleStates`）
- Modify: `internal/application/service/knowledgebase_search_results.go`（`processSearchResults`/`processSearchResultsAtRevisions` 加参数 + 过滤）
- Modify: `internal/application/service/knowledgebase_search.go:199`（透传）
- Modify: `internal/application/service/knowledgebase_search_rerank.go:131,228`（透传）
- Test: `internal/application/service/knowledgebase_search_lifecycle_test.go`（新建）

**Interfaces:**
- Consumes: Task 2 的 `IsSearchableAt` / `EffectiveLifecycleStatus` / 常量。
- Produces:
  - `SearchParams.IncludeLifecycleStates []string`
  - `func lifecycleAllowFilter(includeStates []string) func(k *types.Knowledge, now time.Time) bool`
  - `processSearchResults(ctx, chunks, primaryLimit, skipEnrichment, includeStates)` 与 `processSearchResultsAtRevisions(ctx, chunks, primaryLimit, skipEnrichment, expectedRevisions, includeStates)` 新增末位参数。

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledgebase_search_lifecycle_test.go`（纯函数单测，避免依赖完整检索环境）：

```go
package service

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestLifecycleAllowFilter(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)

	active := &types.Knowledge{LifecycleStatus: types.LifecycleStatusActive}
	historical := &types.Knowledge{LifecycleStatus: types.LifecycleStatusHistorical}
	expiredVirtual := &types.Knowledge{LifecycleStatus: types.LifecycleStatusActive, ValidTo: &past}

	// 默认（空 includeStates）：只允许当前生效
	def := lifecycleAllowFilter(nil)
	require.True(t, def(active, now))
	require.False(t, def(historical, now))
	require.False(t, def(expiredVirtual, now))

	// 显式查看历史 + 过期
	relaxed := lifecycleAllowFilter([]string{types.LifecycleStatusHistorical, types.LifecycleStatusExpired})
	require.False(t, relaxed(active, now))
	require.True(t, relaxed(historical, now))
	require.True(t, relaxed(expiredVirtual, now)) // 虚拟过期算 expired
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/application/service/ -run TestLifecycleAllowFilter -v`
Expected: FAIL（`lifecycleAllowFilter` 未定义）

- [ ] **Step 3: 加 `SearchParams` 字段**

`internal/types/search.go` 的 `SearchParams` 结构体内加：

```go
	// IncludeLifecycleStates, when non-empty, restricts recall to documents
	// whose effective lifecycle status is in this list. Empty means the default:
	// only active, non-expired documents are recalled.
	IncludeLifecycleStates []string `json:"include_lifecycle_states,omitempty"`
```

- [ ] **Step 4: 实现 `lifecycleAllowFilter` 与过滤逻辑**

在 `internal/application/service/knowledgebase_search_results.go` 顶部（import 后）加：

```go
// lifecycleAllowFilter returns a predicate deciding whether a knowledge document
// may be recalled under the requested lifecycle scope. Empty includeStates
// keeps only currently-effective documents; a non-empty list keeps only those
// (read-time computed) statuses.
func lifecycleAllowFilter(includeStates []string) func(k *types.Knowledge, now time.Time) bool {
	if len(includeStates) == 0 {
		return func(k *types.Knowledge, now time.Time) bool { return k.IsSearchableAt(now) }
	}
	allowed := make(map[string]struct{}, len(includeStates))
	for _, s := range includeStates {
		allowed[s] = struct{}{}
	}
	return func(k *types.Knowledge, now time.Time) bool {
		_, ok := allowed[k.EffectiveLifecycleStatus(now)]
		return ok
	}
}
```

改 `processSearchResults` 与 `processSearchResultsAtRevisions` 签名，并在候选循环里用过滤：

```go
func (s *knowledgeBaseService) processSearchResults(ctx context.Context,
	chunks []*types.IndexWithScore,
	primaryLimit int,
	skipEnrichment bool,
	includeStates []string,
) ([]*types.SearchResult, error) {
	return s.processSearchResultsAtRevisions(ctx, chunks, primaryLimit, skipEnrichment, nil, includeStates)
}

func (s *knowledgeBaseService) processSearchResultsAtRevisions(ctx context.Context,
	chunks []*types.IndexWithScore,
	primaryLimit int,
	skipEnrichment bool,
	expectedRevisions map[string]int,
	includeStates []string,
) ([]*types.SearchResult, error) {
	// ... 现有开头保持不变 ...
	now := time.Now()
	allow := lifecycleAllowFilter(includeStates)
	candidates := make([]*types.IndexWithScore, 0, len(chunks))
	chunkIDs := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		knowledge := knowledgeMap[chunk.KnowledgeID]
		if knowledge == nil || knowledge.ParseStatus == types.ParseStatusCancelled {
			continue
		}
		if !allow(knowledge, now) {
			continue
		}
		candidates = append(candidates, chunk)
		chunkIDs = append(chunkIDs, chunk.ChunkID)
	}
	// ... 其余保持不变 ...
}
```

（`time` 若未导入需补。）

- [ ] **Step 5: 透传到三个调用点**

`internal/application/service/knowledgebase_search.go:199`：

```go
	return s.processSearchResults(ctx, chunks, params.MatchCount, params.SkipContextEnrichment, params.IncludeLifecycleStates)
```

`internal/application/service/knowledgebase_search_rerank.go:131`：

```go
	candidates, err := s.processSearchResults(ctx, pool, max(topK, types.DefaultRetrievalTopK), true, params.IncludeLifecycleStates)
```

`internal/application/service/knowledgebase_search_rerank.go:228`：

```go
	enriched, err := s.processSearchResultsAtRevisions(ctx, primary, len(primary), false, revisions, params.IncludeLifecycleStates)
```

- [ ] **Step 6: 跑测试 + 编译确认**

Run: `go test ./internal/application/service/ -run TestLifecycleAllowFilter -v`
Expected: PASS

Run: `go build ./...`
Expected: 编译通过（确认所有 `processSearchResults` 调用点签名已对齐）

- [ ] **Step 7: Commit**

```bash
git add internal/types/search.go internal/application/service/knowledgebase_search_results.go internal/application/service/knowledgebase_search.go internal/application/service/knowledgebase_search_rerank.go internal/application/service/knowledgebase_search_lifecycle_test.go
git commit -m "feat(search): filter retrieval results by lifecycle status (incl. rerank path)"
```

---

### Task 5: 更新接口（handler DTO + service 校验）与读时填充 EffectiveStatus

**Files:**
- Modify: `internal/handler/knowledge.go`（`UpdateKnowledgeRequest` 加字段 + 解析）
- Modify: `internal/application/service/knowledge.go`（`UpdateKnowledge` 校验与写入；列表/详情填 `EffectiveStatus`）
- Test: `internal/application/service/knowledge_lifecycle_update_test.go`（新建）

**Interfaces:**
- Consumes: Task 2 常量/校验函数、`Knowledge` 新字段。
- Produces: `PUT /api/v1/knowledge/:id` 接受 `lifecycle_status/valid_from/valid_to/superseded_by/lifecycle_note`；列表与详情响应带 `effective_lifecycle_status`。

- [ ] **Step 1: 写失败测试（service 校验）**

`internal/application/service/knowledge_lifecycle_update_test.go`。为避免构造完整 service 依赖，测试聚焦一个纯校验辅助函数 `validateLifecycleUpdate`（本 Task 同时新增它）：

```go
package service

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestValidateLifecycleUpdate(t *testing.T) {
	now := time.Now()
	future := now.Add(24 * time.Hour)
	past := now.Add(-24 * time.Hour)

	// 非法状态
	_, err := validateLifecycleUpdate("bogus", nil, nil, "")
	require.Error(t, err)

	// valid_from >= valid_to
	_, err = validateLifecycleUpdate(types.LifecycleStatusActive, &future, &past, "")
	require.Error(t, err)

	// 合法
	status, err := validateLifecycleUpdate(types.LifecycleStatusActive, &past, &future, "note")
	require.NoError(t, err)
	require.Equal(t, types.LifecycleStatusActive, status)

	// 空状态表示不改（返回空串）
	status, err = validateLifecycleUpdate("", nil, nil, "")
	require.NoError(t, err)
	require.Equal(t, "", status)

	// note 超长
	long := make([]rune, 501)
	for i := range long {
		long[i] = 'x'
	}
	_, err = validateLifecycleUpdate("", nil, nil, string(long))
	require.Error(t, err)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/application/service/ -run TestValidateLifecycleUpdate -v`
Expected: FAIL（`validateLifecycleUpdate` 未定义）

- [ ] **Step 3: 实现校验辅助函数**

在 `internal/application/service/knowledge.go`（或新建 `knowledge_lifecycle.go`）加：

```go
// validateLifecycleUpdate checks lifecycle inputs and returns the normalized
// status (empty means "unchanged"). It enforces the status enum, the
// valid_from < valid_to ordering, and the note length budget.
func validateLifecycleUpdate(
	status string, validFrom, validTo *time.Time, note string,
) (string, error) {
	if status != "" && !types.IsValidLifecycleStatus(status) {
		return "", werrors.NewBadRequestError("invalid lifecycle_status: " + status)
	}
	if validFrom != nil && validTo != nil && !validFrom.Before(*validTo) {
		return "", werrors.NewBadRequestError("valid_from must be before valid_to")
	}
	if len([]rune(note)) > 500 {
		return "", werrors.NewBadRequestError("lifecycle_note exceeds 500 characters")
	}
	return status, nil
}
```

（`werrors` 是 `knowledge.go` 现有对 errors 包的别名，确认导入名一致；该文件已用 `werrors.NewBadRequestError`。）

- [ ] **Step 4: 接入 service `UpdateKnowledge`**

在 `internal/application/service/knowledge.go` 的 `UpdateKnowledge` 内，`record` 加载之后、`s.repo.UpdateKnowledge` 之前，加入：

```go
	if knowledge.LifecycleStatus != "" || knowledge.ValidFrom != nil || knowledge.ValidTo != nil ||
		knowledge.SupersededBy != "" || knowledge.LifecycleNote != "" {
		if _, err := validateLifecycleUpdate(
			knowledge.LifecycleStatus, knowledge.ValidFrom, knowledge.ValidTo, knowledge.LifecycleNote,
		); err != nil {
			return err
		}
		if knowledge.LifecycleStatus != "" {
			record.LifecycleStatus = knowledge.LifecycleStatus
		}
		if knowledge.ValidFrom != nil {
			record.ValidFrom = knowledge.ValidFrom
		}
		if knowledge.ValidTo != nil {
			record.ValidTo = knowledge.ValidTo
		}
		if knowledge.SupersededBy != "" {
			record.SupersededBy = knowledge.SupersededBy
		}
		if knowledge.LifecycleNote != "" {
			record.LifecycleNote = knowledge.LifecycleNote
		}
	}
```

> 说明：handler 只在请求显式带了字段时才赋值（见 Step 5），所以 `knowledge.ValidFrom != nil` 即代表“要改”。清空有效期用专门的 nil 语义暂不支持（YAGNI，本期不改）。

- [ ] **Step 5: 扩展 handler DTO 并解析**

`internal/handler/knowledge.go` 的 `UpdateKnowledgeRequest` 加字段：

```go
	LifecycleStatus *string    `json:"lifecycle_status"`
	ValidFrom       *time.Time `json:"valid_from"`
	ValidTo         *time.Time `json:"valid_to"`
	SupersededBy    *string    `json:"superseded_by"`
	LifecycleNote   *string    `json:"lifecycle_note"`
```

在 `UpdateKnowledge` handler 组装 `knowledge := types.Knowledge{...}` 之后加：

```go
	if req.LifecycleStatus != nil {
		knowledge.LifecycleStatus = *req.LifecycleStatus
	}
	if req.ValidFrom != nil {
		knowledge.ValidFrom = req.ValidFrom
	}
	if req.ValidTo != nil {
		knowledge.ValidTo = req.ValidTo
	}
	if req.SupersededBy != nil {
		knowledge.SupersededBy = *req.SupersededBy
	}
	if req.LifecycleNote != nil {
		knowledge.LifecycleNote = *req.LifecycleNote
	}
```

（`time` 需在 handler 文件导入；若已导入则跳过。）

- [ ] **Step 6: 列表与详情填 `EffectiveStatus`**

`internal/application/service/knowledge.go` 的 `ListPagedKnowledgeByKnowledgeBaseID` 在 `return types.NewPageResult(...)` 之前加：

```go
	now := time.Now()
	for _, k := range knowledges {
		k.EffectiveStatus = k.EffectiveLifecycleStatus(now)
	}
```

`GetKnowledgeByID` 返回前填一次 `EffectiveStatus`（在函数末尾对返回的 `*types.Knowledge` 赋值 `EffectiveStatus = EffectiveLifecycleStatus(time.Now())`；若该方法直接 return repo 结果，则先接收变量再填）。

- [ ] **Step 7: 跑测试 + 编译**

Run: `go test ./internal/application/service/ -run TestValidateLifecycleUpdate -v`
Expected: PASS

Run: `go build ./...`
Expected: 编译通过

- [ ] **Step 8: Commit**

```bash
git add internal/handler/knowledge.go internal/application/service/knowledge.go internal/application/service/knowledge_lifecycle.go internal/application/service/knowledge_lifecycle_update_test.go
git commit -m "feat(knowledge): accept lifecycle fields on update and expose effective status"
```

---

### Task 6: 前端 API 与类型

**Files:**
- Modify: `frontend/src/api/knowledge-base/index.ts`
- Modify: `frontend/src/api/knowledge-base/knowledgeFileListQuery.ts`
- Test: `frontend/src/api/knowledge-base/knowledgeFileListQuery.test.ts`（追加）

**Interfaces:**
- Produces:
  - `export type LifecycleStatus = 'historical' | 'active' | 'pending' | 'expired' | 'superseded';`
  - `ListKnowledgeFilesParams.lifecycle_status?: string`
  - `export function updateKnowledgeLifecycle(id: string, data: UpdateKnowledgeLifecycleParams)`
  - `buildListKnowledgeFilesQuery` 输出 `lifecycle_status` 参数。

- [ ] **Step 1: 写失败测试**

在 `frontend/src/api/knowledge-base/knowledgeFileListQuery.test.ts` 末尾追加：

```ts
test('知识文件列表请求会传递生命周期状态', () => {
  const query = new URLSearchParams(buildListKnowledgeFilesQuery({
    page: 1,
    page_size: 20,
    lifecycle_status: 'active',
  }));
  assert.equal(query.get('lifecycle_status'), 'active');
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && npx tsx --test src/api/knowledge-base/knowledgeFileListQuery.test.ts`
Expected: FAIL（`lifecycle_status` 不在类型/未被写入 query）

- [ ] **Step 3: 改 query builder**

`frontend/src/api/knowledge-base/knowledgeFileListQuery.ts` 在 `parse_status` 那行后加：

```ts
  if (params.lifecycle_status) query.append('lifecycle_status', params.lifecycle_status);
```

- [ ] **Step 4: 改类型与新增 API**

`frontend/src/api/knowledge-base/index.ts`：

在 `KnowledgeListSortOrder` 定义附近加：

```ts
export type LifecycleStatus = 'historical' | 'active' | 'pending' | 'expired' | 'superseded';
```

`ListKnowledgeFilesParams` 内加：

```ts
  lifecycle_status?: LifecycleStatus;
```

在 `updateKnowledgeMetadata` 附近加：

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

- [ ] **Step 5: 跑测试确认通过**

Run: `cd frontend && npx tsx --test src/api/knowledge-base/knowledgeFileListQuery.test.ts`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add frontend/src/api/knowledge-base/index.ts frontend/src/api/knowledge-base/knowledgeFileListQuery.ts frontend/src/api/knowledge-base/knowledgeFileListQuery.test.ts
git commit -m "feat(frontend): add lifecycle status API, type, and list query param"
```

---

### Task 7: 前端状态映射工具 + 单测

**Files:**
- Create: `frontend/src/utils/knowledgeLifecycle.ts`
- Test: `frontend/src/utils/knowledgeLifecycle.test.ts`（新建）

**Interfaces:**
- Consumes: Task 6 的 `LifecycleStatus` 类型。
- Produces: `lifecycleColor(status: LifecycleStatus): string`、`lifecycleI18nKey(status: LifecycleStatus): string`（返回 i18n key 后缀，如 `'active'`）。

- [ ] **Step 1: 写失败测试**

`frontend/src/utils/knowledgeLifecycle.test.ts`：

```ts
import assert from 'node:assert/strict';
import test from 'node:test';

import { lifecycleColor, lifecycleI18nKey } from './knowledgeLifecycle';

test('lifecycleColor 映射五态', () => {
  assert.equal(lifecycleColor('active'), 'success');
  assert.equal(lifecycleColor('pending'), 'warning');
  assert.equal(lifecycleColor('expired'), 'default');
  assert.equal(lifecycleColor('historical'), 'primary');
  assert.equal(lifecycleColor('superseded'), 'default');
});

test('lifecycleI18nKey 直接返回状态值作为 key 后缀', () => {
  assert.equal(lifecycleI18nKey('active'), 'active');
  assert.equal(lifecycleI18nKey('expired'), 'expired');
});
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && npx tsx --test src/utils/knowledgeLifecycle.test.ts`
Expected: FAIL（模块不存在）

- [ ] **Step 3: 实现工具**

`frontend/src/utils/knowledgeLifecycle.ts`：

```ts
import type { LifecycleStatus } from '@/api/knowledge-base';

/** TDesign theme token per lifecycle status. */
export function lifecycleColor(status: LifecycleStatus): 'success' | 'warning' | 'default' | 'primary' {
  switch (status) {
    case 'active': return 'success';
    case 'pending': return 'warning';
    case 'historical': return 'primary';
    case 'expired': return 'default';
    case 'superseded': return 'default';
    default: return 'default';
  }
}

/** i18n key suffix under `knowledgeBase.lifecycle.*`. */
export function lifecycleI18nKey(status: LifecycleStatus): string {
  return status;
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd frontend && npx tsx --test src/utils/knowledgeLifecycle.test.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/utils/knowledgeLifecycle.ts frontend/src/utils/knowledgeLifecycle.test.ts
git commit -m "feat(frontend): add lifecycle status color/i18n helpers"
```

---

### Task 8: 前端 i18n 文案（5 语言）

**Files:**
- Modify: `frontend/src/i18n/locales/zh-CN/knowledge.ts`
- Modify: `frontend/src/i18n/locales/zh-TW/knowledge.ts`
- Modify: `frontend/src/i18n/locales/en-US/knowledge.ts`
- Modify: `frontend/src/i18n/locales/ja-JP/knowledge.ts`
- Modify: `frontend/src/i18n/locales/ko-KR/knowledge.ts`

**Interfaces:**
- Produces: `knowledgeBase.lifecycle.{active,pending,historical,expired,superseded,filterLabel,editTitle,validFrom,validTo,note,save}` 文案 key。

- [ ] **Step 1: 在每个语言文件的 `knowledgeBase` 对象内加 `lifecycle` 命名空间**

zh-CN（`frontend/src/i18n/locales/zh-CN/knowledge.ts`，在 `knowledgeBase: { ... }` 内）：

```ts
      lifecycle: {
        active: '当前生效',
        pending: '待确认变化',
        historical: '历史结论',
        expired: '已过期',
        superseded: '被取代',
        filterLabel: '生命周期',
        editTitle: '生命周期设置',
        validFrom: '生效时间',
        validTo: '失效时间',
        note: '备注',
        save: '保存',
      },
```

en-US：

```ts
      lifecycle: {
        active: 'Active',
        pending: 'Pending',
        historical: 'Historical',
        expired: 'Expired',
        superseded: 'Superseded',
        filterLabel: 'Lifecycle',
        editTitle: 'Lifecycle settings',
        validFrom: 'Valid from',
        validTo: 'Valid to',
        note: 'Note',
        save: 'Save',
      },
```

zh-TW：

```ts
      lifecycle: {
        active: '目前生效',
        pending: '待確認變更',
        historical: '歷史結論',
        expired: '已過期',
        superseded: '已被取代',
        filterLabel: '生命週期',
        editTitle: '生命週期設定',
        validFrom: '生效時間',
        validTo: '失效時間',
        note: '備註',
        save: '儲存',
      },
```

ja-JP：

```ts
      lifecycle: {
        active: '有効',
        pending: '確認待ち',
        historical: '過去の結論',
        expired: '期限切れ',
        superseded: '置換済み',
        filterLabel: 'ライフサイクル',
        editTitle: 'ライフサイクル設定',
        validFrom: '有効開始',
        validTo: '有効終了',
        note: 'メモ',
        save: '保存',
      },
```

ko-KR：

```ts
      lifecycle: {
        active: '현재 유효',
        pending: '확인 대기',
        historical: '과거 결론',
        expired: '만료됨',
        superseded: '대체됨',
        filterLabel: '수명 주기',
        editTitle: '수명 주기 설정',
        validFrom: '유효 시작',
        validTo: '유효 종료',
        note: '메모',
        save: '저장',
      },
```

- [ ] **Step 2: 跑 i18n 一致性检查**

Run: `cd frontend && npm run check-i18n`
Expected: PASS（所有语言 key 对齐）

- [ ] **Step 3: Commit**

```bash
git add frontend/src/i18n/locales/zh-CN/knowledge.ts frontend/src/i18n/locales/zh-TW/knowledge.ts frontend/src/i18n/locales/en-US/knowledge.ts frontend/src/i18n/locales/ja-JP/knowledge.ts frontend/src/i18n/locales/ko-KR/knowledge.ts
git commit -m "i18n(frontend): add lifecycle labels in 5 locales"
```

---

### Task 9: 前端列表徽标（卡片 + 表格）

**Files:**
- Modify: `frontend/src/views/knowledge/components/DocumentCardView.vue`
- Modify: `frontend/src/views/knowledge/components/DocumentListView.vue`

**Interfaces:**
- Consumes: Task 6 `LifecycleStatus`、Task 7 `lifecycleColor`/`lifecycleI18nKey`、Task 8 i18n key、后端 `effective_lifecycle_status` 字段。

- [ ] **Step 1: 扩展 `KnowledgeItem` 类型**

在 `DocumentCardView.vue` 与 `DocumentListView.vue` 各自的 `interface KnowledgeItem` 内加：

```ts
  lifecycle_status?: string;
  effective_lifecycle_status?: string;
  valid_from?: string | null;
  valid_to?: string | null;
```

- [ ] **Step 2: 卡片徽标**

`DocumentCardView.vue` `<script setup>` 顶部导入：

```ts
import { lifecycleColor, lifecycleI18nKey } from '@/utils/knowledgeLifecycle';
import type { LifecycleStatus } from '@/api/knowledge-base';
```

加一个计算/方法：

```ts
const lifecycleStatusOf = (item: KnowledgeItem): LifecycleStatus =>
  (item.effective_lifecycle_status || item.lifecycle_status || 'active') as LifecycleStatus;
```

在文件名渲染处（卡片标题行）插入 TDesign tag：

```vue
<t-tag
  v-if="lifecycleStatusOf(item)"
  :theme="lifecycleColor(lifecycleStatusOf(item))"
  size="small"
  variant="light"
>
  {{ t(`knowledgeBase.lifecycle.${lifecycleI18nKey(lifecycleStatusOf(item))}`) }}
</t-tag>
```

- [ ] **Step 3: 列表行内徽标**

`DocumentListView.vue` 用的是 **CSS grid + 自定义行**（不是 `t-table-column`），列宽在 `.doc-list-row` 的 `grid-template-columns` 定义（约第 525 行，含 5 列：勾选/名称/标签/时间/操作）。**不新增网格列**（避免改多处 grid-template），而是把徽标内联到名称单元格 `.row-title-line` 里、文件名按钮之后：

```vue
<div class="row-title-line">
  <button type="button" class="row-file-name" :title="item.description ? `${item.file_name}\n${item.description}` : item.file_name"
    @click.stop="emit('open', item)">{{ item.file_name }}</button>
  <t-tag
    :theme="lifecycleColor((item.effective_lifecycle_status || item.lifecycle_status || 'active') as LifecycleStatus)"
    size="small"
    variant="light"
    style="margin-left: 8px; flex-shrink: 0;"
  >
    {{ t(`knowledgeBase.lifecycle.${item.effective_lifecycle_status || item.lifecycle_status || 'active'}`) }}
  </t-tag>
</div>
```

`<script setup>` 顶部导入同卡片：

```ts
import { lifecycleColor } from '@/utils/knowledgeLifecycle';
import type { LifecycleStatus } from '@/api/knowledge-base';
```

（`lifecycleI18nKey` 在此直接用字符串插值，若已导入 `lifecycleColor` 即可；如偏好可改用 `lifecycleI18nKey(...)` 保持与卡片一致。）

- [ ] **Step 4: 类型检查**

Run: `cd frontend && npm run type-check`
Expected: PASS（无类型错误）

- [ ] **Step 5: Commit**

```bash
git add frontend/src/views/knowledge/components/DocumentCardView.vue frontend/src/views/knowledge/components/DocumentListView.vue
git commit -m "feat(frontend): show lifecycle status badge in document card and list"
```

---

### Task 10: 前端筛选器 + 编辑表单

**Files:**
- Modify: `frontend/src/views/knowledge/KnowledgeBase.vue`

**Interfaces:**
- Consumes: Task 6 `listKnowledgeFiles`/`updateKnowledgeLifecycle`、Task 7 工具、Task 8 i18n。

- [ ] **Step 1: 加筛选状态并接入请求**

`KnowledgeBase.vue` `<script setup>` 内，在 `const selectedParseStatus = ref('');` 附近加：

```ts
const selectedLifecycleStatus = ref('');
```

在 `filterParams` computed 返回值内加：

```ts
    lifecycle_status: selectedLifecycleStatus.value || undefined,
```

在重置筛选的函数（`selectedFileType.value = ''; selectedParseStatus.value = '';` 附近）加：

```ts
  selectedLifecycleStatus.value = '';
```

在筛选 watch（`watch([selectedParseStatus, selectedSource, updatedTimeRange], ...)`）数组内追加 `selectedLifecycleStatus`：

```ts
watch([selectedParseStatus, selectedSource, selectedLifecycleStatus, updatedTimeRange], () => {
```

- [ ] **Step 2: 加筛选下拉 UI**

在现有 `parse_status` 筛选控件旁加一个 TDesign Select：

```vue
<t-select
  v-model="selectedLifecycleStatus"
  clearable
  :placeholder="t('knowledgeBase.lifecycle.filterLabel')"
  style="width: 140px"
>
  <t-option value="active" :label="t('knowledgeBase.lifecycle.active')" />
  <t-option value="pending" :label="t('knowledgeBase.lifecycle.pending')" />
  <t-option value="historical" :label="t('knowledgeBase.lifecycle.historical')" />
  <t-option value="expired" :label="t('knowledgeBase.lifecycle.expired')" />
  <t-option value="superseded" :label="t('knowledgeBase.lifecycle.superseded')" />
</t-select>
```

- [ ] **Step 3: 编辑表单**

在文档操作入口新增“生命周期设置”动作（参考现有 tag/元数据弹层模式），弹层内容：

```vue
<t-dialog :visible="lifecycleDialogVisible" :header="t('knowledgeBase.lifecycle.editTitle')" @confirm="saveLifecycle" @close="lifecycleDialogVisible = false">
  <t-form label-align="top">
    <t-form-item :label="t('knowledgeBase.lifecycle.filterLabel')">
      <t-select v-model="lifecycleForm.status">
        <t-option value="active" :label="t('knowledgeBase.lifecycle.active')" />
        <t-option value="pending" :label="t('knowledgeBase.lifecycle.pending')" />
        <t-option value="historical" :label="t('knowledgeBase.lifecycle.historical')" />
        <t-option value="expired" :label="t('knowledgeBase.lifecycle.expired')" />
        <t-option value="superseded" :label="t('knowledgeBase.lifecycle.superseded')" />
      </t-select>
    </t-form-item>
    <t-form-item :label="t('knowledgeBase.lifecycle.validFrom')">
      <t-date-picker v-model="lifecycleForm.valid_from" enable-time-picker allow-input clearable />
    </t-form-item>
    <t-form-item :label="t('knowledgeBase.lifecycle.validTo')">
      <t-date-picker v-model="lifecycleForm.valid_to" enable-time-picker allow-input clearable />
    </t-form-item>
    <t-form-item :label="t('knowledgeBase.lifecycle.note')">
      <t-input v-model="lifecycleForm.note" />
    </t-form-item>
  </t-form>
</t-dialog>
```

`<script setup>` 加状态与保存逻辑：

```ts
import { updateKnowledgeLifecycle } from '@/api/knowledge-base';
const lifecycleDialogVisible = ref(false);
const lifecycleForm = ref<{ id: string; status: string; valid_from: string | null; valid_to: string | null; note: string }>({
  id: '', status: 'active', valid_from: null, valid_to: null, note: '',
});
function openLifecycleDialog(item: any) {
  lifecycleForm.value = {
    id: item.id,
    status: item.effective_lifecycle_status || item.lifecycle_status || 'active',
    valid_from: item.valid_from ?? null,
    valid_to: item.valid_to ?? null,
    note: item.lifecycle_note ?? '',
  };
  lifecycleDialogVisible.value = true;
}
async function saveLifecycle() {
  const f = lifecycleForm.value;
  await updateKnowledgeLifecycle(f.id, {
    lifecycle_status: f.status as any,
    valid_from: f.valid_from,
    valid_to: f.valid_to,
    lifecycle_note: f.note,
  });
  lifecycleDialogVisible.value = false;
  await loadKnowledgeList(); // 本文件既有的列表刷新函数（约第 1189 行定义）
}
```

并在文档操作菜单里加触发项 `<a @click="openLifecycleDialog(item)">{{ t('knowledgeBase.lifecycle.editTitle') }}</a>`。

> 执行者注意：`loadKnowledgeList` 是本文件既有函数（约第 1189 行）。`openLifecycleDialog` 的触发项需接到文档操作菜单实际渲染处（搜索 `DocumentActionMenu` 或行内 `更多` 按钮的模板位置）。

- [ ] **Step 4: 类型检查 + 构建**

Run: `cd frontend && npm run type-check`
Expected: PASS

Run: `cd frontend && npm run build`
Expected: 构建成功

- [ ] **Step 5: Commit**

```bash
git add frontend/src/views/knowledge/KnowledgeBase.vue
git commit -m "feat(frontend): add lifecycle filter and edit dialog to knowledge base"
```

---

### Task 11: 端到端回归与全量测试

**Files:** 无新增（验证任务）

- [ ] **Step 1: 全量 Go 测试**

Run: `go test ./internal/types/ ./internal/application/repository/ ./internal/application/service/ ./internal/database/ -v`
Expected: 全部 PASS

- [ ] **Step 2: 全量 Go 编译**

Run: `go build ./...`
Expected: 通过

- [ ] **Step 3: 前端全部单测 + 类型检查**

Run: `cd frontend && npm run test`
Expected: PASS

Run: `cd frontend && npm run type-check`
Expected: PASS

- [ ] **Step 4: 手动冒烟（记录结果）**

启动后端 + 前端；在任一知识库上传两份同主题文档 A、B；把 B 状态改为 `historical`；向该 KB 提问 → 确认引用只来自 A；把 A 改为 `historical`、B 改为 `active` → 再问 → 引用只来自 B；列表徽标与筛选随状态正确变化；给 A 设一个已过去的 `valid_to` → 列表徽标显示“已过期”且检索不再召回 A。

- [ ] **Step 5: Commit（如有零散修复）**

```bash
git add -A
git commit -m "test(knowledge): end-to-end lifecycle regression pass"
```

---

## Self-Review（作者自查结果）

- **Spec 覆盖**：§2 数据模型→Task 2；§3 检索过滤（含 rerank）→Task 4；§4.1 迁移→Task 1；§4.2 列表筛选→Task 3；§4.3 更新接口→Task 5；§4.4 读时填充→Task 5；§5 前端 API/类型/徽标/筛选/编辑→Task 6/7/8/9/10；§6 测试→各 Task 内 + Task 11；§9 验收→Task 11 冒烟。无遗漏。
- **占位符扫描**：已用真实函数名 `loadKnowledgeList`（第 1189 行）替换原占位；无 TBD/TODO/“implement later”。
- **类型一致性**：`LifecycleStatus*` 常量在 Task 2 定义、Task 3/4/5 复用；`IsSearchableAt`/`EffectiveLifecycleStatus` 签名统一；`processSearchResults*` 新增末位参数在 Task 4 三个调用点一致透传；前端 `LifecycleStatus` 类型在 Task 6 定义、Task 7/9/10 复用。
