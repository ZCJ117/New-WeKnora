# Situational Knowledge Extraction Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** After a document finishes parsing, ask the user 3–5 AI-generated high-value questions that surface tacit operational knowledge, then generate a "情境判断知识" Markdown entry into the same knowledge base and folder.

**Architecture:** A server-owned conversational session (new `situational_knowledge_sessions` table + `SituationalKnowledgeService`) drives question generation and the 5-question cap using the KB's chat model (`SummaryModelID`). The frontend opens a yes/no prompt after parse completion, then a chat dialog that POSTs each answer; finalize reuses `CreateKnowledgeFromManual` to land a manual-type entry in the source document's `FolderPath`.

**Tech Stack:** Go 1.26 / Gin / GORM (Postgres + SQLite), asynq, Vue 3 + TDesign + Pinia, node:test + vite ssrLoadModule for frontend unit tests.

**Spec:** `docs/superpowers/specs/2026-12-05-situational-knowledge-design.md`

## Global Constraints

- Migrations: Postgres next version is **000144**; SQLite next is **000060**. `expectedSQLiteMigrationVersion` goes 59→**60**.
- Status enum: `active | extracting | completed | cancelled | failed`. Message kinds: `question | answer | notice`.
- `max_turns` default **5**; the cap is enforced server-side, never trusted to the model.
- Generated entry type = `manual`; title = source file name **without extension** + `情境判断知识`; `FolderPath` = source document's folder.
- Chat model = KB `SummaryModelID` (the "对话模型"), resolved via `GetChatModel`.
- Do NOT add columns to `knowledges`; session state is a side table only.
- Tests must pass with: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/...` (put `D:\Config\mingw64\bin` first on PATH first per project memory).
- Frontend: `npm run test`, `npm run type-check`, `npm run check-i18n` all green; 6 locales (zh-CN, zh-TW, en-US, ru-RU, ko-KR, ja-JP).
- All model calls inject a narrow `chat.Chat`-like resolver so unit tests never touch the network.

---

## File Structure

**Backend (new)**
- `migrations/versioned/000144_situational_knowledge.{up,down}.sql`
- `migrations/sqlite/000060_situational_knowledge.{up,down}.sql`
- `internal/types/situational_knowledge.go` — session struct, message struct, status/kind constants, DTOs, message helpers.
- `internal/application/repository/situational_knowledge.go` + `_test.go`
- `internal/application/service/situational_knowledge.go` + `_test.go`
- `internal/handler/situational_knowledge.go` + `_test.go`

**Backend (modify)**
- `internal/types/interfaces/knowledge.go` — add `SituationalKnowledgeRepository` + `SituationalKnowledgeService` interfaces.
- `internal/types/knowledge.go` — add `FolderPath` to `ManualKnowledgePayload`.
- `internal/application/service/knowledge_create.go` — honor `payload.FolderPath` in `CreateKnowledgeFromManual`.
- `internal/router/routes_knowledge.go` — 5 routes.
- `internal/container/container.go` — provide repo + service.
- `internal/handler/knowledge.go` — add `situationalService` field + constructor param.
- `internal/database/migration_sqlite_versioned_schema_test.go` — bump version + table list.

**Frontend (new)**
- `frontend/src/stores/situationalKnowledge.ts` + `situationalKnowledge.test.ts`
- `frontend/src/components/SituationalKnowledgeHost.vue`
- `frontend/src/views/knowledge/components/SituationalPromptDialog.vue` (dialog ①)
- `frontend/src/views/knowledge/components/SituationalKnowledgeDialog.vue` (dialog ②)

**Frontend (modify)**
- `frontend/src/api/knowledge-base/index.ts` — 5 API functions + types.
- `frontend/src/views/knowledge/KnowledgeBase.vue` — upload baseline + parse-completion trigger + refresh.
- `frontend/src/App.vue` — mount `SituationalKnowledgeHost`.
- `frontend/src/i18n/locales/{zh-CN,zh-TW,en-US,ru-RU,ko-KR,ja-JP}/knowledge.ts` — `knowledgeBase.situational.*`.

---

## Phase P1 — Foundation

### Task 1: Database migrations + schema alignment

**Files:**
- Create: `migrations/versioned/000144_situational_knowledge.up.sql`
- Create: `migrations/versioned/000144_situational_knowledge.down.sql`
- Create: `migrations/sqlite/000060_situational_knowledge.up.sql`
- Create: `migrations/sqlite/000060_situational_knowledge.down.sql`
- Modify: `internal/database/migration_sqlite_versioned_schema_test.go:21-52` (table list) and `:98` (version)

**Interfaces:**
- Produces: table `situational_knowledge_sessions` with columns `id, tenant_id, knowledge_id, knowledge_base_id, status, turn_count, max_turns, messages, generated_knowledge_id, created_by, error_message, created_at, updated_at, deleted_at`.

- [ ] **Step 1: Write the Postgres up migration**

Create `migrations/versioned/000144_situational_knowledge.up.sql`:

```sql
CREATE TABLE IF NOT EXISTS situational_knowledge_sessions (
    id                     VARCHAR(36) PRIMARY KEY,
    tenant_id              BIGINT      NOT NULL,
    knowledge_id           VARCHAR(36) NOT NULL,
    knowledge_base_id      VARCHAR(36) NOT NULL,
    status                 VARCHAR(16) NOT NULL DEFAULT 'active',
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

- [ ] **Step 2: Write the Postgres down migration**

Create `migrations/versioned/000144_situational_knowledge.down.sql`:

```sql
DROP INDEX IF EXISTS idx_sks_kb_status;
DROP INDEX IF EXISTS idx_sks_tenant;
DROP INDEX IF EXISTS idx_sks_knowledge;
DROP TABLE IF EXISTS situational_knowledge_sessions;
```

- [ ] **Step 3: Write the SQLite up/down migrations**

Create `migrations/sqlite/000060_situational_knowledge.up.sql` (JSONB→TEXT, TIMESTAMPTZ→DATETIME, BIGINT→INTEGER, `now()`→`CURRENT_TIMESTAMP`):

```sql
CREATE TABLE IF NOT EXISTS situational_knowledge_sessions (
    id                     VARCHAR(36) PRIMARY KEY,
    tenant_id              INTEGER     NOT NULL,
    knowledge_id           VARCHAR(36) NOT NULL,
    knowledge_base_id      VARCHAR(36) NOT NULL,
    status                 VARCHAR(16) NOT NULL DEFAULT 'active',
    turn_count             INTEGER     NOT NULL DEFAULT 0,
    max_turns              INTEGER     NOT NULL DEFAULT 5,
    messages               TEXT        NOT NULL DEFAULT '[]',
    generated_knowledge_id VARCHAR(36),
    created_by             INTEGER,
    error_message          TEXT,
    created_at             DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at             DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at             DATETIME
);
CREATE INDEX IF NOT EXISTS idx_sks_knowledge ON situational_knowledge_sessions(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_sks_tenant    ON situational_knowledge_sessions(tenant_id);
CREATE INDEX IF NOT EXISTS idx_sks_kb_status ON situational_knowledge_sessions(knowledge_base_id, status);
```

Create `migrations/sqlite/000060_situational_knowledge.down.sql` — identical body to the Postgres down file (SQLite `DROP INDEX/TABLE IF EXISTS` works the same).

- [ ] **Step 4: Bump the schema alignment test**

In `internal/database/migration_sqlite_versioned_schema_test.go`:
- Change `const expectedSQLiteMigrationVersion = 59` → `= 60`.
- In `versionedSQLiteTables`, after the `"knowledge_quality_reports", // 000059` line, add `"situational_knowledge_sessions", // 000060`.

- [ ] **Step 5: Run the migration tests**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/database/ -run TestSQLiteMigrations -v`
Expected: PASS (fresh schema reaches version 60, table exists, upgrade test still passes).

- [ ] **Step 6: Commit**

```bash
git add migrations/versioned/000144_situational_knowledge.* migrations/sqlite/000060_situational_knowledge.* internal/database/migration_sqlite_versioned_schema_test.go
git commit -m "feat(situational-knowledge): add session table migration"
```

---

### Task 2: Types and interfaces

**Files:**
- Create: `internal/types/situational_knowledge.go`
- Modify: `internal/types/interfaces/knowledge.go` (append two interfaces at end)

**Interfaces:**
- Produces:
  - `types.SessionMessage{Role, Content, Kind string; Turn int}`
  - `types.SituationalKnowledgeSession{ID, KnowledgeID, KnowledgeBaseID, Status string; TenantID, CreatedBy uint64; TurnCount, MaxTurns int; Messages types.JSON; GeneratedKnowledgeID, ErrorMessage string; CreatedAt, UpdatedAt time.Time; DeletedAt gorm.DeletedAt}`
  - Methods `(*SituationalKnowledgeSession) GetMessages() ([]SessionMessage, error)` and `SetMessages([]SessionMessage) error`
  - Constants `SKSStatusActive/Extracting/Completed/Cancelled/Failed`, `SKSKindQuestion/Answer/Notice`, `SKSDefaultMaxTurns = 5`
  - `types.SituationalSessionDTO`, `types.SituationalFinalizeResult`
  - `interfaces.SituationalKnowledgeRepository`, `interfaces.SituationalKnowledgeService`

- [ ] **Step 1: Write the types file**

Create `internal/types/situational_knowledge.go`:

```go
package types

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Session status values for a situational-knowledge extraction run.
const (
	SKSStatusActive     = "active"
	SKSStatusExtracting = "extracting"
	SKSStatusCompleted  = "completed"
	SKSStatusCancelled  = "cancelled"
	SKSStatusFailed     = "failed"
)

// Message kinds inside a session's message list.
const (
	SKSKindQuestion = "question"
	SKSKindAnswer   = "answer"
	SKSKindNotice   = "notice"
)

// SKSDefaultMaxTurns is the hard cap on AI questions per session.
const SKSDefaultMaxTurns = 5

// SessionMessage is one turn item in a situational-knowledge conversation.
type SessionMessage struct {
	Role    string `json:"role"` // assistant|user
	Content string `json:"content"`
	Kind    string `json:"kind"` // question|answer|notice
	Turn    int    `json:"turn"`
}

// SituationalKnowledgeSession is the persisted state of one extraction run.
type SituationalKnowledgeSession struct {
	ID                   string         `json:"id"                     gorm:"primaryKey;type:varchar(36)"`
	TenantID             uint64         `json:"tenant_id"              gorm:"column:tenant_id;not null"`
	KnowledgeID          string         `json:"knowledge_id"           gorm:"column:knowledge_id;not null"`
	KnowledgeBaseID      string         `json:"knowledge_base_id"      gorm:"column:knowledge_base_id;not null"`
	Status               string         `json:"status"                 gorm:"column:status;not null;default:'active'"`
	TurnCount            int            `json:"turn_count"             gorm:"column:turn_count;not null;default:0"`
	MaxTurns             int            `json:"max_turns"              gorm:"column:max_turns;not null;default:5"`
	Messages             JSON           `json:"messages"               gorm:"column:messages;type:json"`
	GeneratedKnowledgeID string         `json:"generated_knowledge_id" gorm:"column:generated_knowledge_id"`
	CreatedBy            uint64         `json:"created_by"             gorm:"column:created_by"`
	ErrorMessage         string         `json:"error_message"          gorm:"column:error_message"`
	CreatedAt            time.Time      `json:"created_at"             gorm:"column:created_at"`
	UpdatedAt            time.Time      `json:"updated_at"             gorm:"column:updated_at"`
	DeletedAt            gorm.DeletedAt `json:"-"                      gorm:"column:deleted_at;index"`
}

// GetMessages decodes the JSON message list.
func (s *SituationalKnowledgeSession) GetMessages() ([]SessionMessage, error) {
	if len(s.Messages) == 0 {
		return nil, nil
	}
	var out []SessionMessage
	if err := json.Unmarshal([]byte(s.Messages), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetMessages encodes the message list into the JSON column.
func (s *SituationalKnowledgeSession) SetMessages(msgs []SessionMessage) error {
	if msgs == nil {
		msgs = []SessionMessage{}
	}
	raw, err := json.Marshal(msgs)
	if err != nil {
		return err
	}
	s.Messages = JSON(raw)
	return nil
}

// SituationalSessionDTO is the API response for a session.
type SituationalSessionDTO struct {
	SessionID   string           `json:"session_id"`
	Status      string           `json:"status"`
	TurnCount   int              `json:"turn_count"`
	MaxTurns    int              `json:"max_turns"`
	CanFinalize bool             `json:"can_finalize"`
	Messages    []SessionMessage `json:"messages"`
}

// SituationalFinalizeResult is returned after the knowledge entry is created.
type SituationalFinalizeResult struct {
	KnowledgeID string `json:"knowledge_id"`
	Title       string `json:"title"`
}
```

- [ ] **Step 2: Append repository and service interfaces**

At the end of `internal/types/interfaces/knowledge.go` add:

```go
// SituationalKnowledgeRepository persists situational-knowledge sessions.
type SituationalKnowledgeRepository interface {
	Create(ctx context.Context, s *types.SituationalKnowledgeSession) error
	GetByID(ctx context.Context, tenantID uint64, id string) (*types.SituationalKnowledgeSession, error)
	GetLatestByKnowledgeID(ctx context.Context, tenantID uint64, knowledgeID string) (*types.SituationalKnowledgeSession, error)
	Update(ctx context.Context, s *types.SituationalKnowledgeSession) error
	SoftDelete(ctx context.Context, tenantID uint64, id string) error
}

// SituationalKnowledgeService drives the conversational tacit-knowledge flow.
type SituationalKnowledgeService interface {
	Start(ctx context.Context, kbID, knowledgeID string) (*types.SituationalSessionDTO, error)
	Answer(ctx context.Context, kbID, knowledgeID, sessionID, answer string) (*types.SituationalSessionDTO, error)
	Finalize(ctx context.Context, kbID, knowledgeID, sessionID string) (*types.SituationalFinalizeResult, error)
	Cancel(ctx context.Context, kbID, knowledgeID, sessionID string) error
	Get(ctx context.Context, kbID, knowledgeID, sessionID string) (*types.SituationalSessionDTO, error)
}
```

- [ ] **Step 3: Verify it compiles**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go build ./internal/types/...`
Expected: exit 0.

- [ ] **Step 4: Write a types unit test**

Create `internal/types/situational_knowledge_test.go`:

```go
package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSituationalSessionMessageRoundTrip(t *testing.T) {
	s := &SituationalKnowledgeSession{}
	msgs := []SessionMessage{
		{Role: "assistant", Content: "为什么这样配？", Kind: SKSKindQuestion, Turn: 1},
		{Role: "user", Content: "因为旧网关只支持 TLS1.2", Kind: SKSKindAnswer, Turn: 1},
	}
	require.NoError(t, s.SetMessages(msgs))
	got, err := s.GetMessages()
	require.NoError(t, err)
	require.Equal(t, msgs, got)
}

func TestSituationalSessionEmptyMessages(t *testing.T) {
	s := &SituationalKnowledgeSession{}
	got, err := s.GetMessages()
	require.NoError(t, err)
	require.Nil(t, got)
}
```

- [ ] **Step 5: Run the type tests**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/types/ -run TestSituationalSession -v`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/types/situational_knowledge.go internal/types/situational_knowledge_test.go internal/types/interfaces/knowledge.go
git commit -m "feat(situational-knowledge): add session types and interfaces"
```

---

### Task 3: Repository + test

**Files:**
- Create: `internal/application/repository/situational_knowledge.go`
- Create: `internal/application/repository/situational_knowledge_test.go`

**Interfaces:**
- Consumes: `types.SituationalKnowledgeSession`, `interfaces.SituationalKnowledgeRepository`.
- Produces: `repository.NewSituationalKnowledgeRepository(db *gorm.DB) interfaces.SituationalKnowledgeRepository`.

- [ ] **Step 1: Write the failing repository test**

Create `internal/application/repository/situational_knowledge_test.go`:

```go
package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const sksTestDDL = `
CREATE TABLE IF NOT EXISTS situational_knowledge_sessions (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'active',
    turn_count INTEGER NOT NULL DEFAULT 0,
    max_turns INTEGER NOT NULL DEFAULT 5,
    messages TEXT NOT NULL DEFAULT '[]',
    generated_knowledge_id VARCHAR(36),
    created_by INTEGER,
    error_message TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
`

func setupSKSTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(sksTestDDL).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestSKSRepoCreateAndGet(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{
		ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1",
		Status: types.SKSStatusActive, MaxTurns: types.SKSDefaultMaxTurns,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, s.SetMessages([]types.SessionMessage{{Role: "assistant", Content: "q1", Kind: types.SKSKindQuestion, Turn: 1}}))
	require.NoError(t, repo.Create(ctx, s))

	got, err := repo.GetByID(ctx, 1, s.ID)
	require.NoError(t, err)
	require.Equal(t, s.ID, got.ID)
	msgs, err := got.GetMessages()
	require.NoError(t, err)
	require.Len(t, msgs, 1)
}

func TestSKSRepoGetLatestSkipsDeleted(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	old := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusCancelled, MaxTurns: 5, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, old))
	require.NoError(t, repo.SoftDelete(ctx, 1, old.ID))

	got, err := repo.GetLatestByKnowledgeID(ctx, 1, "k1")
	require.NoError(t, err)
	require.Nil(t, got)
}

func TestSKSRepoUpdate(t *testing.T) {
	db := setupSKSTestDB(t)
	repo := NewSituationalKnowledgeRepository(db)
	ctx := context.Background()

	s := &types.SituationalKnowledgeSession{ID: uuid.New().String(), TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1", Status: types.SKSStatusActive, MaxTurns: 5, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, repo.Create(ctx, s))
	s.Status = types.SKSStatusCompleted
	s.TurnCount = 3
	require.NoError(t, repo.Update(ctx, s))

	got, err := repo.GetByID(ctx, 1, s.ID)
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusCompleted, got.Status)
	require.Equal(t, 3, got.TurnCount)
}
```

- [ ] **Step 2: Run the test to verify it fails**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/application/repository/ -run TestSKSRepo -v`
Expected: FAIL with "undefined: NewSituationalKnowledgeRepository".

- [ ] **Step 3: Implement the repository**

Create `internal/application/repository/situational_knowledge.go`:

```go
package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

type situationalKnowledgeRepository struct {
	db *gorm.DB
}

// NewSituationalKnowledgeRepository constructs the session repository.
func NewSituationalKnowledgeRepository(db *gorm.DB) interfaces.SituationalKnowledgeRepository {
	return &situationalKnowledgeRepository{db: db}
}

func (r *situationalKnowledgeRepository) Create(ctx context.Context, s *types.SituationalKnowledgeSession) error {
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *situationalKnowledgeRepository) GetByID(
	ctx context.Context, tenantID uint64, id string,
) (*types.SituationalKnowledgeSession, error) {
	var row types.SituationalKnowledgeSession
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *situationalKnowledgeRepository) GetLatestByKnowledgeID(
	ctx context.Context, tenantID uint64, knowledgeID string,
) (*types.SituationalKnowledgeSession, error) {
	var row types.SituationalKnowledgeSession
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND tenant_id = ? AND deleted_at IS NULL", knowledgeID, tenantID).
		Order("created_at DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *situationalKnowledgeRepository) Update(ctx context.Context, s *types.SituationalKnowledgeSession) error {
	s.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Model(&types.SituationalKnowledgeSession{}).
		Where("id = ? AND tenant_id = ?", s.ID, s.TenantID).
		Updates(map[string]interface{}{
			"status":                 s.Status,
			"turn_count":             s.TurnCount,
			"messages":               s.Messages,
			"generated_knowledge_id": s.GeneratedKnowledgeID,
			"error_message":          s.ErrorMessage,
			"updated_at":             s.UpdatedAt,
		}).Error
}

func (r *situationalKnowledgeRepository) SoftDelete(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Model(&types.SituationalKnowledgeSession{}).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
		Update("deleted_at", time.Now()).Error
}
```

- [ ] **Step 4: Run the test to verify it passes**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/application/repository/ -run TestSKSRepo -v`
Expected: PASS (3 tests).

- [ ] **Step 5: Commit**

```bash
git add internal/application/repository/situational_knowledge.go internal/application/repository/situational_knowledge_test.go
git commit -m "feat(situational-knowledge): add session repository"
```

---

## Phase P2 — Service & API

### Task 4: Manual payload FolderPath

**Files:**
- Modify: `internal/types/knowledge.go` (ManualKnowledgePayload struct, ~line 395-407)
- Modify: `internal/application/service/knowledge_create.go` (`CreateKnowledgeFromManual`, ~line 800-840)
- Test: `internal/application/service/knowledge_create_folder_test.go` (new)

**Interfaces:**
- Produces: `types.ManualKnowledgePayload.FolderPath string` (json `folder_path,omitempty`); `CreateKnowledgeFromManual` sets `knowledge.FolderPath` when non-empty.

- [ ] **Step 1: Add the field**

In `internal/types/knowledge.go`, inside `ManualKnowledgePayload`, after `Channel` add:

```go
	// FolderPath places the entry in the sidebar tree; empty = root. Used by
	// situational-knowledge generation to mirror the source document's folder.
	FolderPath string `json:"folder_path,omitempty"`
```

- [ ] **Step 2: Write the failing test**

Create `internal/application/service/knowledge_create_folder_test.go`:

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestNormalizeManualFolderPathForCreate(t *testing.T) {
	// The service normalizes via types.NormalizeKnowledgeFolderPath; prove the
	// helper the service will call produces a clean, slash-free-trailing value.
	require.Equal(t, "ops/runbook", types.NormalizeKnowledgeFolderPath(" /ops/runbook/ "))
	require.Equal(t, "", types.NormalizeKnowledgeFolderPath("   "))
}
```

- [ ] **Step 3: Run it (should pass already — guards the helper contract)**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/application/service/ -run TestNormalizeManualFolderPathForCreate -v`
Expected: PASS (confirms `NormalizeKnowledgeFolderPath` trims and strips slashes).

- [ ] **Step 4: Honor FolderPath in CreateKnowledgeFromManual**

In `internal/application/service/knowledge_create.go`, in `CreateKnowledgeFromManual`, immediately before building the `knowledge := &types.Knowledge{...}` literal (~line 815), insert:

```go
	folderPath := ""
	if payload.FolderPath != "" {
		safeFolder, ok := secutils.ValidateInput(payload.FolderPath)
		if !ok {
			return nil, werrors.NewValidationError("文件夹路径包含非法字符")
		}
		folderPath = types.NormalizeKnowledgeFolderPath(safeFolder)
	}
```

Then add `FolderPath: folderPath,` to the `knowledge := &types.Knowledge{ ... }` literal (next to `FileName: fileName,`).

- [ ] **Step 5: Build to confirm wiring**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go build ./internal/application/service/...`
Expected: exit 0.

- [ ] **Step 6: Commit**

```bash
git add internal/types/knowledge.go internal/application/service/knowledge_create.go internal/application/service/knowledge_create_folder_test.go
git commit -m "feat(situational-knowledge): honor FolderPath on manual knowledge create"
```

---

### Task 5: SituationalKnowledgeService + tests

**Files:**
- Create: `internal/application/service/situational_knowledge.go`
- Create: `internal/application/service/situational_knowledge_test.go`

**Interfaces:**
- Consumes: `interfaces.SituationalKnowledgeRepository`, narrow getters (below), `types.*` from Task 2.
- Produces: `service.NewSituationalKnowledgeService(...) *SituationalKnowledgeService` implementing `interfaces.SituationalKnowledgeService`.

Narrow dependency interfaces (declared in the service file so tests use tiny fakes):

```go
type sksKnowledgeGetter interface {
	GetKnowledgeByID(ctx context.Context, id string) (*types.Knowledge, error)
}
type sksKBGetter interface {
	GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error)
}
type sksTextChunkLister interface {
	ListChunksByKnowledgeID(ctx context.Context, tenantID uint64, knowledgeID string) ([]*types.Chunk, error)
}
type sksChatResolver interface {
	GetChatModel(ctx context.Context, modelId string) (chat.Chat, error)
}
type sksManualCreator interface {
	CreateKnowledgeFromManual(ctx context.Context, kbID string, payload *types.ManualKnowledgePayload, channel string) (*types.Knowledge, error)
}
```

- [ ] **Step 1: Write the failing service test**

Create `internal/application/service/situational_knowledge_test.go`:

```go
package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// --- fakes -------------------------------------------------------------

type fakeChat struct{ replies []string; i int }

func (f *fakeChat) next() string {
	if f.i >= len(f.replies) {
		return `{"done":true,"question":""}`
	}
	r := f.replies[f.i]
	f.i++
	return r
}
func (f *fakeChat) Chat(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	return &types.ChatResponse{Content: f.next()}, nil
}
func (f *fakeChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, nil
}
func (f *fakeChat) GetModelName() string { return "fake" }
func (f *fakeChat) GetModelID() string   { return "fake" }

type fakeModelResolver struct{ m chat.Chat }
func (f fakeModelResolver) GetChatModel(context.Context, string) (chat.Chat, error) { return f.m, nil }

type fakeKnowledgeGetter struct{ k *types.Knowledge }
func (f fakeKnowledgeGetter) GetKnowledgeByID(context.Context, string) (*types.Knowledge, error) { return f.k, nil }

type fakeKBGetter struct{ kb *types.KnowledgeBase }
func (f fakeKBGetter) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) { return f.kb, nil }

type fakeChunkLister struct{ chunks []*types.Chunk }
func (f fakeChunkLister) ListChunksByKnowledgeID(context.Context, uint64, string) ([]*types.Chunk, error) { return f.chunks, nil }

type fakeManualCreator struct{ last *types.ManualKnowledgePayload; kbID string }
func (f *fakeManualCreator) CreateKnowledgeFromManual(_ context.Context, kbID string, p *types.ManualKnowledgePayload, _ string) (*types.Knowledge, error) {
	f.last = p
	f.kbID = kbID
	return &types.Knowledge{ID: "gen-1", Title: p.Title, FolderPath: p.FolderPath}, nil
}

type memSKSRepo struct{ rows map[string]*types.SituationalKnowledgeSession }
func newMemSKSRepo() *memSKSRepo { return &memSKSRepo{rows: map[string]*types.SituationalKnowledgeSession{}} }
func (r *memSKSRepo) Create(_ context.Context, s *types.SituationalKnowledgeSession) error {
	r.rows[s.ID] = s
	return nil
}
func (r *memSKSRepo) GetByID(_ context.Context, _ uint64, id string) (*types.SituationalKnowledgeSession, error) {
	return r.rows[id], nil
}
func (r *memSKSRepo) GetLatestByKnowledgeID(context.Context, uint64, string) (*types.SituationalKnowledgeSession, error) {
	for _, s := range r.rows { return s, nil }
	return nil, nil
}
func (r *memSKSRepo) Update(_ context.Context, s *types.SituationalKnowledgeSession) error {
	r.rows[s.ID] = s
	return nil
}
func (r *memSKSRepo) SoftDelete(context.Context, uint64, string) error { return nil }

// --- helpers -----------------------------------------------------------

func newTestSKS(t *testing.T, replies []string, chunks []*types.Chunk) (*SituationalKnowledgeService, *fakeManualCreator) {
	t.Helper()
	creator := &fakeManualCreator{}
	svc := NewSituationalKnowledgeService(
		newMemSKSRepo(),
		fakeKnowledgeGetter{k: &types.Knowledge{ID: "k1", KnowledgeBaseID: "kb1", Title: "部署手册.md", FileName: "部署手册.md", FolderPath: "ops", ParseStatus: types.ParseStatusCompleted}},
		fakeKBGetter{kb: &types.KnowledgeBase{ID: "kb1", TenantID: 1, SummaryModelID: "m1"}},
		fakeChunkLister{chunks: chunks},
		fakeModelResolver{m: &fakeChat{replies: replies}},
		creator,
	)
	return svc, creator
}

func textChunks(parts ...string) []*types.Chunk {
	out := make([]*types.Chunk, 0, len(parts))
	for i, p := range parts {
		out = append(out, &types.Chunk{Content: p, ChunkIndex: i, ChunkType: types.ChunkTypeText})
	}
	return out
}

// --- tests -------------------------------------------------------------

func TestSKSStartReturnsFirstQuestion(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"为什么这个服务要先启动依赖？"}, textChunks("启动步骤：先启动数据库"))
	ctx := context.Background()
	ctx = types.WithExecutionTenant(ctx, 1)

	dto, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusActive, dto.Status)
	require.Equal(t, 1, dto.TurnCount)
	require.Len(t, dto.Messages, 1)
	require.Equal(t, types.SKSKindQuestion, dto.Messages[0].Kind)
	require.False(t, dto.CanFinalize)
}

