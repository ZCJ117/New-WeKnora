# 共享空间文件级上传人 + 通用文档跨空间联动 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 让每个文档记录并展示上传人（细化到文件），并让绑定到共享 KB 的通用文档自动出现在其他成员工作空间的「通用」区，可检索、可预览、按权限下载。

**Architecture:** 查询时联动，不做物化复制。`knowledges.uploader_id` 按行记录上传人；通用文档批次与目标 KB 的绑定视为「对 KB 受众的发布」，可见性 = 调用者能否访问批次绑定的任一目标 KB（自有或组织共享）。跨租户预览/下载通过 `access.ResolveUniversalKnowledge` + 新增路由守卫变体放行；检索注入按来源租户生成多个 `SearchTarget`。

**Tech Stack:** Go 1.x + Gin + GORM（Postgres + SQLite 双迁移）、Vue 3 + Pinia + TDesign、testify、node:test (`tsx --test`)。

**Spec:** `docs/superpowers/specs/2026-12-03-shared-space-universal-uploader-design.md`

## Global Constraints

- 双库迁移同步：Postgres `migrations/versioned/000141_knowledge_uploader.{up,down}.sql`，SQLite `migrations/sqlite/000057_knowledge_uploader.{up,down}.sql`；`expectedSQLiteMigrationVersion` 56 → 57；`versionedSQLiteColumns["knowledges"]` 增加 `"uploader_id"`。
- `knowledges.uploader_id`：`VARCHAR(36) NOT NULL DEFAULT ''`，带索引；历史行空串，读接口有值才展示。
- 上传人颗粒度 = 文件行（每条 `knowledges` 一行），不是批次。
- 权限水位：预览/元数据/分块/列表 = viewer；原文件下载 = editor；外来通用批次只读（`SetBindings`/`DeleteBatch` 对外来批次 404）。
- 受限 API Key 不享受通用文档回退：`types.AuthorizeTenantAPIKeyKnowledgeBases` 对隐藏库的拒绝必须照常生效（guard 与 handler 两处）。
- 跨租户展示用户名/空间名仅发生在「调用者可访问该绑定 KB」的前提下；用户/租户解析失败静默留空。
- i18n 6 个 locale 同步新增 key（zh-CN / zh-TW / en-US / ja-JP / ko-KR / ru-RU），`npm run check-i18n` 必须通过。
- 不新增同步任务/物化镜像；撤销 KB 共享后外来批次「下次加载即消失」。
- **本地环境：** 跑 Go 测试前先 `export PATH="/d/Config/mingw64/bin:$PATH"`（MinGW 与 cgo 冲突，见记忆）。所有命令在仓库根目录的 bash 执行。
- **工作区已有未提交改动**：`git status` 显示上一轮通用文档预览/下载/去重工作（`universal_document*.go`、`UniversalDocPanel.vue` 等）。第一次 `git commit` 前必须先问用户「现有改动是否先单独提交」，不要把它们混进本计划的提交。每个任务只 `git add` 该任务列出的文件。

---

## File Structure

| 文件 | 责任 |
|---|---|
| `internal/types/knowledge.go` | `UploaderID`（持久化）+ `UploaderName`（展示） |
| `internal/application/service/knowledge_uploader.go`（新建） | `uploaderIDFromContext` 小工具 |
| `internal/application/service/knowledge_create.go` | 5 处 `types.Knowledge` 构造写入上传人 |
| `internal/application/service/universal_document.go` | 孤儿收养改写上传人；跨租户可见性/绑定/解析 |
| `internal/application/access/universal_docs.go`（新建） | `ResolveUniversalKnowledge` 统一判定 |
| `internal/middleware/kb_access.go` | `RequireKBAccessFromKnowledgeID` + `UniversalKnowledgeAccess` |
| `internal/handler/knowledge.go` | `ListKnowledge` 批量补 `uploader_name` |
| `internal/handler/universal_document.go` | caller 解析、补名、外来批次下载权限 |
| `internal/router/rbac.go` / `router.go` / `routes_knowledge.go` | 守卫变体与装配 |
| `internal/application/service/knowledge.go` | `GetKnowledgeBatchWithSharedAccess` 通用回退 |
| `frontend/src/api/universal-docs/index.ts` | 视图类型新字段 |
| `frontend/src/views/knowledge/components/UniversalDocPanel.vue` | 分组、徽标、只读菜单、上传人 |
| `frontend/src/views/knowledge/components/UniversalDocBindDialog.vue` | 合并可编辑共享 KB |
| `frontend/src/views/knowledge/components/universalDocVisibility.ts`（新建） | 分批/菜单纯函数 |
| `frontend/src/views/knowledge/components/universalDocBindSources.ts`（新建） | 可绑定 KB 合并纯函数 |
| `frontend/src/views/knowledge/components/DocumentCardView.vue` / `DocumentListView.vue` | 文档上传人展示 |

---

### Task 1: 迁移 + 文件级上传人写入

**Files:**
- Create: `migrations/versioned/000141_knowledge_uploader.up.sql`
- Create: `migrations/versioned/000141_knowledge_uploader.down.sql`
- Create: `migrations/sqlite/000057_knowledge_uploader.up.sql`
- Create: `migrations/sqlite/000057_knowledge_uploader.down.sql`
- Create: `internal/application/service/knowledge_uploader.go`
- Create: `internal/application/service/knowledge_uploader_test.go`
- Modify: `internal/types/knowledge.go:230-235`（`Channel` 后加 `UploaderID`）、`:283-285`（`KnowledgeBaseName` 后加 `UploaderName`）
- Modify: `internal/application/service/knowledge_create.go:179,412,650,821,936`（5 处构造）
- Modify: `internal/application/service/universal_document.go:243-270`（`adoptOrphanKnowledge`）
- Modify: `internal/database/migration_sqlite_versioned_schema_test.go:56-72`（列清单）、`:95`（版本号）

**Interfaces:**
- Consumes: 无（首个任务）
- Produces: `types.Knowledge.UploaderID string`；`types.Knowledge.UploaderName string`；`uploaderIDFromContext(ctx context.Context) string`

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledge_uploader_test.go`：

```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploaderIDFromContext(t *testing.T) {
	assert.Empty(t, uploaderIDFromContext(context.Background()))
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "user-9")
	assert.Equal(t, "user-9", uploaderIDFromContext(ctx))
}

func TestCreateKnowledgeFromFile_WritesUploaderID(t *testing.T) {
	repo := &createKnowledgeFileRepoStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}
	ctx := context.WithValue(newCreateKnowledgeFileContext(), types.UserIDContextKey, "user-9")

	_, err := svc.CreateKnowledgeFromFile(
		ctx, "kb-1", newMultipartFileHeader(t, "doc.txt", "hello"), nil, nil, "", nil, "", nil,
	)
	require.NoError(t, err)
	require.NotNil(t, repo.createdKnowledge)
	assert.Equal(t, "user-9", repo.createdKnowledge.UploaderID)
}

func TestAdoptOrphanKnowledge_UpdatesUploaderID(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ukb, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k-orphan", TenantID: 7, KnowledgeBaseID: ukb.ID,
	}).Error)

	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "user-9")
	claimable, err := svc.adoptOrphanKnowledge(ctx, 7, ukb.ID, &types.Knowledge{
		ID: "k-orphan", TenantID: 7, KnowledgeBaseID: ukb.ID,
	}, "")
	require.NoError(t, err)
	assert.True(t, claimable)

	var stored types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-orphan").First(&stored).Error)
	assert.Equal(t, "user-9", stored.UploaderID)
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestUploaderIDFromContext|TestCreateKnowledgeFromFile_WritesUploaderID|TestAdoptOrphanKnowledge_UpdatesUploaderID' -v
```

Expected: 编译失败 `undefined: uploaderIDFromContext` / `repo.createdKnowledge.UploaderID undefined`。

- [ ] **Step 3: 加字段、迁移、helper、写入点**

`internal/types/knowledge.go` — 在 `Channel` 字段后插入：

```go
	// UploaderID is the authenticated user that created this entry. Empty for
	// sync/IM ingestion and rows created before this column existed.
	UploaderID string `json:"uploader_id" gorm:"column:uploader_id;type:varchar(36);index"`
```

在 `KnowledgeBaseName` 字段后插入：

```go
	// UploaderName is the resolved display name of UploaderID; populated by
	// read endpoints, never persisted.
	UploaderName string `json:"uploader_name,omitempty" gorm:"-"`
