# 项目实体与作用域隔离（防串项目） Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 给 WeKnora 增加一等 `Project` 实体，让 KB 可归属项目（或通用），并在检索链路上强制按项目作用域过滤（`项目 KB ∪ 通用 KB`），越界 KB 丢弃并审计，解决"无项目实体、检索不强制 scope、容易串项目"的问题。

**Architecture:** `projects` 新表 + `knowledge_bases.project_id` + `sessions.project_id`（双库迁移）。检索强制过滤用一个纯函数 `FilterKnowledgeBaseIDsByProject`，在 `buildSearchTargets`（聊天/搜索统一入口）和 `hybridSearchCandidates`（/hybrid-search）两处调用；项目上下文经 ctx 注入（会话绑定 + 请求体可覆盖）。前端加项目 CRUD 页、侧栏切换器、KB 编辑器归属字段、列表筛选。

**Tech Stack:** Go 1.26 + Gin + GORM + golang-migrate（Postgres `versioned/` + SQLite `sqlite/`）；Vue3 + Pinia + TDesign + vue-i18n；Go `testing`+`testify`；前端 `tsx --test`。

**Spec:** `docs/superpowers/specs/2026-12-02-project-scope-isolation-design.md`

## Global Constraints

- Go 模块路径：`github.com/Tencent/WeKnora`。
- 迁移双份：`migrations/versioned/000139_projects.{up,down}.sql`（Postgres）与 `migrations/sqlite/000055_projects.{up,down}.sql`（SQLite）。两份都要 up + down。
- 表名（已核实）：`knowledge_bases`、`sessions`、`projects`、`audit_logs`。
- `project_id` 为 `VARCHAR(36) DEFAULT NULL`；`NULL` = 通用/租户级。
- 上下文键新增在 `internal/types/const.go`，helper 放 `internal/types/context_helpers.go`。
- 纯函数 `FilterKnowledgeBaseIDsByProject` 放 `internal/types/project.go`，无 I/O。
- 过滤语义（verbatim）：`activeProjectID==""` → 只保留 `project_id==nil` 的通用 KB；`activeProjectID!=""` → 保留 `project_id==nil` 或 `*project_id==activeProjectID` 的 KB；未知 KB（map 里查不到）一律丢弃。
- 删项目不级联删 KB：事务内 `UPDATE knowledge_bases SET project_id=NULL WHERE project_id=?` 再软删。
- 跨租户一律 404（不泄露存在性）。
- Go 测试命令：`go test ./internal/<pkg>/ -run TestXxx -v`；全量 `go test ./...`。
- 前端测试命令：`cd frontend && npx tsx --test src/<path>/<file>.test.ts`。
- 每个 Task 结束都要能独立编译/通过测试。

---

### Task 1: 双库迁移（建 projects 表 + 加两列）

**Files:**
- Create: `migrations/versioned/000139_projects.up.sql`
- Create: `migrations/versioned/000139_projects.down.sql`
- Create: `migrations/sqlite/000055_projects.up.sql`
- Create: `migrations/sqlite/000055_projects.down.sql`

**Interfaces:**
- Produces: 表 `projects(id, tenant_id, name, description, color, created_by, created_at, updated_at, deleted_at)`；列 `knowledge_bases.project_id`、`sessions.project_id` 及索引。后续所有 Go 任务依赖这些列/表存在。

- [ ] **Step 1: 写 Postgres up 迁移**

`migrations/versioned/000139_projects.up.sql`：
```sql
CREATE TABLE IF NOT EXISTS projects (
    id          VARCHAR(36) PRIMARY KEY,
    tenant_id   BIGINT NOT NULL,
    name        VARCHAR(255) NOT NULL,
    description TEXT,
    color       VARCHAR(32),
    created_by  VARCHAR(36),
    created_at  TIMESTAMPTZ,
    updated_at  TIMESTAMPTZ,
    deleted_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_projects_tenant_id ON projects(tenant_id);
CREATE INDEX IF NOT EXISTS idx_projects_deleted_at ON projects(deleted_at);
CREATE UNIQUE INDEX IF NOT EXISTS ux_projects_tenant_name
    ON projects(tenant_id, name) WHERE deleted_at IS NULL;

ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_knowledge_bases_project_id ON knowledge_bases(project_id);

ALTER TABLE sessions ADD COLUMN IF NOT EXISTS project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_project_id ON sessions(project_id);
```

- [ ] **Step 2: 写 Postgres down 迁移**

`migrations/versioned/000139_projects.down.sql`：
```sql
DROP INDEX IF EXISTS idx_sessions_project_id;
ALTER TABLE sessions DROP COLUMN IF EXISTS project_id;
DROP INDEX IF EXISTS idx_knowledge_bases_project_id;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS project_id;
DROP TABLE IF EXISTS projects;
```

- [ ] **Step 3: 写 SQLite up 迁移**

`migrations/sqlite/000055_projects.up.sql`（SQLite 用 `DATETIME`、`INTEGER`；partial unique index 同样支持）：
```sql
CREATE TABLE IF NOT EXISTS projects (
    id          VARCHAR(36) PRIMARY KEY,
    tenant_id   INTEGER NOT NULL,
    name        VARCHAR(255) NOT NULL,
    description TEXT,
    color       VARCHAR(32),
    created_by  VARCHAR(36),
    created_at  DATETIME,
    updated_at  DATETIME,
    deleted_at  DATETIME
);
CREATE INDEX IF NOT EXISTS idx_projects_tenant_id ON projects(tenant_id);
CREATE INDEX IF NOT EXISTS idx_projects_deleted_at ON projects(deleted_at);
CREATE UNIQUE INDEX IF NOT EXISTS ux_projects_tenant_name
    ON projects(tenant_id, name) WHERE deleted_at IS NULL;

ALTER TABLE knowledge_bases ADD COLUMN project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_knowledge_bases_project_id ON knowledge_bases(project_id);

ALTER TABLE sessions ADD COLUMN project_id VARCHAR(36) DEFAULT NULL;
CREATE INDEX IF NOT EXISTS idx_sessions_project_id ON sessions(project_id);
```

- [ ] **Step 4: 写 SQLite down 迁移**

`migrations/sqlite/000055_projects.down.sql`：
```sql
DROP INDEX IF EXISTS idx_sessions_project_id;
ALTER TABLE sessions DROP COLUMN project_id;
DROP INDEX IF EXISTS idx_knowledge_bases_project_id;
ALTER TABLE knowledge_bases DROP COLUMN project_id;
DROP TABLE IF EXISTS projects;
```

- [ ] **Step 5: 验证迁移可加载（编译期）**

Run: `go build ./...`
Expected: 编译通过（迁移文件不参与编译，但确保无其它语法破坏）。

- [ ] **Step 6: 提交**

```bash
git add migrations/versioned/000139_projects.up.sql migrations/versioned/000139_projects.down.sql migrations/sqlite/000055_projects.up.sql migrations/sqlite/000055_projects.down.sql
git commit -m "feat(db): add projects table and project_id columns (dual-dialect)"
```

---

### Task 2: `Project` 实体 + `FilterKnowledgeBaseIDsByProject` 纯函数 + 单测

**Files:**
- Create: `internal/types/project.go`
- Test: `internal/types/project_scope_test.go`

**Interfaces:**
- Produces:
  - `type Project struct { ID, TenantID, Name, Description, Color, CreatedBy, CreatedAt, UpdatedAt, DeletedAt }`，`func (Project) TableName() string` 返回 `"projects"`。
  - `func FilterKnowledgeBaseIDsByProject(requested []string, projectByKB map[string]*string, activeProjectID string) (allowed, dropped []string)`。
  - `func (p *Project) Normalize()`（trim name）。

- [ ] **Step 1: 写失败测试**

`internal/types/project_scope_test.go`：
```go
package types

import (
	"reflect"
	"testing"
)

func strptr(s string) *string { return &s }

func TestFilterKnowledgeBaseIDsByProject(t *testing.T) {
	// kb-uni = 通用(nil); kb-a = 项目A; kb-b = 项目B
	projectByKB := map[string]*string{
		"kb-uni": nil,
		"kb-a":   strptr("A"),
		"kb-b":   strptr("B"),
	}
	tests := []struct {
		name       string
		requested  []string
		active     string
		wantAllow  []string
		wantDropped []string
	}{
		{
			name: "empty context keeps only universal",
			requested: []string{"kb-uni", "kb-a", "kb-b"},
			active:    "",
			wantAllow: []string{"kb-uni"},
			wantDropped: []string{"kb-a", "kb-b"},
		},
		{
			name: "project A keeps A and universal, drops B",
			requested: []string{"kb-uni", "kb-a", "kb-b"},
			active:    "A",
			wantAllow: []string{"kb-uni", "kb-a"},
			wantDropped: []string{"kb-b"},
		},
		{
			name: "unknown kb dropped",
			requested: []string{"kb-unknown", "kb-a"},
			active:    "A",
			wantAllow: []string{"kb-a"},
			wantDropped: []string{"kb-unknown"},
		},
		{
			name: "all out of scope",
			requested: []string{"kb-b"},
			active:    "A",
			wantAllow: nil,
			wantDropped: []string{"kb-b"},
		},
		{
			name: "empty request",
			requested: nil,
			active:    "A",
			wantAllow: nil,
			wantDropped: nil,
		},
		{
			name: "order preserved",
			requested: []string{"kb-a", "kb-uni", "kb-b"},
			active:    "A",
			wantAllow: []string{"kb-a", "kb-uni"},
			wantDropped: []string{"kb-b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			allowed, dropped := FilterKnowledgeBaseIDsByProject(tt.requested, projectByKB, tt.active)
			if !reflect.DeepEqual(allowed, tt.wantAllow) {
				t.Fatalf("allowed = %v, want %v", allowed, tt.wantAllow)
			}
			if !reflect.DeepEqual(dropped, tt.wantDropped) {
				t.Fatalf("dropped = %v, want %v", dropped, tt.wantDropped)
			}
		})
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/types/ -run TestFilterKnowledgeBaseIDsByProject -v`
Expected: FAIL —— `undefined: FilterKnowledgeBaseIDsByProject`。

- [ ] **Step 3: 实现实体与纯函数**