func TestSKSStartRejectsUnparsed(t *testing.T) {
	creator := &fakeManualCreator{}
	svc := NewSituationalKnowledgeService(
		newMemSKSRepo(),
		fakeKnowledgeGetter{k: &types.Knowledge{ID: "k1", KnowledgeBaseID: "kb1", ParseStatus: types.ParseStatusProcessing}},
		fakeKBGetter{kb: &types.KnowledgeBase{ID: "kb1", TenantID: 1, SummaryModelID: "m1"}},
		fakeChunkLister{chunks: textChunks("x")},
		fakeModelResolver{m: &fakeChat{}},
		creator,
	)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	_, err := svc.Start(ctx, "kb1", "k1")
	require.Error(t, err)
	require.Contains(t, err.Error(), "尚未解析完成")
}

func TestSKSAnswerCompletesWhenModelSaysDone(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"问题一？", `{"done":true,"question":""}`}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)

	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)

	dto, err := svc.Answer(ctx, "kb1", "k1", started.SessionID, "因为历史原因")
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusCompleted, dto.Status)
	require.True(t, dto.CanFinalize)
	// last message must be the completion notice
	last := dto.Messages[len(dto.Messages)-1]
	require.Equal(t, types.SKSKindNotice, last.Kind)
	require.Contains(t, last.Content, "提取完成")
}