```

`migrations/versioned/000141_knowledge_uploader.up.sql`：

```sql
ALTER TABLE knowledges ADD COLUMN IF NOT EXISTS uploader_id VARCHAR(36) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_uploader_id ON knowledges(uploader_id);
```

`migrations/versioned/000141_knowledge_uploader.down.sql`：

```sql
DROP INDEX IF EXISTS idx_knowledges_uploader_id;
ALTER TABLE knowledges DROP COLUMN IF EXISTS uploader_id;
```

`migrations/sqlite/000057_knowledge_uploader.up.sql`：

```sql
ALTER TABLE knowledges ADD COLUMN uploader_id VARCHAR(36) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_knowledges_uploader_id ON knowledges(uploader_id);
```

`migrations/sqlite/000057_knowledge_uploader.down.sql`：

```sql
DROP INDEX IF EXISTS idx_knowledges_uploader_id;
ALTER TABLE knowledges DROP COLUMN uploader_id;
```

`internal/application/service/knowledge_uploader.go`：

```go
package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// uploaderIDFromContext returns the authenticated user that should be recorded
// as a knowledge row's uploader. Sync / IM / MCP ingestion has no user context
// and legitimately returns "".
func uploaderIDFromContext(ctx context.Context) string {
	if userID, ok := types.UserIDFromContext(ctx); ok {
		return userID
	}
	return ""
}
```

`knowledge_create.go` 五处构造各加一行 `UploaderID: uploaderIDFromContext(ctx),`：

1. 文件路径（约 179 行，`knowledge := &types.Knowledge{ ... Channel: ...` 之后）：

```go
		Channel:          defaultChannel(channel),
		UploaderID:       uploaderIDFromContext(ctx),
```

2. URL 路径（约 412 行）、3. file_url 路径（约 650 行）、4. manual 路径（约 821 行）、5. passage 路径（约 936 行）同样在 `Channel: defaultChannel(channel),` 之后加同一行。

`universal_document.go` 的 `adoptOrphanKnowledge` — 把末尾单列更新替换为：

```go
	updates := map[string]interface{}{}
	if existing.FolderPath != newFolderPath {
		updates["folder_path"] = newFolderPath
	}
	// Adopting an interrupted upload makes the retrying user the uploader, so
	// the batch and its files agree on who uploaded them.
	if uploaderID := uploaderIDFromContext(ctx); uploaderID != "" && existing.UploaderID != uploaderID {
		updates["uploader_id"] = uploaderID
	}
	if len(updates) > 0 {
		if err := s.db.WithContext(ctx).Model(&types.Knowledge{}).
			Where("id = ?", existing.ID).
			Updates(updates).Error; err != nil {
			return false, fmt.Errorf("claim universal doc %s: %w", existing.ID, err)
		}
		if v, ok := updates["folder_path"].(string); ok {
			existing.FolderPath = v
		}
		if v, ok := updates["uploader_id"].(string); ok {
			existing.UploaderID = v
		}
	}
	return true, nil
```

`internal/database/migration_sqlite_versioned_schema_test.go`：

```go
	"knowledges": {
		"pending_subtasks_count", "profile", // 000056, 000101
		"lifecycle_status", "valid_from", "valid_to", "superseded_by", "lifecycle_note", // 000054
		"uploader_id", // 000057
	},
```

并把 `const expectedSQLiteMigrationVersion = 56` 改为 `57`。

- [ ] **Step 4: 跑测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestUploaderIDFromContext|TestCreateKnowledgeFromFile_WritesUploaderID|TestAdoptOrphanKnowledge_UpdatesUploaderID' -v
go test ./internal/database -run TestSQLiteMigrationsCreateVersionedSchema -v
```

Expected: 全部 PASS。

- [ ] **Step 5: Commit（先确认工作区）**

```bash
git add migrations/versioned/000141_knowledge_uploader.up.sql migrations/versioned/000141_knowledge_uploader.down.sql \
        migrations/sqlite/000057_knowledge_uploader.up.sql migrations/sqlite/000057_knowledge_uploader.down.sql \
        internal/types/knowledge.go internal/application/service/knowledge_uploader.go \
        internal/application/service/knowledge_uploader_test.go internal/application/service/knowledge_create.go \
        internal/application/service/universal_document.go internal/database/migration_sqlite_versioned_schema_test.go
git commit -m "feat(knowledge): record per-file uploader id and adopt it on orphan retry"
```

---

### Task 2: 知识库列表补上传人姓名

**Files:**
- Modify: `internal/handler/knowledge.go:1078-1210`（`ListKnowledge` 返回前补名）、新增私有 helper
- Create: `internal/handler/knowledge_uploader_test.go`

**Interfaces:**
- Consumes: Task 1 的 `types.Knowledge.UploaderID` / `UploaderName`；`KnowledgeHandler.userSvc`（已存在）
- Produces: `func (h *KnowledgeHandler) fillKnowledgeUploaders(ctx context.Context, rows []*types.Knowledge)`（包内私有）

- [ ] **Step 1: 写失败测试**

`internal/handler/knowledge_uploader_test.go`：

```go
package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUploaderKGService struct {
	interfaces.KnowledgeService
	rows []*types.Knowledge
}

func (s *stubUploaderKGService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, _ string, page *types.Pagination, _ types.KnowledgeListFilter,
) (*types.PageResult, error) {
	return types.NewPageResult(int64(len(s.rows)), page, s.rows), nil
}

type stubUploaderUserService struct {
	interfaces.UserService
	users map[string]*types.User
}

func (s *stubUploaderUserService) GetUsersByIDs(
	_ context.Context, ids []string,
) (map[string]*types.User, error) {
	out := map[string]*types.User{}
	for _, id := range ids {
		if u := s.users[id]; u != nil {
			out[id] = u
		}
	}
	return out, nil
}

func TestListKnowledge_FillsUploaderName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	kg := &stubUploaderKGService{rows: []*types.Knowledge{
		{ID: "k1", TenantID: 1, KnowledgeBaseID: "kb-1", FileName: "a.md", UploaderID: "u1"},
		{ID: "k2", TenantID: 1, KnowledgeBaseID: "kb-1", FileName: "b.md"},
	}}
	h := &KnowledgeHandler{
		kbService: &stubFolderKBService{},
		kgService: kg,
		userSvc: &stubUploaderUserService{users: map[string]*types.User{
			"u1": {ID: "u1", Username: "alice"},
		}},
	}
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "u-test")
		c.Next()
	})
	r.GET("/knowledge-bases/:id/knowledge", h.ListKnowledge)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 2)
	assert.Equal(t, "alice", body.Data[0].UploaderName)
	assert.Empty(t, body.Data[1].UploaderName)
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/handler -run TestListKnowledge_FillsUploaderName -v
```

Expected: FAIL — `body.Data[0].UploaderName` 为空。

- [ ] **Step 3: 实现补名**

在 `ListKnowledge` 的 `c.JSON` 之前插入：

```go
	if rows, ok := result.Data.([]*types.Knowledge); ok {
		h.fillKnowledgeUploaders(ctx, rows)
	}
```

在同文件 `ListKnowledge` 附近新增：

```go
// fillKnowledgeUploaders resolves uploader display names for one page of
// documents. Names are best-effort: a lookup failure or a deleted user leaves
// the field empty rather than failing the list.
func (h *KnowledgeHandler) fillKnowledgeUploaders(ctx context.Context, rows []*types.Knowledge) {
	if h.userSvc == nil || len(rows) == 0 {
		return
	}
	ids := make([]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row == nil || row.UploaderID == "" || seen[row.UploaderID] {
			continue
		}
		seen[row.UploaderID] = true
		ids = append(ids, row.UploaderID)
	}
	if len(ids) == 0 {
		return
	}
	users, err := h.userSvc.GetUsersByIDs(ctx, ids)
	if err != nil {
		logger.Warnf(ctx, "resolve knowledge uploaders failed: %v", err)
		return
	}
	for _, row := range rows {
		if row == nil {
			continue
		}
		if u := users[row.UploaderID]; u != nil {
			row.UploaderName = u.Username
		}
	}
}
```

- [ ] **Step 4: 跑测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/handler -run 'TestListKnowledge_FillsUploaderName|TestListKnowledge_FolderScopeFromQuery' -v
```

Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/handler/knowledge.go internal/handler/knowledge_uploader_test.go
git commit -m "feat(knowledge): expose uploader name in knowledge list"
```

---

### Task 3: 通用文档跨租户解析与多检索目标注入

**Files:**
- Modify: `internal/types/universal_document.go:66-72`（`UniversalDocResolve` 语义升级）
- Modify: `internal/types/interfaces/universal_document.go:25-26`（仓储方法替换）、`:42-58`（服务签名）
- Modify: `internal/application/repository/universal_document.go:28-36`（新增 `GetBatchByID`）、`:98-110`（替换为跨租户查询）
- Modify: `internal/application/service/universal_document.go:585-640`（`ResolveBoundKnowledgeIDs`）
- Modify: `internal/application/service/session_knowledge_qa.go:658-690`（注入）
- Modify: `internal/application/service/session_universal_inject_test.go:16-20,30-55,64-105`
- Modify: `internal/application/service/universal_document_test.go:175-202`（重写为多租户）

**Interfaces:**
- Consumes: Task 1 无直接依赖
- Produces:
  - `types.UniversalDocResolve{ByTenant map[uint64]*types.UniversalDocTenantResolve}`
  - `types.UniversalDocTenantResolve{UniversalKBID string; ByTargetKB map[string][]string}`
  - `UniversalDocRepository.GetBatchByID(ctx, id string) (*types.UniversalDocBatch, error)`
  - `UniversalDocRepository.ListBindingsByTargetKBsAllTenants(ctx, targetKBIDs []string) ([]*types.UniversalDocBinding, error)`
  - `UniversalDocService.ResolveBoundKnowledgeIDs(ctx context.Context, targetKBIDs []string) (*types.UniversalDocResolve, error)`

- [ ] **Step 1: 写失败测试**

重写 `internal/application/service/universal_document_test.go` 中 `TestResolveBoundKnowledgeIDs_FileBatchAndFolderBatch` 为：

```go
func TestResolveBoundKnowledgeIDs_MultiTenantGroups(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb7, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)
	ukb8, err := svc.ensureUniversalDocsKB(ctx, 8)
	require.NoError(t, err)

	// Tenant 7: file batch bound to kb1.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "bf", KnowledgeID: "kf1", TenantID: 7},
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 7, "bf", []string{"kb1"}))

	// Tenant 8: folder batch bound to kb2, membership resolved by prefix.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bd", TenantID: 8, BatchKind: types.UniversalDocBatchKindFolder,
		DisplayName: "docs", FolderPath: "bd",
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 8, "bd", []string{"kb2"}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kd1", TenantID: 8, KnowledgeBaseID: ukb8.ID, FolderPath: "bd/sub",
	}).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kd2", TenantID: 8, KnowledgeBaseID: ukb8.ID, FolderPath: "bd",
	}).Error)

	got, err := svc.ResolveBoundKnowledgeIDs(ctx, []string{"kb1", "kb2", "kb3"})
	require.NoError(t, err)
	require.Contains(t, got.ByTenant, uint64(7))
	require.Contains(t, got.ByTenant, uint64(8))
	assert.Equal(t, ukb7.ID, got.ByTenant[7].UniversalKBID)
	assert.ElementsMatch(t, []string{"kf1"}, got.ByTenant[7].ByTargetKB["kb1"])
	assert.Equal(t, ukb8.ID, got.ByTenant[8].UniversalKBID)
	assert.ElementsMatch(t, []string{"kd1", "kd2"}, got.ByTenant[8].ByTargetKB["kb2"])
	_, leaked := got.ByTenant[7].ByTargetKB["kb2"]
	assert.False(t, leaked)

	empty, err := svc.ResolveBoundKnowledgeIDs(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty.ByTenant)
}
```

同时把 `session_universal_inject_test.go` 的 stub 与断言改为新结构：

```go
type stubUniversalResolver struct {
	interfaces.UniversalDocService
	res      *types.UniversalDocResolve
	gotKBIDs []string
}

func (s *stubUniversalResolver) ResolveBoundKnowledgeIDs(
	_ context.Context, targetKBIDs []string,
) (*types.UniversalDocResolve, error) {
	s.gotKBIDs = append([]string(nil), targetKBIDs...)
	return s.res, nil
}
```

`TestBuildSearchTargets_InjectsBoundUniversalDocs` 的 `res` 改为：

```go
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{
			ByTenant: map[uint64]*types.UniversalDocTenantResolve{
				100: {
					UniversalKBID: "ukb",
					ByTargetKB:    map[string][]string{"kb1": {"ud1", "ud2"}},
				},
			},
		}},
```

并把 scoped 断言块替换为：

```go
		case types.SearchTargetTypeKnowledge:
			scoped++
			assert.Equal(t, "ukb", tg.KnowledgeBaseID)
			assert.Equal(t, uint64(100), tg.TenantID)
			assert.ElementsMatch(t, []string{"ud1", "ud2"}, tg.KnowledgeIDs)
			assert.Equal(t, map[string][]string{"kb1": {"ud1", "ud2"}}, tg.UniversalDocsByKB)
```

新增多来源租户测试：

```go
func TestBuildSearchTargets_InjectsUniversalDocsPerSourceTenant(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
				"kb2": {ID: "kb2", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{
			ByTenant: map[uint64]*types.UniversalDocTenantResolve{
				100: {UniversalKBID: "ukb-100", ByTargetKB: map[string][]string{"kb1": {"ud1"}}},
				200: {UniversalKBID: "ukb-200", ByTargetKB: map[string][]string{"kb2": {"ud2", "ud3"}}},
			},
		}},
	}

	targets, err := svc.buildSearchTargets(tagTargetContext(), 100, []string{"kb1", "kb2"}, nil, nil)
	require.NoError(t, err)

	scoped := map[uint64]*types.SearchTarget{}
	for _, tg := range targets {
		if tg.Type == types.SearchTargetTypeKnowledge {
			scoped[tg.TenantID] = tg
		}
	}
	require.Contains(t, scoped, uint64(100))
	require.Contains(t, scoped, uint64(200))
	assert.Equal(t, "ukb-100", scoped[100].KnowledgeBaseID)
	assert.Equal(t, map[string][]string{"kb1": {"ud1"}}, scoped[100].UniversalDocsByKB)
	assert.Equal(t, "ukb-200", scoped[200].KnowledgeBaseID)
	assert.ElementsMatch(t, []string{"ud2", "ud3"}, scoped[200].KnowledgeIDs)
	assert.Equal(t, map[string][]string{"kb2": {"ud2", "ud3"}}, scoped[200].UniversalDocsByKB)
}
```

`TestBuildSearchTargets_NoBindingsNoInjection` 与 `TestBuildSearchTargets_InjectionOnlyForFullySearchedKBs` 的 `res` 改为 `&types.UniversalDocResolve{ByTenant: map[uint64]*types.UniversalDocTenantResolve{}}`。

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestResolveBoundKnowledgeIDs_MultiTenantGroups|TestBuildSearchTargets_' -v
```

Expected: 编译失败（`ByTenant` undefined，`ResolveBoundKnowledgeIDs` 参数不匹配）。

- [ ] **Step 3: 实现**

`internal/types/universal_document.go` 替换 `UniversalDocResolve`：

```go
// UniversalDocResolve carries, per source tenant, the hidden universal KB id
// and the per-target-KB bound document IDs to inject into search targets.
type UniversalDocResolve struct {
	ByTenant map[uint64]*UniversalDocTenantResolve
}

// UniversalDocTenantResolve is one source tenant's contribution: its hidden
// universal KB and the target-KB -> document-ID mapping its bindings produce.
type UniversalDocTenantResolve struct {
	UniversalKBID string
	ByTargetKB    map[string][]string
}
```

`internal/types/interfaces/universal_document.go` 仓储：

```go
	GetBatchByID(ctx context.Context, id string) (*types.UniversalDocBatch, error)
	// ListBindingsByTargetKBsAllTenants returns bindings to the given target KBs
	// across every source tenant. Callers must pass only KBs the caller can
	// already access; the lookup itself applies no tenant filter.
	ListBindingsByTargetKBsAllTenants(ctx context.Context, targetKBIDs []string) ([]*types.UniversalDocBinding, error)
```

删除原 `ListBindingsByTargetKBs`。

服务接口改：

```go
	// ResolveBoundKnowledgeIDs returns, per source tenant, the hidden universal
	// KB id and the knowledge IDs bound to the given (already authorized)
	// target KBs.
	ResolveBoundKnowledgeIDs(ctx context.Context, targetKBIDs []string) (*types.UniversalDocResolve, error)
```

`internal/application/repository/universal_document.go` 新增：

```go
func (r *universalDocRepository) GetBatchByID(ctx context.Context, id string) (*types.UniversalDocBatch, error) {
	var b types.UniversalDocBatch
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}
```

替换 `ListBindingsByTargetKBs` 为：

```go
func (r *universalDocRepository) ListBindingsByTargetKBsAllTenants(
	ctx context.Context, targetKBIDs []string,
) ([]*types.UniversalDocBinding, error) {
	if len(targetKBIDs) == 0 {
		return nil, nil
	}
	var bs []*types.UniversalDocBinding
	if err := r.db.WithContext(ctx).
		Where("target_kb_id IN ?", targetKBIDs).
		Order("batch_id").
		Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}
```

`universal_document.go` 替换 `ResolveBoundKnowledgeIDs`：

```go
// ResolveBoundKnowledgeIDs groups bound universal documents by their source
// tenant. Each tenant's vectors live in that tenant's hidden KB, so callers
// must emit one search target per tenant instead of one merged target.
func (s *universalDocService) ResolveBoundKnowledgeIDs(
	ctx context.Context, targetKBIDs []string,
) (*types.UniversalDocResolve, error) {
	out := &types.UniversalDocResolve{ByTenant: map[uint64]*types.UniversalDocTenantResolve{}}
	if len(targetKBIDs) == 0 {
		return out, nil
	}
	bindings, err := s.repo.ListBindingsByTargetKBsAllTenants(ctx, targetKBIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return out, nil
	}

	type batchRef struct {
		tenantID    uint64
		targetKBIDs []string
	}
	byBatch := map[string]*batchRef{}
	order := make([]string, 0, len(bindings))
	for _, bd := range bindings {
		ref := byBatch[bd.BatchID]
		if ref == nil {
			ref = &batchRef{tenantID: bd.TenantID}
			byBatch[bd.BatchID] = ref
			order = append(order, bd.BatchID)
		}
		ref.targetKBIDs = append(ref.targetKBIDs, bd.TargetKBID)
	}

	hiddenCache := map[uint64]*types.KnowledgeBase{}
	for _, batchID := range order {
		ref := byBatch[batchID]
		hiddenKB, cached := hiddenCache[ref.tenantID]
		if !cached {
			hiddenKB = s.findUniversalDocsKB(ctx, ref.tenantID)
			hiddenCache[ref.tenantID] = hiddenKB
		}
		if hiddenKB == nil {
			continue
		}
		batch, err := s.repo.GetBatchByID(ctx, batchID)
		if err != nil || batch.TenantID != ref.tenantID {
			continue
		}
		docIDs, err := s.resolveBatchDocIDs(ctx, batch, hiddenKB.ID)
		if err != nil {
			return nil, err
		}
		if len(docIDs) == 0 {
			continue
		}
		resolved := out.ByTenant[ref.tenantID]
		if resolved == nil {
			resolved = &types.UniversalDocTenantResolve{
				UniversalKBID: hiddenKB.ID,
				ByTargetKB:    map[string][]string{},
			}
			out.ByTenant[ref.tenantID] = resolved
		}
		for _, targetKBID := range ref.targetKBIDs {
			resolved.ByTargetKB[targetKBID] = append(resolved.ByTargetKB[targetKBID], docIDs...)
		}
	}
	for _, resolved := range out.ByTenant {
		for kbID, ids := range resolved.ByTargetKB {
			resolved.ByTargetKB[kbID] = uniqueNonEmptyStrings(ids)
		}
	}
	return out, nil
}

// resolveBatchDocIDs returns the documents a batch currently contains: file
// batches use their explicit items, folder batches match the folder prefix.
func (s *universalDocService) resolveBatchDocIDs(
	ctx context.Context, batch *types.UniversalDocBatch, universalKBID string,
) ([]string, error) {
	if batch.BatchKind == types.UniversalDocBatchKindFolder {
		return s.repo.ListKnowledgeIDsByFolderPrefix(ctx, batch.TenantID, universalKBID, batch.FolderPath)
	}
	items, err := s.repo.ListBatchItems(ctx, batch.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.KnowledgeID)
	}
	return ids, nil
}
```

`session_knowledge_qa.go` 替换注入块：

```go
	// Inject universal documents bound to the fully-searched KBs. Each source
	// tenant's bound documents were vectorized with that tenant's embedding
	// model in its hidden universal KB, so emit one knowledge-scoped target per
	// source tenant. UniversalDocsByKB keeps the original target-KB mapping so
	// the search tool can still narrow by the user-selected KB.
	if s.universalDocService != nil && len(fullKBIDs) > 0 {
		resolved, err := s.universalDocService.ResolveBoundKnowledgeIDs(ctx, fullKBIDs)
		if err != nil {
			logger.Warnf(ctx, "resolve bound universal docs failed: %v", err)
		} else if resolved != nil && len(resolved.ByTenant) > 0 {
			sourceTenants := make([]uint64, 0, len(resolved.ByTenant))
			for sourceTenantID := range resolved.ByTenant {
				sourceTenants = append(sourceTenants, sourceTenantID)
			}
			sort.Slice(sourceTenants, func(i, j int) bool { return sourceTenants[i] < sourceTenants[j] })
			for _, sourceTenantID := range sourceTenants {
				tenantResolve := resolved.ByTenant[sourceTenantID]
				if tenantResolve == nil || tenantResolve.UniversalKBID == "" {
					continue
				}
				allDocIDs := make([]string, 0)
				for _, docIDs := range tenantResolve.ByTargetKB {
					allDocIDs = append(allDocIDs, docIDs...)
				}
				allDocIDs = uniqueNonEmptyStrings(allDocIDs)
				if len(allDocIDs) == 0 {
					continue
				}
				targets = append(targets, &types.SearchTarget{
					Type:                    types.SearchTargetTypeKnowledge,
					KnowledgeBaseID:         tenantResolve.UniversalKBID,
					TenantID:                sourceTenantID,
					KnowledgeIDs:            allDocIDs,
					DisableRecallThresholds: true,
					UniversalDocsByKB:       tenantResolve.ByTargetKB,
				})
			}
		}
	}