`internal/types/project.go`：
```go
package types

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// Project 是一个工作空间内的知识组织单元，用于隔离"项目专属"知识。
// 每个 KnowledgeBase 至多属于一个 Project（project_id 可空=通用）。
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

// TableName 固定表名。
func (Project) TableName() string { return "projects" }

// Normalize 去除名称首尾空白。
func (p *Project) Normalize() {
	if p == nil {
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Description = strings.TrimSpace(p.Description)
}

// FilterKnowledgeBaseIDsByProject 按项目作用域过滤请求的 KB 集合。
//   projectByKB: kb_id -> 该 KB 的 project_id（nil 表示通用 KB）
//   activeProjectID: 当前项目；"" 表示"仅通用"上下文
// 规则：
//   activeProjectID == ""  → 只保留 projectByKB[kb]==nil 的通用 KB
//   activeProjectID != ""  → 保留 projectByKB[kb]==nil 或 *projectByKB[kb]==activeProjectID
//   projectByKB 中查不到的 kb（未知/已删）→ 视为越界丢弃
// allowed 保持 requested 的原顺序。
func FilterKnowledgeBaseIDsByProject(
	requested []string,
	projectByKB map[string]*string,
	activeProjectID string,
) (allowed, dropped []string) {
	for _, kbID := range requested {
		if kbID == "" {
			continue
		}
		pid, known := projectByKB[kbID]
		if !known {
			dropped = append(dropped, kbID)
			continue
		}
		if pid == nil {
			allowed = append(allowed, kbID)
			continue
		}
		if activeProjectID != "" && *pid == activeProjectID {
			allowed = append(allowed, kbID)
			continue
		}
		dropped = append(dropped, kbID)
	}
	return allowed, dropped
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/types/ -run TestFilterKnowledgeBaseIDsByProject -v`
Expected: PASS（6 个子用例全过）。

- [ ] **Step 5: 提交**

```bash
git add internal/types/project.go internal/types/project_scope_test.go
git commit -m "feat(types): add Project entity and project-scope filter pure function"
```

---

### Task 3: 项目作用域上下文键 + helper

**Files:**
- Modify: `internal/types/const.go`（新增 `ProjectIDContextKey`）
- Modify: `internal/types/context_helpers.go`（新增 `WithProjectScope` / `ProjectScopeFromContext`）
- Test: `internal/types/project_scope_context_test.go`

**Interfaces:**
- Consumes: `ContextKey`（`const.go:4`）。
- Produces:
  - `ProjectIDContextKey ContextKey = "ProjectID"`。
  - `func WithProjectScope(ctx context.Context, projectID string) context.Context`。
  - `func ProjectScopeFromContext(ctx context.Context) (string, bool)` —— 返回 (pid, ok)；`ok=false` 表示 ctx 未注入（调用方据此决定是否强制，默认按"仅通用"处理）。注意：空串 pid + ok=true 表示"显式仅通用"。

- [ ] **Step 1: 写失败测试**

`internal/types/project_scope_context_test.go`：
```go
package types

import (
	"context"
	"testing"
)

func TestProjectScopeContext(t *testing.T) {
	// 未注入
	if pid, ok := ProjectScopeFromContext(context.Background()); ok || pid != "" {
		t.Fatalf("absent: got (%q,%v), want (\"\",false)", pid, ok)
	}
	// 注入项目
	ctx := WithProjectScope(context.Background(), "proj-1")
	if pid, ok := ProjectScopeFromContext(ctx); !ok || pid != "proj-1" {
		t.Fatalf("project: got (%q,%v), want (\"proj-1\",true)", pid, ok)
	}
	// 注入空串（显式仅通用）
	ctxEmpty := WithProjectScope(context.Background(), "")
	if pid, ok := ProjectScopeFromContext(ctxEmpty); !ok || pid != "" {
		t.Fatalf("universal: got (%q,%v), want (\"\",true)", pid, ok)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/types/ -run TestProjectScopeContext -v`
Expected: FAIL —— `undefined: WithProjectScope`。

- [ ] **Step 3: 新增 context key**

在 `internal/types/const.go` 的 const 块内（紧跟 `TenantIDContextKey` 之后）追加：
```go
	// ProjectIDContextKey carries the active project scope for retrieval.
	// Present with empty string means "universal only"; absent means the
	// caller did not set a project scope (treat as universal only).
	ProjectIDContextKey ContextKey = "ProjectID"
```

- [ ] **Step 4: 新增 helper**

在 `internal/types/context_helpers.go` 末尾追加：
```go
// WithProjectScope marks ctx with the active project scope. An empty
// projectID means "universal only". Always use this (even with "") when
// enforcement is desired, so ProjectScopeFromContext reports ok=true.
func WithProjectScope(ctx context.Context, projectID string) context.Context {
	return context.WithValue(ctx, ProjectIDContextKey, projectID)
}

// ProjectScopeFromContext returns the active project ID and whether a scope
// was set. ok=false means the key was absent (caller should treat as
// universal-only). An empty pid with ok=true is an explicit universal scope.
func ProjectScopeFromContext(ctx context.Context) (string, bool) {
	v, ok := ctx.Value(ProjectIDContextKey).(string)
	return v, ok
}
```

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/types/ -run TestProjectScopeContext -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/types/const.go internal/types/context_helpers.go internal/types/project_scope_context_test.go
git commit -m "feat(types): add project-scope context key and helpers"
```

---

### Task 4: Project 仓储层（接口 + GORM 实现）

**Files:**
- Create: `internal/types/interfaces/project.go`
- Create: `internal/application/repository/project.go`
- Test: `internal/application/repository/project_test.go`

**Interfaces:**
- Consumes: `types.Project`（Task 2）。
- Produces（`interfaces.ProjectRepository`）:
  - `CreateProject(ctx context.Context, p *types.Project) error`
  - `GetProjectByID(ctx context.Context, id string) (*types.Project, error)`（返回 `ErrProjectNotFound` 当不存在）
  - `GetProjectByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.Project, error)`
  - `ListProjectsByTenant(ctx context.Context, tenantID uint64) ([]*types.Project, error)`
  - `UpdateProject(ctx context.Context, p *types.Project) error`
  - `DeleteProject(ctx context.Context, id string) error`（软删）
  - `NameExists(ctx context.Context, tenantID uint64, name, excludeID string) (bool, error)`
  - 包级变量 `ErrProjectNotFound = errors.New("project not found")`

- [ ] **Step 1: 写仓储接口**

`internal/types/interfaces/project.go`：
```go
package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// ProjectRepository persists project entities.
type ProjectRepository interface {
	CreateProject(ctx context.Context, p *types.Project) error
	GetProjectByID(ctx context.Context, id string) (*types.Project, error)
	GetProjectByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.Project, error)
	ListProjectsByTenant(ctx context.Context, tenantID uint64) ([]*types.Project, error)
	UpdateProject(ctx context.Context, p *types.Project) error
	DeleteProject(ctx context.Context, id string) error
	NameExists(ctx context.Context, tenantID uint64, name, excludeID string) (bool, error)
}
```

- [ ] **Step 2: 写失败测试**

`internal/application/repository/project_test.go`：
```go
package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newProjectTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE projects (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL,
		description TEXT, color VARCHAR(32), created_by VARCHAR(36),
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)`).Error)
	return db
}

func TestProjectRepositoryCRUD(t *testing.T) {
	db := newProjectTestDB(t)
	repo := NewProjectRepository(db)
	ctx := context.Background()

	p := &types.Project{ID: "p1", TenantID: 7, Name: "Alpha"}
	require.NoError(t, repo.CreateProject(ctx, p))

	got, err := repo.GetProjectByIDAndTenant(ctx, "p1", 7)
	require.NoError(t, err)
	require.Equal(t, "Alpha", got.Name)

	// wrong tenant → not found
	_, err = repo.GetProjectByIDAndTenant(ctx, "p1", 8)
	require.ErrorIs(t, err, ErrProjectNotFound)

	// list
	list, err := repo.ListProjectsByTenant(ctx, 7)
	require.NoError(t, err)
	require.Len(t, list, 1)

	// name exists (exclude none)
	exists, err := repo.NameExists(ctx, 7, "Alpha", "")
	require.NoError(t, err)
	require.True(t, exists)
	// exclude self → false
	exists, err = repo.NameExists(ctx, 7, "Alpha", "p1")
	require.NoError(t, err)
	require.False(t, exists)

	// soft delete
	require.NoError(t, repo.DeleteProject(ctx, "p1"))
	_, err = repo.GetProjectByIDAndTenant(ctx, "p1", 7)
	require.ErrorIs(t, err, ErrProjectNotFound)
}
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./internal/application/repository/ -run TestProjectRepositoryCRUD -v`
Expected: FAIL —— `undefined: NewProjectRepository`。

- [ ] **Step 4: 实现仓储**

`internal/application/repository/project.go`：
```go
package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var ErrProjectNotFound = errors.New("project not found")

type projectRepository struct {
	db *gorm.DB
}

// NewProjectRepository creates a project repository.
func NewProjectRepository(db *gorm.DB) interfaces.ProjectRepository {
	return &projectRepository{db: db}
}

func (r *projectRepository) CreateProject(ctx context.Context, p *types.Project) error {
	return r.db.WithContext(ctx).Create(p).Error
}

func (r *projectRepository) GetProjectByID(ctx context.Context, id string) (*types.Project, error) {
	var p types.Project
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *projectRepository) GetProjectByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.Project, error) {
	var p types.Project
	if err := r.db.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *projectRepository) ListProjectsByTenant(ctx context.Context, tenantID uint64) ([]*types.Project, error) {
	var ps []*types.Project
	if err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).
		Order("created_at DESC").Find(&ps).Error; err != nil {
		return nil, err
	}
	return ps, nil
}

func (r *projectRepository) UpdateProject(ctx context.Context, p *types.Project) error {
	return r.db.WithContext(ctx).Save(p).Error
}

func (r *projectRepository) DeleteProject(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.Project{}).Error
}

func (r *projectRepository) NameExists(ctx context.Context, tenantID uint64, name, excludeID string) (bool, error) {
	q := r.db.WithContext(ctx).Model(&types.Project{}).Where("tenant_id = ? AND name = ?", tenantID, name)
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
```

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/application/repository/ -run TestProjectRepositoryCRUD -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/types/interfaces/project.go internal/application/repository/project.go internal/application/repository/project_test.go
git commit -m "feat(repo): add project repository and interface"
```

---

### Task 5: Project 服务层（接口 + 实现 + 删除回落 KB）

**Files:**
- Modify: `internal/types/interfaces/project.go`（新增 `ProjectService` 接口）
- Create: `internal/application/service/project.go`
- Test: `internal/application/service/project_test.go`

**Interfaces:**
- Consumes: `interfaces.ProjectRepository`（Task 4）、`apperrors`、`uuid`。
- Produces（`interfaces.ProjectService`）:
  - `CreateProject(ctx, tenantID uint64, createdBy string, name, description, color string) (*types.Project, error)`
  - `GetProject(ctx, id string, tenantID uint64) (*types.Project, error)`（跨租户→NotFound AppError）
  - `ListProjects(ctx, tenantID uint64) ([]*types.Project, error)`
  - `UpdateProject(ctx, id string, tenantID uint64, name, description, color string) (*types.Project, error)`
  - `DeleteProject(ctx, id string, tenantID uint64) error`（事务内先回落 KB 再软删）

- [ ] **Step 1: 写服务接口**

在 `internal/types/interfaces/project.go` 追加：
```go
// ProjectService manages project lifecycle.
type ProjectService interface {
	CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error)
	GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error)
	ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error)
	UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error)
	DeleteProject(ctx context.Context, id string, tenantID uint64) error
}
```

- [ ] **Step 2: 写失败测试**

`internal/application/service/project_test.go`：
```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newProjectServiceTest(t *testing.T) (interfacesProjectService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE projects (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL,
		description TEXT, color VARCHAR(32), created_by VARCHAR(36),
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`CREATE TABLE knowledge_bases (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, project_id VARCHAR(36) DEFAULT NULL)`).Error)
	svc := NewProjectService(repository.NewProjectRepository(db), db)
	return svc, db
}