func TestSKSAnswerHardCapAtMaxTurns(t *testing.T) {
	// Model always wants to keep asking; the server must stop at 5.
	replies := []string{"q1", "q2", "q3", "q4", "q5", "q6", "q7"}
	svc, _ := newTestSKS(t, replies, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)
	require.Equal(t, 1, started.TurnCount)

	dto := started
	for dto.Status == types.SKSStatusActive {
		dto, err = svc.Answer(ctx, "kb1", "k1", dto.SessionID, "回答")
		require.NoError(t, err)
	}
	require.Equal(t, types.SKSStatusCompleted, dto.Status)
	require.Equal(t, 5, dto.TurnCount)
}

func TestSKSFinalizeCreatesManualEntryInSameFolder(t *testing.T) {
	svc, creator := newTestSKS(t, []string{"q1", `{"done":true,"question":""}`, "## 情境背景\n因为历史原因"}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)
	_, err = svc.Answer(ctx, "kb1", "k1", started.SessionID, "回答")
	require.NoError(t, err)

	res, err := svc.Finalize(ctx, "kb1", "k1", started.SessionID)
	require.NoError(t, err)
	require.Equal(t, "gen-1", res.KnowledgeID)
	require.Equal(t, "部署手册情境判断知识", res.Title)
	require.Equal(t, "ops", creator.last.FolderPath)
	require.Equal(t, "publish", creator.last.Status)
	require.Contains(t, creator.last.Content, "情境背景")
}

func TestSKSFinalizeIdempotent(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"q1", `{"done":true,"question":""}`, "整理稿"}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, _ := svc.Start(ctx, "kb1", "k1")
	_, _ = svc.Answer(ctx, "kb1", "k1", started.SessionID, "回答")
	first, err := svc.Finalize(ctx, "kb1", "k1", started.SessionID)
	require.NoError(t, err)
	second, err := svc.Finalize(ctx, "kb1", "k1", started.SessionID)
	require.NoError(t, err)
	require.Equal(t, first.KnowledgeID, second.KnowledgeID)
}

func TestParseAnswerDecisionFallback(t *testing.T) {
	done, q := parseAnswerDecision("这不是JSON\n第二行")
	require.False(t, done)
	require.Equal(t, "这不是JSON", q)
	done, q = parseAnswerDecision("```json\n{\"done\":true,\"question\":\"\"}\n```")
	require.True(t, done)
	require.Equal(t, "", q)
}