```

`session_knowledge_qa.go` 的 import 块当前没有 `sort`，在 `"fmt"` 之后新增一行 `"sort"`。

- [ ] **Step 4: 跑测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestResolveBoundKnowledgeIDs_MultiTenantGroups|TestBuildSearchTargets_' -v
```

Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/types/universal_document.go internal/types/interfaces/universal_document.go \
        internal/application/repository/universal_document.go internal/application/service/universal_document.go \
        internal/application/service/session_knowledge_qa.go internal/application/service/universal_document_test.go \
        internal/application/service/session_universal_inject_test.go
git commit -m "feat(universal-docs): resolve bound documents per source tenant"
```

---

### Task 4: 通用文档统一访问解析（access 包）

**Files:**
- Create: `internal/application/access/universal_docs.go`
- Create: `internal/application/access/universal_docs_test.go`
- Modify: `internal/types/interfaces/universal_document.go`（`ListBatchesByKnowledge`）
- Modify: `internal/application/repository/universal_document.go`（实现 `ListBatchesByKnowledge`）

**Interfaces:**
- Consumes: `types.UniversalDocBatch` / `types.UniversalDocBinding`；`access.KBRequest` / `KBAccess` / `KBShareLookup`
- Produces: `access.ResolveUniversalKnowledge(ctx, request, knowledge, kb, required, batches, kbLookup, shares) (*KBAccess, error)`；`UniversalDocBatchLookup` / `KBGetter` 接口

- [ ] **Step 1: 写失败测试**

`internal/application/access/universal_docs_test.go`：

```go
package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUniversalBatches struct {
	byKnowledge map[string][]*types.UniversalDocBatch
	byFolder    map[string][]*types.UniversalDocBatch
	bindings    map[string][]*types.UniversalDocBinding
}

func (f *fakeUniversalBatches) ListBatchesByKnowledge(
	_ context.Context, _ uint64, knowledgeID, folderRoot string,
) ([]*types.UniversalDocBatch, error) {
	out := append([]*types.UniversalDocBatch{}, f.byKnowledge[knowledgeID]...)
	if folderRoot != "" {
		out = append(out, f.byFolder[folderRoot]...)
	}
	return out, nil
}

func (f *fakeUniversalBatches) ListBindingsByBatch(
	_ context.Context, batchID string,
) ([]*types.UniversalDocBinding, error) {
	return f.bindings[batchID], nil
}

type fakeUniversalKBGetter struct {
	kbs map[string]*types.KnowledgeBase
}

func (f *fakeUniversalKBGetter) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if kb := f.kbs[id]; kb != nil {
		return kb, nil
	}
	return nil, errors.New("not found")
}

type fakeUniversalShares struct {
	roles map[string]types.OrgMemberRole
}

func (f *fakeUniversalShares) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	role, ok := f.roles[kbID]
	return role, ok, nil
}

func universalAccessFixture(role types.OrgMemberRole) (
	*types.Knowledge, *types.KnowledgeBase, *fakeUniversalBatches, *fakeUniversalKBGetter, *fakeUniversalShares,
) {
	kb := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	knowledge := &types.Knowledge{ID: "ud1", TenantID: 2, KnowledgeBaseID: "ukb"}
	batches := &fakeUniversalBatches{
		byKnowledge: map[string][]*types.UniversalDocBatch{
			"ud1": {{ID: "b1", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile}},
		},
		bindings: map[string][]*types.UniversalDocBinding{
			"b1": {{BatchID: "b1", TargetKBID: "kb-target"}},
		},
	}
	getter := &fakeUniversalKBGetter{kbs: map[string]*types.KnowledgeBase{
		"kb-target": {ID: "kb-target", TenantID: 1},
	}}
	shares := &fakeUniversalShares{roles: map[string]types.OrgMemberRole{"kb-target": role}}
	return knowledge, kb, batches, getter, shares
}

func TestResolveUniversalKnowledge_SharedBindingGrantsViewer(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	grant, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, UserID: "u1", Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), grant.EffectiveTenantID)
	assert.Equal(t, types.OrgRoleViewer, grant.Permission)
}

func TestResolveUniversalKnowledge_ViewerCannotDownload(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleEditor, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestResolveUniversalKnowledge_OwnTargetKBGrantsAdmin(t *testing.T) {
	knowledge, kb, batches, getter, _ := universalAccessFixture("")
	getter.kbs["kb-target"].TenantID = 1
	grant, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleEditor, batches, getter, nil,
	)
	require.NoError(t, err)
	assert.Equal(t, types.OrgRoleAdmin, grant.Permission)
}

func TestResolveUniversalKnowledge_FolderBatchResolvesByRoot(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	batches.byKnowledge = map[string][]*types.UniversalDocBatch{}
	knowledge.FolderPath = "folder-root/sub/a.md"
	batches.byFolder = map[string][]*types.UniversalDocBatch{
		"folder-root": {{ID: "folder-root", TenantID: 2, BatchKind: types.UniversalDocBatchKindFolder}},
	}
	batches.bindings = map[string][]*types.UniversalDocBinding{
		"folder-root": {{BatchID: "folder-root", TargetKBID: "kb-target"}},
	}

	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.NoError(t, err)
}

func TestResolveUniversalKnowledge_NonUniversalKBNeverFallsBack(t *testing.T) {
	knowledge, _, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	plain := &types.KnowledgeBase{ID: "ukb", TenantID: 2}
	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, plain, types.OrgRoleViewer, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestResolveUniversalKnowledge_UnboundKnowledgeForbidden(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	batches.byKnowledge = map[string][]*types.UniversalDocBatch{}
	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestResolveUniversalKnowledge_UnauthorizedWithoutTenant(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	_, err := ResolveUniversalKnowledge(
		context.Background(), KBRequest{}, knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrUnauthorized)
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/access -run TestResolveUniversalKnowledge -v
```

Expected: 编译失败 `undefined: ResolveUniversalKnowledge`。

- [ ] **Step 3: 实现**

`internal/application/access/universal_docs.go`：

```go
package access

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// UniversalDocBatchLookup finds the universal-document batches a knowledge row
// belongs to and the knowledge bases those batches are bound to.
type UniversalDocBatchLookup interface {
	ListBatchesByKnowledge(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) ([]*types.UniversalDocBatch, error)
	ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error)
}

// KBGetter loads the metadata of a binding's target knowledge base.
type KBGetter interface {
	GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error)
}

// ResolveUniversalKnowledge authorizes a document stored in a workspace's
// hidden universal-docs KB. Access is granted by publication: at least one
// batch containing the document is bound to a KB the caller can reach (own KB,
// or organization share at the effective permission). The effective tenant is
// always the batch owner's tenant because the vectors live in that tenant's
// hidden KB. This never authorizes a non-universal KB, so it cannot be used to
// bypass ordinary KB isolation.
func ResolveUniversalKnowledge(
	ctx context.Context,
	request KBRequest,
	knowledge *types.Knowledge,
	kb *types.KnowledgeBase,
	required types.OrgMemberRole,
	batches UniversalDocBatchLookup,
	kbLookup KBGetter,
	shares KBShareLookup,
) (*KBAccess, error) {
	if request.Caller.TenantID == 0 {
		return nil, ErrUnauthorized
	}
	if knowledge == nil || kb == nil || kb.ID == "" ||
		kb.ID != knowledge.KnowledgeBaseID || kb.TenantID == 0 ||
		kb.TenantID != knowledge.TenantID || !kb.IsTemporary ||
		kb.Name != types.UniversalDocsKBName {
		return nil, ErrForbidden
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID); err != nil {
		return nil, err
	}
	caller := request.Caller.Normalize()
	if existing, ok := ctx.Value(types.CallerContextKey).(types.Caller); ok && existing != caller {
		return nil, ErrForbidden
	}
	if batches == nil || kbLookup == nil || !required.IsValid() {
		return nil, ErrForbidden
	}

	folderRoot := ""
	if knowledge.FolderPath != "" {
		folderRoot = strings.SplitN(knowledge.FolderPath, "/", 2)[0]
	}
	owned, err := batches.ListBatchesByKnowledge(ctx, kb.TenantID, knowledge.ID, folderRoot)
	if err != nil {
		return nil, err
	}
	permission := types.OrgMemberRole("")
	for _, batch := range owned {
		if batch == nil || batch.TenantID != kb.TenantID {
			continue
		}
		bindings, err := batches.ListBindingsByBatch(ctx, batch.ID)
		if err != nil {
			return nil, err
		}
		for _, binding := range bindings {
			if binding == nil || binding.TargetKBID == "" {
				continue
			}
			target, err := kbLookup.GetKnowledgeBaseByID(ctx, binding.TargetKBID)
			if err != nil || target == nil {
				continue
			}
			role := types.OrgMemberRole("")
			if target.TenantID == caller.TenantID {
				role = types.OrgRoleAdmin
			} else if shares != nil {
				granted, shared, err := shares.CheckTenantKBPermission(
					ctx, target.ID, caller.TenantID, caller.Role,
				)
				if err == nil && shared && granted.IsValid() {
					role = granted
				}
			}
			if role.IsValid() && (!permission.IsValid() || role.HasPermission(permission)) {
				permission = role
			}
		}
	}
	if !permission.IsValid() || !permission.HasPermission(required) {
		return nil, ErrForbidden
	}
	return &KBAccess{
		KnowledgeBase: kb, Caller: caller, EffectiveTenantID: kb.TenantID,
		Permission: permission, operationPermission: required,
	}, nil
}
```

`internal/types/interfaces/universal_document.go` 仓储接口新增：

```go
	// ListBatchesByKnowledge returns the batches that contain a document: file
	// batches through their item rows, folder batches when the document's
	// folder root equals the batch ID.
	ListBatchesByKnowledge(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) ([]*types.UniversalDocBatch, error)
```

`internal/application/repository/universal_document.go` 新增：

```go
func (r *universalDocRepository) ListBatchesByKnowledge(
	ctx context.Context, tenantID uint64, knowledgeID, folderRoot string,
) ([]*types.UniversalDocBatch, error) {
	itemBatch := r.db.Model(&types.UniversalDocBatchItem{}).
		Select("batch_id").
		Where("tenant_id = ? AND knowledge_id = ?", tenantID, knowledgeID)
	query := r.db.WithContext(ctx).Model(&types.UniversalDocBatch{}).
		Where("tenant_id = ?", tenantID)
	if folderRoot == "" {
		query = query.Where("id IN (?)", itemBatch)
	} else {
		query = query.Where("(id IN (?) OR id = ?)", itemBatch, folderRoot)
	}
	var bs []*types.UniversalDocBatch
	if err := query.Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}
```

- [ ] **Step 4: 跑测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/access -run TestResolveUniversalKnowledge -v
```

Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/application/access/universal_docs.go internal/application/access/universal_docs_test.go \
        internal/types/interfaces/universal_document.go internal/application/repository/universal_document.go
git commit -m "feat(universal-docs): authorize hidden-KB documents through batch bindings"
```

---

### Task 5: 通用文档服务对称可见性 + 面板接口

**Files:**
- Modify: `internal/types/interfaces/universal_document.go:40-60`（服务接口）
- Modify: `internal/application/service/universal_document.go:20-48`（构造）、`:395-640`（方法）
- Modify: `internal/handler/universal_document.go`（caller、构造、补名、下载权限）
- Modify: `internal/handler/universal_document_test.go`（stub 与新测试）
- Modify: `internal/application/service/universal_document_test.go`

**Interfaces:**
- Consumes: Task 3 的 `ResolveBoundKnowledgeIDs`、Task 4 的 `access.ResolveUniversalKnowledge`
- Produces:
  - `UniversalDocService.ListBatches(ctx, caller types.Caller)`
  - `UniversalDocService.ListBatchDocuments(ctx, caller types.Caller, batchID string)`
  - `UniversalDocService.GetVisibleBatch(ctx, caller types.Caller, batchID string) (*types.UniversalDocBatch, types.OrgMemberRole, error)`
  - `UniversalDocService.ResolveKnowledgeAccess(ctx, caller, knowledge, kb, required) (uint64, types.OrgMemberRole, error)`
  - `NewUniversalDocService(repo, kbService, knowledgeService, modelService, kbShareService, db)`
  - `NewUniversalDocHandler(svc, knowledgeService, userSvc, tenantService)`

- [ ] **Step 1: 写失败测试**

`internal/application/service/universal_document_test.go` 顶部新增 fake：

```go
type fakeUniversalKBShare struct {
	interfaces.KBShareService
	shared map[string]types.OrgMemberRole
	listed []*types.SharedKnowledgeBaseInfo
}

func (f *fakeUniversalKBShare) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	role, ok := f.shared[kbID]
	return role, ok, nil
}