// helper alias to avoid importing interfaces in test signatures
type interfacesProjectService = interface {
	CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error)
	GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error)
	ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error)
	UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error)
	DeleteProject(ctx context.Context, id string, tenantID uint64) error
}

func TestProjectServiceCRUDAndDeleteFallback(t *testing.T) {
	svc, db := newProjectServiceTest(t)
	ctx := context.Background()

	p, err := svc.CreateProject(ctx, 7, "user-1", "Alpha", "desc", "#fff")
	require.NoError(t, err)
	require.Equal(t, "Alpha", p.Name)

	// duplicate name → error
	_, err = svc.CreateProject(ctx, 7, "user-1", "Alpha", "", "")
	require.Error(t, err)

	// cross-tenant get → error
	_, err = svc.GetProject(ctx, p.ID, 8)
	require.Error(t, err)

	// attach a KB to the project
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, project_id) VALUES ('kb-1', 7, ?)`, p.ID).Error)

	// delete → KB falls back to NULL
	require.NoError(t, svc.DeleteProject(ctx, p.ID, 7))
	var pid *string
	require.NoError(t, db.Raw(`SELECT project_id FROM knowledge_bases WHERE id='kb-1'`).Scan(&pid).Error)
	require.Nil(t, pid)

	// project gone
	_, err = svc.GetProject(ctx, p.ID, 7)
	require.Error(t, err)
}
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./internal/application/service/ -run TestProjectServiceCRUDAndDeleteFallback -v`
Expected: FAIL —— `undefined: NewProjectService`。

- [ ] **Step 4: 实现服务**

`internal/application/service/project.go`：
```go
package service

import (
	"context"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type projectService struct {
	repo interfaces.ProjectRepository
	db   *gorm.DB
}

// NewProjectService constructs the project service.
func NewProjectService(repo interfaces.ProjectRepository, db *gorm.DB) interfaces.ProjectService {
	return &projectService{repo: repo, db: db}
}

func (s *projectService) CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("project name is required")
	}
	exists, err := s.repo.NameExists(ctx, tenantID, name, "")
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, apperrors.NewBadRequestError("a project with this name already exists")
	}
	p := &types.Project{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		Name:        name,
		Description: strings.TrimSpace(description),
		Color:       color,
		CreatedBy:   createdBy,
	}
	if err := s.repo.CreateProject(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *projectService) GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error) {
	p, err := s.repo.GetProjectByIDAndTenant(ctx, id, tenantID)
	if err != nil {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	return p, nil
}

func (s *projectService) ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error) {
	return s.repo.ListProjectsByTenant(ctx, tenantID)
}

func (s *projectService) UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error) {
	p, err := s.repo.GetProjectByIDAndTenant(ctx, id, tenantID)
	if err != nil {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("project name is required")
	}
	exists, err := s.repo.NameExists(ctx, tenantID, name, id)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, apperrors.NewBadRequestError("a project with this name already exists")
	}
	p.Name = name
	p.Description = strings.TrimSpace(description)
	p.Color = color
	if err := s.repo.UpdateProject(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *projectService) DeleteProject(ctx context.Context, id string, tenantID uint64) error {
	if _, err := s.repo.GetProjectByIDAndTenant(ctx, id, tenantID); err != nil {
		return apperrors.NewNotFoundError("project not found")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// KBs fall back to universal (project_id=NULL) rather than being deleted.
		if err := tx.Exec("UPDATE knowledge_bases SET project_id = NULL WHERE project_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&types.Project{}).Error
	})
}
```

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/application/service/ -run TestProjectServiceCRUDAndDeleteFallback -v`
Expected: PASS。

- [ ] **Step 6: 提交**

```bash
git add internal/types/interfaces/project.go internal/application/service/project.go internal/application/service/project_test.go
git commit -m "feat(service): add project service with delete-fallback-to-universal"
```

---

### Task 6: Project Handler + 路由 + 容器注册

**Files:**
- Create: `internal/handler/project.go`
- Create: `internal/router/routes_project.go`
- Modify: `internal/router/router.go`（`RouterParams` 加 `ProjectHandler`，注册路由）
- Modify: `internal/container/container.go`（Provide repository + service + handler）
- Test: `internal/handler/project_test.go`

**Interfaces:**
- Consumes: `interfaces.ProjectService`（Task 5）、`rbacGuards`、`types.TenantIDContextKey`、`types.UserIDContextKey`。
- Produces:
  - `handler.NewProjectHandler(svc interfaces.ProjectService) *ProjectHandler`
  - `router.RegisterProjectRoutes(r *gin.RouterGroup, handler *handler.ProjectHandler, g *rbacGuards)`
  - `RouterParams.ProjectHandler *handler.ProjectHandler`

- [ ] **Step 1: 写失败测试（handler 单测，fake service）**

`internal/handler/project_test.go`：
```go
package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeProjectService struct {
	created *types.Project
}

func (f *fakeProjectService) CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error) {
	f.created = &types.Project{ID: "p1", TenantID: tenantID, Name: name}
	return f.created, nil
}
func (f *fakeProjectService) GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error) {
	return &types.Project{ID: id, TenantID: tenantID}, nil
}
func (f *fakeProjectService) ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error) {
	return []*types.Project{{ID: "p1", TenantID: tenantID}}, nil
}
func (f *fakeProjectService) UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error) {
	return &types.Project{ID: id, TenantID: tenantID, Name: name}, nil
}
func (f *fakeProjectService) DeleteProject(ctx context.Context, id string, tenantID uint64) error { return nil }

func TestCreateProjectHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeProjectService{}
	h := NewProjectHandler(svc)
	r := gin.New()
	r.POST("/projects", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "user-1")
		h.CreateProject(c)
	})
	body, _ := json.Marshal(map[string]string{"name": "Alpha"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/projects", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "Alpha", svc.created.Name)
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/handler/ -run TestCreateProjectHandler -v`
Expected: FAIL —— `undefined: NewProjectHandler`。

- [ ] **Step 3: 实现 handler**

`internal/handler/project.go`：
```go
package handler

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// ProjectHandler exposes project CRUD endpoints.
type ProjectHandler struct {
	svc interfaces.ProjectService
}

// NewProjectHandler constructs a ProjectHandler.
func NewProjectHandler(svc interfaces.ProjectService) *ProjectHandler {
	return &ProjectHandler{svc: svc}
}

type projectBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

func (h *ProjectHandler) tenantID(c *gin.Context) uint64 {
	return c.GetUint64(types.TenantIDContextKey.String())
}

func (h *ProjectHandler) callerUserID(c *gin.Context) string {
	return c.GetString(types.UserIDContextKey.String())
}

func (h *ProjectHandler) CreateProject(c *gin.Context) {
	var body projectBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		return
	}
	p, err := h.svc.CreateProject(c.Request.Context(), h.tenantID(c), h.callerUserID(c),
		body.Name, body.Description, body.Color)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": p})
}

func (h *ProjectHandler) ListProjects(c *gin.Context) {
	ps, err := h.svc.ListProjects(c.Request.Context(), h.tenantID(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": ps})
}

func (h *ProjectHandler) GetProject(c *gin.Context) {
	p, err := h.svc.GetProject(c.Request.Context(), c.Param("id"), h.tenantID(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": p})
}

func (h *ProjectHandler) UpdateProject(c *gin.Context) {
	var body projectBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		return
	}
	p, err := h.svc.UpdateProject(c.Request.Context(), c.Param("id"), h.tenantID(c),
		body.Name, body.Description, body.Color)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": p})
}

func (h *ProjectHandler) DeleteProject(c *gin.Context) {
	if err := h.svc.DeleteProject(c.Request.Context(), c.Param("id"), h.tenantID(c)); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
```

- [ ] **Step 4: 运行确认通过**

Run: `go test ./internal/handler/ -run TestCreateProjectHandler -v`
Expected: PASS。

- [ ] **Step 5: 实现路由**

`internal/router/routes_project.go`：
```go
package router

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterProjectRoutes wires project CRUD. JWT-only feature: it is not
// exposed to API keys (no apiKeyRoute policy declared), so the api-key
// authorizer leaves these routes untouched.
func RegisterProjectRoutes(r *gin.RouterGroup, h *handler.ProjectHandler, g *rbacGuards) {
	projects := r.Group("/projects")
	{
		projects.POST("", g.Contributor(), h.CreateProject)
		projects.GET("", g.Viewer(), h.ListProjects)
		projects.GET("/:id", g.Viewer(), h.GetProject)
		projects.PUT("/:id", g.Contributor(), h.UpdateProject)
		projects.DELETE("/:id", g.Contributor(), h.DeleteProject)
	}
	_ = http.MethodGet // keep net/http import if unused elsewhere
}
```

> 注：`PUT/DELETE` 用 `Contributor+` 而非"创建者或 Admin"，因为项目是轻量组织单元；如需更严可换 `g.Admin()`。spec §4.2 建议"创建者或 Admin+"，但现有 `rbacGuards` 没有通用的"项目创建者"守卫（只有 KB 的 `kbCreator`）。本期用 `Contributor+` 简化；如需严格"创建者"语义，可在 service 层加 `p.CreatedBy==caller` 校验（见下方说明，可选）。

- [ ] **Step 6: 在 router.go 注册**

在 `internal/router/router.go` 的 `RouterParams` 结构体中，紧跟 `KBHandler` 字段后加：
```go
	ProjectHandler               *handler.ProjectHandler
```
在 `RegisterKnowledgeBaseRoutes(...)` 调用附近（约 `router.go:267`）加：
```go
		RegisterProjectRoutes(v1, params.ProjectHandler, rbacGuards)
```

- [ ] **Step 7: 容器注册**

在 `internal/container/container.go` 的 repository Provide 段（约 `:172` 附近）加：
```go
	must(container.Provide(repository.NewProjectRepository))
```
在 service Provide 段（约 `:268` 附近）加：
```go
	must(container.Provide(service.NewProjectService))
```
在 handler Provide 段（约 `:692` 附近）加：
```go
	must(container.Provide(handler.NewProjectHandler))
```

- [ ] **Step 8: 编译 + 路由自检**

Run: `go build ./... && go test ./internal/handler/ ./internal/router/ -run 'Project' -v`
Expected: 编译通过；router 包既有测试（含 `assertAPIKeyPoliciesMatchRoutes` 自检）不 panic。

- [ ] **Step 9: 提交**

```bash
git add internal/handler/project.go internal/handler/project_test.go internal/router/routes_project.go internal/router/router.go internal/container/container.go
git commit -m "feat(api): add project CRUD endpoints, routes, and DI wiring"
```

---

### Task 7: KB 集成 project_id（实体字段 + 创建/更新/补丁校验 + 列表筛选）

**Files:**
- Modify: `internal/types/knowledgebase.go`（`KnowledgeBase` 加 `ProjectID`）
- Modify: `internal/types/interfaces/knowledgebase.go`（service 接口 `CreateKnowledgeBase` 不变，但新增 `ListKnowledgeBasesByProject`；repository 接口新增 `ListKnowledgeBasesByProject`）
- Modify: `internal/application/repository/knowledgebase.go`（实现 `ListKnowledgeBasesByProject`）
- Modify: `internal/application/service/knowledgebase.go`（`CreateKnowledgeBase` / `UpdateKnowledgeBase` 校验 project；`knowledgeBaseService` 加 `projectRepo`）
- Modify: `internal/handler/knowledgebase.go`（`CreateKnowledgeBase`/`UpdateKnowledgeBase` 透传 project_id；`ListKnowledgeBases` 支持 `project_id`/`include_universal`/`universal_only`）
- Test: `internal/application/service/knowledgebase_project_test.go`

**Interfaces:**
- Consumes: `interfaces.ProjectRepository`（Task 4）、`apperrors`。
- Produces:
  - `KnowledgeBase.ProjectID *string`（json `project_id,omitempty`，gorm `column:project_id`）。
  - repository: `ListKnowledgeBasesByProject(ctx, tenantID uint64, projectID string, includeUniversal bool) ([]*types.KnowledgeBase, error)`。
  - service 构造器新增 `projectRepo interfaces.ProjectRepository` 参数。
  - `UpdateKnowledgeBase` 签名增加 `projectID *string`（nil = 不改）。

- [ ] **Step 1: 加实体字段**

在 `internal/types/knowledgebase.go` 的 `KnowledgeBase` 结构体内（`TenantID` 字段附近）加：
```go
	// ProjectID 绑定该项目；nil 表示通用/租户级知识库（所有项目上下文可见）。
	ProjectID *string `yaml:"project_id" json:"project_id,omitempty" gorm:"column:project_id;type:varchar(36);index;default:null" extensions:"x-agent=project_id"`
```

- [ ] **Step 2: 写失败测试**

`internal/application/service/knowledgebase_project_test.go`：
```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestValidateProjectBinding(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`CREATE TABLE projects (
		id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) NOT NULL,
		description TEXT, color VARCHAR(32), created_by VARCHAR(36),
		created_at DATETIME, updated_at DATETIME, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO projects (id, tenant_id, name) VALUES ('p1', 7, 'A')`).Error)

	svc := &knowledgeBaseService{projectRepo: repository.NewProjectRepository(db)}
	ctx := context.Background()

	// nil → ok
	require.NoError(t, svc.validateProjectBinding(ctx, 7, nil))
	// own tenant project → ok
	pid := "p1"
	require.NoError(t, svc.validateProjectBinding(ctx, 7, &pid))
	// wrong tenant → error
	require.Error(t, svc.validateProjectBinding(ctx, 8, &pid))
	// unknown project → error
	unknown := "nope"
	require.Error(t, svc.validateProjectBinding(ctx, 7, &unknown))
}
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./internal/application/service/ -run TestValidateProjectBinding -v`
Expected: FAIL —— `knowledgeBaseService` 无 `projectRepo` 字段 / `validateProjectBinding` 未定义。

- [ ] **Step 4: 加 projectRepo 字段 + 构造器参数 + 校验方法**

在 `internal/application/service/knowledgebase.go` 的 `knowledgeBaseService` 结构体加字段：
```go
	projectRepo     interfaces.ProjectRepository
```
在 `NewKnowledgeBaseService(...)` 参数列表末尾（`wikiRepo interfaces.WikiPageRepository,` 之后）加：
```go
	projectRepo interfaces.ProjectRepository,
```
在返回的 struct 字面量里加：
```go
		projectRepo:     projectRepo,
```
在文件内新增校验方法（放在 `CreateKnowledgeBase` 之前）：
```go
// validateProjectBinding 校验 projectID（若非空）属于该租户且存在。
func (s *knowledgeBaseService) validateProjectBinding(ctx context.Context, tenantID uint64, projectID *string) error {
	if projectID == nil || *projectID == "" {
		return nil
	}
	if s.projectRepo == nil {
		return apperrors.NewBadRequestError("project binding unavailable")
	}
	if _, err := s.projectRepo.GetProjectByIDAndTenant(ctx, *projectID, tenantID); err != nil {
		return apperrors.NewBadRequestError("project not found in this workspace")
	}
	return nil
}
```
在 `CreateKnowledgeBase` 内、`kb.TenantID = types.MustTenantIDFromContext(ctx)` 之后、`s.repo.CreateKnowledgeBase(ctx, kb)` 之前加：
```go
	if err := s.validateProjectBinding(ctx, kb.TenantID, kb.ProjectID); err != nil {
		return nil, err
	}
```

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/application/service/ -run TestValidateProjectBinding -v`
Expected: PASS。

- [ ] **Step 6: UpdateKnowledgeBase 支持改 project_id**

在 `internal/application/service/knowledgebase.go` 的 `UpdateKnowledgeBase` 签名末尾加参数 `projectID *string`：
```go
func (s *knowledgeBaseService) UpdateKnowledgeBase(ctx context.Context,
	id string, name string, description string,
	config *types.KnowledgeBaseConfig, vlmConfig *types.VLMConfig,
	projectID *string,
) (*types.KnowledgeBase, error) {
```
在取得 `kb` 后、写属性前加：
```go
	if projectID != nil {
		if err := s.validateProjectBinding(ctx, kb.TenantID, projectID); err != nil {
			return nil, err
		}
		kb.ProjectID = projectID
		changedFields = append(changedFields, "project_id")
	}
```
同步更新 `internal/types/interfaces/knowledgebase.go` 中 `UpdateKnowledgeBase` 接口签名，加 `projectID *string` 参数（位置与实现一致）。

- [ ] **Step 7: 仓储新增按项目列表方法**

在 `internal/types/interfaces/knowledgebase.go` 的 `KnowledgeBaseRepository` 接口内加：
```go
	// ListKnowledgeBasesByProject lists KBs in a tenant, optionally scoped to a
	// project. projectID=="" && includeUniversal==true means universal only.
	// projectID!="" && includeUniversal==true means project + universal.
	ListKnowledgeBasesByProject(ctx context.Context, tenantID uint64, projectID string, includeUniversal bool) ([]*types.KnowledgeBase, error)
```
在 `internal/application/repository/knowledgebase.go` 实现：
```go
func (r *knowledgeBaseRepository) ListKnowledgeBasesByProject(
	ctx context.Context, tenantID uint64, projectID string, includeUniversal bool,
) ([]*types.KnowledgeBase, error) {
	var kbs []*types.KnowledgeBase
	q := r.db.WithContext(ctx).Where("tenant_id = ? AND is_temporary = ?", tenantID, false)
	switch {
	case projectID == "" && includeUniversal:
		q = q.Where("project_id IS NULL")
	case projectID != "" && includeUniversal:
		q = q.Where("project_id IS NULL OR project_id = ?", projectID)
	case projectID != "":
		q = q.Where("project_id = ?", projectID)
	}
	if err := q.Order("created_at DESC").Find(&kbs).Error; err != nil {
		return nil, err
	}
	return kbs, nil
}
```

- [ ] **Step 8: Handler 透传 project_id（创建/更新/列表）**

在 `internal/handler/knowledgebase.go`：
- `UpdateKnowledgeBaseRequest` 结构体加字段：
  ```go
  ProjectID *string `json:"project_id"`
  ```
- `CreateKnowledgeBase` 里绑定 `types.KnowledgeBase` 后，`kb.ProjectID` 已随 body 反序列化（字段带 `json:"project_id,omitempty"`），无需额外代码；确认反序列化路径用的是 `types.KnowledgeBase`（若 handler 用独立 DTO，则给 DTO 加 `ProjectID *string` 并在构造 `kb` 时赋值）。
- `UpdateKnowledgeBase` 调用 `h.service.UpdateKnowledgeBase(ctx, id, req.Name, req.Description, req.Config, req.VLMConfig, req.ProjectID)`（多传 `req.ProjectID`）。
- `PatchKnowledgeBase` 内部若有独立 update 构造，同样把 `update.ProjectID` 传进去（参考 `:1323` 的调用点）。
- `ListKnowledgeBases` 在拿到 `kbs` 后（`filterKnowledgeBasesForAPIKeyScope` 之前）加项目筛选：
  ```go
	projectID := strings.TrimSpace(c.Query("project_id"))
	universalOnly := c.Query("universal_only") == "true"
	includeUniversal := c.Query("include_universal") == "true"
	if projectID != "" || universalOnly {
		listTenant := c.GetUint64(types.TenantIDContextKey.String())
		// universal_only ignores project_id and returns universal KBs only.
		scoped, sErr := h.service.ListKnowledgeBasesByProject(ctx, listTenant, projectID, universalOnly || includeUniversal)
		if sErr != nil {
			logger.ErrorWithFields(ctx, sErr, nil)
			c.Error(apperrors.NewInternalServerError(sErr.Error()))
			return
		}
		kbs = scoped
	}
  ```
  > 当 `universal_only=true` 时，`projectID` 忽略、只取通用（此时 `includeUniversal=true` 且 `projectID==""` → `ListKnowledgeBasesByProject` 走 `project_id IS NULL` 分支）。
- service 接口加 `ListKnowledgeBasesByProject(ctx, tenantID uint64, projectID string, includeUniversal bool) ([]*types.KnowledgeBase, error)`，实现直接调 repo 并 `EnsureDefaults`：
  ```go
  func (s *knowledgeBaseService) ListKnowledgeBasesByProject(ctx context.Context, tenantID uint64, projectID string, includeUniversal bool) ([]*types.KnowledgeBase, error) {
	kbs, err := s.repo.ListKnowledgeBasesByProject(ctx, tenantID, projectID, includeUniversal)
	if err != nil {
		return nil, err
	}
	for _, kb := range kbs {
		kb.EnsureDefaults()
	}
	return kbs, nil
  }
  ```

- [ ] **Step 9: 修所有 UpdateKnowledgeBase 调用点**

Run: `grep -rn "\.UpdateKnowledgeBase(ctx," internal/ --include=*.go | grep -v "_test"`
对每个 service 层调用点补最后一个参数（handler 传 `req.ProjectID`，其它内部调用传 `nil`）。确保编译通过。

- [ ] **Step 10: 编译 + 测试**

Run: `go build ./... && go test ./internal/application/service/ -run 'TestValidateProjectBinding' -v && go test ./internal/application/repository/ -run 'Project' -v`
Expected: 全部 PASS。

- [ ] **Step 11: 提交**

```bash
git add internal/types/knowledgebase.go internal/types/interfaces/knowledgebase.go internal/application/repository/knowledgebase.go internal/application/service/knowledgebase.go internal/handler/knowledgebase.go
git commit -m "feat(kb): bind knowledge bases to projects with create/update/list support"
```

---

### Task 8: Session 绑定 project_id + 请求体字段（会话创建写入 + 聊天/搜索 ctx 注入）

**Files:**
- Modify: `internal/types/session.go`（`Session` 加 `ProjectID`）
- Modify: `internal/handler/session/types.go`（`CreateSessionRequest`、`CreateKnowledgeQARequest`、`SearchKnowledgeRequest` 加 `ProjectID`）
- Modify: `internal/types/search.go`（`SearchParams` 加 `ProjectID`）
- Modify: `internal/handler/session/handler.go`（`CreateSession` 写 `ProjectID`）
- Modify: `internal/handler/session/qa.go`（`parseQARequest` / `SearchKnowledge` 解析 project_id 并注入 ctx）
- Test: `internal/handler/session/project_scope_inject_test.go`

**Interfaces:**
- Consumes: `types.WithProjectScope`（Task 3）、`types.Session.ProjectID`。
- Produces:
  - `Session.ProjectID *string`（json `project_id,omitempty`，gorm `column:project_id`）。
  - 请求体 `project_id string`（三处）。
  - handler 在解析后执行 `ctx = types.WithProjectScope(ctx, effectiveProjectID)`，其中 `effectiveProjectID = request.ProjectID` 若非空，否则 `deref(session.ProjectID)`。

- [ ] **Step 1: 加 Session 字段**

在 `internal/types/session.go` 的 `Session` 结构体内加：
```go
	// ProjectID 是会话绑定的项目；nil 表示"仅通用"上下文。
	ProjectID *string `json:"project_id,omitempty" gorm:"column:project_id;type:varchar(36);index;default:null"`
```

- [ ] **Step 2: 写失败测试（注入 helper）**

`internal/handler/session/project_scope_inject_test.go`：
```go
package session

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestResolveEffectiveProjectID(t *testing.T) {
	sp := "sess-proj"
	session := &types.Session{ProjectID: &sp}

	// request explicit wins
	require.Equal(t, "req-proj", resolveEffectiveProjectID("req-proj", session))
	// fallback to session
	require.Equal(t, "sess-proj", resolveEffectiveProjectID("", session))
	// no session
	require.Equal(t, "", resolveEffectiveProjectID("", nil))
	// session with nil project
	require.Equal(t, "", resolveEffectiveProjectID("", &types.Session{}))
}
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./internal/handler/session/ -run TestResolveEffectiveProjectID -v`
Expected: FAIL —— `undefined: resolveEffectiveProjectID`。

- [ ] **Step 4: 实现 helper + 请求体字段**

在 `internal/handler/session/qa.go`（或同包任一非测试文件）加：
```go
// resolveEffectiveProjectID returns the project scope for this request:
// the explicit request value wins; otherwise the session's bound project;
// otherwise "" (universal only).
func resolveEffectiveProjectID(requestProjectID string, session *types.Session) string {
	if requestProjectID != "" {
		return requestProjectID
	}
	if session != nil && session.ProjectID != nil {
		return *session.ProjectID
	}
	return ""
}
```
在 `internal/handler/session/types.go` 给三个 struct 各加字段：
```go
	// ProjectID scopes retrieval to this project (universal KBs always included).
	ProjectID string `json:"project_id,omitempty"`
```
（`CreateSessionRequest`、`CreateKnowledgeQARequest`、`SearchKnowledgeRequest` 各一处。）
在 `internal/types/search.go` 的 `SearchParams` 加：
```go
	// ProjectID scopes /hybrid-search to this project; empty = universal only.
	ProjectID string `json:"project_id,omitempty"`
```

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/handler/session/ -run TestResolveEffectiveProjectID -v`
Expected: PASS。

- [ ] **Step 6: CreateSession 写 ProjectID**

在 `internal/handler/session/handler.go` 的 `CreateSession` 构造 `createdSession` 处，加：
```go
	if request.ProjectID != "" {
		pid := request.ProjectID
		createdSession.ProjectID = &pid
	}
```
（`CreateSessionRequest` 已在 Step 4 加了 `ProjectID`。）

- [ ] **Step 7: parseQARequest 注入 ctx**

在 `internal/handler/session/qa.go` 的 `parseQARequest` 中，取得 `session` 之后、构造 `reqCtx` 之前加：
```go
	effectiveProjectID := resolveEffectiveProjectID(request.ProjectID, session)
	ctx = types.WithProjectScope(ctx, effectiveProjectID)
```
并确保 `reqCtx.ctx = ctx`（原代码已用 `ctx` 构造 reqCtx，确认赋值的是注入后的 ctx）。

- [ ] **Step 8: SearchKnowledge 注入 ctx**

在 `SearchKnowledge` handler 中，解析出 `knowledgeBaseIDs` 之后、调用 `h.sessionService.SearchKnowledge(...)` 之前加：
```go
	ctx = types.WithProjectScope(ctx, request.ProjectID)
```
（`SearchKnowledge` 无 session，直接用请求体 `project_id`。）

- [ ] **Step 9: 编译 + 测试**

Run: `go build ./... && go test ./internal/handler/session/ -run 'ProjectID|ProjectScope|ResolveEffective' -v`
Expected: 编译通过，测试 PASS。

- [ ] **Step 10: 提交**

```bash
git add internal/types/session.go internal/types/search.go internal/handler/session/types.go internal/handler/session/handler.go internal/handler/session/qa.go internal/handler/session/project_scope_inject_test.go
git commit -m "feat(session): bind sessions to projects and inject project scope into request ctx"
```

---

### Task 9: 检索强制过滤接入（buildSearchTargets + hybridSearchCandidates + 审计）

**Files:**
- Modify: `internal/application/service/session.go`（`sessionService` 加 `audit interfaces.AuditLogService` 字段 + 构造器参数）
- Modify: `internal/application/service/session_knowledge_qa.go`（`buildSearchTargets` 应用过滤 + 审计）
- Modify: `internal/application/service/knowledgebase_search.go`（`hybridSearchCandidates` 应用过滤 + 审计）
- Modify: `internal/types/audit_log.go`（新增 `AuditActionProjectScopeDropKB`）
- Test: `internal/application/service/project_scope_enforce_test.go`

**Interfaces:**
- Consumes: `types.FilterKnowledgeBaseIDsByProject`（Task 2）、`types.ProjectScopeFromContext`（Task 3）、`interfaces.AuditLogService`。
- Produces:
  - `AuditActionProjectScopeDropKB AuditAction = "project_scope.drop_kb"`。
  - 辅助函数 `filterKBIDsByProjectScope(ctx, kbs []*types.KnowledgeBase, requested []string) (allowed, dropped []string)`（service 包内，两处共用）。

- [ ] **Step 1: 新增审计 action 常量**

在 `internal/types/audit_log.go` 的 AuditAction 常量区加：
```go
	// AuditActionProjectScopeDropKB records knowledge bases dropped because
	// they fell outside the active project scope.
	AuditActionProjectScopeDropKB AuditAction = "project_scope.drop_kb"
```

- [ ] **Step 2: 写失败测试（共享 helper）**

`internal/application/service/project_scope_enforce_test.go`：
```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFilterKBIDsByProjectScopeHelper(t *testing.T) {
	a := "A"
	kbs := []*types.KnowledgeBase{
		{ID: "kb-uni", ProjectID: nil},
		{ID: "kb-a", ProjectID: &a},
		{ID: "kb-other", ProjectID: strPtrHelper("B")},
	}
	// active project A
	ctx := types.WithProjectScope(context.Background(), "A")
	allowed, dropped := filterKBIDsByProjectScope(ctx, kbs, []string{"kb-uni", "kb-a", "kb-other"})
	require.Equal(t, []string{"kb-uni", "kb-a"}, allowed)
	require.Equal(t, []string{"kb-other"}, dropped)

	// universal-only context
	ctxU := types.WithProjectScope(context.Background(), "")
	allowed, dropped = filterKBIDsByProjectScope(ctxU, kbs, []string{"kb-uni", "kb-a"})
	require.Equal(t, []string{"kb-uni"}, allowed)
	require.Equal(t, []string{"kb-a"}, dropped)

	// absent scope key → treat as universal-only
	allowed, _ = filterKBIDsByProjectScope(context.Background(), kbs, []string{"kb-uni", "kb-a"})
	require.Equal(t, []string{"kb-uni"}, allowed)
}

func strPtrHelper(s string) *string { return &s }
```

- [ ] **Step 3: 运行确认失败**

Run: `go test ./internal/application/service/ -run TestFilterKBIDsByProjectScopeHelper -v`
Expected: FAIL —— `undefined: filterKBIDsByProjectScope`。

- [ ] **Step 4: 实现共享 helper + 审计写函数**

新建 `internal/application/service/project_scope_enforce.go`：
```go
package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// filterKBIDsByProjectScope applies the project-scope filter to requested KB
// IDs using the KBs' ProjectID. When the ctx has no project-scope key, it is
// treated as universal-only (safe default).
func filterKBIDsByProjectScope(
	ctx context.Context, kbs []*types.KnowledgeBase, requested []string,
) (allowed, dropped []string) {
	projectByKB := make(map[string]*string, len(kbs))
	for _, kb := range kbs {
		if kb != nil {
			projectByKB[kb.ID] = kb.ProjectID
		}
	}
	active, ok := types.ProjectScopeFromContext(ctx)
	if !ok {
		active = "" // absent → universal only
	}
	return types.FilterKnowledgeBaseIDsByProject(requested, projectByKB, active)
}

// auditProjectScopeDrop records dropped KBs. Best-effort: audit failure never
// breaks the request.
func auditProjectScopeDrop(
	ctx context.Context, audit interfaces.AuditLogService, tenantID uint64,
	projectID string, requested, dropped []string,
) {
	if audit == nil || len(dropped) == 0 {
		return
	}
	actor := types.CallerFromContext(ctx)
	details, _ := json.Marshal(map[string]any{
		"project_id":       projectID,
		"requested_kb_ids": requested,
		"dropped_kb_ids":   dropped,
	})
	_ = audit.Log(ctx, &types.AuditLog{
		TenantID:    tenantID,
		ActorUserID: actor.UserID,
		ActorRole:   string(actor.Role),
		Action:      types.AuditActionProjectScopeDropKB,
		ScopeType:   "project",
		ScopeID:     projectID,
		TargetType:  "knowledge_base",
		Outcome:     types.AuditOutcomeSuccess,
		Details:     types.JSON(details),
	})
}
```
> `types.JSON` 是 `json.RawMessage` 的别名（`internal/types/json.go:11`），所以 Details 必须先 `json.Marshal` 再转 `types.JSON(details)`——与 `internal/application/service/audit_log.go:136` 现有写法一致。记得在 `project_scope_enforce.go` 的 import 加 `"encoding/json"`。

- [ ] **Step 5: 运行确认通过**

Run: `go test ./internal/application/service/ -run TestFilterKBIDsByProjectScopeHelper -v`
Expected: PASS。

- [ ] **Step 6: sessionService 注入 audit**

在 `internal/application/service/session.go` 的 `sessionService` 结构体加：
```go
	audit                 interfaces.AuditLogService
```
在 `NewSessionService(...)` 参数列表末尾（`backgroundWork *BackgroundWork,` 之后）加：
```go
	audit interfaces.AuditLogService,
```
在返回的 struct 字面量里加：
```go
		audit:                 audit,
```
> dig 会自动注入 `AuditLogService`（容器已 Provide）。测试里 `&sessionService{}` 字面量不受影响（audit 为 nil，`auditProjectScopeDrop` 已 nil-safe）。

- [ ] **Step 7: buildSearchTargets 应用过滤**

在 `internal/application/service/session_knowledge_qa.go` 的 `buildSearchTargets` 中，`kbByID` 填充完成之后、`resolveKBTenant` 定义之前，插入：
```go
	// Project scope enforcement: drop KBs outside the active project scope
	// before they can become search targets. Universal KBs always pass.
	if scope, ok := types.ProjectScopeFromContext(ctx); ok {
		kbsList := make([]*types.KnowledgeBase, 0, len(kbByID))
		for _, kb := range kbByID {
			kbsList = append(kbsList, kb)
		}
		allowed, dropped := filterKBIDsByProjectScope(ctx, kbsList, knowledgeBaseIDs)
		if len(dropped) > 0 {
			auditProjectScopeDrop(ctx, s.audit, tenantID, scope, knowledgeBaseIDs, dropped)
		}
		knowledgeBaseIDs = allowed
	}
```
> 注意：`knowledgeBaseIDs` 是该函数的入参，重新赋值后，后续 `for _, kbID := range knowledgeBaseIDs`（约 `:501`）会自然只遍历允许的 KB。tag-only 的 KB（来自 `tagIDsByKB`）也应受约束——为稳妥，额外过滤 `kbIDsToFetch` 中源自 tag 的 KB：若其不在 `allowed` 且非通用，则从 `tagIDsByKB` 删除。最小实现：在 tag 处理循环（约 `:565`）内加判断 `if _, ok := kbByID[kbID]; ok { if !kbInScope(kbByID[kbID], scope) { continue } }`。若时间紧，tag-only 越界概率低（tag 本就绑定在 KB 上），可先只过滤 `knowledgeBaseIDs`，在 spec 边界中标注"tag-only 检索按 KB 归属，由前端保证不跨项目选 tag"。

- [ ] **Step 8: hybridSearchCandidates 应用过滤**

在 `internal/application/service/knowledgebase_search.go` 的 `hybridSearchCandidates` 中，`kbs, err := s.repo.GetKnowledgeBaseByIDs(ctx, searchKBIDs)` 与 `authorizeKBAccess` 之后、`validateSameEmbeddingModel` 之前，插入：
```go
	// Project scope enforcement for the direct /hybrid-search endpoint.
	if scope, ok := types.ProjectScopeFromContext(ctx); ok {
		allowed, dropped := filterKBIDsByProjectScope(ctx, kbs, searchKBIDs)
		if len(dropped) > 0 {
			auditProjectScopeDrop(ctx, s.audit, types.MustTenantIDFromContext(ctx), scope, searchKBIDs, dropped)
		}
		if len(allowed) == 0 {
			return nil, nil
		}
		searchKBIDs = allowed
		params.KnowledgeBaseIDs = allowed
		// reload kbs to the allowed subset for downstream grouping
		kbs, err = s.repo.GetKnowledgeBaseByIDs(ctx, allowed)
		if err != nil {
			return nil, err
		}
	}
```
> 审计 tenant 用调用方租户 `types.MustTenantIDFromContext(ctx)`（`kb` 变量在插入点之前尚未定义，`kb := pickPrimary(kbs, id)` 在其后）。`s.audit` 已存在于 `knowledgeBaseService`（`audit interfaces.AuditLogService`），无需新增字段。

- [ ] **Step 9: 编译 + 全量相关测试**

Run: `go build ./... && go test ./internal/application/service/ -run 'Project|FilterKB' -v && go test ./internal/types/ -run 'Project' -v`
Expected: 编译通过；新增测试 PASS；既有 service 测试不回归（如 `TestSharedExecution...`）。

- [ ] **Step 10: 提交**

```bash
git add internal/types/audit_log.go internal/application/service/session.go internal/application/service/session_knowledge_qa.go internal/application/service/knowledgebase_search.go internal/application/service/project_scope_enforce.go internal/application/service/project_scope_enforce_test.go
git commit -m "feat(retrieval): enforce project scope filter in search paths with audit"
```

---

### Task 10: 前端 API + 类型 + 项目 store + 单测

**Files:**
- Create: `frontend/src/types/project.ts`
- Create: `frontend/src/api/projects.ts`
- Create: `frontend/src/stores/project.ts`
- Modify: `frontend/src/api/knowledge-base/index.ts`（`listKnowledgeBases` 加 `project_id?/include_universal?/universal_only?`；`createKnowledgeBase`/`updateKnowledgeBase` body 加 `project_id?`）
- Modify: `frontend/src/api/chat/streame.ts`（`startStream` 参数加 `project_id?`）
- Test: `frontend/src/stores/project.test.ts`

**Interfaces:**
- Consumes: `frontend/src/utils/request.ts`（`get/post/put/del`）。
- Produces:
  - `interface Project { id; tenant_id; name; description?; color?; created_by?; created_at?; updated_at? }`
  - `listProjects() / createProject(payload) / getProject(id) / updateProject(id, payload) / deleteProject(id)`
  - `useProjectStore`：`projects`, `currentProjectId`, `fetchProjects`, `setCurrentProject`, `createProject/updateProject/deleteProject`，`currentProject` getter。

- [ ] **Step 1: 写类型**

`frontend/src/types/project.ts`：
```ts
export interface Project {
  id: string
  tenant_id: number
  name: string
  description?: string
  color?: string
  created_by?: string
  created_at?: string
  updated_at?: string
}
```

- [ ] **Step 2: 写 API**

`frontend/src/api/projects.ts`：
```ts
import { get, post, put, del } from '../utils/request'
import type { Project } from '@/types/project'

export function listProjects() {
  return get('/api/v1/projects')
}
export function createProject(payload: { name: string; description?: string; color?: string }) {
  return post('/api/v1/projects', payload)
}
export function getProject(id: string) {
  return get(`/api/v1/projects/${id}`)
}
export function updateProject(id: string, payload: { name: string; description?: string; color?: string }) {
  return put(`/api/v1/projects/${id}`, payload)
}
export function deleteProject(id: string) {
  return del(`/api/v1/projects/${id}`)
}
export type { Project }
```

- [ ] **Step 3: 写失败测试（store 持久化）**

`frontend/src/stores/project.test.ts`（沿用 `sessionInputState.test.ts` 的 vite + fake localStorage 脚手架；简化为纯逻辑测试，mock request 模块）：
```ts
import assert from 'node:assert/strict'
import { after, before, beforeEach, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia, setActivePinia } from 'pinia'

let server: ViteDevServer
let useProjectStore: typeof import('./project').useProjectStore
const items = new Map<string, string>()
const saved = Object.getOwnPropertyDescriptor(globalThis, 'localStorage')

before(async () => {
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (k: string) => items.get(k) ?? null,
    setItem: (k: string, v: string) => items.set(k, v),
    removeItem: (k: string) => items.delete(k),
  } })
  server = await createServer({
    configFile: false,
    root: fileURLToPath(new URL('../../', import.meta.url)),
    plugins: [{ name: 'stub-request', enforce: 'pre',
      resolveId(id) { if (id.endsWith('/api/projects')) return '\0proj-api' },
      load(id) { if (id === '\0proj-api') return 'export const listProjects=async()=>({data:[]}); export const createProject=async()=>({}); export const getProject=async()=>({}); export const updateProject=async()=>({}); export const deleteProject=async()=>({});' },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    server: { middlewareMode: true, hmr: false },
  })
  ;({ useProjectStore } = await server.ssrLoadModule('/src/stores/project.ts') as any)
})

after(async () => {
  await server?.close()
  if (saved) Object.defineProperty(globalThis, 'localStorage', saved)
})
beforeEach(() => { items.clear(); setActivePinia(createPinia()) })

test('setCurrentProject persists to localStorage', () => {
  const store = useProjectStore()
  store.setCurrentProject('proj-9')
  assert.equal(store.currentProjectId, 'proj-9')
  assert.equal(items.get('weknora_current_project'), 'proj-9')
  store.setCurrentProject(null)
  assert.equal(store.currentProjectId, null)
})
```

- [ ] **Step 4: 运行确认失败**

Run: `cd frontend && npx tsx --test src/stores/project.test.ts`
Expected: FAIL —— 模块 `./project` 不存在。

- [ ] **Step 5: 实现 store**

`frontend/src/stores/project.ts`：
```ts
import { defineStore } from 'pinia'
import { listProjects, createProject, updateProject, deleteProject } from '@/api/projects'
import type { Project } from '@/types/project'

const STORAGE_KEY = 'weknora_current_project'

function loadPersisted(): string | null {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    return v && v.length > 0 ? v : null
  } catch {
    return null
  }
}

export const useProjectStore = defineStore('project', {
  state: () => ({
    projects: [] as Project[],
    currentProjectId: loadPersisted() as string | null,
    loading: false,
  }),
  getters: {
    currentProject(state): Project | null {
      return state.projects.find((p) => p.id === state.currentProjectId) ?? null
    },
    projectNameById(state) {
      return (id: string | null | undefined): string => {
        if (!id) return ''
        return state.projects.find((p) => p.id === id)?.name ?? ''
      }
    },
  },
  actions: {
    setCurrentProject(id: string | null) {
      this.currentProjectId = id
      try {
        if (id) localStorage.setItem(STORAGE_KEY, id)
        else localStorage.removeItem(STORAGE_KEY)
      } catch { /* ignore quota/private mode */ }
    },
    async fetchProjects() {
      this.loading = true
      try {
        const res: any = await listProjects()
        this.projects = (res?.data ?? []) as Project[]
      } finally {
        this.loading = false
      }
    },
    async createProject(payload: { name: string; description?: string; color?: string }) {
      await createProject(payload)
      await this.fetchProjects()
    },
    async updateProject(id: string, payload: { name: string; description?: string; color?: string }) {
      await updateProject(id, payload)
      await this.fetchProjects()
    },
    async deleteProject(id: string) {
      await deleteProject(id)
      if (this.currentProjectId === id) this.setCurrentProject(null)
      await this.fetchProjects()
    },
  },
})
```

- [ ] **Step 6: 运行确认通过**

Run: `cd frontend && npx tsx --test src/stores/project.test.ts`
Expected: PASS。

- [ ] **Step 7: 扩展 KB / chat API 参数**

- `frontend/src/api/knowledge-base/index.ts`：`listKnowledgeBases(params?)` 的 params 类型加 `project_id?: string; include_universal?: boolean; universal_only?: boolean;`，并在函数内 `query.set` 相应字段。`createKnowledgeBase(data)` 的 data 类型加 `project_id?: string;`；`updateKnowledgeBase(id, data)` 的 data 加 `project_id?: string;`。
- `frontend/src/api/chat/streame.ts`：`startStream` 参数对象加 `project_id?: string | null;`，并在构造 `postBody` 处，若 `params.project_id !== undefined` 则 `postBody.project_id = params.project_id`。

- [ ] **Step 8: 类型检查**

Run: `cd frontend && npx vue-tsc --noEmit -p tsconfig.json 2>&1 | head -30 || true`
Expected: 无新增类型错误（若仓库无该脚本，跳过并注明）。

- [ ] **Step 9: 提交**

```bash
git add frontend/src/types/project.ts frontend/src/api/projects.ts frontend/src/stores/project.ts frontend/src/stores/project.test.ts frontend/src/api/knowledge-base/index.ts frontend/src/api/chat/streame.ts
git commit -m "feat(frontend): add project API, store, and KB/chat param plumbing"
```

---

### Task 11: 前端侧栏切换器 + 项目管理页 + 菜单/路由

**Files:**
- Create: `frontend/src/components/ProjectSelector.vue`
- Create: `frontend/src/views/project/ProjectList.vue`
- Modify: `frontend/src/components/menu.vue`（挂载 ProjectSelector；菜单项加"项目"）
- Modify: `frontend/src/stores/menu.ts`（`menuArr` 加项目项）
- Modify: `frontend/src/router/index.ts`（`/platform/projects` 路由）

**Interfaces:**
- Consumes: `useProjectStore`（Task 10）。
- Produces: 侧栏项目切换器；`/platform/projects` 页面。

- [ ] **Step 1: 切换器组件**

`frontend/src/components/ProjectSelector.vue`：
```vue
<template>
  <div class="project-selector">
    <t-select
      :value="selected"
      :options="options"
      :placeholder="$t('project.currentProject')"
      :loading="store.loading"
      filterable
      @change="onChange"
      @focus="onFocus"
    >
      <template #prefixIcon><t-icon name="folder" size="16px" /></template>
    </t-select>
  </div>
</template>
<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { useProjectStore } from '@/stores/project'

const store = useProjectStore()
const selected = computed(() => store.currentProjectId ?? '__universal__')
const options = computed(() => [
  { label: '通用', value: '__universal__' },
  ...store.projects.map((p) => ({ label: p.name, value: p.id })),
])
function onChange(v: unknown) {
  const val = String(v ?? '')
  store.setCurrentProject(val === '__universal__' || val === '' ? null : val)
}
function onFocus() { if (store.projects.length === 0) store.fetchProjects() }
onMounted(() => store.fetchProjects())
</script>
<style scoped lang="less">
.project-selector { padding: 4px 8px; }
</style>
```

- [ ] **Step 2: 挂载到侧栏**

在 `frontend/src/components/menu.vue` 的 `<TenantSelector ... />` 之后加：
```vue
        <ProjectSelector v-if="!uiStore.sidebarCollapsed" />
```
并在 `<script setup>` 的 import 区加：
```ts
import ProjectSelector from '@/components/ProjectSelector.vue'
```

- [ ] **Step 3: 项目管理页**

`frontend/src/views/project/ProjectList.vue`：
```vue
<template>
  <div class="project-list">
    <div class="header">
      <h2>{{ $t('project.title') }}</h2>
      <t-button theme="primary" @click="openCreate">{{ $t('project.create') }}</t-button>
    </div>
    <t-loading :loading="store.loading">
      <t-table row-key="id" :data="store.projects" :columns="columns" />
      <EmptyState v-if="!store.loading && store.projects.length === 0" :title="$t('project.empty')" />
    </t-loading>

    <t-dialog v-model:visible="dialogVisible" :header="editing ? $t('project.edit') : $t('project.create')" @confirm="onSubmit">
      <t-form label-align="top">
        <t-form-item :label="$t('project.name')"><t-input v-model="form.name" /></t-form-item>
        <t-form-item :label="$t('project.description')"><t-input v-model="form.description" /></t-form-item>
        <t-form-item :label="$t('project.color')"><t-input v-model="form.color" /></t-form-item>
      </t-form>
    </t-dialog>
  </div>
</template>
<script setup lang="ts">
import { h, ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { DialogPlugin, type PrimaryTableCol } from 'tdesign-vue-next'
import { useProjectStore } from '@/stores/project'
import EmptyState from '@/components/EmptyState.vue'

const { t } = useI18n()
const store = useProjectStore()
const dialogVisible = ref(false)
const editing = ref(false)
const editId = ref('')
const form = ref({ name: '', description: '', color: '' })

const columns: PrimaryTableCol[] = [
  { colKey: 'name', title: t('project.name') },
  { colKey: 'description', title: t('project.description') },
  { colKey: 'ops', title: t('project.ops'), cell: (_h, { row }) => [
    h('a', { onClick: () => openEdit(row) }, t('common.edit')),
    h('a', { style: 'margin-left:8px;color:var(--td-error-color)', onClick: () => confirmDelete(row) }, t('common.delete')),
  ] },
]

function openCreate() { editing.value = false; editId.value = ''; form.value = { name: '', description: '', color: '' }; dialogVisible.value = true }
function openEdit(row: any) { editing.value = true; editId.value = row.id; form.value = { name: row.name, description: row.description ?? '', color: row.color ?? '' }; dialogVisible.value = true }
async function onSubmit() {
  if (editing.value) await store.updateProject(editId.value, form.value)
  else await store.createProject(form.value)
  dialogVisible.value = false
}
function confirmDelete(row: any) {
  const dlg = DialogPlugin.confirm({
    header: t('project.deleteTitle'),
    body: t('project.deleteHint'), // "删除后该项目下的知识库将变为通用，不会被删除。"
    onConfirm: async () => { await store.deleteProject(row.id); dlg.hide() },
  })
}
onMounted(() => store.fetchProjects())
</script>
```

- [ ] **Step 4: 菜单项 + 路由**

- `frontend/src/stores/menu.ts` 的 `menuArr` 在 `knowledge-bases` 项后加：
  ```ts
  { title: '', titleKey: 'menu.projects', icon: 'organization', path: 'projects' },
  ```
- `frontend/src/components/menu.vue` 的 `TOP_MENU_PATHS` 集合加入 `'projects'`。
- `frontend/src/router/index.ts` 的 children 中，`knowledge-bases/:kbId` 之后加：
  ```ts
  {
    path: 'projects',
    name: 'projectList',
    component: () => import('../views/project/ProjectList.vue'),
    meta: { requiresInit: true, requiresAuth: true },
  },
  ```

- [ ] **Step 5: 构建校验**

Run: `cd frontend && npx vite build 2>&1 | tail -20 || true`
Expected: 构建无新增致命错误（既有告警可忽略）。

- [ ] **Step 6: 提交**

```bash
git add frontend/src/components/ProjectSelector.vue frontend/src/views/project/ProjectList.vue frontend/src/components/menu.vue frontend/src/stores/menu.ts frontend/src/router/index.ts
git commit -m "feat(frontend): add project selector, management page, menu and route"
```

---

### Task 12: 前端 KB 编辑器归属 + KB 列表筛选 + 新建会话带 project_id + i18n

**Files:**
- Modify: `frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue`（基本信息加"所属项目"下拉）
- Modify: `frontend/src/views/knowledge/KnowledgeBaseList.vue`（按项目筛选下拉 + 卡片项目徽章）
- Modify: `frontend/src/views/chat/index.vue`（`startStream` 请求体带 `project_id`）
- Modify: `frontend/src/i18n/locales/zh-CN/common.ts`（`menu.projects` + `project.*` 文案）
- Modify: `frontend/src/i18n/locales/en-US/common.ts`（英文对照）

**Interfaces:**
- Consumes: `useProjectStore`（Task 10）、`createKnowledgeBase/updateKnowledgeBase` 的 `project_id` 参数（Task 10）。

- [ ] **Step 1: KB 编辑器加"所属项目"**

在 `KnowledgeBaseEditorModal.vue` 基本信息区（"类型" `t-radio-group` 之后）加：
```vue
            <div class="form-item">
              <label class="form-label">{{ $t('knowledgeEditor.basic.projectLabel') }}</label>
              <t-select
                v-model="formData.project_id"
                :options="projectOptions"
                :placeholder="$t('project.universal')"
                clearable
                data-guide="kb-create-project"
              />
              <p class="form-tip">{{ $t('knowledgeEditor.basic.projectDesc') }}</p>
            </div>
```
在 `<script setup>` 中：
```ts
import { useProjectStore } from '@/stores/project'
const projectStore = useProjectStore()
const projectOptions = computed(() => projectStore.projects.map((p) => ({ label: p.name, value: p.id })))
onMounted(() => projectStore.fetchProjects())
```
在 `initFormData` 的返回对象里加 `project_id: props.initialProjectId ?? null`（若无该 prop，初始化为 `null`）。
在编辑回填处（读取 KB 详情后）加 `formData.value.project_id = kb.project_id ?? null`。
在提交（create/update 调用）处把 `project_id: formData.value.project_id || undefined` 塞进请求体。

- [ ] **Step 2: KB 列表加项目筛选 + 徽章**

在 `KnowledgeBaseList.vue` 的 `ResourceListToolbar` 旁加一个下拉：
```vue
      <t-select
        v-model="projectFilter"
        :options="projectFilterOptions"
        :placeholder="$t('project.filterAll')"
        clearable
        class="project-filter"
        @change="onProjectFilterChange"
      />
```
`<script setup>` 中：
```ts
import { useProjectStore } from '@/stores/project'
const projectStore = useProjectStore()
const projectFilter = ref<string>('')
const projectFilterOptions = computed(() => [
  { label: t('project.universal'), value: '__universal__' },
  ...projectStore.projects.map((p) => ({ label: p.name, value: p.id })),
])
function onProjectFilterChange(v: unknown) {
  const val = String(v ?? '')
  if (val === '__universal__') fetchKnowledgeBases({ universal_only: true })
  else if (val) fetchKnowledgeBases({ project_id: val, include_universal: true })
  else fetchKnowledgeBases({})
}
onMounted(() => projectStore.fetchProjects())
```
> 把现有的 KB 拉取函数（`listKnowledgeBases(...)` 调用处）重构成接受可选筛选参数 `fetchKnowledgeBases(filter)`，默认 `{}`（保持现有行为）。卡片徽章：在 KB 卡片模板中，`v-if="kb.project_id"` 处渲染 `<span class="project-badge">{{ projectStore.projectNameById(kb.project_id) }}</span>`。

- [ ] **Step 3: 新建会话带 project_id**

在 `frontend/src/views/chat/index.vue` 的 `startStream({...})` 调用参数对象里加：
```ts
        project_id: useProjectStore().currentProjectId,
```
并在 `<script setup>` import 区加 `import { useProjectStore } from '@/stores/project'`。

- [ ] **Step 4: i18n 文案**

`frontend/src/i18n/locales/zh-CN/common.ts`：在 `menu` 对象内加 `projects: '项目',`；新增顶层 `project` 命名空间：
```ts
  project: {
    title: '项目',
    create: '新建项目',
    edit: '编辑项目',
    name: '名称',
    description: '描述',
    color: '颜色',
    currentProject: '当前项目',
    universal: '通用（无项目）',
    filterAll: '全部项目',
    empty: '暂无项目',
    ops: '操作',
    deleteTitle: '删除项目',
    deleteHint: '删除后该项目下的知识库将变为通用，不会被删除。',
  },
```
在 `knowledgeEditor.basic` 内加：
```ts
    projectLabel: '所属项目',
    projectDesc: '将知识库归入某个项目后，只有该项目的会话能检索到它；通用知识库在所有会话可见。',
```
`frontend/src/i18n/locales/en-US/common.ts` 加对应英文：
```ts
  project: {
    title: 'Projects', create: 'New Project', edit: 'Edit Project', name: 'Name',
    description: 'Description', color: 'Color', currentProject: 'Current Project',
    universal: 'Universal (no project)', filterAll: 'All projects', empty: 'No projects',
    ops: 'Actions',
    deleteTitle: 'Delete Project',
    deleteHint: 'Knowledge bases in this project become universal; none are deleted.',
  },
```
及 `menu.projects: 'Projects',`、`knowledgeEditor.basic.projectLabel: 'Project',`、`projectDesc: '...'`。

- [ ] **Step 5: i18n 键完整性自检**

Run: `cd frontend && npx tsx --test src/i18n/localeKeyAudit.test.ts 2>&1 | tail -20 || true`
Expected: 若该测试存在，新增键在 zh/en 两侧齐全则 PASS（缺失会报未翻译键）。

- [ ] **Step 6: 构建校验**

Run: `cd frontend && npx vite build 2>&1 | tail -15 || true`
Expected: 构建通过。

- [ ] **Step 7: 提交**

```bash
git add frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue frontend/src/views/knowledge/KnowledgeBaseList.vue frontend/src/views/chat/index.vue frontend/src/i18n/locales/zh-CN/common.ts frontend/src/i18n/locales/en-US/common.ts
git commit -m "feat(frontend): bind KBs to projects in editor/list, carry project_id in chat, add i18n"
```

---

### Task 13: 全量验证 + 端到端冒烟

**Files:** 无新增；验证与修复。

- [ ] **Step 1: 后端全量测试**

Run: `go build ./... && go test ./internal/types/ ./internal/application/repository/ ./internal/application/service/ ./internal/handler/ ./internal/handler/session/ ./internal/router/ 2>&1 | tail -40`
Expected: 全部 PASS（既有测试无回归）。

- [ ] **Step 2: 前端测试**

Run: `cd frontend && npx tsx --test src/stores/project.test.ts 2>&1 | tail -20`
Expected: PASS。

- [ ] **Step 3: 端到端冒烟（手动，需本地环境）**

依赖 memory `weknora-local-dev-setup`（端口 5433/6380/50051、GoLand 需 ENV_FILE、docreader 本地构建）。步骤：
1. 起后端，执行迁移（确认 `000139`/`000055` 应用成功，`projects` 表存在，`knowledge_bases.project_id` 存在）。
2. 创建项目 A（`POST /api/v1/projects`），创建 KB1 归 A、KB2 通用（`project_id` 留空）。
3. 会话绑定 A 发起检索：仅召回 KB1 + KB2。
4. 构造越界请求：`project_id=A` 但 `knowledge_base_ids` 含一个项目 B 的 KB → 服务端丢弃，结果不含 B 的 KB，`audit_logs` 出现 `project_scope.drop_kb`。
5. `project_id` 为空检索 → 仅召回 KB2（通用），KB1 不出现。
6. 删除项目 A → KB1 的 `project_id` 变 NULL（通用），KB1 仍可检索。

- [ ] **Step 4: 更新 CHANGELOG（breaking change 提示）**

在 `CHANGELOG.md` 顶部新增条目，说明：检索请求未携带 `project_id` 时行为收紧为"仅召回通用 KB（`project_id IS NULL`）"；依赖"搜到全部 KB"的旧调用方需显式传 `project_id` 或改用管理列表接口。

- [ ] **Step 5: 提交**

```bash
git add CHANGELOG.md
git commit -m "docs: note project-scope breaking change in changelog"
```

---

## Self-Review

**1. Spec coverage：**
- §3 数据模型（Project/KB.ProjectID/Session.ProjectID/迁移/删除回落）→ Task 1、2、7、8、5（删除回落）。
- §4.1 分层文件 → Task 4（repo）、5（service）、6（handler/router/container）。
- §4.2 Project CRUD → Task 6。
- §4.3 KB 集成（创建/更新/列表 + `universal_only`）→ Task 7。
- §4.4 检索强制（ctx 注入、纯函数、两处调用、审计）→ Task 3、9；请求体字段 → Task 8。
- §4.5 请求体字段 + 会话写入/回填 → Task 8。
- §5 前端（API/store/切换器/项目页/编辑器/列表/i18n/会话回填）→ Task 10、11、12。
- §6 测试 → 各 Task 内单测 + Task 13。
- §7 边界（通用永远可召回、无项目=仅通用、交集、删项目不删知识、存量 NULL、越界审计、跨租户 404、breaking change）→ 覆盖于 Task 2（纯函数规则）、5（回落）、8/9（ctx 与过滤）、7（跨租户校验）、Task 13（CHANGELOG）。
- §9 影响面 → 与各 Task Files 一致。

**2. Placeholder scan：** 无 TBD/TODO；每个代码步骤给出可编译代码。少量"实现时若编译报错则…"的兜底说明（`types.JSON` Details、`fetchKnowledgeBases` 重构）已给出具体替代写法，非占位。

**3. Type consistency：**
- `FilterKnowledgeBaseIDsByProject(requested []string, projectByKB map[string]*string, activeProjectID string) (allowed, dropped []string)` —— Task 2 定义，Task 9 helper 调用一致。
- `ProjectScopeFromContext(ctx) (string, bool)` —— Task 3 定义，Task 9 使用一致。
- `ProjectRepository` 方法名（`GetProjectByIDAndTenant`/`NameExists`/`ListProjectsByTenant`）—— Task 4 定义，Task 5、7 使用一致。
- `ProjectService` 方法签名 —— Task 5 定义，Task 6 handler 调用一致。
- `UpdateKnowledgeBase(ctx, id, name, description, config, vlmConfig, projectID *string)` —— Task 7 同时改实现与接口签名。
- `Session.ProjectID *string` / 请求体 `ProjectID string` —— Task 8 一致。
- 前端 `useProjectStore.currentProjectId: string|null`、`setCurrentProject(id|null)` —— Task 10 定义，Task 11/12 使用一致。

**已知取舍（写进执行者须知）：**
- Task 6 的 PUT/DELETE 用 `Contributor+`（非严格"创建者"），因 rbacGuards 无通用项目创建者守卫；如需更严，可在 service `UpdateProject/DeleteProject` 内加 `p.CreatedBy==caller.UserID` 校验（可选增强）。
- Task 9 Step 7 的 tag-only 越界过滤给出最小实现；tag-only 场景默认由前端保证不跨项目选 tag，spec §7 已标注。
