# 通用文档（Universal Documents）Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在知识库列表新增「通用」tab，允许上传「通用文档/通用文件夹」，勾选绑定到目标知识库；Agent 检索被 @ 的 KB 时，一并召回其绑定的通用文档。

**Architecture:** 每个租户一个隐藏通用库 KB（`__universal_docs__`，`is_temporary`）承载所有通用文档，上传/解析/向量化**零改动复用** `CreateKnowledgeFromFile`。新增 3 张表（批次、批次成员、批次↔KB 绑定）。检索时在 `buildSearchTargets` 把被 @ KB 绑定的通用文档 id 注入为 `SearchTargetTypeKnowledge` target，检索器零改动复用（已支持 `knowledge_ids` 过滤）。

**Tech Stack:** Go 1.2x + Gin + GORM（postgres/sqlite 双库），Vue3 + Pinia + TDesign，uber-go/dig DI。

**Spec:** `docs/superpowers/specs/2026-12-02-universal-documents-design.md`

## Global Constraints

- 迁移双库必须同时写：`migrations/versioned/`（PG，下一个编号 `000140`）与 `migrations/sqlite/`（下一个编号 `000056`）。
- 迁移后必须把 `internal/database/migration_sqlite_versioned_schema_test.go` 的 `expectedSQLiteMigrationVersion`（当前 `54`）改到 `56`。
- 上传/删除/检索**优先复用**现有 service 方法，不重写解析或检索逻辑。
- 隐藏库 `is_temporary=true`，必须被所有用户 KB 列表自动排除（现有 `ListKnowledgeBasesByTenantID`/`ByProject` 已过滤，不要破坏）。
- 所有新增 Go 代码遵循现有包结构：`internal/types`（实体）、`internal/types/interfaces`（接口）、`internal/application/repository`（仓储）、`internal/application/service`（服务）、`internal/handler`（HTTP）、`internal/router`（路由）、`internal/container`（DI）。
- 测试用 sqlite 内存库（`gorm.io/driver/sqlite` + `AutoMigrate`），参照 `internal/application/repository/agent_grant_repository_test.go:16-22`。
- 错误用 `apperrors "github.com/Tencent/WeKnora/internal/errors"` 的 `NewBadRequestError` / `NewNotFoundError` / `NewInternalServerError`。
- 提交信息遵循仓库风格（`feat(kb): ...` / `test(...): ...`）。

---

## File Structure

**后端新增：**
- `internal/types/universal_document.go` — 3 个实体 + 视图结构
- `internal/types/interfaces/universal_document.go` — `UniversalDocRepository` + `UniversalDocService` 接口
- `internal/application/repository/universal_document.go` — 仓储实现
- `internal/application/repository/universal_document_test.go`
- `internal/application/service/universal_document.go` — 服务实现
- `internal/application/service/universal_document_test.go`
- `internal/handler/universal_document.go` — HTTP handler
- `internal/handler/universal_document_test.go`
- `internal/router/routes_universal_document.go`
- `migrations/versioned/000140_universal_documents.{up,down}.sql`
- `migrations/sqlite/000056_universal_documents.{up,down}.sql`

**后端修改：**
- `internal/application/service/session_knowledge_qa.go` — `buildSearchTargets` 末尾注入（+ 新增测试文件 `session_universal_inject_test.go`）
- `internal/application/service/session.go` — `sessionService` 加 `universalDocService` 字段 + `NewSessionService` 参数
- `internal/router/router.go` — `RouterParams` 加 `UniversalDocHandler` + 注册路由
- `internal/container/container.go` — Provide 仓储/服务/handler
- `internal/database/migration_sqlite_versioned_schema_test.go` — bump 常量

**前端新增：**
- `frontend/src/api/universal-docs/formData.ts` — FormData 纯函数 helper
- `frontend/src/api/universal-docs/formData.test.ts`（node:test）
- `frontend/src/api/universal-docs/index.ts` — API 模块
- `frontend/src/views/knowledge/components/UniversalDocBindDialog.vue` — 绑定弹窗
- `frontend/src/views/knowledge/components/UniversalDocPanel.vue` — 通用 tab 主体（列表 + 上传按钮）
- `frontend/src/views/knowledge/components/universalDocUpload.ts` — 上传选择归类纯函数
- `frontend/src/views/knowledge/components/universalDocUpload.test.ts`（node:test）

**前端修改：**
- `frontend/src/components/ResourceListToolbar.vue` — scopes 加 `universal` + `countUniversal` prop
- `frontend/src/views/knowledge/KnowledgeBaseList.vue` — `RESERVED_SCOPES` 加 `universal` + 渲染分支
- `frontend/src/views/knowledge/components/KbUploadSourceDropdown.vue` — 加 `includeUrl` prop
- `frontend/src/i18n/locales/zh-CN/common.ts` / `en-US/common.ts` — `listSpaceSidebar.universal`
- `frontend/src/i18n/locales/zh-CN/knowledge.ts` / `en-US/knowledge.ts` — 通用上传/绑定文案

---

## Task 1: 数据实体与双库迁移

**Files:**
- Create: `internal/types/universal_document.go`
- Create: `migrations/versioned/000140_universal_documents.up.sql`
- Create: `migrations/versioned/000140_universal_documents.down.sql`
- Create: `migrations/sqlite/000056_universal_documents.up.sql`
- Create: `migrations/sqlite/000056_universal_documents.down.sql`
- Modify: `internal/database/migration_sqlite_versioned_schema_test.go:95`

**Interfaces:**
- Produces:
  - `types.UniversalDocBatch{ ID, TenantID uint64, BatchKind, DisplayName, FolderPath, CreatorID string, CreatedAt time.Time }`，`TableName()="universal_doc_batches"`
  - `types.UniversalDocBatchItem{ BatchID, KnowledgeID string, TenantID uint64 }`，`TableName()="universal_doc_batch_items"`
  - `types.UniversalDocBinding{ ID, TenantID, BatchID, TargetKBID string, CreatedAt time.Time }`，`TableName()="universal_doc_bindings"`
  - 常量 `types.UniversalDocBatchKindFile = "file"`、`types.UniversalDocBatchKindFolder = "folder"`、`types.UniversalDocsKBName = "__universal_docs__"`
  - `types.UniversalDocBatchView`（列表返回视图，见 Task 3）

- [ ] **Step 1: 写实体文件**

Create `internal/types/universal_document.go`:

```go
package types

import "time"

const (
	// UniversalDocBatchKindFile marks a batch created from a single file upload.
	UniversalDocBatchKindFile = "file"
	// UniversalDocBatchKindFolder marks a batch created from a folder upload.
	UniversalDocBatchKindFolder = "folder"
	// UniversalDocsKBName is the name of the hidden per-tenant knowledge base
	// that stores every universal document. It is is_temporary so user-facing
	// KB lists exclude it.
	UniversalDocsKBName = "__universal_docs__"
)

// UniversalDocBatch is one upload unit ("file" or "folder"). Every universal
// document belongs to exactly one batch; a batch can be bound to many KBs.
type UniversalDocBatch struct {
	ID          string    `json:"id"          gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64    `json:"tenant_id"   gorm:"index;not null"`
	BatchKind   string    `json:"batch_kind"  gorm:"type:varchar(16);not null"`
	DisplayName string    `json:"display_name" gorm:"type:varchar(512);not null"`
	// FolderPath is the unique root path inside the hidden KB for folder
	// batches (equal to the batch ID); empty for file batches.
	FolderPath string    `json:"folder_path" gorm:"type:varchar(1024);not null;default:''"`
	CreatorID  string    `json:"creator_id"  gorm:"type:varchar(36);index"`
	CreatedAt  time.Time `json:"created_at"`
}

func (UniversalDocBatch) TableName() string { return "universal_doc_batches" }