func (f *fakeUniversalKBShare) ListSharedKnowledgeBases(
	_ context.Context, _ uint64, _ types.TenantRole,
) ([]*types.SharedKnowledgeBaseInfo, error) {
	return f.listed, nil
}
```

并给 `fakeKBService` 补方法（`access.KBGetter` 需要）：

```go
func (f *fakeKBService) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return f.GetKnowledgeBaseByIDOnly(ctx, id)
}
```

新增测试：

```go
func TestListBatches_IncludesBatchSharedThroughAccessibleKB(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	hidden, err := svc.ensureUniversalDocsKB(ctx, 2)
	require.NoError(t, err)
	svc.kbShareService = &fakeUniversalKBShare{
		shared: map[string]types.OrgMemberRole{"kb-shared": types.OrgRoleViewer},
		listed: []*types.SharedKnowledgeBaseInfo{{
			KnowledgeBase: &types.KnowledgeBase{ID: "kb-shared", TenantID: 2},
			Permission:    types.OrgRoleViewer,
		}},
	}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b2", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "shared.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "b2", KnowledgeID: "k2", TenantID: 2},
	}))
	// kb-hidden is bound but not accessible; the view must only expose kb-shared.
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 2, "b2", []string{"kb-shared", "kb-hidden"}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k2", TenantID: 2, KnowledgeBaseID: hidden.ID, FileName: "shared.md",
	}).Error)

	views, err := svc.ListBatches(ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer})
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.True(t, views[0].FromShared)
	assert.Equal(t, uint64(2), views[0].OwnerTenantID)
	assert.Equal(t, []string{"kb-shared"}, views[0].BoundKBIDs)
	assert.Equal(t, 1, views[0].DocumentCount)
}

func TestSetBindings_AllowsSharedEditorKBAndRejectsViewer(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	kbSvc.byID = map[string]*types.KnowledgeBase{
		"kb-shared": {ID: "kb-shared", TenantID: 8},
	}
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})

	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleEditor,
	}}
	require.NoError(t, svc.SetBindings(ctx, 7, "b1", []string{"kb-shared"}))

	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleViewer,
	}}
	require.Error(t, svc.SetBindings(ctx, 7, "b1", []string{"kb-shared"}))
}

func TestGetVisibleBatch_ForeignBatchReturnsEffectivePermission(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b2", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "x",
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 2, "b2", []string{"kb-shared"}))
	kbSvc.byID = map[string]*types.KnowledgeBase{"kb-shared": {ID: "kb-shared", TenantID: 2}}
	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleViewer,
	}}

	batch, permission, err := svc.GetVisibleBatch(
		ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer}, "b2",
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), batch.TenantID)
	assert.Equal(t, types.OrgRoleViewer, permission)

	svc.kbShareService = &fakeUniversalKBShare{}
	_, _, err = svc.GetVisibleBatch(ctx, types.Caller{TenantID: 3}, "b2")
	require.Error(t, err)
}

func TestResolveKnowledgeAccess_ViewerViaSharedBinding(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	kbSvc.byID = map[string]*types.KnowledgeBase{
		"ukb":       ukb,
		"kb-shared": {ID: "kb-shared", TenantID: 2},
	}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b1", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "b1", KnowledgeID: "ud1", TenantID: 2},
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 2, "b1", []string{"kb-shared"}))
	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleViewer,
	}}
	knowledge := &types.Knowledge{ID: "ud1", TenantID: 2, KnowledgeBaseID: "ukb"}

	tenantID, permission, err := svc.ResolveKnowledgeAccess(
		ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer},
		knowledge, ukb, types.OrgRoleViewer,
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), tenantID)
	assert.Equal(t, types.OrgRoleViewer, permission)

	_, _, err = svc.ResolveKnowledgeAccess(
		ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer},
		knowledge, ukb, types.OrgRoleEditor,
	)
	require.Error(t, err)
}
```

同时把已有调用改为新签名：

- `svc.ListBatches(ctx, 7)` → `svc.ListBatches(ctx, types.Caller{TenantID: 7})`（2 处）
- `svc.ListBatchDocuments(ctx, 7, "bf")` → `svc.ListBatchDocuments(ctx, types.Caller{TenantID: 7}, "bf")`（2 处）

`internal/handler/universal_document_test.go` — 更新 stub：

```go
func (s *stubUniversalDocService) ListBatches(
	_ context.Context, _ types.Caller,
) ([]*types.UniversalDocBatchView, error) {
	return s.listView, nil
}

func (s *stubUniversalDocService) GetVisibleBatch(
	_ context.Context, _ types.Caller, _ string,
) (*types.UniversalDocBatch, types.OrgMemberRole, error) {
	permission := s.batchPermission
	if !permission.IsValid() {
		permission = types.OrgRoleAdmin
	}
	return s.batch, permission, nil
}

func (s *stubUniversalDocService) ListBatchDocuments(
	_ context.Context, _ types.Caller, _ string,
) ([]*types.UniversalDocDocumentView, error) {
	return s.docs, nil
}
```

stub 结构体加字段 `batchPermission types.OrgMemberRole`，删除 `GetBatch` 方法；所有 `NewUniversalDocHandler(svc, kg)` 调用补成 `NewUniversalDocHandler(svc, kg, nil, nil)`。

已有两个下载测试（`TestUniversalDocHandler_DownloadBatch_FolderZIPKeepsStructure`、`TestUniversalDocHandler_DownloadBatch_EmptyBatchIs400`）的 `stubUniversalDocService.batch` 字面量补 `TenantID: 7`，让「本批次」判定与 gin 中的调用者租户一致。

新增 handler 测试（追加到同文件）：

```go
type stubUniversalUserService struct {
	interfaces.UserService
	users map[string]*types.User
}

func (s *stubUniversalUserService) GetUsersByIDs(
	_ context.Context, ids []string,
) (map[string]*types.User, error) {
	out := map[string]*types.User{}
	for _, id := range ids {
		if u := s.users[id]; u != nil {
			out[id] = u
		}
	}
	return out, nil
}

type stubUniversalTenantService struct {
	interfaces.TenantService
	tenants map[uint64]*types.Tenant
}

func (s *stubUniversalTenantService) GetTenantsByIDs(
	_ context.Context, ids []uint64,
) (map[uint64]*types.Tenant, error) {
	out := map[uint64]*types.Tenant{}
	for _, id := range ids {
		if tenant := s.tenants[id]; tenant != nil {
			out[id] = tenant
		}
	}
	return out, nil
}

func newUniversalDocListRouter(h *UniversalDocHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.GET("/universal-docs", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "u-7")
		h.ListBatches(c)
	})
	r.GET("/universal-docs/:batchId/documents", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "u-7")
		h.ListBatchDocuments(c)
	})
	return r
}

func TestUniversalDocHandler_ListBatches_FillsNames(t *testing.T) {
	svc := &stubUniversalDocService{listView: []*types.UniversalDocBatchView{{
		ID: "b1", DisplayName: "a.md", CreatorID: "u1", OwnerTenantID: 2,
	}}}
	h := NewUniversalDocHandler(svc, nil,
		&stubUniversalUserService{users: map[string]*types.User{
			"u1": {ID: "u1", Username: "alice"},
		}},
		&stubUniversalTenantService{tenants: map[uint64]*types.Tenant{
			2: {ID: 2, Name: "Beta"},
		}},
	)
	r := newUniversalDocListRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/universal-docs", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []*types.UniversalDocBatchView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	assert.Equal(t, "alice", body.Data[0].CreatorName)
	assert.Equal(t, "Beta", body.Data[0].OwnerTenantName)
}

func TestUniversalDocHandler_ListBatchDocuments_FillsUploaderName(t *testing.T) {
	svc := &stubUniversalDocService{docs: []*types.UniversalDocDocumentView{
		{ID: "ud1", FileName: "a.md", UploaderID: "u1"},
	}}
	h := NewUniversalDocHandler(svc, nil,
		&stubUniversalUserService{users: map[string]*types.User{
			"u1": {ID: "u1", Username: "alice"},
		}}, nil,
	)
	r := newUniversalDocListRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/universal-docs/b1/documents", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []*types.UniversalDocDocumentView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	assert.Equal(t, "alice", body.Data[0].UploaderName)
}