func TestSituationalTitle(t *testing.T) {
	require.Equal(t, "部署手册情境判断知识", situationalTitle("部署手册.md"))
	require.Equal(t, "文档情境判断知识", situationalTitle(""))
	require.True(t, strings.HasSuffix(situationalTitle("a.tar.gz"), "情境判断知识"))
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/application/service/ -run 'TestSKS|TestParseAnswerDecision|TestSituationalTitle' -v`
Expected: FAIL (undefined: NewSituationalKnowledgeService).

- [ ] **Step 3: Implement the service**

Create `internal/application/service/situational_knowledge.go`:

```go
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// Narrow dependency interfaces keep the service unit-testable with tiny fakes.
type sksKnowledgeGetter interface {
	GetKnowledgeByID(ctx context.Context, id string) (*types.Knowledge, error)
}
type sksKBGetter interface {
	GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error)
}
type sksTextChunkLister interface {
	ListChunksByKnowledgeID(ctx context.Context, tenantID uint64, knowledgeID string) ([]*types.Chunk, error)
}
type sksChatResolver interface {
	GetChatModel(ctx context.Context, modelId string) (chat.Chat, error)
}
type sksManualCreator interface {
	CreateKnowledgeFromManual(ctx context.Context, kbID string, payload *types.ManualKnowledgePayload, channel string) (*types.Knowledge, error)
}

const (
	sksMaxContextRunes   = 6000
	sksQuestionMaxTokens = 512
	sksFormatMaxTokens   = 2048
)

// SituationalKnowledgeService drives the conversational tacit-knowledge flow.
type SituationalKnowledgeService struct {
	repo        interfaces.SituationalKnowledgeRepository
	knowledge   sksKnowledgeGetter
	kb          sksKBGetter
	chunks      sksTextChunkLister
	models      sksChatResolver
	manualMaker sksManualCreator
}

// NewSituationalKnowledgeService constructs the service.
func NewSituationalKnowledgeService(
	repo interfaces.SituationalKnowledgeRepository,
	knowledge sksKnowledgeGetter,
	kb sksKBGetter,
	chunks sksTextChunkLister,
	models sksChatResolver,
	manualMaker sksManualCreator,
) *SituationalKnowledgeService {
	return &SituationalKnowledgeService{
		repo: repo, knowledge: knowledge, kb: kb,
		chunks: chunks, models: models, manualMaker: manualMaker,
	}
}

// Start creates a session and asks the first question.
func (s *SituationalKnowledgeService) Start(
	ctx context.Context, kbID, knowledgeID string,
) (*types.SituationalSessionDTO, error) {
	knowledge, err := s.knowledge.GetKnowledgeByID(ctx, knowledgeID)
	if err != nil {
		return nil, err
	}
	if knowledge == nil || knowledge.KnowledgeBaseID != kbID {
		return nil, errors.NewNotFoundError("文档不存在")
	}
	if knowledge.ParseStatus != types.ParseStatusCompleted {
		return nil, errors.NewConflictError("文档尚未解析完成")
	}

	tenantID, _ := types.TenantIDFromContext(ctx)
	docCtx, err := s.buildDocContext(ctx, tenantID, knowledgeID)
	if err != nil {
		return nil, err
	}
	if docCtx == "" {
		return nil, errors.NewConflictError("文档无可提取内容")
	}

	kb, err := s.kb.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if kb == nil || kb.SummaryModelID == "" {
		return nil, errors.NewServiceUnavailableError("知识库未配置对话模型")
	}
	model, err := s.models.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return nil, err
	}

	question, err := s.askFirstQuestion(ctx, model, docCtx)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	session := &types.SituationalKnowledgeSession{
		ID: uuid.New().String(), TenantID: tenantID,
		KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
		Status: types.SKSStatusActive, TurnCount: 1, MaxTurns: types.SKSDefaultMaxTurns,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := session.SetMessages([]types.SessionMessage{
		{Role: "assistant", Content: question, Kind: types.SKSKindQuestion, Turn: 1},
	}); err != nil {
		return nil, err
	}
	if err := s.repo.Create(ctx, session); err != nil {
		return nil, err
	}
	return s.toDTO(session)
}

// Answer records the user's answer and either asks the next question or finishes.
func (s *SituationalKnowledgeService) Answer(
	ctx context.Context, kbID, knowledgeID, sessionID, answer string,
) (*types.SituationalSessionDTO, error) {
	session, err := s.loadSession(ctx, kbID, knowledgeID, sessionID)
	if err != nil {
		return nil, err
	}
	if session.Status != types.SKSStatusActive {
		return nil, errors.NewConflictError("会话已结束")
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return nil, errors.NewValidationError("回答不能为空")
	}

	msgs, err := session.GetMessages()
	if err != nil {
		return nil, err
	}
	msgs = append(msgs, types.SessionMessage{Role: "user", Content: answer, Kind: types.SKSKindAnswer, Turn: session.TurnCount})

	tenantID, _ := types.TenantIDFromContext(ctx)
	docCtx, err := s.buildDocContext(ctx, tenantID, knowledgeID)
	if err != nil {
		return nil, err
	}
	kb, err := s.kb.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return nil, err
	}
	model, err := s.models.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return nil, err
	}

	done := session.TurnCount >= session.MaxTurns // hard cap, independent of model
	var nextQuestion string
	if !done {
		raw, err := s.askNext(ctx, model, docCtx, msgs)
		if err != nil {
			return nil, err
		}
		var q string
		done, q = parseAnswerDecision(raw)
		nextQuestion = q
		if done {
			// model signalled completion before the cap
		}
	}

	if done || nextQuestion == "" {
		msgs = append(msgs, types.SessionMessage{Role: "assistant", Content: "情境判断知识提取完成", Kind: types.SKSKindNotice, Turn: session.TurnCount})
		session.Status = types.SKSStatusCompleted
	} else {
		session.TurnCount++
		msgs = append(msgs, types.SessionMessage{Role: "assistant", Content: nextQuestion, Kind: types.SKSKindQuestion, Turn: session.TurnCount})
	}
	if err := session.SetMessages(msgs); err != nil {
		return nil, err
	}
	if err := s.repo.Update(ctx, session); err != nil {
		return nil, err
	}
	return s.toDTO(session)
}

// Finalize summarizes the Q&A into Markdown and creates a manual knowledge entry.
func (s *SituationalKnowledgeService) Finalize(
	ctx context.Context, kbID, knowledgeID, sessionID string,
) (*types.SituationalFinalizeResult, error) {
	session, err := s.loadSession(ctx, kbID, knowledgeID, sessionID)
	if err != nil {
		return nil, err
	}
	if session.GeneratedKnowledgeID != "" {
		// Idempotent: already generated, return the existing entry.
		title := ""
		if k, kerr := s.knowledge.GetKnowledgeByID(ctx, knowledgeID); kerr == nil && k != nil {
			title = situationalTitle(k.FileName)
		}
		return &types.SituationalFinalizeResult{KnowledgeID: session.GeneratedKnowledgeID, Title: title}, nil
	}
	if session.Status != types.SKSStatusActive && session.Status != types.SKSStatusCompleted {
		return nil, errors.NewConflictError("会话状态不可生成")
	}

	// Claim the row to avoid concurrent double creation.
	session.Status = types.SKSStatusExtracting
	if err := s.repo.Update(ctx, session); err != nil {
		return nil, err
	}

	knowledge, err := s.knowledge.GetKnowledgeByID(ctx, knowledgeID)
	if err != nil {
		return nil, err
	}
	msgs, _ := session.GetMessages()

	content, err := s.buildSummary(ctx, kbID, msgs)
	if err != nil {
		// Non-fatal: fall back to a template built from the Q&A.
		content = buildTemplateSummary(msgs)
	}

	title := situationalTitle(knowledge.FileName)
	payload := &types.ManualKnowledgePayload{
		Title:      title,
		Content:    content,
		Status:     types.ManualKnowledgeStatusPublish,
		FolderPath: knowledge.FolderPath,
	}
	created, err := s.manualMaker.CreateKnowledgeFromManual(ctx, kbID, payload, "situational")
	if err != nil {
		session.Status = types.SKSStatusCompleted
		session.ErrorMessage = err.Error()
		_ = s.repo.Update(ctx, session)
		return nil, err
	}

	session.Status = types.SKSStatusCompleted
	session.GeneratedKnowledgeID = created.ID
	_ = s.repo.Update(ctx, session)
	return &types.SituationalFinalizeResult{KnowledgeID: created.ID, Title: title}, nil
}

// Cancel soft-deletes the session without generating anything.
func (s *SituationalKnowledgeService) Cancel(ctx context.Context, kbID, knowledgeID, sessionID string) error {
	session, err := s.loadSession(ctx, kbID, knowledgeID, sessionID)
	if err != nil {
		return err
	}
	if session.GeneratedKnowledgeID != "" {
		return errors.NewConflictError("已生成文件，无法取消")
	}
	session.Status = types.SKSStatusCancelled
	if err := s.repo.Update(ctx, session); err != nil {
		return err
	}
	return s.repo.SoftDelete(ctx, session.TenantID, session.ID)
}

// Get returns a session DTO (used for restore).
func (s *SituationalKnowledgeService) Get(
	ctx context.Context, kbID, knowledgeID, sessionID string,
) (*types.SituationalSessionDTO, error) {
	var session *types.SituationalKnowledgeSession
	var err error
	if sessionID != "" {
		session, err = s.loadSession(ctx, kbID, knowledgeID, sessionID)
	} else {
		tenantID, _ := types.TenantIDFromContext(ctx)
		session, err = s.repo.GetLatestByKnowledgeID(ctx, tenantID, knowledgeID)
	}
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, errors.NewNotFoundError("会话不存在")
	}
	return s.toDTO(session)
}

// --- internals ---------------------------------------------------------

func (s *SituationalKnowledgeService) loadSession(
	ctx context.Context, kbID, knowledgeID, sessionID string,
) (*types.SituationalKnowledgeSession, error) {
	tenantID, _ := types.TenantIDFromContext(ctx)
	session, err := s.repo.GetByID(ctx, tenantID, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil || session.KnowledgeID != knowledgeID || session.KnowledgeBaseID != kbID {
		return nil, errors.NewNotFoundError("会话不存在")
	}
	return session, nil
}

func (s *SituationalKnowledgeService) buildDocContext(
	ctx context.Context, tenantID uint64, knowledgeID string,
) (string, error) {
	chunks, err := s.chunks.ListChunksByKnowledgeID(ctx, tenantID, knowledgeID)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, c := range chunks {
		if c == nil || strings.TrimSpace(c.Content) == "" {
			continue
		}
		b.WriteString(c.Content)
		b.WriteString("\n\n")
		if len([]rune(b.String())) >= sksMaxContextRunes {
			break
		}
	}
	out := strings.TrimSpace(b.String())
	if r := []rune(out); len(r) > sksMaxContextRunes {
		out = string(r[:sksMaxContextRunes])
	}
	return out, nil
}

func (s *SituationalKnowledgeService) askFirstQuestion(
	ctx context.Context, model chat.Chat, docCtx string,
) (string, error) {
	system := "你是资深老员工。基于以下文档内容，只问 1 个最能挖出隐性经验（判断依据、边界条件、踩坑经验）的问题；" +
		"不要问文档里已经写明的信息。只输出问题本身，不要编号，不要解释。"
	resp, err := model.Chat(types.WithLLMCallMetadata(ctx, "situational_first", ""), []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: "文档内容：\n" + docCtx},
	}, &chat.ChatOptions{Temperature: 0.5, MaxTokens: sksQuestionMaxTokens})
	if err != nil {
		return "", err
	}
	q := strings.TrimSpace(resp.Content)
	if q == "" {
		return "", errors.NewServiceUnavailableError("模型未返回问题")
	}
	return q, nil
}