// UniversalDocBatchItem links a file batch to its explicit knowledge IDs.
// Folder batches do NOT write items; their membership is resolved by folder
// path prefix at query time.
type UniversalDocBatchItem struct {
	BatchID     string `json:"batch_id"     gorm:"type:varchar(36);primaryKey"`
	KnowledgeID string `json:"knowledge_id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64 `json:"tenant_id"    gorm:"index;not null"`
}

func (UniversalDocBatchItem) TableName() string { return "universal_doc_batch_items" }

// UniversalDocBinding maps a batch to one target knowledge base.
type UniversalDocBinding struct {
	ID         string    `json:"id"           gorm:"type:varchar(36);primaryKey"`
	TenantID   uint64    `json:"tenant_id"    gorm:"index;not null"`
	BatchID    string    `json:"batch_id"     gorm:"type:varchar(36);not null;uniqueIndex:uq_universal_batch_kb"`
	TargetKBID string    `json:"target_kb_id" gorm:"type:varchar(36);not null;uniqueIndex:uq_universal_batch_kb"`
	CreatedAt  time.Time `json:"created_at"`
}

func (UniversalDocBinding) TableName() string { return "universal_doc_bindings" }
```

- [ ] **Step 2: 写 PG 迁移**

Create `migrations/versioned/000140_universal_documents.up.sql`:

```sql
CREATE TABLE IF NOT EXISTS universal_doc_batches (
    id           VARCHAR(36) PRIMARY KEY,
    tenant_id    BIGINT NOT NULL,
    batch_kind   VARCHAR(16) NOT NULL,
    display_name VARCHAR(512) NOT NULL,
    folder_path  VARCHAR(1024) NOT NULL DEFAULT '',
    creator_id   VARCHAR(36),
    created_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batches_tenant_id ON universal_doc_batches(tenant_id);

CREATE TABLE IF NOT EXISTS universal_doc_batch_items (
    batch_id     VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    tenant_id    BIGINT NOT NULL,
    PRIMARY KEY (batch_id, knowledge_id)
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batch_items_tenant_id ON universal_doc_batch_items(tenant_id);

CREATE TABLE IF NOT EXISTS universal_doc_bindings (
    id           VARCHAR(36) PRIMARY KEY,
    tenant_id    BIGINT NOT NULL,
    batch_id     VARCHAR(36) NOT NULL,
    target_kb_id VARCHAR(36) NOT NULL,
    created_at   TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_bindings_tenant_id ON universal_doc_bindings(tenant_id);
CREATE INDEX IF NOT EXISTS idx_universal_doc_bindings_target_kb ON universal_doc_bindings(target_kb_id);
CREATE UNIQUE INDEX IF NOT EXISTS uq_universal_batch_kb ON universal_doc_bindings(batch_id, target_kb_id);
```

Create `migrations/versioned/000140_universal_documents.down.sql`:

```sql
DROP TABLE IF EXISTS universal_doc_bindings;
DROP TABLE IF EXISTS universal_doc_batch_items;
DROP TABLE IF EXISTS universal_doc_batches;
```

- [ ] **Step 3: 写 SQLite 迁移**

Create `migrations/sqlite/000056_universal_documents.up.sql`:

```sql
CREATE TABLE IF NOT EXISTS universal_doc_batches (
    id           VARCHAR(36) PRIMARY KEY,
    tenant_id    INTEGER NOT NULL,
    batch_kind   VARCHAR(16) NOT NULL,
    display_name VARCHAR(512) NOT NULL,
    folder_path  VARCHAR(1024) NOT NULL DEFAULT '',
    creator_id   VARCHAR(36),
    created_at   DATETIME
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batches_tenant_id ON universal_doc_batches(tenant_id);

CREATE TABLE IF NOT EXISTS universal_doc_batch_items (
    batch_id     VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    tenant_id    INTEGER NOT NULL,
    PRIMARY KEY (batch_id, knowledge_id)
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_batch_items_tenant_id ON universal_doc_batch_items(tenant_id);

CREATE TABLE IF NOT EXISTS universal_doc_bindings (
    id           VARCHAR(36) PRIMARY KEY,
    tenant_id    INTEGER NOT NULL,
    batch_id     VARCHAR(36) NOT NULL,
    target_kb_id VARCHAR(36) NOT NULL,
    created_at   DATETIME
);
CREATE INDEX IF NOT EXISTS idx_universal_doc_bindings_tenant_id ON universal_doc_bindings(tenant_id);
CREATE INDEX IF NOT EXISTS idx_universal_doc_bindings_target_kb ON universal_doc_bindings(target_kb_id);
CREATE UNIQUE INDEX IF NOT EXISTS uq_universal_batch_kb ON universal_doc_bindings(batch_id, target_kb_id);
```

Create `migrations/sqlite/000056_universal_documents.down.sql`:

```sql
DROP TABLE IF EXISTS universal_doc_bindings;
DROP TABLE IF EXISTS universal_doc_batch_items;
DROP TABLE IF EXISTS universal_doc_batches;
```

- [ ] **Step 4: bump sqlite 版本常量**

Modify `internal/database/migration_sqlite_versioned_schema_test.go:95`，把 `const expectedSQLiteMigrationVersion = 54` 改为 `const expectedSQLiteMigrationVersion = 56`。

- [ ] **Step 5: 编译验证**

Run: `go build ./internal/types/... && go test ./internal/database/ -run TestSQLiteMigrationSchemaSync -count=1`
Expected: build 通过；若测试名不同，先 `grep -n "func Test" internal/database/migration_sqlite_versioned_schema_test.go` 找到实际测试函数名再跑。若迁移 schema 对比失败，按报错补列。

- [ ] **Step 6: Commit**

```bash
git add internal/types/universal_document.go migrations/versioned/000140_universal_documents.*.sql migrations/sqlite/000056_universal_documents.*.sql internal/database/migration_sqlite_versioned_schema_test.go
git commit -m "feat(universal-docs): add entities and dual-dialect migrations"
```

---

## Task 2: 仓储层

**Files:**
- Create: `internal/types/interfaces/universal_document.go`
- Create: `internal/application/repository/universal_document.go`
- Test: `internal/application/repository/universal_document_test.go`

**Interfaces:**
- Consumes: Task 1 的实体类型。
- Produces `interfaces.UniversalDocRepository`：
  - `CreateBatch(ctx, *types.UniversalDocBatch) error`
  - `GetBatchByIDAndTenant(ctx, id string, tenantID uint64) (*types.UniversalDocBatch, error)`
  - `ListBatchesByTenant(ctx, tenantID uint64) ([]*types.UniversalDocBatch, error)`
  - `DeleteBatch(ctx, id string) error`
  - `CreateBatchItems(ctx, items []*types.UniversalDocBatchItem) error`
  - `ListBatchItems(ctx, batchID string) ([]*types.UniversalDocBatchItem, error)`
  - `DeleteBatchItems(ctx, batchID string) error`
  - `ReplaceBindings(ctx, tenantID uint64, batchID string, targetKBIDs []string) error`
  - `ListBindingsByBatch(ctx, batchID string) ([]*types.UniversalDocBinding, error)`
  - `ListBindingsByTargetKBs(ctx, tenantID uint64, targetKBIDs []string) ([]*types.UniversalDocBinding, error)`
  - `DeleteBindingsByBatch(ctx, batchID string) error`
  - `ListKnowledgeIDsByFolderPrefix(ctx, tenantID uint64, kbID string, folderPrefix string) ([]string, error)` — folder 前缀匹配（复用 `escapeLikeKeyword`/`likeEscapeChar` 范式，但它们在 repository 包内私有，可直接用）

- [ ] **Step 1: 写接口**

Create `internal/types/interfaces/universal_document.go`:

```go
package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// UniversalDocRepository persists universal-document batches, their file
// members, and their bindings to target knowledge bases.
type UniversalDocRepository interface {
	CreateBatch(ctx context.Context, batch *types.UniversalDocBatch) error
	GetBatchByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.UniversalDocBatch, error)
	ListBatchesByTenant(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatch, error)
	DeleteBatch(ctx context.Context, id string) error

	CreateBatchItems(ctx context.Context, items []*types.UniversalDocBatchItem) error
	ListBatchItems(ctx context.Context, batchID string) ([]*types.UniversalDocBatchItem, error)
	DeleteBatchItems(ctx context.Context, batchID string) error

	// ReplaceBindings deletes the batch's current bindings and inserts the new
	// set atomically.
	ReplaceBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error
	ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error)
	ListBindingsByTargetKBs(ctx context.Context, tenantID uint64, targetKBIDs []string) ([]*types.UniversalDocBinding, error)
	DeleteBindingsByBatch(ctx context.Context, batchID string) error

	// ListKnowledgeIDsByFolderPrefix returns the IDs of documents in kbID whose
	// folder_path equals folderPrefix or lives under it.
	ListKnowledgeIDsByFolderPrefix(ctx context.Context, tenantID uint64, kbID string, folderPrefix string) ([]string, error)
}
```

- [ ] **Step 2: 写失败测试**

Create `internal/application/repository/universal_document_test.go`:

```go
package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newUniversalDocTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.UniversalDocBatch{},
		&types.UniversalDocBatchItem{},
		&types.UniversalDocBinding{},
		&types.Knowledge{},
	))
	return db
}

func TestUniversalDocRepository_BatchAndItemsRoundTrip(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	b := &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}
	require.NoError(t, repo.CreateBatch(ctx, b))
	require.NoError(t, repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "b1", KnowledgeID: "k1", TenantID: 7},
		{BatchID: "b1", KnowledgeID: "k2", TenantID: 7},
	}))

	got, err := repo.GetBatchByIDAndTenant(ctx, "b1", 7)
	require.NoError(t, err)
	assert.Equal(t, "a.md", got.DisplayName)

	items, err := repo.ListBatchItems(ctx, "b1")
	require.NoError(t, err)
	assert.Len(t, items, 2)
}

func TestUniversalDocRepository_ReplaceBindingsDedupesAndReplaces(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	require.NoError(t, repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))
	require.NoError(t, repo.ReplaceBindings(ctx, 7, "b1", []string{"kb1", "kb2"}))
	require.NoError(t, repo.ReplaceBindings(ctx, 7, "b1", []string{"kb2", "kb3"}))

	bindings, err := repo.ListBindingsByBatch(ctx, "b1")
	require.NoError(t, err)
	ids := make([]string, 0, len(bindings))
	for _, bd := range bindings {
		ids = append(ids, bd.TargetKBID)
	}
	assert.ElementsMatch(t, []string{"kb2", "kb3"}, ids)
}

func TestUniversalDocRepository_ListKnowledgeIDsByFolderPrefix(t *testing.T) {
	db := newUniversalDocTestDB(t)
	repo := NewUniversalDocRepository(db)
	ctx := context.Background()

	rows := []*types.Knowledge{
		{ID: "k1", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "batchA/sub"},
		{ID: "k2", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "batchA"},
		{ID: "k3", TenantID: 7, KnowledgeBaseID: "ukb", FolderPath: "batchAB"},
		{ID: "k4", TenantID: 7, KnowledgeBaseID: "other", FolderPath: "batchA/sub"},
	}
	require.NoError(t, db.Create(&rows).Error)

	ids, err := repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, "ukb", "batchA")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"k1", "k2"}, ids)
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `go test ./internal/application/repository/ -run TestUniversalDocRepository -count=1`
Expected: FAIL，`undefined: NewUniversalDocRepository`

- [ ] **Step 4: 写仓储实现**

Create `internal/application/repository/universal_document.go`:

```go
package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type universalDocRepository struct {
	db *gorm.DB
}

// NewUniversalDocRepository creates a universal-document repository.
func NewUniversalDocRepository(db *gorm.DB) interfaces.UniversalDocRepository {
	return &universalDocRepository{db: db}
}

func (r *universalDocRepository) CreateBatch(ctx context.Context, batch *types.UniversalDocBatch) error {
	return r.db.WithContext(ctx).Create(batch).Error
}

func (r *universalDocRepository) GetBatchByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.UniversalDocBatch, error) {
	var b types.UniversalDocBatch
	if err := r.db.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *universalDocRepository) ListBatchesByTenant(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatch, error) {
	var bs []*types.UniversalDocBatch
	if err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) DeleteBatch(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.UniversalDocBatch{}).Error
}

func (r *universalDocRepository) CreateBatchItems(ctx context.Context, items []*types.UniversalDocBatchItem) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&items).Error
}

func (r *universalDocRepository) ListBatchItems(ctx context.Context, batchID string) ([]*types.UniversalDocBatchItem, error) {
	var items []*types.UniversalDocBatchItem
	if err := r.db.WithContext(ctx).Where("batch_id = ?", batchID).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *universalDocRepository) DeleteBatchItems(ctx context.Context, batchID string) error {
	return r.db.WithContext(ctx).Where("batch_id = ?", batchID).Delete(&types.UniversalDocBatchItem{}).Error
}

func (r *universalDocRepository) ReplaceBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("batch_id = ?", batchID).Delete(&types.UniversalDocBinding{}).Error; err != nil {
			return err
		}
		seen := make(map[string]bool, len(targetKBIDs))
		rows := make([]*types.UniversalDocBinding, 0, len(targetKBIDs))
		for _, kbID := range targetKBIDs {
			if kbID == "" || seen[kbID] {
				continue
			}
			seen[kbID] = true
			rows = append(rows, &types.UniversalDocBinding{
				ID:         uuid.New().String(),
				TenantID:   tenantID,
				BatchID:    batchID,
				TargetKBID: kbID,
			})
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

func (r *universalDocRepository) ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error) {
	var bs []*types.UniversalDocBinding
	if err := r.db.WithContext(ctx).Where("batch_id = ?", batchID).Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) ListBindingsByTargetKBs(ctx context.Context, tenantID uint64, targetKBIDs []string) ([]*types.UniversalDocBinding, error) {
	if len(targetKBIDs) == 0 {
		return nil, nil
	}
	var bs []*types.UniversalDocBinding
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND target_kb_id IN ?", tenantID, targetKBIDs).
		Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) DeleteBindingsByBatch(ctx context.Context, batchID string) error {
	return r.db.WithContext(ctx).Where("batch_id = ?", batchID).Delete(&types.UniversalDocBinding{}).Error
}