func TestUniversalDocHandler_DownloadBatch_ForeignViewerForbidden(t *testing.T) {
	svc := &stubUniversalDocService{
		batch: &types.UniversalDocBatch{
			ID: "b1", TenantID: 9, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
		},
		batchPermission: types.OrgRoleViewer,
	}
	r := newUniversalDocDownloadRouter(t, svc, nil)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/universal-docs/b1/download", nil))

	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestListBatches_IncludesBatchSharedThroughAccessibleKB|TestSetBindings_AllowsSharedEditorKBAndRejectsViewer|TestGetVisibleBatch_ForeignBatchReturnsEffectivePermission|TestResolveKnowledgeAccess_ViewerViaSharedBinding' -v
go test ./internal/handler -run 'TestUniversalDocHandler_ListBatches_FillsNames|TestUniversalDocHandler_DownloadBatch_ForeignViewerForbidden' -v
```

Expected: 编译失败（新方法未定义 / 构造参数不匹配）。

- [ ] **Step 3: 实现服务**

`internal/application/service/universal_document.go` 的 import 块新增 `"github.com/Tencent/WeKnora/internal/application/access"`。构造与结构体：

```go
type universalDocService struct {
	repo             interfaces.UniversalDocRepository
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
	modelService     interfaces.ModelService
	kbShareService   interfaces.KBShareService
	db               *gorm.DB
	ensureGroup      singleflight.Group
}

// NewUniversalDocService constructs the universal-document service.
func NewUniversalDocService(
	repo interfaces.UniversalDocRepository,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	modelService interfaces.ModelService,
	kbShareService interfaces.KBShareService,
	db *gorm.DB,
) interfaces.UniversalDocService {
	return &universalDocService{
		repo:             repo,
		kbService:        kbService,
		knowledgeService: knowledgeService,
		modelService:     modelService,
		kbShareService:   kbShareService,
		db:               db,
	}
}
```

`SetBindings` 替换为目标 KB 校验新逻辑：

```go
func (s *universalDocService) SetBindings(
	ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string,
) error {
	if _, err := s.repo.GetBatchByIDAndTenant(ctx, batchID, tenantID); err != nil {
		return apperrors.NewNotFoundError("universal document batch not found")
	}
	caller := types.CallerFromContext(ctx).Normalize()
	if caller.TenantID == 0 {
		caller.TenantID = tenantID
	}
	for _, kbID := range targetKBIDs {
		if kbID == "" {
			continue
		}
		kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
		if err != nil || kb == nil || kb.IsTemporary {
			return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
		}
		if kb.TenantID == tenantID {
			continue
		}
		// Cross-tenant targets are allowed only when the owner itself can edit
		// the KB through an organization share; binding is the publication act.
		permission := types.OrgMemberRole("")
		if s.kbShareService != nil && caller.TenantID == tenantID {
			permission, _, err = s.kbShareService.CheckTenantKBPermission(
				ctx, kbID, caller.TenantID, caller.Role,
			)
			if err != nil {
				return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
			}
		}
		if !permission.HasPermission(types.OrgRoleEditor) {
			return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
		}
	}
	return s.repo.ReplaceBindings(ctx, tenantID, batchID, targetKBIDs)
}
```

`ListBatches` 替换为：

```go
func (s *universalDocService) ListBatches(
	ctx context.Context, caller types.Caller,
) ([]*types.UniversalDocBatchView, error) {
	caller = caller.Normalize()
	if caller.TenantID == 0 {
		return []*types.UniversalDocBatchView{}, nil
	}
	batches, err := s.repo.ListBatchesByTenant(ctx, caller.TenantID)
	if err != nil {
		return nil, err
	}
	// Repair the hidden KB's summary model on every panel load so documents
	// uploaded by an older build can regenerate their summaries too.
	hiddenKB := s.ensureUniversalDocsSummaryModel(
		ctx, caller.TenantID, s.findUniversalDocsKB(ctx, caller.TenantID),
	)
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
		view, err := s.buildBatchView(ctx, b, boundIDs, hiddenKB)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	accessible, err := s.accessibleKBIDs(ctx, caller)
	if err != nil {
		return nil, err
	}
	if len(accessible) > 0 {
		shared, err := s.listSharedBatchViews(ctx, caller, accessible)
		if err != nil {
			return nil, err
		}
		views = append(views, shared...)
	}
	return views, nil
}

// buildBatchView projects one batch for the panel. Folder membership is
// resolved by prefix; file batches also expose their document IDs so the UI
// can stream the original file without another round trip.
func (s *universalDocService) buildBatchView(
	ctx context.Context, b *types.UniversalDocBatch, boundKBIDs []string,
	hiddenKB *types.KnowledgeBase,
) (*types.UniversalDocBatchView, error) {
	var docIDs []string
	if b.BatchKind == types.UniversalDocBatchKindFolder {
		if hiddenKB != nil {
			ids, err := s.repo.ListKnowledgeIDsByFolderPrefix(
				ctx, b.TenantID, hiddenKB.ID, b.FolderPath,
			)
			if err != nil {
				return nil, err
			}
			docIDs = ids
		}
	} else {
		items, err := s.repo.ListBatchItems(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		docIDs = make([]string, 0, len(items))
		for _, it := range items {
			docIDs = append(docIDs, it.KnowledgeID)
		}
	}
	if boundKBIDs == nil {
		boundKBIDs = []string{}
	}
	view := &types.UniversalDocBatchView{
		ID:            b.ID,
		BatchKind:     b.BatchKind,
		DisplayName:   b.DisplayName,
		DocumentCount: len(docIDs),
		BoundKBIDs:    boundKBIDs,
		CreatedAt:     b.CreatedAt,
		CreatorID:     b.CreatorID,
		OwnerTenantID: b.TenantID,
	}
	if b.BatchKind == types.UniversalDocBatchKindFile {
		view.DocumentIDs = docIDs
	}
	return view, nil
}

// accessibleKBIDs is the caller's view of knowledge it may read: own
// non-temporary KBs plus organization-shared KBs with an effective role.
func (s *universalDocService) accessibleKBIDs(
	ctx context.Context, caller types.Caller,
) ([]string, error) {
	seen := map[string]bool{}
	ids := make([]string, 0)
	own, err := s.kbService.ListKnowledgeBasesByTenantID(ctx, caller.TenantID)
	if err != nil {
		return nil, err
	}
	for _, kb := range own {
		if kb == nil || kb.ID == "" || kb.IsTemporary || seen[kb.ID] {
			continue
		}
		seen[kb.ID] = true
		ids = append(ids, kb.ID)
	}
	if s.kbShareService == nil {
		return ids, nil
	}
	shared, err := s.kbShareService.ListSharedKnowledgeBases(ctx, caller.TenantID, caller.Role)
	if err != nil {
		return nil, err
	}
	for _, info := range shared {
		if info == nil || info.KnowledgeBase == nil {
			continue
		}
		kbID := info.KnowledgeBase.ID
		if kbID == "" || seen[kbID] || !info.Permission.IsValid() {
			continue
		}
		seen[kbID] = true
		ids = append(ids, kbID)
	}
	return ids, nil
}

// listSharedBatchViews lists batches owned by other workspaces that are
// published (bound) to any KB in the caller's accessible set. Only the
// accessible subset of each batch's bindings is exposed.
func (s *universalDocService) listSharedBatchViews(
	ctx context.Context, caller types.Caller, accessible []string,
) ([]*types.UniversalDocBatchView, error) {
	accessibleSet := make(map[string]bool, len(accessible))
	for _, id := range accessible {
		accessibleSet[id] = true
	}
	bindings, err := s.repo.ListBindingsByTargetKBsAllTenants(ctx, accessible)
	if err != nil {
		return nil, err
	}
	handled := map[string]bool{}
	hiddenCache := map[uint64]*types.KnowledgeBase{}
	views := make([]*types.UniversalDocBatchView, 0)
	for _, binding := range bindings {
		if binding == nil || binding.TenantID == caller.TenantID || handled[binding.BatchID] {
			continue
		}
		handled[binding.BatchID] = true
		batch, err := s.repo.GetBatchByID(ctx, binding.BatchID)
		if err != nil || batch.TenantID != binding.TenantID {
			continue
		}
		hiddenKB, cached := hiddenCache[batch.TenantID]
		if !cached {
			hiddenKB = s.findUniversalDocsKB(ctx, batch.TenantID)
			hiddenCache[batch.TenantID] = hiddenKB
		}
		batchBindings, err := s.repo.ListBindingsByBatch(ctx, batch.ID)
		if err != nil {
			return nil, err
		}
		boundIDs := make([]string, 0, len(batchBindings))
		for _, bd := range batchBindings {
			if accessibleSet[bd.TargetKBID] {
				boundIDs = append(boundIDs, bd.TargetKBID)
			}
		}
		view, err := s.buildBatchView(ctx, batch, boundIDs, hiddenKB)
		if err != nil {
			return nil, err
		}
		view.FromShared = true
		views = append(views, view)
	}
	sort.SliceStable(views, func(i, j int) bool {
		return views[i].CreatedAt.After(views[j].CreatedAt)
	})
	return views, nil
}

// effectiveReadPermission resolves the caller's read role on one KB. Missing
// KBs and shares resolve to no permission rather than an error so one stale
// binding never hides an otherwise visible batch.
func (s *universalDocService) effectiveReadPermission(
	ctx context.Context, caller types.Caller, kbID string,
) (types.OrgMemberRole, error) {
	if kbID == "" || caller.TenantID == 0 {
		return "", nil
	}
	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil || kb == nil {
		return "", nil
	}
	if kb.TenantID == caller.TenantID {
		if kb.IsTemporary {
			return "", nil
		}
		return types.OrgRoleAdmin, nil
	}
	if s.kbShareService == nil {
		return "", nil
	}
	permission, shared, err := s.kbShareService.CheckTenantKBPermission(
		ctx, kbID, caller.TenantID, caller.Role,
	)
	if err != nil {
		return "", err
	}
	if !shared || !permission.IsValid() {
		return "", nil
	}
	return permission, nil
}

// visibleBatchPermission returns the best effective permission across the
// batch's bound target KBs.
func (s *universalDocService) visibleBatchPermission(
	ctx context.Context, caller types.Caller, batchID string,
) (types.OrgMemberRole, error) {
	bindings, err := s.repo.ListBindingsByBatch(ctx, batchID)
	if err != nil {
		return "", err
	}
	best := types.OrgMemberRole("")
	for _, binding := range bindings {
		permission, err := s.effectiveReadPermission(ctx, caller, binding.TargetKBID)
		if err != nil {
			return "", err
		}
		if permission.IsValid() && (!best.IsValid() || permission.HasPermission(best)) {
			best = permission
		}
	}
	return best, nil
}

// GetVisibleBatch returns a batch the caller may read. Own batches grant
// admin; foreign batches grant the best effective permission on their bound
// target KBs. Foreign batches with no such binding are reported as not found
// so their existence does not leak.
func (s *universalDocService) GetVisibleBatch(
	ctx context.Context, caller types.Caller, batchID string,
) (*types.UniversalDocBatch, types.OrgMemberRole, error) {
	caller = caller.Normalize()
	batch, err := s.repo.GetBatchByID(ctx, batchID)
	if err != nil || batch == nil {
		return nil, "", apperrors.NewNotFoundError("universal document batch not found")
	}
	if caller.TenantID != 0 && batch.TenantID == caller.TenantID {
		return batch, types.OrgRoleAdmin, nil
	}
	permission, err := s.visibleBatchPermission(ctx, caller, batchID)
	if err != nil {
		return nil, "", err
	}
	if !permission.IsValid() {
		return nil, "", apperrors.NewNotFoundError("universal document batch not found")
	}
	return batch, permission, nil
}
```

`ListBatchDocuments` 替换为「可见性判定 + 原逻辑」：

```go
func (s *universalDocService) ListBatchDocuments(
	ctx context.Context, caller types.Caller, batchID string,
) ([]*types.UniversalDocDocumentView, error) {
	batch, _, err := s.GetVisibleBatch(ctx, caller, batchID)
	if err != nil {
		return nil, err
	}
	return s.listBatchDocuments(ctx, batch)
}

// listBatchDocuments renders one already-authorized batch. All lookups run in
// the batch owner's tenant; the caller's tenant is never substituted.
func (s *universalDocService) listBatchDocuments(
	ctx context.Context, batch *types.UniversalDocBatch,
) ([]*types.UniversalDocDocumentView, error) {
	kb := s.ensureUniversalDocsSummaryModel(
		ctx, batch.TenantID, s.findUniversalDocsKB(ctx, batch.TenantID),
	)
	if kb == nil {
		return []*types.UniversalDocDocumentView{}, nil
	}
	var docIDs []string
	var err error
	if batch.BatchKind == types.UniversalDocBatchKindFolder {
		docIDs, err = s.repo.ListKnowledgeIDsByFolderPrefix(
			ctx, batch.TenantID, kb.ID, batch.FolderPath,
		)
		if err != nil {
			return nil, err
		}
	} else {
		items, ierr := s.repo.ListBatchItems(ctx, batch.ID)
		if ierr != nil {
			return nil, ierr
		}
		for _, it := range items {
			docIDs = append(docIDs, it.KnowledgeID)
		}
	}
	docIDs = uniqueNonEmptyStrings(docIDs)
	if len(docIDs) == 0 {
		return []*types.UniversalDocDocumentView{}, nil
	}
	docs, err := s.knowledgeService.GetKnowledgeBatch(ctx, batch.TenantID, docIDs)
	if err != nil {
		return nil, err
	}
	views := make([]*types.UniversalDocDocumentView, 0, len(docs))
	for _, k := range docs {
		if k == nil || k.KnowledgeBaseID != kb.ID {
			continue
		}
		relativePath := k.FileName
		if batch.BatchKind == types.UniversalDocBatchKindFolder {
			rel := strings.TrimPrefix(strings.TrimPrefix(k.FolderPath, batch.FolderPath), "/")
			if rel != "" {
				relativePath = path.Join(rel, k.FileName)
			}
		}
		views = append(views, &types.UniversalDocDocumentView{
			ID:              k.ID,
			KnowledgeBaseID: k.KnowledgeBaseID,
			Title:           k.Title,
			FileName:        k.FileName,
			FileType:        k.FileType,
			FileSize:        k.FileSize,
			ParseStatus:     k.ParseStatus,
			EnableStatus:    k.EnableStatus,
			RelativePath:    relativePath,
			UploaderID:      k.UploaderID,
			CreatedAt:       k.CreatedAt,
			UpdatedAt:       k.UpdatedAt,
		})
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].RelativePath != views[j].RelativePath {
			return views[i].RelativePath < views[j].RelativePath
		}
		return views[i].ID < views[j].ID
	})
	return views, nil
}

// ResolveKnowledgeAccess is the middleware/lookup fallback for documents in a
// hidden universal KB. It returns the effective (batch owner) tenant and the
// caller's highest permission on a bound target KB.
func (s *universalDocService) ResolveKnowledgeAccess(
	ctx context.Context, caller types.Caller, knowledge *types.Knowledge,
	kb *types.KnowledgeBase, required types.OrgMemberRole,
) (uint64, types.OrgMemberRole, error) {
	grant, err := access.ResolveUniversalKnowledge(
		ctx, access.KBRequest{Caller: caller}, knowledge, kb, required,
		s.repo, s.kbService, s.kbShareService,
	)
	if err != nil {
		return 0, "", err
	}
	return grant.EffectiveTenantID, grant.Permission, nil
}
```

`internal/types/universal_document.go` 的 view 结构扩展：

```go
type UniversalDocBatchView struct {
	// 既有字段...
	CreatorID       string `json:"creator_id,omitempty"`
	CreatorName     string `json:"creator_name,omitempty"`
	OwnerTenantID   uint64 `json:"owner_tenant_id"`
	OwnerTenantName string `json:"owner_tenant_name,omitempty"`
	// FromShared marks a batch owned by another workspace and published
	// through a bound KB; such batches are read-only.
	FromShared bool `json:"from_shared,omitempty"`
}

type UniversalDocDocumentView struct {
	// 既有字段...
	UploaderID   string `json:"uploader_id,omitempty"`
	UploaderName string `json:"uploader_name,omitempty"`
}
```

`internal/types/interfaces/universal_document.go` 服务接口替换为：

```go
type UniversalDocService interface {
	ListBatches(ctx context.Context, caller types.Caller) ([]*types.UniversalDocBatchView, error)
	CreateFileBatch(ctx context.Context, tenantID uint64, creatorID string, file *multipart.FileHeader, customFileName string) (*types.UniversalDocBatch, error)
	CreateFolderBatch(ctx context.Context, tenantID uint64, creatorID string, files []*multipart.FileHeader, relativePaths []string, folderName string) (*types.UniversalDocBatch, error)
	SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error
	DeleteBatch(ctx context.Context, tenantID uint64, batchID string) error
	// ResolveBoundKnowledgeIDs returns, per source tenant, the hidden universal
	// KB id and the knowledge IDs bound to the given (already authorized)
	// target KBs.
	ResolveBoundKnowledgeIDs(ctx context.Context, targetKBIDs []string) (*types.UniversalDocResolve, error)
	// ListBatchDocuments returns the documents inside one visible batch.
	ListBatchDocuments(ctx context.Context, caller types.Caller, batchID string) ([]*types.UniversalDocDocumentView, error)
	// GetVisibleBatch returns one batch the caller may read: own batches grant
	// admin, foreign batches grant the best effective permission on their
	// bound target KBs. Invisible foreign batches are reported as not found.
	GetVisibleBatch(ctx context.Context, caller types.Caller, batchID string) (*types.UniversalDocBatch, types.OrgMemberRole, error)
	// ResolveKnowledgeAccess is the fallback used by route guards and batch
	// access for documents stored in a hidden universal KB.
	ResolveKnowledgeAccess(ctx context.Context, caller types.Caller, knowledge *types.Knowledge, kb *types.KnowledgeBase, required types.OrgMemberRole) (uint64, types.OrgMemberRole, error)
}
```

（`GetBatch` 被 `GetVisibleBatch` 取代，删除。）

- [ ] **Step 4: 实现 handler**

`internal/handler/universal_document.go` 结构体与构造：

```go
type UniversalDocHandler struct {
	svc interfaces.UniversalDocService
	// knowledgeService backs the batch download: the archive helper streams the
	// original stored files of the hidden universal KB the same way the
	// knowledge-base batch download does.
	knowledgeService interfaces.KnowledgeService
	userSvc          interfaces.UserService
	tenantService    interfaces.TenantService
}

// NewUniversalDocHandler constructs a UniversalDocHandler.
func NewUniversalDocHandler(
	svc interfaces.UniversalDocService,
	knowledgeService interfaces.KnowledgeService,
	userSvc interfaces.UserService,
	tenantService interfaces.TenantService,
) *UniversalDocHandler {
	return &UniversalDocHandler{
		svc: svc, knowledgeService: knowledgeService,
		userSvc: userSvc, tenantService: tenantService,
	}
}