func (s *SituationalKnowledgeService) askNext(
	ctx context.Context, model chat.Chat, docCtx string, history []types.SessionMessage,
) (string, error) {
	system := "你是资深老员工，正在通过追问把文档里没写的隐性经验问出来。" +
		"基于文档内容和已有问答，判断关键信息是否已经提取充分。" +
		"若已充分或再问价值不大，输出 JSON：{\"done\":true,\"question\":\"\"}；" +
		"否则输出 JSON：{\"done\":false,\"question\":\"下一个高价值问题\"}。只输出 JSON。"
	var sb strings.Builder
	sb.WriteString("文档内容：\n")
	sb.WriteString(docCtx)
	sb.WriteString("\n\n已有问答：\n")
	for _, m := range history {
		if m.Kind == types.SKSKindNotice {
			continue
		}
		sb.WriteString(m.Role)
		sb.WriteString(": ")
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	resp, err := model.Chat(types.WithLLMCallMetadata(ctx, "situational_next", ""), []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: sb.String()},
	}, &chat.ChatOptions{Temperature: 0.4, MaxTokens: sksQuestionMaxTokens})
	if err != nil {
		return "", err
	}
	return resp.Content, nil
}

func (s *SituationalKnowledgeService) buildSummary(
	ctx context.Context, kbID string, msgs []types.SessionMessage,
) (string, error) {
	kb, err := s.kb.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return "", err
	}
	model, err := s.models.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return "", err
	}
	system := "把下面这段围绕文档的问答整理成结构化 Markdown，只包含四个二级标题：" +
		"## 情境背景、## 关键判断、## 操作要点、## 隐性经验。内容必须来自问答，不要编造。"
	var sb strings.Builder
	for _, m := range msgs {
		if m.Kind == types.SKSKindNotice {
			continue
		}
		sb.WriteString(m.Role)
		sb.WriteString(": ")
		sb.WriteString(m.Content)
		sb.WriteString("\n")
	}
	resp, err := model.Chat(types.WithLLMCallMetadata(ctx, "situational_format", ""), []chat.Message{
		{Role: "system", Content: system},
		{Role: "user", Content: sb.String()},
	}, &chat.ChatOptions{Temperature: 0.3, MaxTokens: sksFormatMaxTokens})
	if err != nil {
		return "", err
	}
	out := strings.TrimSpace(resp.Content)
	if out == "" {
		return "", fmt.Errorf("empty summary")
	}
	return out, nil
}

func (s *SituationalKnowledgeService) toDTO(session *types.SituationalKnowledgeSession) (*types.SituationalSessionDTO, error) {
	msgs, err := session.GetMessages()
	if err != nil {
		return nil, err
	}
	return &types.SituationalSessionDTO{
		SessionID:   session.ID,
		Status:      session.Status,
		TurnCount:   session.TurnCount,
		MaxTurns:    session.MaxTurns,
		CanFinalize: session.Status == types.SKSStatusCompleted || session.TurnCount >= session.MaxTurns,
		Messages:    msgs,
	}, nil
}

// parseAnswerDecision extracts {done,question} from a model reply, tolerating
// code fences and falling back to the first line as a question.
func parseAnswerDecision(raw string) (done bool, question string) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "```json")
	cleaned = strings.TrimPrefix(cleaned, "```")
	cleaned = strings.TrimSuffix(cleaned, "```")
	cleaned = strings.TrimSpace(cleaned)
	var parsed struct {
		Done     bool   `json:"done"`
		Question string `json:"question"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err == nil {
		return parsed.Done, strings.TrimSpace(parsed.Question)
	}
	for _, line := range strings.Split(cleaned, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return false, t
		}
	}
	return false, ""
}

// situationalTitle strips the extension and appends the fixed suffix.
func situationalTitle(fileName string) string {
	base := strings.TrimSpace(fileName)
	if base == "" {
		return "文档情境判断知识"
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	if stem == "" {
		stem = base
	}
	return stem + "情境判断知识"
}

func buildTemplateSummary(msgs []types.SessionMessage) string {
	var b strings.Builder
	b.WriteString("## 情境背景\n\n")
	b.WriteString("## 关键判断\n\n")
	b.WriteString("## 操作要点\n\n")
	b.WriteString("## 隐性经验\n\n")
	for _, m := range msgs {
		if m.Kind == types.SKSKindAnswer {
			b.WriteString("- ")
			b.WriteString(m.Content)
			b.WriteString("\n")
		}
	}
	return b.String()
}

var _ interfaces.SituationalKnowledgeService = (*SituationalKnowledgeService)(nil)
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/application/service/ -run 'TestSKS|TestParseAnswerDecision|TestSituationalTitle' -v`
Expected: PASS (all service tests).

- [ ] **Step 5: Commit**

```bash
git add internal/application/service/situational_knowledge.go internal/application/service/situational_knowledge_test.go
git commit -m "feat(situational-knowledge): add conversational extraction service"
```

---

### Task 6: Handler + tests

**Files:**
- Create: `internal/handler/situational_knowledge.go`
- Create: `internal/handler/situational_knowledge_test.go`
- Modify: `internal/handler/knowledge.go` (struct field + constructor param)

**Interfaces:**
- Consumes: `interfaces.SituationalKnowledgeService`.
- Produces: handler methods `StartSituationalSession`, `AnswerSituationalQuestion`, `FinalizeSituationalSession`, `CancelSituationalSession`, `GetSituationalSession` on `*KnowledgeHandler`.

- [ ] **Step 1: Add the service field and constructor param**

In `internal/handler/knowledge.go`:
- In `type KnowledgeHandler struct { ... }`, add `situationalService interfaces.SituationalKnowledgeService` after `qualityService`.
- In `func NewKnowledgeHandler(...)`, add parameter `situationalService interfaces.SituationalKnowledgeService,` after `qualityService interfaces.KnowledgeQualityService,`, and in the returned struct add `situationalService: situationalService,`.

- [ ] **Step 2: Write the failing handler test**

Create `internal/handler/situational_knowledge_test.go`:

```go
package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/errors"
	middleware "github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type stubSKS struct {
	start    func(ctx context.Context, kbID, kid string) (*types.SituationalSessionDTO, error)
	answer   func(ctx context.Context, kbID, kid, sid, a string) (*types.SituationalSessionDTO, error)
	finalize func(ctx context.Context, kbID, kid, sid string) (*types.SituationalFinalizeResult, error)
	cancel   func(ctx context.Context, kbID, kid, sid string) error
	get      func(ctx context.Context, kbID, kid, sid string) (*types.SituationalSessionDTO, error)
}

func (s *stubSKS) Start(ctx context.Context, kbID, kid string) (*types.SituationalSessionDTO, error) {
	return s.start(ctx, kbID, kid)
}
func (s *stubSKS) Answer(ctx context.Context, kbID, kid, sid, a string) (*types.SituationalSessionDTO, error) {
	return s.answer(ctx, kbID, kid, sid, a)
}
func (s *stubSKS) Finalize(ctx context.Context, kbID, kid, sid string) (*types.SituationalFinalizeResult, error) {
	return s.finalize(ctx, kbID, kid, sid)
}
func (s *stubSKS) Cancel(ctx context.Context, kbID, kid, sid string) error { return s.cancel(ctx, kbID, kid, sid) }
func (s *stubSKS) Get(ctx context.Context, kbID, kid, sid string) (*types.SituationalSessionDTO, error) {
	return s.get(ctx, kbID, kid, sid)
}

func newSKSRouter(svc *stubSKS) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) { c.Set(types.TenantIDContextKey.String(), uint64(1)); c.Next() })
	h := &KnowledgeHandler{situationalService: svc}
	base := "/knowledge-bases/:id/knowledge/situational-knowledge/:knowledge_id"
	r.POST(base+"/start", h.StartSituationalSession)
	r.POST(base+"/:session_id/answer", h.AnswerSituationalQuestion)
	r.POST(base+"/:session_id/finalize", h.FinalizeSituationalSession)
	r.DELETE(base+"/:session_id", h.CancelSituationalSession)
	r.GET(base, h.GetSituationalSession)
	return r
}

func TestSKSHandlerStartOK(t *testing.T) {
	svc := &stubSKS{start: func(_ context.Context, kbID, kid string) (*types.SituationalSessionDTO, error) {
		return &types.SituationalSessionDTO{SessionID: "s1", Status: "active", TurnCount: 1, MaxTurns: 5}, nil
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb1/knowledge/situational-knowledge/k1/start", nil)
	newSKSRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"session_id":"s1"`) {
		t.Fatalf("got %d body=%s", w.Code, w.Body.String())
	}
}

func TestSKSHandlerStartMapsConflict(t *testing.T) {
	svc := &stubSKS{start: func(context.Context, string, string) (*types.SituationalSessionDTO, error) {
		return nil, errors.NewConflictError("文档尚未解析完成")
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb1/knowledge/situational-knowledge/k1/start", nil)
	newSKSRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestSKSHandlerAnswerRequiresBody(t *testing.T) {
	svc := &stubSKS{answer: func(_ context.Context, _, _, _, a string) (*types.SituationalSessionDTO, error) {
		if a != "因为历史原因" {
			t.Fatalf("answer not parsed: %q", a)
		}
		return &types.SituationalSessionDTO{SessionID: "s1", Status: "completed"}, nil
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/knowledge-bases/kb1/knowledge/situational-knowledge/k1/s1/answer",
		strings.NewReader(`{"answer":"因为历史原因"}`))
	req.Header.Set("Content-Type", "application/json")
	newSKSRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d body=%s", w.Code, w.Body.String())
	}
}
```

- [ ] **Step 3: Run to verify it fails**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/handler/ -run TestSKSHandler -v`
Expected: FAIL (undefined: StartSituationalSession / situationalService).

- [ ] **Step 4: Implement the handler**

Create `internal/handler/situational_knowledge.go`:

```go
package handler

import (
	"net/http"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
)

func (h *KnowledgeHandler) sksUnavailable(c *gin.Context) bool {
	if h.situationalService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("situational service unavailable"))
		return true
	}
	return false
}

// StartSituationalSession opens a session and returns the first question.
func (h *KnowledgeHandler) StartSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	kid := c.Param("knowledge_id")
	dto, err := h.situationalService.Start(ctx, kbID, kid)
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"kb_id": kbID, "knowledge_id": kid})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dto})
}

// AnswerSituationalQuestion records an answer and returns the next turn.
func (h *KnowledgeHandler) AnswerSituationalQuestion(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	kid := c.Param("knowledge_id")
	sid := c.Param("session_id")
	var body struct {
		Answer string `json:"answer"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(apperrors.NewValidationError("请求体无效"))
		return
	}
	dto, err := h.situationalService.Answer(ctx, kbID, kid, sid, body.Answer)
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"session_id": sid})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dto})
}