func (r *universalDocRepository) ListKnowledgeIDsByFolderPrefix(ctx context.Context, tenantID uint64, kbID string, folderPrefix string) ([]string, error) {
	var ids []string
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID)
	if folderPrefix != "" {
		query = query.Where(
			"(folder_path = ? OR folder_path LIKE ? ESCAPE ?)",
			folderPrefix,
			escapeLikeKeyword(folderPrefix)+"/%",
			likeEscapeChar,
		)
	}
	if err := query.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/application/repository/ -run TestUniversalDocRepository -count=1`
Expected: PASS（3 个测试）

- [ ] **Step 6: Commit**

```bash
git add internal/types/interfaces/universal_document.go internal/application/repository/universal_document.go internal/application/repository/universal_document_test.go
git commit -m "feat(universal-docs): add repository with batch/binding/folder-prefix queries"
```

---

## Task 3: 服务层（隐藏库懒创建 + 批次 + 绑定 + 检索解析）

**Files:**
- Create: `internal/types/interfaces/universal_document.go`（追加 Service 接口与视图类型）
- Create: `internal/application/service/universal_document.go`
- Test: `internal/application/service/universal_document_test.go`

**Interfaces:**
- Consumes: `interfaces.UniversalDocRepository`（Task 2）、`interfaces.KnowledgeBaseService`（现有）、`interfaces.KnowledgeService`（现有）、`*gorm.DB`。
- Produces `interfaces.UniversalDocService`：
  - `ListBatches(ctx, tenantID uint64) ([]*types.UniversalDocBatchView, error)`
  - `CreateFileBatch(ctx, tenantID uint64, creatorID string, file *multipart.FileHeader, customFileName string) (*types.UniversalDocBatch, error)`
  - `CreateFolderBatch(ctx, tenantID uint64, creatorID string, files []*multipart.FileHeader, relativePaths []string, folderName string) (*types.UniversalDocBatch, error)`
  - `SetBindings(ctx, tenantID uint64, batchID string, targetKBIDs []string) error`
  - `DeleteBatch(ctx, tenantID uint64, batchID string) error`
  - `ResolveBoundKnowledgeIDs(ctx, tenantID uint64, targetKBIDs []string) (*types.UniversalDocResolve, error)`
- Produces `types.UniversalDocBatchView`：
  ```go
  type UniversalDocBatchView struct {
      ID            string   `json:"id"`
      BatchKind     string   `json:"batch_kind"`
      DisplayName   string   `json:"display_name"`
      DocumentCount int      `json:"document_count"`
      BoundKBIDs    []string `json:"bound_kb_ids"`
      CreatedAt     time.Time `json:"created_at"`
  }
  ```
- Produces `types.UniversalDocResolve`（**关键**：检索注入必须用 `UniversalKBID` 作为 target 的 `KnowledgeBaseID`，因为通用文档的向量是用隐藏库的 embedding 模型生成的；用用户 KB id 会导致向量空间不匹配、召回失败）：
  ```go
  type UniversalDocResolve struct {
      // UniversalKBID is the hidden KB that hosts all universal documents. It
      // carries the embedding model the documents were vectorized with, so the
      // injected search target MUST use it as KnowledgeBaseID.
      UniversalKBID string
      // ByTargetKB maps each mentioned KB to the universal document IDs bound
      // to it (D4: only that KB's bound docs are searched).
      ByTargetKB map[string][]string
  }
  ```

- [ ] **Step 1: 在接口文件追加 Service 接口与视图**

在 `internal/types/interfaces/universal_document.go` 末尾追加：

```go
// UniversalDocService manages universal-document batches and their bindings.
type UniversalDocService interface {
	ListBatches(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatchView, error)
	CreateFileBatch(ctx context.Context, tenantID uint64, creatorID string, file *multipart.FileHeader, customFileName string) (*types.UniversalDocBatch, error)
	CreateFolderBatch(ctx context.Context, tenantID uint64, creatorID string, files []*multipart.FileHeader, relativePaths []string, folderName string) (*types.UniversalDocBatch, error)
	SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error
	DeleteBatch(ctx context.Context, tenantID uint64, batchID string) error
	// ResolveBoundKnowledgeIDs returns the hidden universal KB id and, for each
	// target KB that has bound universal documents, the knowledge IDs to search
	// alongside it.
	ResolveBoundKnowledgeIDs(ctx context.Context, tenantID uint64, targetKBIDs []string) (*types.UniversalDocResolve, error)
}
```

并把 import 改为：

```go
import (
	"context"
	"mime/multipart"

	"github.com/Tencent/WeKnora/internal/types"
)
```

在 `internal/types/universal_document.go` 末尾追加视图类型：

```go
// UniversalDocBatchView is the list projection returned to the UI.
type UniversalDocBatchView struct {
	ID            string    `json:"id"`
	BatchKind     string    `json:"batch_kind"`
	DisplayName   string    `json:"display_name"`
	DocumentCount int       `json:"document_count"`
	BoundKBIDs    []string  `json:"bound_kb_ids"`
	CreatedAt     time.Time `json:"created_at"`
}

// UniversalDocResolve carries the hidden universal KB id and the per-target-KB
// bound document IDs to inject into search targets.
type UniversalDocResolve struct {
	UniversalKBID string
	ByTargetKB    map[string][]string
}
```

- [ ] **Step 2: 写失败测试（聚焦纯逻辑：ensure 幂等、Resolve 映射、SetBindings 校验）**

Create `internal/application/service/universal_document_test.go`:

```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// fakeKBService satisfies just enough of KnowledgeBaseService for these tests.
// CreateKnowledgeBase persists to the same DB so findUniversalDocsKB (which
// queries the DB directly) sees the row on subsequent ensure calls.
type fakeKBService struct {
	KnowledgeBaseService
	db      *gorm.DB
	created []*types.KnowledgeBase
	byID    map[string]*types.KnowledgeBase
}

func (f *fakeKBService) ListKnowledgeBasesByTenantID(_ context.Context, tenantID uint64) ([]*types.KnowledgeBase, error) {
	var out []*types.KnowledgeBase
	for _, kb := range f.created {
		if kb.TenantID == tenantID {
			out = append(out, kb)
		}
	}
	return out, nil
}

func (f *fakeKBService) CreateKnowledgeBase(_ context.Context, kb *types.KnowledgeBase) (*types.KnowledgeBase, error) {
	if kb.ID == "" {
		kb.ID = "ukb-" + kb.Name
	}
	f.created = append(f.created, kb)
	if f.byID == nil {
		f.byID = map[string]*types.KnowledgeBase{}
	}
	f.byID[kb.ID] = kb
	if f.db != nil {
		_ = f.db.Create(kb).Error
	}
	return kb, nil
}

func (f *fakeKBService) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb := f.byID[id]; kb != nil {
		return kb, nil
	}
	// Fall back to the DB so bindings validated against real rows resolve too.
	var kb types.KnowledgeBase
	if err := f.db.Where("id = ?", id).First(&kb).Error; err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	return &kb, nil
}

func newUniversalDocServiceForTest(t *testing.T) (*universalDocService, *gorm.DB, *fakeKBService) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.UniversalDocBatch{}, &types.UniversalDocBatchItem{},
		&types.UniversalDocBinding{}, &types.Knowledge{}, &types.KnowledgeBase{},
	))
	kbSvc := &fakeKBService{db: db}
	svc := &universalDocService{
		repo:             newUniversalDocRepoForTest(db),
		kbService:        kbSvc,
		db:               db,
		knowledgeService: &fakeKnowledgeServiceForUniversal{db: db},
	}
	return svc, db, kbSvc
}

func TestEnsureUniversalDocsKB_CreatesOnceThenReuses(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()

	kb1, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)
	kb2, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, kb1.ID, kb2.ID)
	assert.Len(t, kbSvc.created, 1)
	assert.Equal(t, types.UniversalDocsKBName, kb1.Name)
	assert.True(t, kb1.IsTemporary)
}

func TestResolveBoundKnowledgeIDs_FileBatchAndFolderBatch(t *testing.T) {
	svc, db, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()

	// Seed the hidden universal KB so findUniversalDocsKB resolves its id.
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	// file batch bound to kb1
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{{BatchID: "bf", KnowledgeID: "kf1", TenantID: 7}}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 7, "bf", []string{"kb1"}))

	// folder batch bound to kb2
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "bd", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder, DisplayName: "docs", FolderPath: "bd"}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 7, "bd", []string{"kb2"}))
	require.NoError(t, db.Create(&types.Knowledge{ID: "kd1", TenantID: 7, KnowledgeBaseID: ukb.ID, FolderPath: "bd/sub"}).Error)
	require.NoError(t, db.Create(&types.Knowledge{ID: "kd2", TenantID: 7, KnowledgeBaseID: ukb.ID, FolderPath: "bd"}).Error)
	_ = kbSvc

	got, err := svc.ResolveBoundKnowledgeIDs(ctx, 7, []string{"kb1", "kb2", "kb3"})
	require.NoError(t, err)
	assert.Equal(t, ukb.ID, got.UniversalKBID)
	assert.ElementsMatch(t, []string{"kf1"}, got.ByTargetKB["kb1"])
	assert.ElementsMatch(t, []string{"kd1", "kd2"}, got.ByTargetKB["kb2"])
	_, hasKb3 := got.ByTargetKB["kb3"]
	assert.False(t, hasKb3)
}

func TestSetBindings_RejectsUnknownTargetKB(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	kbSvc.byID = map[string]*types.KnowledgeBase{"kb1": {ID: "kb1", TenantID: 7}}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))

	err := svc.SetBindings(ctx, 7, "b1", []string{"kb1", "ghost"})
	require.Error(t, err)
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `go test ./internal/application/service/ -run 'TestEnsureUniversalDocsKB|TestResolveBoundKnowledgeIDs|TestSetBindings' -count=1`
Expected: FAIL，`undefined: universalDocService` / `undefined: newUniversalDocRepoForTest`

- [ ] **Step 4: 写服务实现**

Create `internal/application/service/universal_document.go`:

```go
package service

import (
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"path"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

type universalDocService struct {
	repo             interfaces.UniversalDocRepository
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
	db               *gorm.DB
	ensureGroup      singleflight.Group
}

// NewUniversalDocService constructs the universal-document service.
func NewUniversalDocService(
	repo interfaces.UniversalDocRepository,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	db *gorm.DB,
) interfaces.UniversalDocService {
	return &universalDocService{
		repo:             repo,
		kbService:        kbService,
		knowledgeService: knowledgeService,
		db:               db,
	}
}

// ensureUniversalDocsKB returns the tenant's hidden universal-docs KB, creating
// it on first use. Singleflight serializes concurrent first-use calls so two
// uploads cannot both create the KB.
func (s *universalDocService) ensureUniversalDocsKB(ctx context.Context, tenantID uint64) (*types.KnowledgeBase, error) {
	if kb := s.findUniversalDocsKB(ctx, tenantID); kb != nil {
		return kb, nil
	}
	key := fmt.Sprintf("universal-kb-%d", tenantID)
	v, err, _ := s.ensureGroup.Do(key, func() (interface{}, error) {
		if kb := s.findUniversalDocsKB(ctx, tenantID); kb != nil {
			return kb, nil
		}
		return s.kbService.CreateKnowledgeBase(ctx, &types.KnowledgeBase{
			Name:        types.UniversalDocsKBName,
			Type:        types.KnowledgeBaseTypeDocument,
			IsTemporary: true,
			Description: "Auto-managed knowledge base for universal documents",
		})
	})
	if err != nil {
		return nil, err
	}
	return v.(*types.KnowledgeBase), nil
}

func (s *universalDocService) findUniversalDocsKB(ctx context.Context, tenantID uint64) *types.KnowledgeBase {
	// ListKnowledgeBasesByTenantID excludes temporary KBs, so query directly.
	var kb types.KnowledgeBase
	err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND name = ? AND is_temporary = ?", tenantID, types.UniversalDocsKBName, true).
		First(&kb).Error
	if err != nil {
		return nil
	}
	return &kb
}

func (s *universalDocService) CreateFileBatch(ctx context.Context, tenantID uint64, creatorID string, file *multipart.FileHeader, customFileName string) (*types.UniversalDocBatch, error) {
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	k, err := s.knowledgeService.CreateKnowledgeFromFile(ctx, kb.ID, file, nil, nil, customFileName, nil, "web", nil)
	if err != nil {
		return nil, err
	}
	name := customFileName
	if name == "" {
		name = file.Filename
	}
	batch := &types.UniversalDocBatch{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		BatchKind:   types.UniversalDocBatchKindFile,
		DisplayName: path.Base(name),
		CreatorID:   creatorID,
	}
	if err := s.repo.CreateBatch(ctx, batch); err != nil {
		return nil, err
	}
	if err := s.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: batch.ID, KnowledgeID: k.ID, TenantID: tenantID},
	}); err != nil {
		return nil, err
	}
	return batch, nil
}

func (s *universalDocService) CreateFolderBatch(ctx context.Context, tenantID uint64, creatorID string, files []*multipart.FileHeader, relativePaths []string, folderName string) (*types.UniversalDocBatch, error) {
	if len(files) == 0 {
		return nil, apperrors.NewBadRequestError("no files in folder upload")
	}
	if len(files) != len(relativePaths) {
		return nil, apperrors.NewBadRequestError("files and relativePaths length mismatch")
	}
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	batchID := uuid.New().String()
	rootPath := batchID // unique per batch so same-named folders never collide

	createdIDs := make([]string, 0, len(files))
	for i, f := range files {
		rel := strings.TrimLeft(relativePaths[i], "/")
		customName := path.Join(rootPath, rel)
		k, err := s.knowledgeService.CreateKnowledgeFromFile(ctx, kb.ID, f, nil, nil, customName, nil, "web", nil)
		if err != nil {
			// Best-effort cleanup of already-created docs.
			for _, id := range createdIDs {
				_ = s.knowledgeService.DeleteKnowledge(ctx, id)
			}
			return nil, err
		}
		createdIDs = append(createdIDs, k.ID)
	}

	batch := &types.UniversalDocBatch{
		ID:          batchID,
		TenantID:    tenantID,
		BatchKind:   types.UniversalDocBatchKindFolder,
		DisplayName: folderName,
		FolderPath:  rootPath,
		CreatorID:   creatorID,
	}
	if err := s.repo.CreateBatch(ctx, batch); err != nil {
		return nil, err
	}
	return batch, nil
}

func (s *universalDocService) SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error {
	if _, err := s.repo.GetBatchByIDAndTenant(ctx, batchID, tenantID); err != nil {
		return apperrors.NewNotFoundError("universal document batch not found")
	}
	for _, kbID := range targetKBIDs {
		if kbID == "" {
			continue
		}
		// GetKnowledgeBaseByIDOnly is the tenant-agnostic service getter; the
		// tenant + temporary checks below provide the scoping the repository's
		// GetKnowledgeBaseByIDAndTenant would, without adding a new interface
		// method.
		kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
		if err != nil || kb == nil || kb.TenantID != tenantID || kb.IsTemporary {
			return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
		}
	}
	return s.repo.ReplaceBindings(ctx, tenantID, batchID, targetKBIDs)
}

func (s *universalDocService) DeleteBatch(ctx context.Context, tenantID uint64, batchID string) error {
	batch, err := s.repo.GetBatchByIDAndTenant(ctx, batchID, tenantID)
	if err != nil {
		return apperrors.NewNotFoundError("universal document batch not found")
	}
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return err
	}
	var docIDs []string
	if batch.BatchKind == types.UniversalDocBatchKindFolder {
		docIDs, err = s.repo.ListKnowledgeIDsByFolderPrefix(ctx, tenantID, kb.ID, batch.FolderPath)
	} else {
		items, ierr := s.repo.ListBatchItems(ctx, batchID)
		if ierr != nil {
			return ierr
		}
		for _, it := range items {
			docIDs = append(docIDs, it.KnowledgeID)
		}
	}
	if err != nil {
		return err
	}
	for _, id := range docIDs {
		if err := s.knowledgeService.DeleteKnowledge(ctx, id); err != nil {
			logger.Warnf(ctx, "delete universal doc %s failed: %v", id, err)
		}
	}
	if err := s.repo.DeleteBatchItems(ctx, batchID); err != nil {
		return err
	}
	if err := s.repo.DeleteBindingsByBatch(ctx, batchID); err != nil {
		return err
	}
	return s.repo.DeleteBatch(ctx, batchID)
}

func (s *universalDocService) ListBatches(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatchView, error) {
	batches, err := s.repo.ListBatchesByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	views := make([]*types.UniversalDocBatchView, 0, len(batches))
	for _, b := range batches {
		bindings, err := s.repo.ListBindingsByBatch(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		boundIDs := make([]string, 0, len(bindings))
		for _, bd := range bindings {
			boundIDs = append(boundIDs, bd.TargetKBID)
		}
		var docCount int
		if b.BatchKind == types.UniversalDocBatchKindFolder {
			ids, err := s.repo.ListKnowledgeIDsByFolderPrefix(ctx, tenantID, kb.ID, b.FolderPath)
			if err != nil {
				return nil, err
			}
			docCount = len(ids)
		} else {
			items, err := s.repo.ListBatchItems(ctx, b.ID)
			if err != nil {
				return nil, err
			}
			docCount = len(items)
		}
		views = append(views, &types.UniversalDocBatchView{
			ID:            b.ID,
			BatchKind:     b.BatchKind,
			DisplayName:   b.DisplayName,
			DocumentCount: docCount,
			BoundKBIDs:    boundIDs,
			CreatedAt:     b.CreatedAt,
		})
	}
	return views, nil
}

func (s *universalDocService) ResolveBoundKnowledgeIDs(ctx context.Context, tenantID uint64, targetKBIDs []string) (*types.UniversalDocResolve, error) {
	empty := &types.UniversalDocResolve{ByTargetKB: map[string][]string{}}
	if len(targetKBIDs) == 0 {
		return empty, nil
	}
	bindings, err := s.repo.ListBindingsByTargetKBs(ctx, tenantID, targetKBIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return empty, nil
	}
	kb := s.findUniversalDocsKB(ctx, tenantID)
	if kb == nil {
		// No universal KB means nothing was ever uploaded; nothing to resolve.
		return empty, nil
	}
	batchCache := make(map[string]*types.UniversalDocBatch)
	out := map[string][]string{}
	for _, bd := range bindings {
		batch := batchCache[bd.BatchID]
		if batch == nil {
			b, gerr := s.repo.GetBatchByIDAndTenant(ctx, bd.BatchID, tenantID)
			if gerr != nil {
				continue
			}
			batch = b
			batchCache[bd.BatchID] = b
		}
		var ids []string
		if batch.BatchKind == types.UniversalDocBatchKindFolder {
			ids, err = s.repo.ListKnowledgeIDsByFolderPrefix(ctx, tenantID, kb.ID, batch.FolderPath)
			if err != nil {
				return nil, err
			}
		} else {
			items, ierr := s.repo.ListBatchItems(ctx, bd.BatchID)
			if ierr != nil {
				return nil, ierr
			}
			for _, it := range items {
				ids = append(ids, it.KnowledgeID)
			}
		}
		if len(ids) > 0 {
			out[bd.TargetKBID] = append(out[bd.TargetKBID], ids...)
		}
	}
	for kbID, ids := range out {
		out[kbID] = uniqueNonEmptyStrings(ids)
	}
	return &types.UniversalDocResolve{UniversalKBID: kb.ID, ByTargetKB: out}, nil
}
```

> **注意**：测试用的 `newUniversalDocRepoForTest(db)` 是测试辅助，Step 2 测试已引用。在测试文件里加：

```go
func newUniversalDocRepoForTest(db *gorm.DB) interfaces.UniversalDocRepository {
	return repository.NewUniversalDocRepository(db)
}
```

并在测试 import 加 `"mime/multipart"`、`"github.com/google/uuid"`、`"github.com/Tencent/WeKnora/internal/application/repository"` 与 `"github.com/Tencent/WeKnora/internal/types/interfaces"`，把 `knowledgeService: &fakeKnowledgeServiceForUniversal{db: db}` 的假实现也加到测试文件：