// caller reconstructs the authenticated caller. Production middleware stores
// it on the request context; direct handler tests only seed gin keys, so fall
// back to those.
func (h *UniversalDocHandler) caller(c *gin.Context) types.Caller {
	caller := types.CallerFromContext(c.Request.Context())
	if caller.TenantID == 0 {
		caller.TenantID = h.tenantID(c)
	}
	if caller.UserID == "" {
		caller.UserID = h.userID(c)
	}
	return caller.Normalize()
}
```

`ListBatches` / `ListBatchDocuments` 替换并补名：

```go
func (h *UniversalDocHandler) ListBatches(c *gin.Context) {
	ctx := h.ctx(c)
	views, err := h.svc.ListBatches(ctx, h.caller(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	h.fillBatchNames(ctx, views)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

func (h *UniversalDocHandler) ListBatchDocuments(c *gin.Context) {
	ctx := h.ctx(c)
	docs, err := h.svc.ListBatchDocuments(ctx, h.caller(c), c.Param("batchId"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	h.fillDocumentUploaders(ctx, docs)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": docs})
}

// resolveUserNames batch-fetches user display names; failures are logged and
// left empty so lists stay usable.
func (h *UniversalDocHandler) resolveUserNames(ctx context.Context, ids []string) map[string]*types.User {
	users := map[string]*types.User{}
	if h.userSvc == nil || len(ids) == 0 {
		return users
	}
	resolved, err := h.userSvc.GetUsersByIDs(ctx, ids)
	if err != nil {
		logger.Warnf(ctx, "resolve universal doc user names failed: %v", err)
		return users
	}
	return resolved
}

func (h *UniversalDocHandler) fillBatchNames(ctx context.Context, views []*types.UniversalDocBatchView) {
	if len(views) == 0 {
		return
	}
	userIDs := make([]string, 0, len(views))
	userSeen := map[string]bool{}
	tenantIDs := make([]uint64, 0, len(views))
	tenantSeen := map[uint64]bool{}
	for _, view := range views {
		if view == nil {
			continue
		}
		if view.CreatorID != "" && !userSeen[view.CreatorID] {
			userSeen[view.CreatorID] = true
			userIDs = append(userIDs, view.CreatorID)
		}
		if view.OwnerTenantID != 0 && !tenantSeen[view.OwnerTenantID] {
			tenantSeen[view.OwnerTenantID] = true
			tenantIDs = append(tenantIDs, view.OwnerTenantID)
		}
	}
	users := h.resolveUserNames(ctx, userIDs)
	tenants := map[uint64]*types.Tenant{}
	if h.tenantService != nil && len(tenantIDs) > 0 {
		resolved, err := h.tenantService.GetTenantsByIDs(ctx, tenantIDs)
		if err != nil {
			logger.Warnf(ctx, "resolve universal doc owner workspaces failed: %v", err)
		} else {
			tenants = resolved
		}
	}
	for _, view := range views {
		if view == nil {
			continue
		}
		if u := users[view.CreatorID]; u != nil {
			view.CreatorName = u.Username
		}
		if tenant := tenants[view.OwnerTenantID]; tenant != nil {
			view.OwnerTenantName = tenant.Name
		}
	}
}

func (h *UniversalDocHandler) fillDocumentUploaders(
	ctx context.Context, docs []*types.UniversalDocDocumentView,
) {
	if len(docs) == 0 {
		return
	}
	ids := make([]string, 0, len(docs))
	seen := map[string]bool{}
	for _, doc := range docs {
		if doc == nil || doc.UploaderID == "" || seen[doc.UploaderID] {
			continue
		}
		seen[doc.UploaderID] = true
		ids = append(ids, doc.UploaderID)
	}
	users := h.resolveUserNames(ctx, ids)
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		if u := users[doc.UploaderID]; u != nil {
			doc.UploaderName = u.Username
		}
	}
}
```

`DownloadBatch` 开头替换（其余归档逻辑不变）：

```go
func (h *UniversalDocHandler) DownloadBatch(c *gin.Context) {
	ctx := h.ctx(c)
	caller := h.caller(c)
	batchID := c.Param("batchId")

	batch, permission, err := h.svc.GetVisibleBatch(ctx, caller, batchID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	// Original-file download stays editor-level even for published batches;
	// viewers preview through the knowledge endpoints instead.
	if batch.TenantID != caller.TenantID &&
		(!permission.IsValid() || !permission.HasPermission(types.OrgRoleEditor)) {
		_ = c.Error(errors.NewForbiddenError("Permission denied to download this universal document"))
		return
	}
	docs, err := h.svc.ListBatchDocuments(ctx, caller, batchID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	// ...原 entries / 归档逻辑不变...
	if err := writeKnowledgeDownloadArchive(
		types.WithExecutionTenant(ctx, batch.TenantID),
		archive, entries, h.knowledgeService.GetKnowledgeFile, maxBatchDownloadBytes,
	); err != nil {
		// ...原错误映射不变...
	}
```

- [ ] **Step 5: 跑测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestListBatches_|TestSetBindings_|TestGetVisibleBatch_|TestResolveKnowledgeAccess_|TestListBatchDocuments_|TestResolveBoundKnowledgeIDs_' -v
go test ./internal/handler -run TestUniversalDocHandler -v
```

Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/types/interfaces/universal_document.go internal/types/universal_document.go \
        internal/application/service/universal_document.go internal/application/service/universal_document_test.go \
        internal/handler/universal_document.go internal/handler/universal_document_test.go
git commit -m "feat(universal-docs): symmetric batch visibility, uploader names, shared-KB bindings"
```

---

### Task 6: 路由守卫回退 + 装配

**Files:**
- Modify: `internal/middleware/kb_access.go`（新增 `UniversalKnowledgeAccess` + `RequireKBAccessFromKnowledgeID`）
- Create: `internal/middleware/kb_access_universal_test.go`
- Modify: `internal/router/rbac.go:114-191`（字段 + newRBACGuards 参数）、`:586-612` 附近（新增两个工厂）
- Modify: `internal/router/router.go:31-60`（RouterParams）、`:245-257`（调用）
- Modify: `internal/router/routes_knowledge.go:35,131-133,146-147`
- Modify: `internal/router/operations_test.go:56`（多一个 nil）

**Interfaces:**
- Consumes: Task 4 `access.ResolveUniversalKnowledge`（经 service）；Task 5 `UniversalDocService.ResolveKnowledgeAccess`
- Produces:
  - `middleware.UniversalKnowledgeAccess`（`ResolveKnowledgeAccess(ctx, caller, knowledge, kb, required) (uint64, types.OrgMemberRole, error)`）
  - `middleware.RequireKBAccessFromKnowledgeID(knowledgeParam, required, kgService, kbService, kbShareService, agentShareService, universal, cfg)`
  - `rbacGuards.KBAccessReadFromKnowledgeIDParamWithUniversal(param)` / `KBAccessWriteFromKnowledgeIDParamWithUniversal(param)`

- [ ] **Step 1: 写失败测试**

`internal/middleware/kb_access_universal_test.go`：

```go
package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUniversalKnowledgeLookup struct {
	knowledge *types.Knowledge
}

func (s *stubUniversalKnowledgeLookup) GetKnowledgeByIDOnly(
	_ context.Context, _ string,
) (*types.Knowledge, error) {
	return s.knowledge, nil
}

type stubUniversalAccess struct {
	tenantID   uint64
	permission types.OrgMemberRole
	err        error
	called     bool
}

func (s *stubUniversalAccess) ResolveKnowledgeAccess(
	_ context.Context, _ types.Caller, _ *types.Knowledge, _ *types.KnowledgeBase, _ types.OrgMemberRole,
) (uint64, types.OrgMemberRole, error) {
	s.called = true
	if s.err != nil {
		return 0, "", s.err
	}
	return s.tenantID, s.permission, nil
}

func newUniversalGuardTestRouter(
	kg *stubUniversalKnowledgeLookup,
	kbSvc *stubKBLookup,
	universal *stubUniversalAccess,
) (*gin.Engine, *uint64) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1, UserID: "u1", Role: types.TenantRoleViewer,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	seenTenant := new(uint64)
	r.GET("/knowledge/:id", RequireKBAccessFromKnowledgeID(
		"id", types.OrgRoleViewer, kg, kbSvc, &stubKBShareForGuard{}, nil,
		universal, &config.Config{},
	), func(c *gin.Context) {
		*seenTenant, _ = types.TenantIDFromContext(c.Request.Context())
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r, seenTenant
}

func TestRequireKBAccessFromKnowledgeID_OwnKBSkipsUniversal(t *testing.T) {
	universal := &stubUniversalAccess{}
	r, _ := newUniversalGuardTestRouter(
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "k1", KnowledgeBaseID: "kb-1", TenantID: 1,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 1},
		}},
		universal,
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/k1", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.False(t, universal.called)
}

func TestRequireKBAccessFromKnowledgeID_UniversalFallbackGrants(t *testing.T) {
	hidden := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	universal := &stubUniversalAccess{tenantID: 2, permission: types.OrgRoleViewer}
	r, seenTenant := newUniversalGuardTestRouter(
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "ud1", KnowledgeBaseID: "ukb", TenantID: 2,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{"ukb": hidden}},
		universal,
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/ud1", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, universal.called)
	assert.Equal(t, uint64(2), *seenTenant)
}

func TestRequireKBAccessFromKnowledgeID_UniversalDeniedIs403(t *testing.T) {
	hidden := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	r, _ := newUniversalGuardTestRouter(
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "ud1", KnowledgeBaseID: "ukb", TenantID: 2,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{"ukb": hidden}},
		&stubUniversalAccess{err: access.ErrForbidden},
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/ud1", nil))

	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/middleware -run TestRequireKBAccessFromKnowledgeID -v
```

Expected: 编译失败 `undefined: RequireKBAccessFromKnowledgeID`。

- [ ] **Step 3: 实现 middleware**

`kb_access.go` 新增（放在 `RequireKBAccess` 之后）：

```go
// UniversalKnowledgeAccess resolves read access to a document stored in a
// hidden universal-docs KB by following the batches containing it to the
// target KBs they are bound to. Implemented by the universal-doc service; the
// tuple keeps this package free of a service dependency.
type UniversalKnowledgeAccess interface {
	ResolveKnowledgeAccess(ctx context.Context, caller types.Caller, knowledge *types.Knowledge,
		kb *types.KnowledgeBase, required types.OrgMemberRole) (uint64, types.OrgMemberRole, error)
}

// RequireKBAccessFromKnowledgeID is RequireKBAccess specialised for routes
// addressed by a knowledge/document id. It first resolves the document's KB
// through the ordinary policy (own / org-shared / shared agent); only when that
// denies with ErrForbidden does it ask the injected universal-doc resolver,
// which authorizes hidden-KB documents whose batches are bound to a KB the
// caller can reach. All other error mapping matches RequireKBAccess.
func RequireKBAccessFromKnowledgeID(
	knowledgeParam string,
	requiredPermission types.OrgMemberRole,
	kgService KnowledgeLookup,
	kbService KBLookup,
	kbShareService interfaces.KBShareService,
	agentShareService interfaces.AgentShareService,
	universal UniversalKnowledgeAccess,
	cfg *config.Config,
) gin.HandlerFunc {
	warnOnNilConfig(cfg)
	return func(c *gin.Context) {
		knowledgeID := c.Param(knowledgeParam)
		if knowledgeID == "" {
			_ = c.Error(apperrors.NewBadRequestError("missing " + knowledgeParam + " in path"))
			c.Abort()
			return
		}
		ctx := c.Request.Context()
		knowledge, err := kgService.GetKnowledgeByIDOnly(ctx, knowledgeID)
		if err != nil {
			if isResourceNotFound(err) {
				_ = c.Error(apperrors.NewNotFoundError("Knowledge not found"))
			} else {
				logger.ErrorWithFields(ctx, err, nil)
				_ = c.Error(apperrors.NewServiceUnavailableError("cannot verify KB access right now"))
			}
			c.Abort()
			return
		}
		if knowledge == nil {
			_ = c.Error(apperrors.NewNotFoundError("Knowledge not found"))
			c.Abort()
			return
		}
		if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, knowledge.KnowledgeBaseID); err != nil {
			_ = c.Error(err)
			c.Abort()
			return
		}
		grant, err := resolveKnowledgeKBAccess(
			ctx, c, knowledge, requiredPermission,
			kbService, kbShareService, agentShareService, universal,
		)
		switch {
		case stderrors.Is(err, access.ErrUnauthorized):
			_ = c.Error(apperrors.NewUnauthorizedError("Unauthorized"))
			c.Abort()
			return
		case stderrors.Is(err, access.ErrNotFound):
			_ = c.Error(apperrors.NewNotFoundError("knowledge base not found"))
			c.Abort()
			return
		case stderrors.Is(err, access.ErrForbidden):
			_ = c.Error(apperrors.NewForbiddenError("Permission denied to access this knowledge base"))
			c.Abort()
			return
		case stderrors.Is(err, access.ErrInvalidAgentSource):
			_ = c.Error(apperrors.NewBadRequestError("invalid agent_source_tenant_id"))
			c.Abort()
			return
		case err != nil:
			logger.ErrorWithFields(ctx, err, nil)
			_ = c.Error(apperrors.NewServiceUnavailableError("cannot verify KB access right now"))
			c.Abort()
			return
		}
		c.Set(KBAccessContextKey, grant)
		c.Request = c.Request.WithContext(grant.Context(ctx))
		c.Next()
	}
}

func resolveKnowledgeKBAccess(
	ctx context.Context,
	c *gin.Context,
	knowledge *types.Knowledge,
	required types.OrgMemberRole,
	kbService KBLookup,
	kbShareService interfaces.KBShareService,
	agentShareService interfaces.AgentShareService,
	universal UniversalKnowledgeAccess,
) (*KBAccess, error) {
	request := KBAccessRequest(c)
	if request.Caller.TenantID == 0 {
		return nil, access.ErrUnauthorized
	}
	kb, err := kbService.GetKnowledgeBaseByID(ctx, knowledge.KnowledgeBaseID)
	if err != nil {
		if stderrors.Is(err, apprepo.ErrKnowledgeBaseNotFound) {
			return nil, access.ErrNotFound
		}
		return nil, err
	}
	grant, err := access.ResolveKB(ctx, request, kb, required, kbShareService, agentShareService)
	if err == nil {
		return grant, nil
	}
	if !stderrors.Is(err, access.ErrForbidden) || universal == nil {
		return nil, err
	}
	tenantID, permission, fallbackErr := universal.ResolveKnowledgeAccess(
		ctx, request.Caller, knowledge, kb, required,
	)
	if fallbackErr != nil {
		if stderrors.Is(fallbackErr, access.ErrForbidden) {
			return nil, err
		}
		return nil, fallbackErr
	}
	return &KBAccess{
		KnowledgeBase: kb, Caller: request.Caller.Normalize(),
		EffectiveTenantID: tenantID, Permission: permission,
	}, nil
}
```

- [ ] **Step 4: 跑 middleware 测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/middleware -run TestRequireKBAccessFromKnowledgeID -v
```

Expected: PASS。

- [ ] **Step 5: 路由与装配**

`internal/router/rbac.go` — `rbacGuards` 结构体尾部（`agentShareService` 之后）加：

```go
	// universalDocAccess authorizes hidden universal-KB documents through the
	// batches that bind them to an accessible target KB.
	universalDocAccess middleware.UniversalKnowledgeAccess
```

`newRBACGuards` 参数表末尾加 `universalDocService interfaces.UniversalDocService`，函数体尾部加：

```go
	if universalDocService != nil {
		g.universalDocAccess = universalDocService
	}
```

在 `KBAccessWriteFromKnowledgeIDParam` 之后新增：

```go
// KBAccessReadFromKnowledgeIDParamWithUniversal mirrors
// KBAccessReadFromKnowledgeIDParam but additionally authorizes documents whose
// hidden universal-doc batches are bound to a KB the caller can read. Use only
// on read routes; mutation routes keep the plain guard so foreign universal
// documents stay read-only.
func (g *rbacGuards) KBAccessReadFromKnowledgeIDParamWithUniversal(param string) gin.HandlerFunc {
	return middleware.RequireKBAccessFromKnowledgeID(
		param,
		types.OrgRoleViewer,
		g.knowledgeService,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.universalDocAccess,
		g.cfg,
	)
}

// KBAccessWriteFromKnowledgeIDParamWithUniversal is the editor-level variant,
// used only by GET /knowledge/:id/download so published universal documents
// follow the same original-file boundary as ordinary KB documents.
func (g *rbacGuards) KBAccessWriteFromKnowledgeIDParamWithUniversal(param string) gin.HandlerFunc {
	return middleware.RequireKBAccessFromKnowledgeID(
		param,
		types.OrgRoleEditor,
		g.knowledgeService,
		g.kbService,
		g.kbShareService,
		g.agentShareService,
		g.universalDocAccess,
		g.cfg,
	)
}
```

`internal/router/router.go` — `RouterParams` 在 `UniversalDocHandler` 后加：

```go
	UniversalDocService          interfaces.UniversalDocService
```

`newRBACGuards(...)` 调用末尾加 `params.UniversalDocService,`。

`internal/router/routes_knowledge.go` — 仅这些行换守卫：

```go
// 35
chunkRead.GET("/:knowledge_id", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("knowledge_id"), handler.ListKnowledgeChunks)
// 131
kRead.GET("/:id", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("id"), handler.GetKnowledge)
// 132
kRead.GET("/:id/stages", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("id"), handler.GetKnowledgeSpans)
// 133
kRead.GET("/:id/spans", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("id"), handler.GetKnowledgeSpans)
// 146 — 下载保持 Contributor + editor 水位
kRead.GET("/:id/download", g.Contributor(), g.KBAccessWriteFromKnowledgeIDParamWithUniversal("id"), handler.DownloadKnowledgeFile)
// 147
kRead.GET("/:id/preview", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("id"), handler.PreviewKnowledgeFile)
```

其余 knowledge/chunk 写路由不改。

`internal/router/operations_test.go:56` 的 `newRBACGuards(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)` 末尾补一个 `nil`（共 12 个参数）。

- [ ] **Step 6: 跑路由/中间件测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go build ./...
go test ./internal/middleware ./internal/router -run 'TestRequireKBAccessFromKnowledgeID|TestKBGuard|TestOperations' -v
```

Expected: 编译通过，相关测试 PASS。

- [ ] **Step 7: Commit**

```bash
git add internal/middleware/kb_access.go internal/middleware/kb_access_universal_test.go \
        internal/router/rbac.go internal/router/router.go internal/router/routes_knowledge.go \
        internal/router/operations_test.go
git commit -m "feat(rbac): allow universal-doc fallback on knowledge read and download routes"
```

---

### Task 7: 聊天引用批量拉取支持通用文档回退

**Files:**
- Modify: `internal/application/service/knowledge.go:50-105`（结构体 + 构造）、`:954-999`（`GetKnowledgeBatchWithSharedAccess`）
- Modify: `internal/router/sync_task_transfer_test.go:79-86`（构造补参）
- Modify: `internal/application/service/knowledge_shared_access_test.go`（新增 fake 与 2 个测试）

**Interfaces:**
- Consumes: Task 4 `access.ResolveUniversalKnowledge`、`interfaces.UniversalDocRepository.ListBatchesByKnowledge/ListBindingsByBatch`
- Produces: `knowledgeService.universalDocRepo`；`NewKnowledgeService(..., kbShareService, universalDocRepo, imageResolver, ...)`

- [ ] **Step 1: 写失败测试**

在 `knowledge_shared_access_test.go` 新增：

```go
type fakeUniversalDocRepoForSharedAccess struct {
	interfaces.UniversalDocRepository
	batches  map[string][]*types.UniversalDocBatch
	bindings map[string][]*types.UniversalDocBinding
}

func (f *fakeUniversalDocRepoForSharedAccess) ListBatchesByKnowledge(
	_ context.Context, _ uint64, knowledgeID, _ string,
) ([]*types.UniversalDocBatch, error) {
	return f.batches[knowledgeID], nil
}

func (f *fakeUniversalDocRepoForSharedAccess) ListBindingsByBatch(
	_ context.Context, batchID string,
) ([]*types.UniversalDocBinding, error) {
	return f.bindings[batchID], nil
}

type sharedAccessKBService struct {
	interfaces.KnowledgeBaseService
	kbs map[string]*types.KnowledgeBase
}

func (s *sharedAccessKBService) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if kb := s.kbs[id]; kb != nil {
		return kb, nil
	}
	return nil, repository.ErrKnowledgeBaseNotFound
}

func newUniversalSharedAccessService(
	allowed map[string]bool, batches map[string][]*types.UniversalDocBatch,
	bindings map[string][]*types.UniversalDocBinding,
) (*knowledgeService, *gorm.DB) {
	db := setupKnowledgeSharedAccessDB(t)
	return &knowledgeService{
		repo:            repository.NewKnowledgeRepository(db),
		kbShareService:  &fakeKBShareService{allowedKBs: allowed},
		kbService:       &sharedAccessKBService{kbs: map[string]*types.KnowledgeBase{
			"ukb": {ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true},
		}},
		universalDocRepo: &fakeUniversalDocRepoForSharedAccess{batches: batches, bindings: bindings},
	}, db
}

func TestGetKnowledgeBatchWithSharedAccess_IncludesBoundUniversalDocs(t *testing.T) {
	svc, db := newUniversalSharedAccessService(
		map[string]bool{"kb-shared": true},
		map[string][]*types.UniversalDocBatch{"ud1": {{ID: "b1", TenantID: 2}}},
		map[string][]*types.UniversalDocBinding{"b1": {{BatchID: "b1", TargetKBID: "kb-shared"}}},
	)
	seedKnowledge(t, db, &types.Knowledge{ID: "ud1", TenantID: 2, KnowledgeBaseID: "ukb"})

	got, err := svc.GetKnowledgeBatchWithSharedAccess(newSharedAccessContext(), 1, []string{"ud1"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "ud1", got[0].ID)
}

func TestGetKnowledgeBatchWithSharedAccess_ExcludesUnboundUniversalDocs(t *testing.T) {
	svc, db := newUniversalSharedAccessService(
		map[string]bool{},
		map[string][]*types.UniversalDocBatch{"ud1": {{ID: "b1", TenantID: 2}}},
		map[string][]*types.UniversalDocBinding{"b1": {{BatchID: "b1", TargetKBID: "kb-unshared"}}},
	)
	seedKnowledge(t, db, &types.Knowledge{ID: "ud1", TenantID: 2, KnowledgeBaseID: "ukb"})

	got, err := svc.GetKnowledgeBatchWithSharedAccess(newSharedAccessContext(), 1, []string{"ud1"})
	require.NoError(t, err)
	assert.Empty(t, got)
}
```

- [ ] **Step 2: 跑测试确认失败**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestGetKnowledgeBatchWithSharedAccess_(IncludesBoundUniversalDocs|ExcludesUnboundUniversalDocs)' -v
```

Expected: 编译失败 `unknown field universalDocRepo`。

- [ ] **Step 3: 实现**

`knowledge.go` import 块加：

```go
	"github.com/Tencent/WeKnora/internal/application/access"
```

结构体 `kbShareService` 后加：

```go
	universalDocRepo interfaces.UniversalDocRepository
```

`NewKnowledgeService` 参数在 `kbShareService interfaces.KBShareService,` 后加：

```go
	universalDocRepo interfaces.UniversalDocRepository,
```

构造返回的 `&knowledgeService{...}` 中加：

```go
		kbShareService:  kbShareService,
		universalDocRepo: universalDocRepo,
```

`GetKnowledgeBatchWithSharedAccess` 的 `appendAllowed` 替换为：

```go
	appendAllowed := func(k *types.Knowledge) {
		if k == nil || foundSet[k.ID] {
			return
		}
		allowed, err := permissions.Check(k.KnowledgeBaseID, k.TenantID, types.OrgRoleViewer)
		if err == nil && allowed {
			ownList = append(ownList, k)
			foundSet[k.ID] = true
			return
		}
		// A denied API-key scope is not something the universal fallback may
		// override; only an ordinary share denial can be re-checked here.
		if err != nil || s.universalDocRepo == nil || s.kbService == nil {
			return
		}
		kb, kbErr := s.kbService.GetKnowledgeBaseByID(ctx, k.KnowledgeBaseID)
		if kbErr != nil || kb == nil {
			return
		}
		if _, universalErr := access.ResolveUniversalKnowledge(
			ctx,
			access.KBRequest{Caller: types.CallerFromContext(ctx)},
			k,
			kb,
			types.OrgRoleViewer,
			s.universalDocRepo,
			s.kbService,
			s.kbShareService,
		); universalErr == nil {
			ownList = append(ownList, k)
			foundSet[k.ID] = true
		}
	}
```

`internal/router/sync_task_transfer_test.go` 构造改为：

```go
	kgService, err := service.NewKnowledgeService(
		cfg, kgRepository, nil, kbService, tenantRepository, nil,
		chunkSvc, chunkRepository, tagRepository, nil,
		localFiles, nil, nil, nil, syncExec, nil, nil, nil, nil,
		nil, // redisClient == nil
		nil, // universalDocRepo == nil (no universal-doc injection in this test)
		nil, nil, nil, nil, nil, nil, nil,
	)
```

- [ ] **Step 4: 跑测试确认通过**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go test ./internal/application/service -run 'TestGetKnowledgeBatchWithSharedAccess' -v
go build ./...
```

Expected: PASS，且全仓库可编译。

- [ ] **Step 5: Commit**

```bash
git add internal/application/service/knowledge.go internal/application/service/knowledge_shared_access_test.go \
        internal/router/sync_task_transfer_test.go
git commit -m "feat(knowledge): include bound universal docs in shared batch access"
```

---

### Task 8: 前端展示与交互

**Files:**
- Modify: `frontend/src/api/universal-docs/index.ts:4-30`
- Create: `frontend/src/views/knowledge/components/universalDocVisibility.ts`
- Create: `frontend/src/views/knowledge/components/universalDocVisibility.test.ts`
- Create: `frontend/src/views/knowledge/components/universalDocBindSources.ts`
- Create: `frontend/src/views/knowledge/components/universalDocBindSources.test.ts`
- Modify: `frontend/src/views/knowledge/components/UniversalDocPanel.vue`
- Modify: `frontend/src/views/knowledge/components/UniversalDocBindDialog.vue`
- Modify: `frontend/src/views/knowledge/components/DocumentCardView.vue`
- Modify: `frontend/src/views/knowledge/components/DocumentListView.vue`
- Modify: `frontend/src/i18n/locales/{zh-CN,zh-TW,en-US,ja-JP,ko-KR,ru-RU}/knowledge.ts`

**Interfaces:**
- Consumes: Task 5 后端返回的 `creator_name` / `owner_tenant_name` / `from_shared` / `uploader_name`
- Produces: `splitUniversalBatches` / `canManageUniversalBatch` / `mergeBindableKbs` 纯函数

- [ ] **Step 1: 写失败测试**

`universalDocVisibility.test.ts`：

```ts
import assert from 'node:assert/strict'
import test from 'node:test'

import type { UniversalDocBatchView } from '@/api/universal-docs'
import { canManageUniversalBatch, splitUniversalBatches } from './universalDocVisibility'

function batch(id: string, fromShared = false): UniversalDocBatchView {
  return {
    id,
    batch_kind: 'file',
    display_name: id,
    document_count: 1,
    bound_kb_ids: [],
    created_at: '',
    from_shared: fromShared,
  }
}

test('own batches render before shared batches', () => {
  const groups = splitUniversalBatches([batch('mine'), batch('theirs', true), batch('mine-2')])
  assert.deepEqual(groups.own.map(b => b.id), ['mine', 'mine-2'])
  assert.deepEqual(groups.shared.map(b => b.id), ['theirs'])
  assert.deepEqual(groups.display.map(b => b.id), ['mine', 'mine-2', 'theirs'])
})

test('only own batches are manageable', () => {
  assert.equal(canManageUniversalBatch(batch('mine')), true)
  assert.equal(canManageUniversalBatch(batch('theirs', true)), false)
})
```

`universalDocBindSources.test.ts`：

```ts
import assert from 'node:assert/strict'
import test from 'node:test'

import { mergeBindableKbs } from './universalDocBindSources'

test('own KBs come first, temporary and duplicate ids are skipped', () => {
  const merged = mergeBindableKbs(
    [
      { id: 'kb1', name: 'Mine' },
      { id: 'kb1', name: 'Mine dup' },
      { id: 'hidden', name: 'Hidden', is_temporary: true },
    ],
    [],
  )
  assert.deepEqual(merged, [{ id: 'kb1', name: 'Mine' }])
})

test('only editor/admin shares are bindable and carry the org name', () => {
  const merged = mergeBindableKbs(
    [{ id: 'kb1', name: 'Mine' }],
    [
      { knowledge_base: { id: 'kb1', name: 'Mine' }, org_name: 'Org', permission: 'editor' },
      { knowledge_base: { id: 'kb2', name: 'Shared' }, org_name: 'Org', permission: 'editor' },
      { knowledge_base: { id: 'kb3', name: 'Readonly' }, org_name: 'Org', permission: 'viewer' },
    ],
  )
  assert.deepEqual(merged, [
    { id: 'kb1', name: 'Mine' },
    { id: 'kb2', name: 'Shared', orgName: 'Org' },
  ])
})
```

- [ ] **Step 2: 跑测试确认失败**

```bash
cd frontend
npx tsx --test src/views/knowledge/components/universalDocVisibility.test.ts src/views/knowledge/components/universalDocBindSources.test.ts
```

Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现纯函数与 API 类型**

`frontend/src/api/universal-docs/index.ts` — 两个 view 接口补字段：

```ts
export interface UniversalDocBatchView {
  // 既有字段...
  creator_id?: string
  creator_name?: string
  owner_tenant_id?: number
  owner_tenant_name?: string
  // True when another workspace published this batch through a shared KB;
  // such batches are read-only in the panel.
  from_shared?: boolean
}

export interface UniversalDocDocumentView {
  // 既有字段...
  uploader_id?: string
  uploader_name?: string
}
```

`universalDocVisibility.ts`：

```ts
import type { UniversalDocBatchView } from '@/api/universal-docs'

export interface UniversalBatchGroups {
  own: UniversalDocBatchView[]
  shared: UniversalDocBatchView[]
  display: UniversalDocBatchView[]
}

// Own batches render first, then batches other workspaces published through a
// bound KB. Order inside each group keeps the server's created_at DESC.
export function splitUniversalBatches(batches: UniversalDocBatchView[]): UniversalBatchGroups {
  const own = batches.filter(b => !b.from_shared)
  const shared = batches.filter(b => b.from_shared)
  return { own, shared, display: [...own, ...shared] }
}

// Binding and deletion are owner-only; published batches are read-only.
export function canManageUniversalBatch(batch: UniversalDocBatchView): boolean {
  return !batch.from_shared
}
```

`universalDocBindSources.ts`：

```ts
export interface BindableKB {
  id: string
  name: string
  /** Organization name shown as a suffix for KBs shared into an editable space. */
  orgName?: string
}

export interface OwnKBSource {
  id: string
  name: string
  is_temporary?: boolean
}

export interface SharedKBSource {
  knowledge_base?: { id: string; name: string }
  org_name?: string
  permission?: string
}

// Bindable targets are the caller's own non-temporary KBs plus KBs shared to
// an organization where the caller is editor or admin. A viewer share cannot
// publish universal docs to that KB's audience, so it is excluded.
export function mergeBindableKbs(own: OwnKBSource[], shared: SharedKBSource[]): BindableKB[] {
  const seen = new Set<string>()
  const out: BindableKB[] = []
  for (const kb of own) {
    if (!kb || !kb.id || kb.is_temporary || seen.has(kb.id)) continue
    seen.add(kb.id)
    out.push({ id: kb.id, name: kb.name })
  }
  for (const item of shared) {
    const kb = item?.knowledge_base
    if (!kb?.id || seen.has(kb.id)) continue
    if (item.permission !== 'editor' && item.permission !== 'admin') continue
    seen.add(kb.id)
    out.push({ id: kb.id, name: kb.name, orgName: item.org_name })
  }
  return out
}
```

- [ ] **Step 4: 跑纯函数测试确认通过**

```bash
cd frontend
npx tsx --test src/views/knowledge/components/universalDocVisibility.test.ts src/views/knowledge/components/universalDocBindSources.test.ts
```

Expected: PASS。

- [ ] **Step 5: 接入面板与弹窗**

`UniversalDocPanel.vue` — `<script setup>`：

```ts
import { computed, nextTick, ref } from 'vue'
...
import { canManageUniversalBatch, splitUniversalBatches } from './universalDocVisibility'
...
const batches = ref<UniversalDocBatchView[]>([])
const visibleBatches = computed(() => splitUniversalBatches(batches.value))
```

模板批次区：

old（开）：

```html
      <div v-else class="kb-card-wrap">
        <div v-for="b in batches" :key="b.id" class="kb-card universal-card" role="link" tabindex="0"
          @click="openBatch(b)" @keydown.enter.self.prevent="openBatch(b)" @keydown.space.self.prevent="openBatch(b)">
```

new：

```html
      <div v-else class="kb-card-wrap">
        <template v-for="(b, index) in visibleBatches.display" :key="b.id">
          <div v-if="index === visibleBatches.own.length && visibleBatches.shared.length > 0"
            class="universal-doc-section-title">
            {{ $t('universalDocs.fromSharedSection') }}
          </div>
          <div class="kb-card universal-card" role="link" tabindex="0"
            @click="openBatch(b)" @keydown.enter.self.prevent="openBatch(b)" @keydown.space.self.prevent="openBatch(b)">
```

old（闭，批次循环末尾）：

```html
        </div>
      </div>
    </template>

    <!-- 文件夹内容：同样的小卡片，点开走「本空间」的文档预览 -->
```

new：

```html
          </div>
        </template>
      </div>
    </template>

    <!-- 文件夹内容：同样的小卡片，点开走「本空间」的文档预览 -->
```

批次卡片 `card-content` 之后（`card-bottom` 之前）加：

```html
          <div v-if="b.from_shared || b.creator_name" class="universal-card-people">
            <span v-if="b.from_shared" class="universal-shared-badge">
              <t-icon name="share" size="12px" />
              {{ $t('universalDocs.fromShared', { name: b.owner_tenant_name || '' }) }}
            </span>
            <span v-if="b.creator_name" class="universal-uploader">
              {{ $t('universalDocs.uploadedBy', { name: b.creator_name }) }}
            </span>
          </div>
```

菜单里把「生效知识库」「删除」包进所有权判断：

```html
                  <template v-if="canManageUniversalBatch(b)">
                    <div class="popup-menu-item" @click.stop="openBind(b)">
                      <t-icon class="menu-icon" name="link" />
                      <span>{{ $t('universalDocs.effectiveKBs') }}</span>
                    </div>
                    <div class="popup-menu-item delete" @click.stop="remove(b)">
                      <t-icon class="menu-icon" name="delete" />
                      <span>{{ $t('universalDocs.delete') }}</span>
                    </div>
                  </template>
```

文件夹内文档卡片 `card-content` 里加：

```html
            <div v-if="doc.uploader_name" class="universal-uploader">
              {{ $t('universalDocs.uploadedBy', { name: doc.uploader_name }) }}
            </div>
```

样式区追加：

```less
.universal-doc-section-title {
  grid-column: 1 / -1;
  margin: 8px 0 -4px;
  font-size: var(--app-text-base);
  font-weight: 600;
  color: var(--td-text-color-secondary);
}

.universal-card-people { display: flex; flex-direction: column; gap: 2px; margin-top: 4px; }

.universal-shared-badge {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--app-text-sm);
  color: var(--td-brand-color);
}

.universal-uploader { font-size: var(--app-text-sm); color: var(--td-text-color-placeholder); }
```

`UniversalDocBindDialog.vue` — script：

```ts
import { useOrganizationStore } from '@/stores/organization'
import { mergeBindableKbs, type BindableKB } from './universalDocBindSources'

const orgStore = useOrganizationStore()
const kbs = ref<BindableKB[]>([])

async function load() {
  loading.value = true
  try {
    const res: any = await listKnowledgeBases()
    await orgStore.fetchSharedKnowledgeBases().catch(() => [])
    kbs.value = mergeBindableKbs(res?.data ?? [], orgStore.sharedKnowledgeBases ?? [])
  } catch (e: any) {
    MessagePlugin.error(e?.message || t('common.operationFailed'))
  } finally {
    loading.value = false
  }
}
```

模板行改为：

```html
      <label v-for="kb in kbs" :key="kb.id" class="bind-row">
        <t-checkbox :checked="selected.includes(kb.id)" @change="(v: boolean) => toggle(kb.id, v)" />
        <span class="bind-name">{{ kb.name }}</span>
        <span v-if="kb.orgName" class="bind-org">{{ kb.orgName }}</span>
      </label>
```

样式追加：

```less
.bind-org { font-size: 12px; color: var(--td-text-color-placeholder); margin-left: 4px; }
```

- [ ] **Step 6: 文档卡片/列表展示上传人**

`DocumentCardView.vue` — `KnowledgeCard` 接口在 `file_size?: number | string;` 后加：

```ts
  uploader_id?: string;
  uploader_name?: string;
```

`.card-popover-extra` 内追加：

```html
            <span v-if="(hoveredCardItem as any).uploader_name" class="card-popover-uploader">
              {{ $t('knowledgeBase.uploadedBy') }}：{{ (hoveredCardItem as any).uploader_name }}
            </span>
```

`DocumentListView.vue` — `KnowledgeItem` 在 `source?: string;` 后加：

```ts
  uploader_name?: string;
```

`.row-file-meta` 内、更新时间的 `span` 之前加：

```html
              <template v-if="item.uploader_name">
                <span class="meta-sep" aria-hidden="true">·</span>
                <span :title="item.uploader_name">{{ t('knowledgeBase.uploadedBy') }}：{{ item.uploader_name }}</span>
              </template>
```

- [ ] **Step 7: i18n（6 语言）**

每个 locale 的 `universalDocs` 块在 `uploadedSkipped:` 行之后加：

| locale | uploadedBy | fromShared | fromSharedSection |
|---|---|---|---|
| zh-CN | `'上传者：{name}'` | `'来自共享空间 · {name}'` | `'来自共享空间'` |
| zh-TW | `'上傳者：{name}'` | `'來自共享空間 · {name}'` | `'來自共享空間'` |
| en-US | `'Uploaded by {name}'` | `'From shared space · {name}'` | `'From shared spaces'` |
| ja-JP | `'アップロード者：{name}'` | `'共有スペースから · {name}'` | `'共有スペースから'` |
| ko-KR | `'업로드한 사용자: {name}'` | `'공유 공간에서 · {name}'` | `'공유 공간에서'` |
| ru-RU | `'Загрузил(а): {name}'` | `'Из общего пространства · {name}'` | `'Из общих пространств'` |

每个 locale 的 `knowledgeBase` 块在 `createdAt` / `updatedAt` 之间加：

| locale | uploadedBy | unknownUploader |
|---|---|---|
| zh-CN | `'上传者'` | `'未知'` |
| zh-TW | `'上傳者'` | `'未知'` |
| en-US | `'Uploaded by'` | `'Unknown'` |
| ja-JP | `'アップロード者'` | `'不明'` |
| ko-KR | `'업로드한 사용자'` | `'알 수 없음'` |
| ru-RU | `'Загрузил(а)'` | `'Неизвестно'` |

示例（zh-CN，其余 locale 用上表替换字符串）：

```ts
    uploadedSkipped: '上传成功，已跳过 {count} 个重复文件',
    uploadedBy: '上传者：{name}',
    fromShared: '来自共享空间 · {name}',
    fromSharedSection: '来自共享空间',
```

```ts
    createdAt: '创建',
    uploadedBy: '上传者',
    unknownUploader: '未知',
    updatedAt: '更新',
```

- [ ] **Step 8: 前端验证**

```bash
cd frontend
npx tsx --test src/views/knowledge/components/universalDocVisibility.test.ts src/views/knowledge/components/universalDocBindSources.test.ts
npm run check-i18n
npm run type-check
```

Expected: 全部通过。

- [ ] **Step 9: Commit**

```bash
git add frontend/src/api/universal-docs/index.ts \
        frontend/src/views/knowledge/components/universalDocVisibility.ts \
        frontend/src/views/knowledge/components/universalDocVisibility.test.ts \
        frontend/src/views/knowledge/components/universalDocBindSources.ts \
        frontend/src/views/knowledge/components/universalDocBindSources.test.ts \
        frontend/src/views/knowledge/components/UniversalDocPanel.vue \
        frontend/src/views/knowledge/components/UniversalDocBindDialog.vue \
        frontend/src/views/knowledge/components/DocumentCardView.vue \
        frontend/src/views/knowledge/components/DocumentListView.vue \
        frontend/src/i18n/locales/zh-CN/knowledge.ts frontend/src/i18n/locales/zh-TW/knowledge.ts \
        frontend/src/i18n/locales/en-US/knowledge.ts frontend/src/i18n/locales/ja-JP/knowledge.ts \
        frontend/src/i18n/locales/ko-KR/knowledge.ts frontend/src/i18n/locales/ru-RU/knowledge.ts
git commit -m "feat(ui): show document uploaders and shared universal docs"
```

---

### Task 9: 全量验证与回归

**Files:**
- 无新增；只跑验证并按失败修复

**Interfaces:**
- Consumes: Task 1–8 全部产物
- Produces: 可交付的通过状态

- [ ] **Step 1: 后端全量构建 + 目标测试**

```bash
export PATH="/d/Config/mingw64/bin:$PATH"
go build ./...
go test ./internal/application/access ./internal/middleware ./internal/application/service ./internal/handler ./internal/database ./internal/router -count=1
```

Expected: 全部 PASS。若 router/handler 有未预期的签名波及（例如其他构造调用点），按编译错误逐个补 `nil`，不要放宽断言。

- [ ] **Step 2: 前端全量测试**

```bash
cd frontend
npm run test
npm run type-check
npm run check-i18n
```

Expected: 全部通过。

- [ ] **Step 3: 手工验收清单（对照 spec 11 节）**

- 上传一个文件到知识库 → 列表卡片 hover / 列表行显示「上传者」。
- 通用面板上传文件/文件夹 → 批次卡片显示上传人；文件夹内每个文件显示各自上传人。
- 管理员把 KB 共享到共享空间，并把通用批次绑定到该 KB → 成员账号的「通用」区出现「来自共享空间 · {空间名}」分组，批次/文件带管理员上传人，只能预览/下载，没有绑定/删除菜单。
- 成员在该 KB 上 @ 提问 → 检索命中通用文档（`SearchTarget.TenantID` 为管理员租户）。
- viewer 点击共享批次下载 → 403 提示；editor 下载成功。
- 撤销 KB 共享 → 刷新通用面板，外来批次消失。
- 受限 API key 访问隐藏库 → 仍被拒绝（不因回退放行）。

- [ ] **Step 4: 收尾提交（如有修复）**

```bash
# 只 add 本步实际修复过的文件，逐个列出；不要用 git add -A（工作区可能有无关改动）
git add <修复文件1> <修复文件2>
git commit -m "test: fix fallout from universal-doc visibility changes"
```

（若 Step 1–2 一次通过，跳过本步。）

---

## Self-Review

**1. Spec coverage**

| Spec 节 | 覆盖任务 |
|---|---|
| 3.1 `knowledges.uploader_id` + 双迁移 | Task 1 |
| 3.2 View 字段扩展 | Task 5 |
| 4 上传人写入（5 条路径 + 孤儿收养） | Task 1 |
| 5.1 后端补名（列表 / 通用批次 / 批次文档） | Task 2、Task 5 |
| 5.2 前端展示（卡片 / 列表 / 面板 / i18n） | Task 8 |
| 6.1–6.3 可见性 / 绑定 / 只读 | Task 5 |
| 6.4 绑定弹窗合并共享 KB | Task 8 |
| 7 检索注入（多租户 target） | Task 3 |
| 8.1 `ResolveUniversalKnowledge` + 仓储方法 | Task 4 |
| 8.2 守卫变体 + 路由切换 | Task 6 |
| 8.3 `GetKnowledgeBatchWithSharedAccess` 回退 | Task 7 |
| 8.4 面板接口 / 下载权限 | Task 5 |
| 8.5 受限 API Key 不放行 | Task 4（`AuthorizeTenantAPIKeyKnowledgeBases`）、Task 6（guard 提前检查） |
| 8.6 装配 | Task 5（constructor）、Task 6（RouterParams） |
| 11 测试矩阵 | 各任务 + Task 9 |

**2. Placeholder scan:** 未发现 TBD/TODO；每个代码步骤都给了可直接粘贴的实现。

**3. Type consistency:**
- `ResolveBoundKnowledgeIDs` 在 Task 3 起统一为 `(ctx, targetKBIDs)`，Task 5/6 的消费一致。
- `GetVisibleBatch` 返回 `(*types.UniversalDocBatch, types.OrgMemberRole, error)`，handler/stub/service 三处一致。
- `ResolveKnowledgeAccess` 返回 `(uint64, types.OrgMemberRole, error)`，middleware 接口、service 接口、handler 测试 stub 一致。
- `NewUniversalDocHandler` 四个参数（svc、knowledgeService、userSvc、tenantService）在所有测试调用点同步。
- `NewKnowledgeService` 新参数 `universalDocRepo` 紧随 `kbShareService`，sync 测试按位补 `nil`。

**4. 有意的实现取舍（与 spec 文字差异，行为一致）:**
- `UniversalDocService.GetBatch` 被 `GetVisibleBatch` 取代：`GetBatch` 只被下载 handler 使用，而下载必须拿到权限；保留两个方法会留下未使用的接口面。
- `interfaces.UniversalDocService` 不能引用 `*access.KBAccess`（`access` 包已 import `types/interfaces`，会形成循环），因此 `ResolveKnowledgeAccess` 按 spec 8.2 的 tuple 签名返回；middleware 用导出的 `KBAccess` 字段重建 grant。
- 额外新增 `universalDocs.fromSharedSection`（分组标题）与两个前端纯函数文件，用于满足 spec 11 的可测性要求。