// FinalizeSituationalSession generates the knowledge entry.
func (h *KnowledgeHandler) FinalizeSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	res, err := h.situationalService.Finalize(ctx, c.Param("id"), c.Param("knowledge_id"), c.Param("session_id"))
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"session_id": c.Param("session_id")})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CancelSituationalSession aborts a session without generating.
func (h *KnowledgeHandler) CancelSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	if err := h.situationalService.Cancel(ctx, c.Param("id"), c.Param("knowledge_id"), c.Param("session_id")); err != nil {
		h.sksError(c, err, map[string]interface{}{"session_id": c.Param("session_id")})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetSituationalSession returns a session (restore).
func (h *KnowledgeHandler) GetSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	dto, err := h.situationalService.Get(ctx, c.Param("id"), c.Param("knowledge_id"), c.Query("session_id"))
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"knowledge_id": c.Param("knowledge_id")})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dto})
}

func (h *KnowledgeHandler) sksError(c *gin.Context, err error, fields map[string]interface{}) {
	logger.ErrorWithFields(c.Request.Context(), err, fields)
	if appErr, ok := apperrors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	_ = c.Error(apperrors.NewInternalServerError(err.Error()))
}
```

> **If `apperrors.AppError` is not the exported type name**, check `internal/errors/errors.go`: the constructor returns `*AppError`, so `errors.As(err, &appErr)` with `var appErr *apperrors.AppError` is correct.

- [ ] **Step 5: Run the handler tests**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/handler/ -run TestSKSHandler -v`
Expected: PASS (3 tests). The test helper mounts `middleware.ErrorHandler()`, which maps `AppError` to its HTTP status (409 for conflict).

- [ ] **Step 6: Commit**

```bash
git add internal/handler/situational_knowledge.go internal/handler/situational_knowledge_test.go internal/handler/knowledge.go
git commit -m "feat(situational-knowledge): add HTTP handlers"
```

---

### Task 7: Routes + DI wiring

**Files:**
- Modify: `internal/router/routes_knowledge.go` (inside the `kb` block, ~line 73-85)
- Modify: `internal/container/container.go` (repo ~line 176, service ~line 317)

**Interfaces:**
- Consumes: `handler.*` methods from Task 6; `service.NewSituationalKnowledgeService`.
- Produces: 5 live routes; DI graph resolves.

- [ ] **Step 1: Register routes**

In `internal/router/routes_knowledge.go`, inside the `{ ... }` block of the `kb` group (after the `kb.POST("/manual", ...)` line), add:

```go
		// 情境判断知识：上传解析后的会话式隐性经验提取。
		kbRead.GET("/situational-knowledge/:knowledge_id", g.Viewer(), g.KBAccessRead("id"), handler.GetSituationalSession)
		kb.POST("/situational-knowledge/:knowledge_id/start", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.StartSituationalSession)
		kb.POST("/situational-knowledge/:knowledge_id/:session_id/answer", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.AnswerSituationalQuestion)
		kb.POST("/situational-knowledge/:knowledge_id/:session_id/finalize", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.FinalizeSituationalSession)
		kb.DELETE("/situational-knowledge/:knowledge_id/:session_id", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.CancelSituationalSession)
```

- [ ] **Step 2: Register repo and service in the container**

In `internal/container/container.go`:
- After `must(container.Provide(repository.NewKnowledgeQualityRepository))` (~line 176) add:
  ```go
  must(container.Provide(repository.NewSituationalKnowledgeRepository))
  ```
- After the `KnowledgeQualityService` providers (~line 317-320) add:
  ```go
  must(container.Provide(service.NewSituationalKnowledgeService))
  must(container.Provide(func(s *service.SituationalKnowledgeService) interfaces.SituationalKnowledgeService { return s }))
  ```

> `NewSituationalKnowledgeService` takes the narrow interfaces declared in the service file. Wire them from the wide service/repository interfaces the container already provides. **The knowledge getter must be `interfaces.KnowledgeService`, NOT `interfaces.KnowledgeRepository`** — the repository's `GetKnowledgeByID(ctx, tenantID, id)` takes a tenant argument and does not match the narrow `GetKnowledgeByID(ctx, id)`; `KnowledgeService.GetKnowledgeByID(ctx, id)` does. Replace the bare `container.Provide(service.NewSituationalKnowledgeService)` with this explicit constructor provider:

```go
must(container.Provide(func(
	repo interfaces.SituationalKnowledgeRepository,
	knowledgeService interfaces.KnowledgeService,
	kbService interfaces.KnowledgeBaseService,
	chunkRepo interfaces.ChunkRepository,
	modelService interfaces.ModelService,
) interfaces.SituationalKnowledgeService {
	return service.NewSituationalKnowledgeService(repo, knowledgeService, kbService, chunkRepo, modelService, knowledgeService)
}))
```

(`interfaces.KnowledgeService` is passed twice: it satisfies both the `sksKnowledgeGetter` and `sksManualCreator` narrow interfaces because it declares `GetKnowledgeByID(ctx, id)` and `CreateKnowledgeFromManual(ctx, kbID, payload, channel)`.)

- [ ] **Step 3: Build the whole binary**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go build ./...`
Expected: exit 0.

- [ ] **Step 4: Run router + container tests**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/router/... ./internal/container/...`
Expected: PASS (route registration tests tolerate a nil `situationalService` on the zero-value handler).

- [ ] **Step 5: Commit**

```bash
git add internal/router/routes_knowledge.go internal/container/container.go
git commit -m "feat(situational-knowledge): wire routes and DI"
```

---

## Phase P3 — Frontend

### Task 8: API layer

**Files:**
- Modify: `frontend/src/api/knowledge-base/index.ts` (after `createManualKnowledge`, ~line 563)

**Interfaces:**
- Produces: `startSituationalSession`, `answerSituationalQuestion`, `finalizeSituationalSession`, `cancelSituationalSession`, `getSituationalSession`, and types `SituationalSessionDTO`, `SituationalMessage`, `SituationalFinalizeResult`.

- [ ] **Step 1: Add API functions and types**

Insert after the `createManualKnowledge` function:

```ts
// 情境判断知识（上传解析后的会话式隐性经验提取）
export interface SituationalMessage {
  role: 'assistant' | 'user';
  content: string;
  kind: 'question' | 'answer' | 'notice';
  turn: number;
}

export interface SituationalSessionDTO {
  session_id: string;
  status: 'active' | 'extracting' | 'completed' | 'cancelled' | 'failed';
  turn_count: number;
  max_turns: number;
  can_finalize: boolean;
  messages: SituationalMessage[];
}

export interface SituationalFinalizeResult {
  knowledge_id: string;
  title: string;
}

export function startSituationalSession(kbId: string, knowledgeId: string) {
  return post(`/api/v1/knowledge-bases/${kbId}/knowledge/situational-knowledge/${knowledgeId}/start`, {});
}

export function answerSituationalQuestion(
  kbId: string, knowledgeId: string, sessionId: string, answer: string,
) {
  return post(
    `/api/v1/knowledge-bases/${kbId}/knowledge/situational-knowledge/${knowledgeId}/${sessionId}/answer`,
    { answer },
  );
}

export function finalizeSituationalSession(kbId: string, knowledgeId: string, sessionId: string) {
  return post(
    `/api/v1/knowledge-bases/${kbId}/knowledge/situational-knowledge/${knowledgeId}/${sessionId}/finalize`,
    {},
  );
}

export function cancelSituationalSession(kbId: string, knowledgeId: string, sessionId: string) {
  return del(
    `/api/v1/knowledge-bases/${kbId}/knowledge/situational-knowledge/${knowledgeId}/${sessionId}`,
  );
}

export function getSituationalSession(kbId: string, knowledgeId: string, sessionId?: string) {
  const q = sessionId ? `?session_id=${encodeURIComponent(sessionId)}` : '';
  return get(
    `/api/v1/knowledge-bases/${kbId}/knowledge/situational-knowledge/${knowledgeId}${q}`,
  );
}
```

> `post`, `get`, `del` are already imported at the top of the file (`import { get, post, put, del, postUpload, getDown }`).

- [ ] **Step 2: Type-check**

Run: `cd frontend && npm run type-check`
Expected: exit 0 (new exports compile; no unused-symbol errors).

- [ ] **Step 3: Commit**

```bash
git add frontend/src/api/knowledge-base/index.ts
git commit -m "feat(situational-knowledge): add frontend API layer"
```

---

### Task 9: Pinia store + test

**Files:**
- Create: `frontend/src/stores/situationalKnowledge.ts`
- Create: `frontend/src/stores/situationalKnowledge.test.ts`

**Interfaces:**
- Produces: `useSituationalKnowledgeStore()` with state `visible`, `step: 'prompt' | 'dialog'`, `kbId`, `knowledgeId`, `session`, `loading`, `error`; actions `prompt(opts)`, `chooseYes()`, `chooseNo()`, `sendAnswer(text)`, `finalizeNow()`, `cancel()`, `reset()`.

- [ ] **Step 1: Write the store**

Create `frontend/src/stores/situationalKnowledge.ts`:

```ts
import { defineStore } from 'pinia'
import {
  startSituationalSession,
  answerSituationalQuestion,
  finalizeSituationalSession,
  cancelSituationalSession,
  type SituationalSessionDTO,
} from '@/api/knowledge-base'

export interface SituationalPromptOptions {
  kbId: string
  knowledgeId: string
  title?: string
  folderPath?: string
}

export const useSituationalKnowledgeStore = defineStore('situationalKnowledge', {
  state: () => ({
    visible: false,
    step: 'prompt' as 'prompt' | 'dialog',
    kbId: '',
    knowledgeId: '',
    title: '',
    session: null as SituationalSessionDTO | null,
    loading: false,
    error: '',
  }),
  actions: {
    prompt(opts: SituationalPromptOptions) {
      this.visible = true
      this.step = 'prompt'
      this.kbId = opts.kbId
      this.knowledgeId = opts.knowledgeId
      this.title = opts.title || ''
      this.session = null
      this.error = ''
    },
    chooseNo() {
      this.reset()
    },
    async chooseYes() {
      this.loading = true
      this.error = ''
      try {
        const res: any = await startSituationalSession(this.kbId, this.knowledgeId)
        this.session = (res?.data as SituationalSessionDTO) || null
        this.step = 'dialog'
      } catch (e: any) {
        this.error = e?.message || 'start failed'
        this.reset()
        throw e
      } finally {
        this.loading = false
      }
    },
    async sendAnswer(text: string) {
      if (!this.session) return
      this.loading = true
      this.error = ''
      try {
        const res: any = await answerSituationalQuestion(
          this.kbId, this.knowledgeId, this.session.session_id, text,
        )
        this.session = (res?.data as SituationalSessionDTO) || this.session
      } catch (e: any) {
        this.error = e?.message || 'answer failed'
      } finally {
        this.loading = false
      }
    },
    async finalizeNow() {
      if (!this.session) return null
      this.loading = true
      this.error = ''
      try {
        const res: any = await finalizeSituationalSession(
          this.kbId, this.knowledgeId, this.session.session_id,
        )
        return res?.data || null
      } catch (e: any) {
        this.error = e?.message || 'finalize failed'
        return null
      } finally {
        this.loading = false
      }
    },
    async cancel() {
      const sid = this.session?.session_id
      if (sid) {
        try { await cancelSituationalSession(this.kbId, this.knowledgeId, sid) } catch { /* ignore */ }
      }
      this.reset()
    },
    reset() {
      this.visible = false
      this.step = 'prompt'
      this.kbId = ''
      this.knowledgeId = ''
      this.title = ''
      this.session = null
      this.loading = false
      this.error = ''
    },
  },
})
```