```go
type fakeKnowledgeServiceForUniversal struct {
	interfaces.KnowledgeService
	db *gorm.DB
}

func (f *fakeKnowledgeServiceForUniversal) CreateKnowledgeFromFile(_ context.Context, kbID string, file *multipart.FileHeader, _ map[string]string, _ *bool, customName string, _ []string, _ string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	k := &types.Knowledge{ID: uuid.New().String(), KnowledgeBaseID: kbID, FileName: customName}
	_ = f.db.Create(k).Error
	return k, nil
}

func (f *fakeKnowledgeServiceForUniversal) DeleteKnowledge(_ context.Context, id string) error {
	return f.db.Where("id = ?", id).Delete(&types.Knowledge{}).Error
}
```

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/application/service/ -run 'TestEnsureUniversalDocsKB|TestResolveBoundKnowledgeIDs|TestSetBindings' -count=1`
Expected: PASS

- [ ] **Step 6: Commit**

```bash
git add internal/types/universal_document.go internal/types/interfaces/universal_document.go internal/application/service/universal_document.go internal/application/service/universal_document_test.go
git commit -m "feat(universal-docs): add service (lazy KB, batches, bindings, resolve)"
```

---

## Task 4: HTTP Handler + 路由 + DI 装配

**Files:**
- Create: `internal/handler/universal_document.go`
- Create: `internal/handler/universal_document_test.go`
- Create: `internal/router/routes_universal_document.go`
- Modify: `internal/router/router.go`（RouterParams + 注册）
- Modify: `internal/container/container.go`（3 处 Provide）

**Interfaces:**
- Consumes: `interfaces.UniversalDocService`（Task 3）。
- Produces `handler.UniversalDocHandler` + `router.RegisterUniversalDocRoutes`。

- [ ] **Step 1: 写失败测试（路由注册与列表 handler 基本形状）**

Create `internal/handler/universal_document_test.go`:

```go
package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUniversalDocService struct {
	interfaces.UniversalDocService
	listView []*types.UniversalDocBatchView
}

func (s *stubUniversalDocService) ListBatches(_ context.Context, _ uint64) ([]*types.UniversalDocBatchView, error) {
	return s.listView, nil
}

func TestUniversalDocHandler_ListBatches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUniversalDocHandler(&stubUniversalDocService{
		listView: []*types.UniversalDocBatchView{{ID: "b1", DisplayName: "a.md", BatchKind: "file"}},
	})
	r := gin.New()
	r.GET("/universal-docs", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		h.ListBatches(c)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/universal-docs", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Success bool                          `json:"success"`
		Data    []*types.UniversalDocBatchView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.Len(t, body.Data, 1)
}
```

- [ ] **Step 2: 跑测试确认失败**

Run: `go test ./internal/handler/ -run TestUniversalDocHandler_ListBatches -count=1`
Expected: FAIL，`undefined: NewUniversalDocHandler`

- [ ] **Step 3: 写 handler**

Create `internal/handler/universal_document.go`:

```go
package handler

import (
	"context"
	"fmt"
	"net/http"
	"path"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// UniversalDocHandler exposes universal-document batch endpoints.
type UniversalDocHandler struct {
	svc interfaces.UniversalDocService
}

// NewUniversalDocHandler constructs a UniversalDocHandler.
func NewUniversalDocHandler(svc interfaces.UniversalDocService) *UniversalDocHandler {
	return &UniversalDocHandler{svc: svc}
}

func (h *UniversalDocHandler) tenantID(c *gin.Context) uint64 {
	return c.GetUint64(types.TenantIDContextKey.String())
}

func (h *UniversalDocHandler) userID(c *gin.Context) string {
	return c.GetString(types.UserIDContextKey.String())
}

// ctx pins the execution tenant so CreateKnowledgeFromFile (which reads
// TenantIDContextKey + TenantInfoContextKey) and DeleteKnowledge resolve
// storage/tenant exactly like the KB upload handler does.
func (h *UniversalDocHandler) ctx(c *gin.Context) context.Context {
	return types.WithExecutionTenant(c.Request.Context(), h.tenantID(c))
}

func (h *UniversalDocHandler) ListBatches(c *gin.Context) {
	views, err := h.svc.ListBatches(h.ctx(c), h.tenantID(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

func (h *UniversalDocHandler) UploadFile(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		_ = c.Error(err)
		return
	}
	batch, err := h.svc.CreateFileBatch(h.ctx(c), h.tenantID(c), h.userID(c), file, c.PostForm("fileName"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": batch})
}

func (h *UniversalDocHandler) UploadFolder(c *gin.Context) {
	form, err := c.MultipartForm()
	if err != nil {
		_ = c.Error(err)
		return
	}
	files := form.File["file"]
	relPaths := form.Value["relativePath"]
	if len(files) == 0 {
		_ = c.Error(fmt.Errorf("no files in folder upload"))
		return
	}
	if len(relPaths) != len(files) {
		_ = c.Error(fmt.Errorf("relativePath count mismatch"))
		return
	}
	folderName := c.PostForm("folderName")
	if folderName == "" && len(relPaths) > 0 {
		folderName = path.Base(path.Dir(relPaths[0]))
	}
	batch, err := h.svc.CreateFolderBatch(h.ctx(c), h.tenantID(c), h.userID(c), files, relPaths, folderName)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": batch})
}

type setBindingsBody struct {
	TargetKBIDs []string `json:"target_kb_ids"`
}

func (h *UniversalDocHandler) SetBindings(c *gin.Context) {
	var body setBindingsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		return
	}
	if err := h.svc.SetBindings(h.ctx(c), h.tenantID(c), c.Param("batchId"), body.TargetKBIDs); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *UniversalDocHandler) DeleteBatch(c *gin.Context) {
	if err := h.svc.DeleteBatch(h.ctx(c), h.tenantID(c), c.Param("batchId")); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
```

- [ ] **Step 4: 写路由文件**

Create `internal/router/routes_universal_document.go`:

```go
package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterUniversalDocRoutes wires universal-document batch endpoints.
// JWT-only feature: no api-key policy, so the api-key authorizer leaves these
// routes untouched (mirrors RegisterProjectRoutes).
func RegisterUniversalDocRoutes(r *gin.RouterGroup, h *handler.UniversalDocHandler, g *rbacGuards) {
	ud := r.Group("/universal-docs")
	{
		ud.GET("", g.Viewer(), h.ListBatches)
		ud.POST("/file", g.Contributor(), h.UploadFile)
		ud.POST("/folder", g.Contributor(), h.UploadFolder)
		ud.PUT("/:batchId/bindings", g.Contributor(), h.SetBindings)
		ud.DELETE("/:batchId", g.Contributor(), h.DeleteBatch)
	}
}
```

- [ ] **Step 5: 装配 RouterParams 与注册**

Modify `internal/router/router.go`：在 `RouterParams` 结构体里 `ProjectHandler *handler.ProjectHandler` 之后加一行：

```go
	UniversalDocHandler          *handler.UniversalDocHandler
```

在 `RegisterProjectRoutes(v1, params.ProjectHandler, rbacGuards)` 之后加：

```go
		RegisterUniversalDocRoutes(v1, params.UniversalDocHandler, rbacGuards)
```

- [ ] **Step 6: DI 装配**

Modify `internal/container/container.go`：

在 `must(container.Provide(repository.NewProjectRepository))`（约 :173）之后加：

```go
	must(container.Provide(repository.NewUniversalDocRepository))
```

在 `must(container.Provide(service.NewProjectService))`（约 :270）之后加：

```go
	must(container.Provide(service.NewUniversalDocService))
```

在 `must(container.Provide(handler.NewProjectHandler))`（约 :695）之后加：

```go
	must(container.Provide(handler.NewUniversalDocHandler))
```

- [ ] **Step 7: 跑测试 + 编译**

Run: `go test ./internal/handler/ -run TestUniversalDocHandler_ListBatches -count=1 && go build ./...`
Expected: 测试 PASS，全量 build 通过

- [ ] **Step 8: Commit**

```bash
git add internal/handler/universal_document.go internal/handler/universal_document_test.go internal/router/routes_universal_document.go internal/router/router.go internal/container/container.go
git commit -m "feat(universal-docs): add HTTP handler, routes, and DI wiring"
```

---

## Task 5: 检索注入（buildSearchTargets）

**Files:**
- Modify: `internal/application/service/session.go`（struct 字段 + 构造参数）
- Modify: `internal/application/service/session_knowledge_qa.go`（`buildSearchTargets` 末尾注入）
- Test: `internal/application/service/session_universal_inject_test.go`

**Interfaces:**
- Consumes: `interfaces.UniversalDocService.ResolveBoundKnowledgeIDs`（Task 3）。
- Produces: `buildSearchTargets` 在返回前，为每个有绑定通用文档的 `SearchTargetTypeKnowledgeBase` 目标追加/合并 `SearchTargetTypeKnowledge` target。

- [ ] **Step 1: 给 sessionService 加字段与构造参数**

Modify `internal/application/service/session.go`：

struct 中 `kbShareService interfaces.KBShareService` 之后加：

```go
	universalDocService   interfaces.UniversalDocService // Bound universal documents injected into search targets
```

`NewSessionService` 参数列表末尾（`audit interfaces.AuditLogService,` 之后）加：

```go
	universalDocService interfaces.UniversalDocService,
```

构造体 `audit: audit,` 之后加：

```go
		universalDocService:   universalDocService,
```

- [ ] **Step 2: 写失败测试**

Create `internal/application/service/session_universal_inject_test.go`:

```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUniversalResolver struct {
	interfaces.UniversalDocService
	res *types.UniversalDocResolve
}

func (s *stubUniversalResolver) ResolveBoundKnowledgeIDs(_ context.Context, _ uint64, _ []string) (*types.UniversalDocResolve, error) {
	return s.res, nil
}

func TestBuildSearchTargets_InjectsBoundUniversalDocs(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
				"ukb": {ID: "ukb", TenantID: 100, Type: types.KnowledgeBaseTypeDocument, IsTemporary: true},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{
			UniversalKBID: "ukb",
			ByTargetKB:    map[string][]string{"kb1": {"ud1", "ud2"}},
		}},
	}

	targets, err := svc.buildSearchTargets(
		tagTargetContext(), 100, []string{"kb1"}, nil, nil,
	)
	require.NoError(t, err)

	// One full-KB target (kb1) plus one knowledge-scoped target on the hidden
	// universal KB (ukb) carrying the bound doc IDs.
	var full, scoped int
	for _, tg := range targets {
		switch tg.Type {
		case types.SearchTargetTypeKnowledgeBase:
			full++
			assert.Equal(t, "kb1", tg.KnowledgeBaseID)
		case types.SearchTargetTypeKnowledge:
			scoped++
			assert.Equal(t, "ukb", tg.KnowledgeBaseID) // hidden KB carries the embedding model
			assert.ElementsMatch(t, []string{"ud1", "ud2"}, tg.KnowledgeIDs)
		}
	}
	assert.Equal(t, 1, full)
	assert.Equal(t, 1, scoped)
}

func TestBuildSearchTargets_NoBindingsNoInjection(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{ByTargetKB: map[string][]string{}}},
	}

	targets, err := svc.buildSearchTargets(tagTargetContext(), 100, []string{"kb1"}, nil, nil)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, types.SearchTargetTypeKnowledgeBase, targets[0].Type)
}
```

- [ ] **Step 3: 跑测试确认失败**

Run: `go test ./internal/application/service/ -run 'TestBuildSearchTargets_InjectsBoundUniversalDocs|TestBuildSearchTargets_NoBindingsNoInjection' -count=1`
Expected: FAIL（注入逻辑未实现，scoped 计数为 0）

- [ ] **Step 4: 实现注入**

Modify `internal/application/service/session_knowledge_qa.go`：在 `buildSearchTargets` 的 `return targets, nil`（函数末尾，`logger.Infof(ctx, "Built %d search targets...` 之后）之前插入：

```go
	// Inject universal documents bound to the fully-searched KBs. Their chunks
	// live in the hidden universal KB, so we add ONE knowledge-scoped target on
	// that hidden KB carrying the union of bound doc IDs. The hidden KB carries
	// the embedding model the documents were vectorized with — using a user KB
	// id here would search the wrong vector space and recall nothing.
	if s.universalDocService != nil && len(knowledgeBaseIDs) > 0 {
		resolved, err := s.universalDocService.ResolveBoundKnowledgeIDs(ctx, tenantID, knowledgeBaseIDs)
		if err != nil {
			logger.Warnf(ctx, "resolve bound universal docs failed: %v", err)
		} else if resolved != nil && resolved.UniversalKBID != "" && len(resolved.ByTargetKB) > 0 {
			allDocIDs := make([]string, 0)
			for _, docIDs := range resolved.ByTargetKB {
				allDocIDs = append(allDocIDs, docIDs...)
			}
			allDocIDs = uniqueNonEmptyStrings(allDocIDs)
			if len(allDocIDs) > 0 {
				targets = append(targets, &types.SearchTarget{
					Type:                    types.SearchTargetTypeKnowledge,
					KnowledgeBaseID:         resolved.UniversalKBID,
					TenantID:                tenantID,
					KnowledgeIDs:            allDocIDs,
					DisableRecallThresholds: true,
				})
			}
		}
	}
```

> **说明**：
> - `knowledgeBaseIDs` 在此处已通过 project-scope 过滤（`session_knowledge_qa.go:490-503`），越界 KB 连同其绑定文档天然被排除。
> - **一个隐藏库 target 合并所有被 @ KB 的绑定文档 id**（而非每 KB 一个 target）：通用文档全在同一个隐藏库、共用同一 embedding 模型，合并成一次检索更高效；D4「仅检索该 KB 绑定的通用文档」仍然成立——因为进入 `allDocIDs` 的只有被 @ KB 所绑定的文档。
> - 用 `resolved.UniversalKBID` 作为 `KnowledgeBaseID` 是正确性要求（向量空间匹配），不是简化。

- [ ] **Step 5: 跑测试确认通过**

Run: `go test ./internal/application/service/ -run 'TestBuildSearchTargets' -count=1`
Expected: PASS（新测试 + 既有 `TestBuildSearchTargets_*` 全部通过）

- [ ] **Step 6: 全量 service 包测试**

Run: `go test ./internal/application/service/ -count=1 -run 'TestBuild|TestSession|TestAgent'`
Expected: PASS（确认 `NewSessionService` 签名变更没有破坏既有测试；若构造调用点编译失败，同步修 `session.go` 唯一构造调用处——它就在同文件 `NewSessionService` 返回处）

- [ ] **Step 7: Commit**

```bash
git add internal/application/service/session.go internal/application/service/session_knowledge_qa.go internal/application/service/session_universal_inject_test.go
git commit -m "feat(universal-docs): inject bound universal docs into search targets"
```

---

## Task 6: 前端 API 模块

> **测试框架说明（重要）**：本项目前端测试用 `tsx --test`（Node 内置 test runner），**不是 vitest**。惯例是把可单测的逻辑抽成纯函数 helper 再用 `node:test` 测（参照 `frontend/src/api/knowledge-base/knowledgeFileListQuery.test.ts`）。因此本任务的 FormData 构造抽到 `formData.ts`，API 模块只做薄包装。

**Files:**
- Create: `frontend/src/api/universal-docs/formData.ts`（纯函数，可单测）
- Create: `frontend/src/api/universal-docs/index.ts`
- Test: `frontend/src/api/universal-docs/formData.test.ts`

**Interfaces:**
- Consumes: `get/post/put/del/postUpload` from `@/utils/request`。
- Produces:
  - `listUniversalBatches(): Promise<WithStatus<UniversalDocBatchView[]>>`
  - `uploadUniversalFile(file: File, fileName?: string, onProgress?, config?): Promise<...>`
  - `uploadUniversalFolder(files: { file: File; relativePath: string }[], folderName: string, onProgress?): Promise<...>`
  - `setUniversalBindings(batchId: string, kbIds: string[]): Promise<...>`
  - `deleteUniversalBatch(batchId: string): Promise<...>`
  - `interface UniversalDocBatchView { id: string; batch_kind: 'file'|'folder'; display_name: string; document_count: number; bound_kb_ids: string[]; created_at: string }`

- [ ] **Step 1: 写失败测试**

Create `frontend/src/api/universal-docs/formData.test.ts`:

```ts
import assert from 'node:assert/strict'
import test from 'node:test'

import { buildFileFormData, buildFolderFormData } from './formData'

test('buildFileFormData appends file and optional fileName', () => {
  const file = new File(['x'], 'a.md')
  const fd = buildFileFormData(file, 'docs/a.md')
  assert.equal(fd.get('file'), file)
  assert.equal(fd.get('fileName'), 'docs/a.md')
})

test('buildFileFormData omits empty fileName', () => {
  const file = new File(['x'], 'a.md')
  const fd = buildFileFormData(file)
  assert.equal(fd.get('fileName'), null)
})

test('buildFolderFormData appends paired files/relativePaths and folderName', () => {
  const f1 = new File(['x'], 'a.md')
  const f2 = new File(['y'], 'b.md')
  const fd = buildFolderFormData(
    [{ file: f1, relativePath: 'docs/a.md' }, { file: f2, relativePath: 'docs/sub/b.md' }],
    'docs',
  )
  const files = fd.getAll('file')
  const paths = fd.getAll('relativePath')
  assert.equal(files.length, 2)
  assert.deepEqual(paths, ['docs/a.md', 'docs/sub/b.md'])
  assert.equal(fd.get('folderName'), 'docs')
})
```

- [ ] **Step 2: 跑测试确认失败**

Run: `cd frontend && npx tsx --test src/api/universal-docs/formData.test.ts`
Expected: FAIL（模块 `./formData` 不存在）

- [ ] **Step 3: 写纯函数 helper 与 API 模块**

Create `frontend/src/api/universal-docs/formData.ts`:

```ts
export function buildFileFormData(file: File, fileName?: string): FormData {
  const fd = new FormData()
  fd.append('file', file)
  if (fileName) fd.append('fileName', fileName)
  return fd
}

export function buildFolderFormData(
  files: { file: File; relativePath: string }[],
  folderName: string,
): FormData {
  const fd = new FormData()
  for (const { file, relativePath } of files) {
    fd.append('file', file)
    fd.append('relativePath', relativePath)
  }
  fd.append('folderName', folderName)
  return fd
}
```

Create `frontend/src/api/universal-docs/index.ts`:

```ts
import { get, put, del, postUpload } from '@/utils/request'
import { buildFileFormData, buildFolderFormData } from './formData'

export interface UniversalDocBatchView {
  id: string
  batch_kind: 'file' | 'folder'
  display_name: string
  document_count: number
  bound_kb_ids: string[]
  created_at: string
}

export function listUniversalBatches() {
  return get<UniversalDocBatchView[]>('/api/v1/universal-docs')
}

export function uploadUniversalFile(
  file: File,
  fileName?: string,
  onProgress?: (e: any) => void,
  config?: { signal?: AbortSignal },
) {
  return postUpload('/api/v1/universal-docs/file', buildFileFormData(file, fileName), onProgress, config)
}

export function uploadUniversalFolder(
  files: { file: File; relativePath: string }[],
  folderName: string,
  onProgress?: (e: any) => void,
) {
  return postUpload('/api/v1/universal-docs/folder', buildFolderFormData(files, folderName), onProgress)
}

export function setUniversalBindings(batchId: string, kbIds: string[]) {
  return put(`/api/v1/universal-docs/${batchId}/bindings`, { target_kb_ids: kbIds })
}

export function deleteUniversalBatch(batchId: string) {
  return del(`/api/v1/universal-docs/${batchId}`)
}
```

- [ ] **Step 4: 跑测试确认通过**

Run: `cd frontend && npx tsx --test src/api/universal-docs/formData.test.ts`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add frontend/src/api/universal-docs/formData.ts frontend/src/api/universal-docs/formData.test.ts frontend/src/api/universal-docs/index.ts
git commit -m "feat(universal-docs): add frontend API module"
```

---

## Task 7: 「通用」tab（工具栏 + 列表页）

**Files:**
- Modify: `frontend/src/components/ResourceListToolbar.vue`
- Modify: `frontend/src/views/knowledge/KnowledgeBaseList.vue`
- Modify: `frontend/src/i18n/locales/zh-CN/common.ts` / `en-US/common.ts`

**Interfaces:**
- Consumes: `UniversalDocPanel.vue`（Task 8 创建；本任务先渲染占位并在 Task 8 填实）。
- Produces: `spaceSelection === 'universal'` 时渲染 `<UniversalDocPanel />`。

- [ ] **Step 1: 加 i18n 键**

Modify `frontend/src/i18n/locales/zh-CN/common.ts` 的 `listSpaceSidebar` 块，加 `universal: '通用'`：

```ts
  listSpaceSidebar: {
    all: '全部',
    workspace: '本空间',
    spaces: '共享给我',
    favorites: '收藏',
    recents: '最近',
    universal: '通用'
  },
```

Modify `frontend/src/i18n/locales/en-US/common.ts` 的 `listSpaceSidebar` 块，加 `universal: 'Universal'`：

```ts
  listSpaceSidebar: {
    all: 'All',
    workspace: 'Workspace',
    spaces: 'Shared with me',
    favorites: 'Starred',
    recents: 'Recent',
    universal: 'Universal'
  },
```

- [ ] **Step 2: 工具栏加 tab + prop**

Modify `frontend/src/components/ResourceListToolbar.vue`：

props 里 `countMine?: number` 之后加：

```ts
  countUniversal?: number
```

`scopes` computed 的 resource 分支（`{ value: 'mine', ... }` 那行之后）加：

```ts
  { value: 'universal', label: t('listSpaceSidebar.universal'), count: props.countUniversal },
```

- [ ] **Step 3: 列表页加 reserved scope、watcher 放行与渲染分支**

Modify `frontend/src/views/knowledge/KnowledgeBaseList.vue`：

**(a)** `RESERVED_SCOPES` 改为：

```ts
const RESERVED_SCOPES = new Set(['all', 'mine', 'favorites', 'recents', 'universal'])
```

**(b)** `watch(spaceSelection, ...)`（约 :1207）里的内联伪 scope 判断**必须加 `universal`**，否则 `'universal'` 会落进「按组织 ID 拉共享知识库」分支而 404：

```ts
  if (val === 'all' || val === 'mine' || val === 'favorites' || val === 'recents' || val === 'universal' || !val) {
    spaceKbsList.value = []
    return
  }
```

**(c)** 在模板里找到 `spaceSelection === 'mine'` 的 `<div v-if="...">`（约 :361）之前，插入通用分支：

```html
        <UniversalDocPanel
          v-if="spaceSelection === 'universal'"
          :active="spaceSelection === 'universal'"
        />
```

**(d)** 在 `<script setup>` import 区加：

```ts
import UniversalDocPanel from './components/UniversalDocPanel.vue'
```

- [ ] **Step 4: 创建占位面板（Task 8 填实）**

Create `frontend/src/views/knowledge/components/UniversalDocPanel.vue`（最小可渲染版本）：

```vue
<template>
  <div class="universal-doc-panel">
    <div class="universal-doc-empty">{{ $t('listSpaceSidebar.universal') }}</div>
  </div>
</template>

<script setup lang="ts">
defineProps<{ active: boolean }>()
</script>
```

- [ ] **Step 5: 类型检查**

Run: `cd frontend && npx vue-tsc --noEmit -p tsconfig.json 2>&1 | head -30`（若无该脚本，跑 `npm run build -- --mode development 2>&1 | head -30`）
Expected: 无新增类型错误

- [ ] **Step 6: Commit**

```bash
git add frontend/src/components/ResourceListToolbar.vue frontend/src/views/knowledge/KnowledgeBaseList.vue frontend/src/views/knowledge/components/UniversalDocPanel.vue frontend/src/i18n/locales/zh-CN/common.ts frontend/src/i18n/locales/en-US/common.ts
git commit -m "feat(universal-docs): add 通用 tab to KB list toolbar"
```

---

## Task 8: 通用面板（上传按钮 + 列表 + 绑定弹窗）

**Files:**
- Modify: `frontend/src/views/knowledge/components/KbUploadSourceDropdown.vue`（加 `includeUrl` prop）
- Create: `frontend/src/views/knowledge/components/UniversalDocBindDialog.vue`
- Rewrite: `frontend/src/views/knowledge/components/UniversalDocPanel.vue`
- Test: `frontend/src/views/knowledge/components/universalDocUpload.test.ts`（纯逻辑 helper 测试，node:test）
- Create: `frontend/src/views/knowledge/components/universalDocUpload.ts`
- Modify: `frontend/src/i18n/locales/zh-CN/knowledge.ts` / `en-US/knowledge.ts`

**Interfaces:**
- Consumes: Task 6 API、`KbUploadSourceDropdown`（加 prop 后复用）、`listKnowledgeBases`（`@/api/knowledge-base/index`）。
- Produces: 通用面板完整交互。

- [ ] **Step 1: 给上传下拉加 includeUrl + 自定义两项文案的 props**

Modify `frontend/src/views/knowledge/components/KbUploadSourceDropdown.vue`：

props 定义加：

```ts
  includeUrl?: boolean
  uploadLabel?: string
  uploadFolderLabel?: string
```

withDefaults 默认加：

```ts
  includeUrl: true,
  uploadLabel: '',
  uploadFolderLabel: '',
```

`dropdownOptions` 里把「导入网页」项改为条件包含，并让两项文案可被覆盖。将现有：

```ts
  const options = [
    { content: t('upload.uploadDocument'), value: 'upload', prefixIcon: () => h(FileAddIcon, sourceIconProps) },
    { content: t('upload.uploadFolder'), value: 'uploadFolder', prefixIcon: () => h(FolderAddIcon, sourceIconProps) },
    { content: t('knowledgeBase.importURL'), value: 'importURL', prefixIcon: () => h(LinkIcon, sourceIconProps) },
  ]
```

改为：

```ts
  const options = [
    { content: props.uploadLabel || t('upload.uploadDocument'), value: 'upload', prefixIcon: () => h(FileAddIcon, sourceIconProps) },
    { content: props.uploadFolderLabel || t('upload.uploadFolder'), value: 'uploadFolder', prefixIcon: () => h(FolderAddIcon, sourceIconProps) },
  ]
  if (props.includeUrl) {
    options.push({ content: t('knowledgeBase.importURL'), value: 'importURL', prefixIcon: () => h(LinkIcon, sourceIconProps) })
  }
```

- [ ] **Step 2: 加 i18n 键**

Modify `frontend/src/i18n/locales/zh-CN/knowledge.ts`，在顶层对象里加一个命名空间：

```ts
  universalDocs: {
    addDocument: '添加通用文档',
    uploadDocument: '上传通用文档',
    uploadFolder: '上传通用文件夹',
    bindTitle: '选择生效的知识库',
    bindHint: '勾选后，Agent 检索这些知识库时会一并检索该通用文档/文件夹。',
    effectiveKBs: '生效知识库',
    delete: '删除',
    empty: '还没有通用文档，点击右上角「添加通用文档」开始上传。',
    uploaded: '上传成功，请选择生效的知识库',
    docCount: '{count} 个文档',
    boundCount: '已绑定 {count} 个知识库',
  },
```

Modify `frontend/src/i18n/locales/en-US/knowledge.ts` 对应加：

```ts
  universalDocs: {
    addDocument: 'Add Universal Doc',
    uploadDocument: 'Upload Universal Doc',
    uploadFolder: 'Upload Universal Folder',
    bindTitle: 'Choose Knowledge Bases',
    bindHint: 'When these knowledge bases are searched, the universal docs/folders are retrieved too.',
    effectiveKBs: 'Effective KBs',
    delete: 'Delete',
    empty: 'No universal docs yet. Click "Add Universal Doc" at the top right to upload.',
    uploaded: 'Uploaded. Choose the knowledge bases to bind.',
    docCount: '{count} docs',
    boundCount: 'Bound to {count} KBs',
  },
```

- [ ] **Step 3: 写绑定弹窗组件**

Create `frontend/src/views/knowledge/components/UniversalDocBindDialog.vue`:

```vue
<template>
  <t-dialog
    :visible="visible"
    :header="$t('universalDocs.bindTitle')"
    width="520px"
    :confirm-btn="{ content: $t('common.confirm'), theme: 'primary', loading: saving }"
    :cancel-btn="{ content: $t('common.cancel') }"
    @confirm="onConfirm"
    @cancel="close"
    @update:visible="(v: boolean) => { if (!v) close() }"
  >
    <div class="bind-hint">{{ $t('universalDocs.bindHint') }}</div>
    <div v-if="loading" class="bind-loading"><t-loading size="small" /></div>
    <div v-else class="bind-list">
      <label v-for="kb in kbs" :key="kb.id" class="bind-row">
        <t-checkbox :checked="selected.includes(kb.id)" @change="(v: boolean) => toggle(kb.id, v)" />
        <span class="bind-name">{{ kb.name }}</span>
      </label>
      <div v-if="kbs.length === 0" class="bind-empty">{{ $t('universalDocs.empty') }}</div>
    </div>
  </t-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import { listKnowledgeBases } from '@/api/knowledge-base/index'
import { setUniversalBindings } from '@/api/universal-docs'

const props = defineProps<{ visible: boolean; batchId: string; initialKbIds: string[] }>()
const emit = defineEmits<{ 'update:visible': [boolean]; saved: [] }>()

const kbs = ref<{ id: string; name: string }[]>([])
const selected = ref<string[]>([])
const loading = ref(false)
const saving = ref(false)

async function load() {
  loading.value = true
  try {
    const res: any = await listKnowledgeBases()
    const list = res?.data ?? []
    kbs.value = list
      .filter((kb: any) => !kb.is_temporary)
      .map((kb: any) => ({ id: kb.id, name: kb.name }))
  } finally {
    loading.value = false
  }
}

watch(() => props.visible, (v) => {
  if (v) {
    selected.value = [...props.initialKbIds]
    load()
  }
})

function toggle(id: string, checked: boolean) {
  if (checked) {
    if (!selected.value.includes(id)) selected.value.push(id)
  } else {
    selected.value = selected.value.filter(x => x !== id)
  }
}

function close() {
  emit('update:visible', false)
}

async function onConfirm() {
  saving.value = true
  try {
    await setUniversalBindings(props.batchId, selected.value)
    MessagePlugin.success('OK')
    emit('saved')
    close()
  } finally {
    saving.value = false
  }
}
</script>

<style scoped lang="less">
.bind-hint { color: var(--td-text-color-secondary); font-size: 12px; margin-bottom: 12px; }
.bind-list { max-height: 360px; overflow-y: auto; }
.bind-row { display: flex; align-items: center; gap: 8px; padding: 6px 0; cursor: pointer; }
.bind-name { font-size: 14px; }
.bind-empty { color: var(--td-text-color-placeholder); text-align: center; padding: 24px 0; }
</style>
```

- [ ] **Step 4: 写失败测试（上传选择归类逻辑）**

Create `frontend/src/views/knowledge/components/universalDocUpload.ts` 的测试 `frontend/src/views/knowledge/components/universalDocUpload.test.ts`（node:test）：

```ts
import assert from 'node:assert/strict'
import test from 'node:test'

import { describeUploadSelection } from './universalDocUpload'

test('single plain file resolves to a file upload', () => {
  const f = new File(['x'], 'a.md')
  const sel = describeUploadSelection([f])
  assert.equal(sel.kind, 'file')
  assert.equal(sel.file, f)
})

test('webkitRelativePath files resolve to a folder upload with root name', () => {
  const a = Object.assign(new File(['x'], 'a.md'), { webkitRelativePath: 'docs/a.md' })
  const b = Object.assign(new File(['y'], 'b.md'), { webkitRelativePath: 'docs/sub/b.md' })
  const sel = describeUploadSelection([a, b])
  assert.equal(sel.kind, 'folder')
  assert.equal(sel.folderName, 'docs')
  assert.deepEqual(sel.files.map(x => x.relativePath), ['docs/a.md', 'docs/sub/b.md'])
})

test('empty selection resolves to none', () => {
  assert.equal(describeUploadSelection([]).kind, 'none')
})
```

- [ ] **Step 5: 跑测试确认失败**

Run: `cd frontend && npx tsx --test src/views/knowledge/components/universalDocUpload.test.ts`
Expected: FAIL（模块不存在）

- [ ] **Step 5b: 写纯函数 helper**

Create `frontend/src/views/knowledge/components/universalDocUpload.ts`:

```ts
export type UploadSelection =
  | { kind: 'none' }
  | { kind: 'file'; file: File }
  | { kind: 'folder'; folderName: string; files: { file: File; relativePath: string }[] }

/**
 * Classifies a file-picker selection. A folder picker stamps every File with
 * webkitRelativePath; a plain picker leaves it empty. Mirrors how the KB page
 * distinguishes the two (folder upload = relative-path-qualified fileName).
 */
export function describeUploadSelection(files: File[]): UploadSelection {
  if (files.length === 0) return { kind: 'none' }
  const first = files[0] as File & { webkitRelativePath?: string }
  if (first.webkitRelativePath) {
    return {
      kind: 'folder',
      folderName: first.webkitRelativePath.split('/')[0] || 'folder',
      files: files.map(f => ({
        file: f,
        relativePath: (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name,
      })),
    }
  }
  return { kind: 'file', file: first }
}
```

- [ ] **Step 5c: 跑测试确认通过**

Run: `cd frontend && npx tsx --test src/views/knowledge/components/universalDocUpload.test.ts`
Expected: PASS

- [ ] **Step 6: 写完整面板**

Rewrite `frontend/src/views/knowledge/components/UniversalDocPanel.vue`:

```vue
<template>
  <div class="universal-doc-panel">
    <div class="universal-doc-toolbar">
      <KbUploadSourceDropdown
        :trigger-label="$t('universalDocs.addDocument')"
        trigger-icon="add"
        trigger-class="universal-add-btn"
        :include-url="false"
        :include-manual="false"
        :upload-label="$t('universalDocs.uploadDocument')"
        :upload-folder-label="$t('universalDocs.uploadFolder')"
        :tooltip="$t('universalDocs.addDocument')"
        @files="onFiles"
      />
    </div>

    <div v-if="loading" class="universal-doc-loading"><t-loading size="small" /></div>
    <div v-else-if="batches.length === 0" class="universal-doc-empty">
      {{ $t('universalDocs.empty') }}
    </div>
    <div v-else class="universal-doc-list">
      <div v-for="b in batches" :key="b.id" class="universal-doc-card">
        <div class="card-main">
          <div class="card-title">{{ b.display_name }}</div>
          <div class="card-meta">
            <span>{{ $t('universalDocs.docCount', { count: b.document_count }) }}</span>
            <span>·</span>
            <span>{{ $t('universalDocs.boundCount', { count: b.bound_kb_ids.length }) }}</span>
          </div>
        </div>
        <div class="card-actions">
          <t-button variant="text" size="small" @click="openBind(b)">
            {{ $t('universalDocs.effectiveKBs') }}
          </t-button>
          <t-button variant="text" size="small" theme="danger" @click="remove(b)">
            {{ $t('universalDocs.delete') }}
          </t-button>
        </div>
      </div>
    </div>

    <UniversalDocBindDialog
      v-model:visible="bindVisible"
      :batch-id="bindBatchId"
      :initial-kb-ids="bindInitialKbIds"
      @saved="reload"
    />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { MessagePlugin } from 'tdesign-vue-next'
import KbUploadSourceDropdown from './KbUploadSourceDropdown.vue'
import UniversalDocBindDialog from './UniversalDocBindDialog.vue'
import { describeUploadSelection } from './universalDocUpload'
import {
  listUniversalBatches, uploadUniversalFile, uploadUniversalFolder, deleteUniversalBatch,
  type UniversalDocBatchView,
} from '@/api/universal-docs'

defineProps<{ active: boolean }>()

const batches = ref<UniversalDocBatchView[]>([])
const loading = ref(false)
const bindVisible = ref(false)
const bindBatchId = ref('')
const bindInitialKbIds = ref<string[]>([])

async function reload() {
  loading.value = true
  try {
    const res: any = await listUniversalBatches()
    batches.value = res?.data ?? []
  } finally {
    loading.value = false
  }
}

async function onFiles(files: File[]) {
  const sel = describeUploadSelection(files)
  if (sel.kind === 'none') return
  try {
    let res: any
    if (sel.kind === 'folder') {
      res = await uploadUniversalFolder(sel.files, sel.folderName)
    } else {
      res = await uploadUniversalFile(sel.file, sel.file.name)
    }
    MessagePlugin.success('OK')
    await reload()
    openBind({ id: res?.data?.id, bound_kb_ids: [] } as any)
  } catch (e: any) {
    MessagePlugin.error(e?.message ?? 'upload failed')
  }
}

function openBind(b: { id: string; bound_kb_ids: string[] }) {
  bindBatchId.value = b.id
  bindInitialKbIds.value = [...(b.bound_kb_ids ?? [])]
  bindVisible.value = true
}

async function remove(b: UniversalDocBatchView) {
  await deleteUniversalBatch(b.id)
  await reload()
}

reload()
</script>

<style scoped lang="less">
.universal-doc-panel { padding: 16px 0; }
.universal-doc-toolbar { display: flex; justify-content: flex-end; margin-bottom: 16px; }
.universal-doc-toolbar :deep(.universal-add-btn) {
  background: var(--td-brand-color);
  color: var(--td-text-color-anti);
}
.universal-doc-list { display: flex; flex-direction: column; gap: 12px; }
.universal-doc-card {
  display: flex; align-items: center; justify-content: space-between;
  padding: 12px 16px; border: 1px solid var(--td-component-stroke); border-radius: 8px;
}
.card-title { font-size: 14px; font-weight: 500; }
.card-meta { font-size: 12px; color: var(--td-text-color-secondary); margin-top: 4px; display: flex; gap: 6px; }
.universal-doc-empty { text-align: center; color: var(--td-text-color-placeholder); padding: 48px 0; }
</style>
```

- [ ] **Step 7: 跑测试确认通过**

Run: `cd frontend && npx tsx --test src/views/knowledge/components/universalDocUpload.test.ts`
Expected: PASS

- [ ] **Step 8: 类型检查**

Run: `cd frontend && npx vue-tsc --noEmit -p tsconfig.json 2>&1 | head -30`（若项目无该调用，用 `npm run build -- --mode development 2>&1 | head -40`）
Expected: 无新增类型错误

- [ ] **Step 9: Commit**

```bash
git add frontend/src/views/knowledge/components/KbUploadSourceDropdown.vue frontend/src/views/knowledge/components/UniversalDocBindDialog.vue frontend/src/views/knowledge/components/UniversalDocPanel.vue frontend/src/views/knowledge/components/universalDocUpload.ts frontend/src/views/knowledge/components/universalDocUpload.test.ts frontend/src/i18n/locales/zh-CN/knowledge.ts frontend/src/i18n/locales/en-US/knowledge.ts
git commit -m "feat(universal-docs): add panel with upload, list, and bind dialog"
```

---

## Task 9: 端到端验证

**Files:** 无新增，仅验证。

- [ ] **Step 1: 后端全量测试（相关包）**

Run: `go test ./internal/types/... ./internal/application/repository/... ./internal/application/service/... ./internal/handler/... ./internal/database/... -count=1 2>&1 | tail -30`
Expected: PASS（或仅既有无关失败；记录并确认与本次改动无关）

- [ ] **Step 2: 后端全量编译**

Run: `go build ./...`
Expected: 成功

- [ ] **Step 3: 前端测试**

Run: `cd frontend && npx tsx --test src/api/universal-docs/formData.test.ts src/views/knowledge/components/universalDocUpload.test.ts`
Expected: PASS

- [ ] **Step 4: 前端类型检查**

Run: `cd frontend && npx vue-tsc --noEmit -p tsconfig.json 2>&1 | head -30`
Expected: 无新增错误

- [ ] **Step 5: 手工冒烟（如环境可跑）**

按 spec §6 验证：进入知识库列表 → 点「通用」→ 右上角「添加通用文档」悬停出现两个选项 → 上传一个文件 → 自动弹出绑定框，勾选一个 KB → 确认 → 该 KB 卡片显示已绑定。在聊天里 @ 该 KB 提问，确认通用文档内容被召回（日志可见 `ResolveBoundKnowledgeIDs` 返回非空）。

- [ ] **Step 6: 最终提交（若冒烟中有微调）**

```bash
git add -A
git commit -m "chore(universal-docs): end-to-end verification fixes"
```

---

## Self-Review（已执行）

**Spec coverage：**
- §4.1 隐藏库 → Task 3 `ensureUniversalDocsKB` ✅
- §4.2/4.3/4.4 三张表 → Task 1 ✅
- §4.5 双库迁移 + bump → Task 1 ✅
- §5 接口 5 个 → Task 4（路由）+ Task 3（service）+ Task 6（前端 API）✅
- §5.1 service 方法 → Task 3 ✅
- §5.2 检索注入 → Task 5 ✅
- §6.1 通用 tab → Task 7 ✅
- §6.2 绿色按钮 + 下拉两项 → Task 8（`includeUrl=false`）✅
- §6.3 绑定弹窗 → Task 8 ✅
- §6.4 前端 API → Task 6 ✅
- §6.5 轻量上传（复用 filterUploadFiles/buildUploadFileName）→ Task 8 直接读 `webkitRelativePath`，等价复用；未引入 uploadTasksStore ✅
- §6.6 列表卡片 → Task 8 ✅
- §7 错误处理 → Task 3（SetBindings 校验、DeleteBatch 容错）✅
- §8 测试 → 各 Task TDD ✅

**Type consistency：** `UniversalDocBatchView` 字段在后端 Task 1/3、前端 Task 6/8 一致（`batch_kind`/`display_name`/`document_count`/`bound_kb_ids`）。`ResolveBoundKnowledgeIDs` 返回 `*types.UniversalDocResolve`，Task 3（接口+实现）、Task 5（注入 + stub）三处签名一致。`NewSessionService` 参数追加在 Task 5，构造调用点同文件。

**Placeholder scan：** 无 TBD/TODO；所有 code step 含完整代码。

**关键正确性点（已修正，非简化）：** 检索注入使用 `resolved.UniversalKBID`（隐藏库）作为注入 target 的 `KnowledgeBaseID`——通用文档的向量由隐藏库的 embedding 模型生成，若用用户 KB id 会搜错向量空间、召回为空。所有被 @ KB 的绑定文档 id 合并成一个隐藏库 target（同库同模型，一次检索即可，D4 仍成立）。

**已知简化（记录，非缺陷）：** Task 8 上传进度用 `MessagePlugin` 轻提示而非进度条，符合 spec §6.5 的「轻量」定位；若后续要进度条，可在 Task 8 的 `onFiles` 里接 `XMLHttpRequest.upload.onprogress`。