- [ ] **Step 2: Write the store test**

Create `frontend/src/stores/situationalKnowledge.test.ts`:

```ts
import assert from 'node:assert/strict'
import { after, before, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer, type ViteDevServer } from 'vite'
import { createPinia } from 'pinia'

let server: ViteDevServer
let useSituationalKnowledgeStore: typeof import('./situationalKnowledge').useSituationalKnowledgeStore

before(async () => {
  server = await createServer({
    configFile: false,
    plugins: [{
      name: 'stub-sks-api', enforce: 'pre',
      resolveId(id) { if (id.endsWith('/api/knowledge-base') || id.endsWith('/api/knowledge-base/index')) return '\0sks-api' },
      load(id) {
        if (id === '\0sks-api') {
          return `
            export const startSituationalSession = async () => ({ data: { session_id: 's1', status: 'active', turn_count: 1, max_turns: 5, can_finalize: false, messages: [{ role: 'assistant', content: 'q1', kind: 'question', turn: 1 }] } });
            export const answerSituationalQuestion = async () => ({ data: { session_id: 's1', status: 'completed', turn_count: 1, max_turns: 5, can_finalize: true, messages: [{ role: 'assistant', content: '情境判断知识提取完成', kind: 'notice', turn: 1 }] } });
            export const finalizeSituationalSession = async () => ({ data: { knowledge_id: 'gen-1', title: 'x情境判断知识' } });
            export const cancelSituationalSession = async () => ({});
          `
        }
      },
    }],
    optimizeDeps: { noDiscovery: true, entries: [] },
    resolve: { alias: { '@': fileURLToPath(new URL('../', import.meta.url)) } },
    server: { middlewareMode: true, hmr: false }, appType: 'custom',
  })
  ;({ useSituationalKnowledgeStore } = await server.ssrLoadModule('/src/stores/situationalKnowledge.ts'))
})

after(async () => { await server?.close() })

// Pass an explicit pinia: the store is loaded through vite's own module graph,
// so setActivePinia from this file's pinia copy would not reach it (same
// convention as project.test.ts).
test('prompt then chooseYes opens dialog with first question', async () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  assert.equal(s.visible, true)
  assert.equal(s.step, 'prompt')
  await s.chooseYes()
  assert.equal(s.step, 'dialog')
  assert.equal(s.session?.messages[0].content, 'q1')
})

test('sendAnswer reaches completed and can_finalize', async () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  await s.chooseYes()
  await s.sendAnswer('因为历史原因')
  assert.equal(s.session?.status, 'completed')
  assert.equal(s.session?.can_finalize, true)
})

test('finalizeNow returns generated knowledge id', async () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  await s.chooseYes()
  const res: any = await s.finalizeNow()
  assert.equal(res.knowledge_id, 'gen-1')
})

test('chooseNo resets', () => {
  const s = useSituationalKnowledgeStore(createPinia())
  s.prompt({ kbId: 'kb1', knowledgeId: 'k1' })
  s.chooseNo()
  assert.equal(s.visible, false)
})
```

- [ ] **Step 3: Run the store test**

Run: `cd frontend && npx tsx --test src/stores/situationalKnowledge.test.ts`
Expected: PASS (4 tests).

- [ ] **Step 4: Commit**

```bash
git add frontend/src/stores/situationalKnowledge.ts frontend/src/stores/situationalKnowledge.test.ts
git commit -m "feat(situational-knowledge): add Pinia store with tests"
```

---

### Task 10: Dialog components (① prompt, ② chat)

**Files:**
- Create: `frontend/src/views/knowledge/components/SituationalPromptDialog.vue`
- Create: `frontend/src/views/knowledge/components/SituationalKnowledgeDialog.vue`

**Interfaces:**
- Consumes: `useSituationalKnowledgeStore()`.
- Produces: two self-contained dialogs bound to the store.

- [ ] **Step 1: Create the prompt dialog (①)**

Create `frontend/src/views/knowledge/components/SituationalPromptDialog.vue`:

```vue
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useSituationalKnowledgeStore } from '@/stores/situationalKnowledge'

const { t } = useI18n()
const store = useSituationalKnowledgeStore()
</script>

<template>
  <t-dialog
    :visible="store.visible && store.step === 'prompt'"
    :header="t('knowledgeBase.situational.promptTitle')"
    width="420px"
    :close-on-overlay-click="false"
    @close="store.chooseNo"
  >
    <div class="situational-prompt__actions">
      <t-button theme="default" @click="store.chooseNo">{{ t('knowledgeBase.situational.no') }}</t-button>
      <t-button theme="primary" :loading="store.loading" @click="store.chooseYes">
        {{ t('knowledgeBase.situational.yes') }}
      </t-button>
    </div>
  </t-dialog>
</template>

<style scoped>
.situational-prompt__actions {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
}
</style>
```

- [ ] **Step 2: Create the chat dialog (②)**

Create `frontend/src/views/knowledge/components/SituationalKnowledgeDialog.vue`:

```vue
<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { MessagePlugin } from 'tdesign-vue-next'
import { useSituationalKnowledgeStore } from '@/stores/situationalKnowledge'

const { t } = useI18n()
const store = useSituationalKnowledgeStore()
const input = ref('')
const scroller = ref<HTMLElement | null>(null)

const visible = computed({
  get: () => store.visible && store.step === 'dialog',
  set: (v: boolean) => { if (!v) store.cancel() },
})

const messages = computed(() => store.session?.messages || [])
const isActive = computed(() => store.session?.status === 'active')
const canConfirm = computed(() => store.session?.can_finalize === true)
const hasAnswer = computed(() => messages.value.some(m => m.kind === 'answer'))

watch(messages, async () => {
  await nextTick()
  if (scroller.value) scroller.value.scrollTop = scroller.value.scrollHeight
}, { deep: true })

const send = async () => {
  const text = input.value.trim()
  if (!text || store.loading) return
  input.value = ''
  await store.sendAnswer(text)
}

const confirm = async () => {
  const res: any = await store.finalizeNow()
  if (res) {
    MessagePlugin.success(t('knowledgeBase.situational.success'))
    store.reset()
  } else if (store.error) {
    MessagePlugin.error(t('knowledgeBase.situational.error'))
  }
}

const close = async () => {
  await store.cancel()
}
</script>

<template>
  <t-dialog
    v-model:visible="visible"
    :header="t('knowledgeBase.situational.dialogTitle')"
    width="560px"
    :close-on-overlay-click="false"
    :footer="false"
    @close="close"
  >
    <div ref="scroller" class="situational-chat">
      <div
        v-for="(m, i) in messages"
        :key="i"
        class="situational-chat__row"
        :class="`situational-chat__row--${m.role}`"
      >
        <div class="situational-chat__bubble" :class="{ 'is-notice': m.kind === 'notice' }">
          {{ m.content }}
        </div>
      </div>
      <div v-if="store.error" class="situational-chat__error">{{ store.error }}</div>
    </div>

    <div class="situational-chat__input">
      <t-textarea
        v-model="input"
        :placeholder="t('knowledgeBase.situational.inputPlaceholder')"
        :autosize="{ minRows: 2, maxRows: 5 }"
        :disabled="!isActive || store.loading"
        @keydown.enter.exact.prevent="send"
      />
      <t-button theme="primary" :loading="store.loading" :disabled="!isActive" @click="send">
        {{ t('knowledgeBase.situational.send') }}
      </t-button>
    </div>

    <div class="situational-chat__footer">
      <t-button theme="default" variant="outline" @click="close">
        {{ t('knowledgeBase.situational.cancel') }}
      </t-button>
      <t-button
        v-if="isActive && hasAnswer"
        theme="default"
        :loading="store.loading"
        @click="confirm"
      >
        {{ t('knowledgeBase.situational.endAndGenerate') }}
      </t-button>
      <t-button theme="primary" :disabled="!canConfirm" :loading="store.loading" @click="confirm">
        {{ t('knowledgeBase.situational.confirm') }}
      </t-button>
    </div>
  </t-dialog>
</template>

<style scoped>
.situational-chat { max-height: 360px; overflow-y: auto; padding: 4px; }
.situational-chat__row { display: flex; margin: 8px 0; }
.situational-chat__row--user { justify-content: flex-end; }
.situational-chat__bubble {
  max-width: 80%; padding: 8px 12px; border-radius: 8px;
  background: var(--td-bg-color-component, #f3f3f3); white-space: pre-wrap; line-height: 1.5;
}
.situational-chat__row--user .situational-chat__bubble { background: var(--td-brand-color-light, #e6f0ff); }
.situational-chat__bubble.is-notice { background: var(--td-success-color-light, #e8f8ee); color: var(--td-success-color, #2ba471); }
.situational-chat__error { color: var(--td-error-color, #d54941); font-size: 12px; margin-top: 8px; }
.situational-chat__input { display: flex; gap: 8px; margin-top: 12px; align-items: flex-end; }
.situational-chat__input :deep(.t-textarea) { flex: 1; }
.situational-chat__footer { display: flex; justify-content: flex-end; gap: 8px; margin-top: 12px; }
</style>
```

- [ ] **Step 3: Type-check**

Run: `cd frontend && npm run type-check`
Expected: exit 0.

- [ ] **Step 4: Commit**

```bash
git add frontend/src/views/knowledge/components/SituationalPromptDialog.vue frontend/src/views/knowledge/components/SituationalKnowledgeDialog.vue
git commit -m "feat(situational-knowledge): add prompt and chat dialogs"
```

---

### Task 11: Host component + App mount

**Files:**
- Create: `frontend/src/components/SituationalKnowledgeHost.vue`
- Modify: `frontend/src/App.vue` (import ~line 8, template ~line 284)

**Interfaces:**
- Consumes: the two dialogs from Task 10.

- [ ] **Step 1: Create the host**

Create `frontend/src/components/SituationalKnowledgeHost.vue`:

```vue
<script setup lang="ts">
import SituationalPromptDialog from '@/views/knowledge/components/SituationalPromptDialog.vue'
import SituationalKnowledgeDialog from '@/views/knowledge/components/SituationalKnowledgeDialog.vue'
</script>

<template>
  <SituationalPromptDialog />
  <SituationalKnowledgeDialog />
</template>
```

- [ ] **Step 2: Mount it in App.vue**

In `frontend/src/App.vue`:
- After `import UploadConfirmHost from '@/components/UploadConfirmHost.vue'` add:
  ```ts
  import SituationalKnowledgeHost from '@/components/SituationalKnowledgeHost.vue'
  ```
- In the template, after `<UploadConfirmHost />` add:
  ```html
  <SituationalKnowledgeHost />
  ```

- [ ] **Step 3: Type-check**

Run: `cd frontend && npm run type-check`
Expected: exit 0.

- [ ] **Step 4: Commit**

```bash
git add frontend/src/components/SituationalKnowledgeHost.vue frontend/src/App.vue
git commit -m "feat(situational-knowledge): mount dialogs globally"
```

---

### Task 12: Trigger wiring in KnowledgeBase.vue

**Files:**
- Modify: `frontend/src/views/knowledge/KnowledgeBase.vue` (imports, `handleUploadConfirmResult` ~line 1938, `updateStatus` poll loop ~line 1589-1599, refresh after finalize)

**Interfaces:**
- Consumes: `useSituationalKnowledgeStore` from Task 9.

- [ ] **Step 1: Import the store and add trigger state**

Near the other store imports (after `import { useUploadConfirmStore ... }` ~line 58), add:

```ts
import { useSituationalKnowledgeStore } from '@/stores/situationalKnowledge'
```

Near `const uploadConfirmStore = useUploadConfirmStore();` (~line 1865) add:

```ts
const situationalStore = useSituationalKnowledgeStore();
// Documents uploaded in this session that we still owe a situational prompt for.
const uploadBaselineIds = new Set<string>();
const situationalPrompted = new Set<string>();
```

- [ ] **Step 2: Capture the baseline before enqueue**

In `handleUploadConfirmResult` (~line 1938), at the top of the `files.length > 0` branch, before `enqueueUploads(...)`, record current ids:

```ts
  if (files.length > 0) {
    cardList.value.forEach(card => uploadBaselineIds.add(card.id));
    enqueueUploads(files, {
      processConfig,
      tagIds,
      targetFolder: result.targetFolder || ROOT_FOLDER_PATH,
    });
  }
```

- [ ] **Step 3: Trigger the prompt when a new document completes parsing**

In `updateStatus`, inside the `(result.data as KnowledgeCard[]).forEach((item: KnowledgeCard) => { ... })` block, after the existing `card.parse_status = parseStatus;` assignment (~line 1596), add:

```ts
          if (
            parseStatus === 'completed' &&
            !uploadBaselineIds.has(item.id) &&
            !situationalPrompted.has(item.id)
          ) {
            situationalPrompted.add(item.id);
            situationalStore.prompt({
              kbId: targetKbId,
              knowledgeId: item.id,
              title: card.title || card.file_name,
              folderPath: (card as any).folder_path,
            });
          }
```

> `targetKbId` is already in scope inside `updateStatus` (defined at the top of the polling closure).

- [ ] **Step 4: Refresh the list after finalize**

In the chat dialog's success path the store resets itself; to refresh the list, subscribe in `KnowledgeBase.vue`. Add after the `situationalStore` declaration:

```ts
import { watch } from 'vue';
watch(
  () => situationalStore.visible,
  (visible, prev) => {
    // Dialog closed after having a generated entry → refresh.
    if (prev === true && visible === false && !situationalStore.session) {
      resetPage();
      loadKnowledgeFiles(kbId.value);
    }
  },
);
```

> If `watch` is already imported at the top of the file, do not import it twice — reuse the existing import.

- [ ] **Step 5: Type-check**

Run: `cd frontend && npm run type-check`
Expected: exit 0. If `card.title`/`card.file_name` are possibly-undefined, the `||` chain already yields `string | undefined`; the store accepts `title?: string`.

- [ ] **Step 6: Commit**

```bash
git add frontend/src/views/knowledge/KnowledgeBase.vue
git commit -m "feat(situational-knowledge): trigger prompt after upload parse completion"
```

---

### Task 13: i18n for 6 locales

**Files:**
- Modify: `frontend/src/i18n/locales/zh-CN/knowledge.ts`
- Modify: `frontend/src/i18n/locales/zh-TW/knowledge.ts`
- Modify: `frontend/src/i18n/locales/en-US/knowledge.ts`
- Modify: `frontend/src/i18n/locales/ru-RU/knowledge.ts`
- Modify: `frontend/src/i18n/locales/ko-KR/knowledge.ts`
- Modify: `frontend/src/i18n/locales/ja-JP/knowledge.ts`

**Interfaces:**
- Produces: `knowledgeBase.situational.{promptTitle,yes,no,dialogTitle,inputPlaceholder,send,cancel,confirm,endAndGenerate,success,error}` in all 6 locales.

- [ ] **Step 1: Add zh-CN keys**

In `frontend/src/i18n/locales/zh-CN/knowledge.ts`, inside the `knowledgeBase` object (sibling of `quality`), add:

```ts
    situational: {
      promptTitle: '是否加入情境判断知识文件？',
      yes: '是',
      no: '否',
      dialogTitle: '情境判断知识提取',
      inputPlaceholder: '请输入你的回答…',
      send: '发送',
      cancel: '取消',
      confirm: '确定',
      endAndGenerate: '结束并生成',
      success: '情境判断知识已生成并加入知识库',
      error: '操作失败，请重试',
    },
```

- [ ] **Step 2: Add the other 5 locales**

Add the same `situational` block (translated) inside each `knowledgeBase` object:

zh-TW:
```ts
    situational: {
      promptTitle: '是否加入情境判斷知識檔案？',
      yes: '是',
      no: '否',
      dialogTitle: '情境判斷知識提取',
      inputPlaceholder: '請輸入你的回答…',
      send: '傳送',
      cancel: '取消',
      confirm: '確定',
      endAndGenerate: '結束並生成',
      success: '情境判斷知識已生成並加入知識庫',
      error: '操作失敗，請重試',
    },
```

en-US:
```ts
    situational: {
      promptTitle: 'Add a situational-knowledge file?',
      yes: 'Yes',
      no: 'No',
      dialogTitle: 'Situational knowledge extraction',
      inputPlaceholder: 'Type your answer…',
      send: 'Send',
      cancel: 'Cancel',
      confirm: 'Confirm',
      endAndGenerate: 'Finish & generate',
      success: 'Situational knowledge created and added to the knowledge base',
      error: 'Operation failed, please retry',
    },
```

ru-RU:
```ts
    situational: {
      promptTitle: 'Добавить файл ситуационных знаний?',
      yes: 'Да',
      no: 'Нет',
      dialogTitle: 'Извлечение ситуационных знаний',
      inputPlaceholder: 'Введите ответ…',
      send: 'Отправить',
      cancel: 'Отмена',
      confirm: 'Подтвердить',
      endAndGenerate: 'Завершить и создать',
      success: 'Ситуационные знания созданы и добавлены в базу знаний',
      error: 'Ошибка операции, повторите попытку',
    },
```

ko-KR:
```ts
    situational: {
      promptTitle: '상황 판단 지식 파일을 추가할까요?',
      yes: '예',
      no: '아니요',
      dialogTitle: '상황 판단 지식 추출',
      inputPlaceholder: '답변을 입력하세요…',
      send: '보내기',
      cancel: '취소',
      confirm: '확인',
      endAndGenerate: '종료 및 생성',
      success: '상황 판단 지식이 생성되어 지식 베이스에 추가되었습니다',
      error: '작업 실패, 다시 시도하세요',
    },
```

ja-JP:
```ts
    situational: {
      promptTitle: '状況判断知識ファイルを追加しますか？',
      yes: 'はい',
      no: 'いいえ',
      dialogTitle: '状況判断知識の抽出',
      inputPlaceholder: '回答を入力してください…',
      send: '送信',
      cancel: 'キャンセル',
      confirm: '確定',
      endAndGenerate: '終了して生成',
      success: '状況判断知識を生成し、ナレッジベースに追加しました',
      error: '操作に失敗しました。再試行してください',
    },
```

- [ ] **Step 3: Run the i18n key audit**

Run: `cd frontend && npm run check-i18n`
Expected: PASS (all 6 locales expose identical key sets).

- [ ] **Step 4: Commit**

```bash
git add frontend/src/i18n/locales/*/knowledge.ts
git commit -m "feat(situational-knowledge): add i18n for 6 locales"
```

---

## Phase P4 — Polish & verification

### Task 14: Full-suite verification

**Files:** none (verification only).

- [ ] **Step 1: Backend full test**

Run:
```bash
export PATH="/d/Config/mingw64/bin:$PATH"
CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/...
```
Expected: PASS. If unrelated packages fail on a pre-existing baseline, confirm by running the same on `master` before this branch and note it; do not mask new failures.

- [ ] **Step 2: Frontend test + type-check + i18n**

Run:
```bash
cd frontend
npm run test
npm run type-check
npm run check-i18n
```
Expected: all PASS.

- [ ] **Step 3: Manual smoke (documented, not automated)**

With the local stack up (ports 5433/6380/50051 per project memory):
1. Upload a file; wait for `parse_status=completed`.
2. Confirm the "是否加入情境判断知识文件？" dialog appears; click 是.
3. Answer 1–5 questions; observe the completion notice; click 确定.
4. Confirm a new document titled `<原文件名>情境判断知识` appears in the **same folder** and is searchable.

- [ ] **Step 4: Final commit (if any formatting/tidy changes)**

```bash
git add -A
git commit -m "test(situational-knowledge): verify end-to-end" || echo "nothing to commit"
```

---

## Self-Review Notes (already applied)

- **Spec coverage:** §3 data model → Tasks 1–3; §4 API/service → Tasks 4–7; §5 frontend → Tasks 8–13; §6 verification → Task 14. Recovery (`Get`) implemented in Task 5, exposed in Task 6/7/8.
- **Early-finish reconciliation:** the spec's "确定 disabled until completed" (Task 10 `canConfirm`) AND the brainstorming decision "allow early finish" are both honored — the active-state "结束并生成" button calls the same `finalizeNow()`; the primary 确定 unlocks only at completion.
- **Type consistency:** `SessionMessage`, `SituationalSessionDTO`, `SituationalFinalizeResult`, `SKSStatus*`, `SKSKind*` names are identical across types, service, handler, store, and API.
- **No placeholders:** every code step is complete; no TBDs remain.
- **Signatures verified against the repo:** `chat.Chat`/`chat.Message`/`chat.ChatOptions`, `types.ChatResponse.Content`, `types.Chunk{Content,ChunkIndex,ChunkType}`, `types.Knowledge{ID,KnowledgeBaseID,FileName,FolderPath,ParseStatus}`, `types.KnowledgeBase.SummaryModelID`, `types.ManualKnowledgePayload` (folder_path added), `types.WithExecutionTenant`/`TenantIDFromContext`/`WithLLMCallMetadata`, `errors.IsAppError`, `middleware.ErrorHandler`, `KnowledgeService.GetKnowledgeByID(ctx,id)` + `CreateKnowledgeFromManual`, `ChunkRepository.ListChunksByKnowledgeID(ctx,tenant,id)`, `ModelService.GetChatModel`.
- **DI wiring:** passes `interfaces.KnowledgeService` for both the knowledge getter and the manual creator (NOT `KnowledgeRepository`, whose `GetKnowledgeByID` takes a tenant arg); `KnowledgeBaseService`, `ChunkRepository`, `ModelService`, and the new repo round it out.
- **Frontend test harness:** mirrors `project.test.ts` (vite `ssrLoadModule` + explicit `createPinia()` argument; stub module matcher keyed on the resolved `/api/knowledge-base` suffix).
