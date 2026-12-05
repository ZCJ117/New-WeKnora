# WeKnora 文档质量治理 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 WeKnora 入库流水线中内建一套"文档即代码"质量治理：入库同步抓取结构快照、异步跑确定性规则产出质量报告、可配置的读时门禁、KB 治理面板与前端徽标/抽屉。

**Architecture:** 两阶段。阶段一在 `processChunks`（全文唯一在手时刻）同步解析 Markdown 结构快照落库；阶段二为 best-effort 异步子任务，等 `Profile.DocType` 就绪后按 Diátaxis 模板跑纯函数规则引擎，写回报告行与 `knowledges.quality_status`。门禁在读时按 KB 配置过滤（默认 advisory 不影响检索）。

**Tech Stack:** Go 1.26 + Gin + GORM（PostgreSQL / SQLite 双库）、asynq 任务队列、goldmark AST、gopkg.in/yaml.v3、Vue3 + TDesign。

**Spec:** `docs/superpowers/specs/2026-12-04-document-quality-governance-design.md`

## Global Constraints

- **迁移版本**：Postgres 最新 000142 → 新建 **000143**；SQLite 最新 000058 → 新建 **000059**；`expectedSQLiteMigrationVersion` 58 → **59**。
- **测试命令**（MinGW 需先把 `D:\Config\mingw64\bin` 放到 PATH 最前）：
  ```
  CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/quality/... ./internal/application/repository/... ./internal/application/service/... ./internal/handler/... ./internal/types/... ./internal/database/...
  ```
- **前端命令**：`npm run test`、`npm run type-check`、`npm run check-i18n`（6 locale 全绿）。
- **质量状态语义**：`''`=未检查（列默认，永不阻断）；`unknown`=检查失败/无快照（永不阻断）；`pass`/`warn` 允许；`fail` 仅在 enforce 模式被检索过滤。
- **错误分级**：`error` 级（确定性，可进硬门禁）；`warning` 级（提示，永不阻断）。
- **不误伤**：`generic` 类型不查必需章节；`metadata.title` 用 `Knowledge.Title` 兜底（不兜底 owner/sources）；门禁默认 advisory。
- **命名**：新包 `internal/quality`；任务类型常量 `TypeKnowledgeQuality = "knowledge:quality"`；挂 `QueueSummary`（enrichment 池）。
- **代码风格**：与相邻文件一致——注释用英文（与 `knowledge_profile.go`/`knowledge_auto_tag.go` 一致），导出符号需有注释。

---

## Phase P1 — 地基（迁移 + 类型 + 纯规则引擎）

### Task 1: 双库迁移 + 迁移对齐测试

**Files:**
- Create: `migrations/versioned/000143_knowledge_quality.up.sql`
- Create: `migrations/versioned/000143_knowledge_quality.down.sql`
- Create: `migrations/sqlite/000059_knowledge_quality.up.sql`
- Create: `migrations/sqlite/000059_knowledge_quality.down.sql`
- Modify: `internal/database/migration_sqlite_versioned_schema_test.go:21,55-94,96`

**Interfaces:**
- Produces: 表 `knowledge_quality_reports`、列 `knowledges.quality_status`/`quality_checked_at`、列 `knowledge_bases.quality_config`。

- [ ] **Step 1: 写 Postgres up 迁移**

`migrations/versioned/000143_knowledge_quality.up.sql`：

```sql
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT      NOT NULL,
    knowledge_id      VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status            VARCHAR(16) NOT NULL DEFAULT 'unknown',
    score             INTEGER     NOT NULL DEFAULT 0,
    doc_type          VARCHAR(32) NOT NULL DEFAULT '',
    doc_type_source   VARCHAR(16) NOT NULL DEFAULT '',
    error_count       INTEGER     NOT NULL DEFAULT 0,
    warning_count     INTEGER     NOT NULL DEFAULT 0,
    issues            JSONB       NOT NULL DEFAULT '[]',
    snapshot          JSONB       NOT NULL DEFAULT '{}',
    snapshot_version  INTEGER     NOT NULL DEFAULT 1,
    ruleset_version   INTEGER     NOT NULL DEFAULT 1,
    checked_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at        TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_kb      ON knowledge_quality_reports(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_status  ON knowledge_quality_reports(knowledge_base_id, status);
CREATE INDEX IF NOT EXISTS idx_quality_reports_tenant  ON knowledge_quality_reports(tenant_id);

ALTER TABLE knowledges ADD COLUMN quality_status     VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN quality_checked_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_knowledges_quality_status ON knowledges(quality_status);

ALTER TABLE knowledge_bases ADD COLUMN quality_config JSONB;
```

- [ ] **Step 2: 写 Postgres down 迁移**

`migrations/versioned/000143_knowledge_quality.down.sql`：

```sql
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS quality_config;
DROP INDEX IF EXISTS idx_knowledges_quality_status;
ALTER TABLE knowledges DROP COLUMN IF EXISTS quality_checked_at;
ALTER TABLE knowledges DROP COLUMN IF EXISTS quality_status;
DROP INDEX IF EXISTS idx_quality_reports_tenant;
DROP INDEX IF EXISTS idx_quality_reports_status;
DROP INDEX IF EXISTS idx_quality_reports_kb;
DROP INDEX IF EXISTS uq_quality_reports_knowledge;
DROP TABLE IF EXISTS knowledge_quality_reports;
```

- [ ] **Step 3: 写 SQLite up 迁移**

`migrations/sqlite/000059_knowledge_quality.up.sql`（`JSONB→TEXT`、`TIMESTAMPTZ→DATETIME`、`now()→CURRENT_TIMESTAMP`、`BIGINT→INTEGER`）：

```sql
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER     NOT NULL,
    knowledge_id      VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status            VARCHAR(16) NOT NULL DEFAULT 'unknown',
    score             INTEGER     NOT NULL DEFAULT 0,
    doc_type          VARCHAR(32) NOT NULL DEFAULT '',
    doc_type_source   VARCHAR(16) NOT NULL DEFAULT '',
    error_count       INTEGER     NOT NULL DEFAULT 0,
    warning_count     INTEGER     NOT NULL DEFAULT 0,
    issues            TEXT        NOT NULL DEFAULT '[]',
    snapshot          TEXT        NOT NULL DEFAULT '{}',
    snapshot_version  INTEGER     NOT NULL DEFAULT 1,
    ruleset_version   INTEGER     NOT NULL DEFAULT 1,
    checked_at        DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    created_at        DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at        DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_kb      ON knowledge_quality_reports(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_quality_reports_status  ON knowledge_quality_reports(knowledge_base_id, status);
CREATE INDEX IF NOT EXISTS idx_quality_reports_tenant  ON knowledge_quality_reports(tenant_id);

ALTER TABLE knowledges ADD COLUMN quality_status     VARCHAR(16) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN quality_checked_at DATETIME;
CREATE INDEX IF NOT EXISTS idx_knowledges_quality_status ON knowledges(quality_status);

ALTER TABLE knowledge_bases ADD COLUMN quality_config TEXT;
```

- [ ] **Step 4: 写 SQLite down 迁移**

`migrations/sqlite/000059_knowledge_quality.down.sql`：

```sql
ALTER TABLE knowledge_bases DROP COLUMN quality_config;
DROP INDEX IF EXISTS idx_knowledges_quality_status;
ALTER TABLE knowledges DROP COLUMN quality_checked_at;
ALTER TABLE knowledges DROP COLUMN quality_status;
DROP INDEX IF EXISTS idx_quality_reports_tenant;
DROP INDEX IF EXISTS idx_quality_reports_status;
DROP INDEX IF EXISTS idx_quality_reports_kb;
DROP INDEX IF EXISTS uq_quality_reports_knowledge;
DROP TABLE IF EXISTS knowledge_quality_reports;
```

- [ ] **Step 5: 更新迁移对齐测试**

`internal/database/migration_sqlite_versioned_schema_test.go`：

在 `versionedSQLiteTables` 切片末尾追加：

```go
	"credential_vault_items",
	"knowledge_quality_reports", // 000059
```

在 `versionedSQLiteColumns["knowledges"]` 的值末尾追加两列（注意该值已含 lifecycle 等，用逗号续写）：

```go
	"knowledges": {
		"pending_subtasks_count", "profile",
		"lifecycle_status", "valid_from", "valid_to", "superseded_by", "lifecycle_note",
		"uploader_id",
		"quality_status", "quality_checked_at", // 000059
	},
```

在 `versionedSQLiteColumns["knowledge_bases"]` 追加：

```go
	"knowledge_bases": {"profile_config", "generated_profile", "quality_config"}, // 000101, 000059
```

把 `expectedSQLiteMigrationVersion` 从 `58` 改为 `59`：

```go
const expectedSQLiteMigrationVersion = 59
```

- [ ] **Step 6: 运行迁移测试，验证通过**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/database/... -run TestSQLiteMigrations -v`
Expected: PASS（fresh + upgrade 两条路径均到 version 59）。

- [ ] **Step 7: Commit**

```bash
git add migrations/versioned/000143_knowledge_quality.*.sql migrations/sqlite/000059_knowledge_quality.*.sql internal/database/migration_sqlite_versioned_schema_test.go
git commit -m "feat(quality): add knowledge_quality_reports migrations (PG 143 / SQLite 59)"
```

---

### Task 2: 类型层 — quality.go + Knowledge/KB 字段

**Files:**
- Create: `internal/types/quality.go`
- Modify: `internal/types/knowledge.go`（Knowledge 结构体加两字段，约 L275 后）
- Modify: `internal/types/knowledgebase.go`（KnowledgeBase 加 `QualityConfig` 字段约 L118 后；`KnowledgeBaseConfig` 加字段约 L183 后）

**Interfaces:**
- Produces:
  - 常量：`QualityStatusUnknown/Pass/Warn/Fail`、`QualitySeverityError/Warning`、`QualityCategoryStructure/Metadata/Link`、`QualityDocTypeTutorial/HowTo/Reference/Explanation/Generic`、`QualityDocTypeSourceUser/Model/Heuristic/Default`
  - 结构：`Heading`、`Section`、`Link`、`CodeFence`、`Placeholder`、`Outline`（实现 `driver.Valuer`/`sql.Scanner`）、`Issue`、`Report`、`KnowledgeQualityReport`（GORM 行 + API 形状）、`KnowledgeQualityConfig`（Valuer/Scanner + `IsEnabled`/`EffectiveGateMode`）、`QualityReportFilter`
  - `Knowledge.QualityStatus string`、`Knowledge.QualityCheckedAt *time.Time`
  - `KnowledgeBase.QualityConfig *KnowledgeQualityConfig`、`KnowledgeBaseConfig.QualityConfig *KnowledgeQualityConfig`

- [ ] **Step 1: 写失败测试**

`internal/types/quality_test.go`：

```go
package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeQualityConfigDefaults(t *testing.T) {
	var nilCfg *KnowledgeQualityConfig
	assert.True(t, nilCfg.IsEnabled(), "nil config must default to enabled")
	assert.Equal(t, "advisory", nilCfg.EffectiveGateMode())

	disabled := false
	off := &KnowledgeQualityConfig{Enabled: &disabled}
	assert.False(t, off.IsEnabled())

	enforce := &KnowledgeQualityConfig{GateMode: "enforce"}
	assert.Equal(t, "enforce", enforce.EffectiveGateMode())
	assert.True(t, enforce.IsEnabled())
}

func TestKnowledgeQualityConfigValueScan(t *testing.T) {
	enabled := true
	original := KnowledgeQualityConfig{
		Enabled:          &enabled,
		GateMode:         "enforce",
		RequiredMetadata: []string{"type", "owner"},
		RequiredSections: map[string][]string{"how-to": {"目标", "步骤"}},
	}
	v, err := original.Value()
	require.NoError(t, err)

	var restored KnowledgeQualityConfig
	require.NoError(t, restored.Scan(v))
	assert.Equal(t, original.GateMode, restored.GateMode)
	assert.Equal(t, original.RequiredMetadata, restored.RequiredMetadata)
	assert.Equal(t, original.RequiredSections, restored.RequiredSections)
}

func TestOutlineValueScanRoundTrip(t *testing.T) {
	outline := &Outline{
		HeadingCount: 2,
		Headings:     []Heading{{Level: 1, Text: "标题", Line: 1}},
		CharCount:    120,
	}
	v, err := outline.Value()
	require.NoError(t, err)

	var restored Outline
	require.NoError(t, restored.Scan(v))
	assert.Equal(t, outline.HeadingCount, restored.HeadingCount)
	assert.Equal(t, outline.Headings[0].Text, restored.Headings[0].Text)
}

func TestNilOutlineValueIsNull(t *testing.T) {
	var outline *Outline
	v, err := outline.Value()
	require.NoError(t, err)
	assert.Nil(t, v)
}

func TestKnowledgeQualityReportJSONShape(t *testing.T) {
	row := KnowledgeQualityReport{
		KnowledgeID: "k1", Status: QualityStatusFail, Score: 62,
		DocType: QualityDocTypeHowTo, DocTypeSource: QualityDocTypeSourceModel,
		ErrorCount: 1, Issues: IssueList{{Code: "structure.missing_section", Severity: QualitySeverityError}},
	}
	raw, err := json.Marshal(row)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, "fail", decoded["status"])
	assert.Equal(t, "k1", decoded["knowledge_id"])
	issues, ok := decoded["issues"].([]any)
	require.True(t, ok, "issues must serialize as a JSON array")
	assert.Len(t, issues, 1)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/types/ -run 'TestKnowledgeQuality|TestOutline|TestNilOutline|TestKnowledgeQualityReport' -v`
Expected: FAIL — `undefined: KnowledgeQualityConfig` 等。

- [ ] **Step 3: 创建 `internal/types/quality.go`**

```go
package types

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"
)

// Quality status values persisted on Knowledge.QualityStatus and the report row.
// The empty string is deliberately NOT a constant: it is the column default and
// means "never checked", distinct from QualityStatusUnknown (checked, but the
// evaluation could not complete).
const (
	QualityStatusUnknown = "unknown"
	QualityStatusPass    = "pass"
	QualityStatusWarn    = "warn"
	QualityStatusFail    = "fail"
)

// Quality issue severities. Only error-level issues can gate retrieval.
const (
	QualitySeverityError   = "error"
	QualitySeverityWarning = "warning"
)

// Quality issue categories.
const (
	QualityCategoryStructure = "structure"
	QualityCategoryMetadata  = "metadata"
	QualityCategoryLink      = "link"
)

// Diátaxis document types plus the generic fallback (no required-section check).
const (
	QualityDocTypeTutorial    = "tutorial"
	QualityDocTypeHowTo       = "how-to"
	QualityDocTypeReference   = "reference"
	QualityDocTypeExplanation = "explanation"
	QualityDocTypeGeneric     = "generic"
)

// How the document type was resolved.
const (
	QualityDocTypeSourceUser      = "user"
	QualityDocTypeSourceModel     = "model"
	QualityDocTypeSourceHeuristic = "heuristic"
	QualityDocTypeSourceDefault   = "default"
)

// Heading is one markdown heading. Parent is the index of the enclosing
// heading in Outline.Headings, or -1 at the root.
type Heading struct {
	Level  int    `json:"level"`
	Text   string `json:"text"`
	Line   int    `json:"line"`
	Parent int    `json:"parent"`
}

// Section is the body between one heading and the next same-or-higher heading.
type Section struct {
	HeadingIndex int    `json:"heading_index"`
	Title        string `json:"title"`
	Level        int    `json:"level"`
	Line         int    `json:"line"`
	CharCount    int    `json:"char_count"`
	IsEmpty      bool   `json:"is_empty"`
}

// Link is one markdown link or image. Kind is internal|anchor|external|mailto|image.
type Link struct {
	Text   string `json:"text"`
	Target string `json:"target"`
	Line   int    `json:"line"`
	Kind   string `json:"kind"`
}

// CodeFence records one fenced code block and whether it was closed.
type CodeFence struct {
	Info   string `json:"info"`
	Line   int    `json:"line"`
	Closed bool   `json:"closed"`
}

// Placeholder is a hit on the placeholder-text scan (TODO/TBD/待补充/…).
type Placeholder struct {
	Text string `json:"text"`
	Line int    `json:"line"`
	Kind string `json:"kind"`
}

// Outline is the structural snapshot of one document. It records facts only and
// is re-evaluated by any rule set without re-parsing.
type Outline struct {
	HeadingCount   int            `json:"heading_count"`
	MaxDepth       int            `json:"max_depth"`
	Headings       []Heading      `json:"headings"`
	Sections       []Section      `json:"sections"`
	Links          []Link         `json:"links"`
	CodeFences     []CodeFence    `json:"code_fences"`
	Placeholders   []Placeholder  `json:"placeholders"`
	CharCount      int            `json:"char_count"`
	HasFrontmatter bool           `json:"has_frontmatter"`
	Frontmatter    map[string]any `json:"frontmatter,omitempty"`
}

// Value implements driver.Valuer. A nil *Outline stores SQL NULL.
func (o *Outline) Value() (driver.Value, error) {
	if o == nil {
		return nil, nil
	}
	return json.Marshal(o)
}

// Scan implements sql.Scanner.
func (o *Outline) Scan(value interface{}) error {
	return scanQualityJSON(value, o)
}

// Issue is one problem found by the rule engine.
type Issue struct {
	Code       string `json:"code"`
	Severity   string `json:"severity"`
	Category   string `json:"category"`
	Message    string `json:"message"`
	Detail     string `json:"detail,omitempty"`
	Line       int    `json:"line,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
	Fixable    bool   `json:"fixable,omitempty"`
}

// IssueList is a JSON-serializable slice persisted in the report row.
type IssueList []Issue

// Value implements driver.Valuer.
func (l IssueList) Value() (driver.Value, error) {
	if l == nil {
		return []byte("[]"), nil
	}
	return json.Marshal(l)
}

// Scan implements sql.Scanner.
func (l *IssueList) Scan(value interface{}) error {
	return scanQualityJSON(value, l)
}

// Report is the pure engine output (no IDs or timestamps).
type Report struct {
	Status         string    `json:"status"`
	Score          int       `json:"score"`
	DocType        string    `json:"doc_type"`
	DocTypeSource  string    `json:"doc_type_source"`
	Issues         IssueList `json:"issues"`
	ErrorCount     int       `json:"error_count"`
	WarningCount   int       `json:"warning_count"`
	RulesetVersion int       `json:"ruleset_version"`
}

// KnowledgeQualityReport is the persisted row and the API response shape. The
// snapshot column is intentionally not exposed (json:"-") to keep the payload
// small; it is read back only by the evaluator.
type KnowledgeQualityReport struct {
	ID              string     `json:"-"                    gorm:"column:id;type:varchar(36);primaryKey"`
	TenantID        uint64     `json:"-"                    gorm:"column:tenant_id"`
	KnowledgeID     string     `json:"knowledge_id"         gorm:"column:knowledge_id;type:varchar(36)"`
	KnowledgeBaseID string     `json:"knowledge_base_id"    gorm:"column:knowledge_base_id;type:varchar(36)"`
	Status          string     `json:"status"               gorm:"column:status;type:varchar(16);default:'unknown'"`
	Score           int        `json:"score"                gorm:"column:score;default:0"`
	DocType         string     `json:"doc_type"             gorm:"column:doc_type;type:varchar(32)"`
	DocTypeSource   string     `json:"doc_type_source"      gorm:"column:doc_type_source;type:varchar(16)"`
	ErrorCount      int        `json:"error_count"          gorm:"column:error_count;default:0"`
	WarningCount    int        `json:"warning_count"        gorm:"column:warning_count;default:0"`
	Issues          IssueList  `json:"issues"               gorm:"column:issues;type:json"`
	Snapshot        *Outline   `json:"-"                    gorm:"column:snapshot;type:json"`
	SnapshotVersion int        `json:"-"                    gorm:"column:snapshot_version;default:1"`
	RulesetVersion  int        `json:"ruleset_version"      gorm:"column:ruleset_version;default:1"`
	CheckedAt       time.Time  `json:"checked_at"           gorm:"column:checked_at"`
	CreatedAt       time.Time  `json:"-"                    gorm:"column:created_at"`
	UpdatedAt       time.Time  `json:"-"                    gorm:"column:updated_at"`
	DeletedAt       *time.Time `json:"-"                    gorm:"column:deleted_at"`
}

// KnowledgeBaseQualityOverview is the KB-level governance summary.
type KnowledgeBaseQualityOverview struct {
	Total      int            `json:"total"`
	Checked    int            `json:"checked"`
	Unchecked  int            `json:"unchecked"`
	Pass       int            `json:"pass"`
	Warn       int            `json:"warn"`
	Fail       int            `json:"fail"`
	PassRate   float64        `json:"pass_rate"`
	ByCategory map[string]int `json:"by_category"`
	TopIssues  []NamedCount   `json:"top_issues"`
	GateMode   string         `json:"gate_mode"`
}

// QualityReportFilter narrows ListByKB.
type QualityReportFilter struct {
	Status []string
	Offset int
	Limit  int
}

// KnowledgeQualityConfig controls per-KB document quality governance. A nil
// config means "inherit the global default (enabled, advisory)".
type KnowledgeQualityConfig struct {
	// Enabled turns automatic quality evaluation on ingest. nil = inherit (on).
	Enabled *bool `json:"enabled,omitempty"`
	// GateMode is "advisory" (default, report only) or "enforce".
	GateMode string `json:"gate_mode,omitempty"`
	// RequiredMetadata overrides the default required frontmatter keys.
	RequiredMetadata []string `json:"required_metadata,omitempty"`
	// RequiredSections overrides the built-in Diátaxis templates, keyed by doc type.
	RequiredSections map[string][]string `json:"required_sections,omitempty"`
}

// IsEnabled reports whether evaluation is on, treating nil/unset as on.
func (c *KnowledgeQualityConfig) IsEnabled() bool {
	return c == nil || c.Enabled == nil || *c.Enabled
}

// EffectiveGateMode returns "advisory" unless explicitly "enforce".
func (c *KnowledgeQualityConfig) EffectiveGateMode() string {
	if c != nil && c.GateMode == "enforce" {
		return "enforce"
	}
	return "advisory"
}

// Value implements driver.Valuer.
func (c KnowledgeQualityConfig) Value() (driver.Value, error) { return json.Marshal(c) }

// Scan implements sql.Scanner.
func (c *KnowledgeQualityConfig) Scan(value interface{}) error {
	return scanJSONColumn(value, c, "knowledge quality config")
}

func scanQualityJSON(value interface{}, target interface{}) error {
	if value == nil {
		return nil
	}
	var b []byte
	switch v := value.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	default:
		return errors.New("unsupported quality JSON column type")
	}
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, target)
}
```

> 注：`NamedCount` 已存在于 `internal/types/knowledgebase_profile.go`（复用，勿重复定义）。

- [ ] **Step 4: 给 `Knowledge` 加两字段**

`internal/types/knowledge.go`，在 `LifecycleNote` 字段（约 L275）之后插入：

```go
	// QualityStatus is the latest document-quality verdict; the empty string
	// means "never checked" (column default). Only QualityStatusFail can be
	// gated out of retrieval, and only when the KB enables enforce mode.
	QualityStatus string `json:"quality_status" gorm:"type:varchar(16);not null;default:'';index" extensions:"x-agent"`
	// QualityCheckedAt is when the current quality report was produced; nil
	// means the document has never been checked.
	QualityCheckedAt *time.Time `json:"quality_checked_at,omitempty" gorm:"column:quality_checked_at"`
```

- [ ] **Step 5: 给 `KnowledgeBase` 与 `KnowledgeBaseConfig` 加字段**

`internal/types/knowledgebase.go`，在 `ProfileConfig` 字段（约 L118）后插入：

```go
	// QualityConfig controls per-KB document quality governance (evaluation on
	// ingest, gate mode, metadata/section overrides). nil means "inherit the
	// global default: enabled, advisory".
	QualityConfig *KnowledgeQualityConfig `yaml:"quality_config" json:"quality_config" gorm:"column:quality_config;type:json" extensions:"x-agent,x-agent-detail"` //nolint:lll // one-line struct tag
```

在同文件 `KnowledgeBaseConfig` 内（`ProfileConfig` 字段约 L183 后）插入：

```go
	// QualityConfig replaces the document-quality settings when set. nil means
	// no change on update.
	QualityConfig *KnowledgeQualityConfig `yaml:"quality_config" json:"quality_config,omitempty"`
```

- [ ] **Step 6: 运行测试确认通过**

Run: `go test ./internal/types/ -run 'TestKnowledgeQuality|TestOutline|TestNilOutline' -v`
Expected: PASS。

- [ ] **Step 7: 编译整个 types 包**

Run: `go build ./internal/types/...`
Expected: 无错误。

- [ ] **Step 8: Commit**

```bash
git add internal/types/quality.go internal/types/quality_test.go internal/types/knowledge.go internal/types/knowledgebase.go
git commit -m "feat(quality): add quality types, config and Knowledge/KB fields"
```

---

### Task 3: 纯规则引擎 — Outline 解析

**Files:**
- Create: `internal/quality/outline.go`
- Create: `internal/quality/outline_test.go`

**Interfaces:**
- Consumes: `types.Outline` 等（Task 2）。
- Produces: `func ParseOutline(md string) *types.Outline`；包内辅助 `lineIndex`/`collectText`。

- [ ] **Step 1: 写失败测试**

`internal/quality/outline_test.go`：

```go
package quality

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseOutlineHeadingsAndSections(t *testing.T) {
	md := `# 标题

正文内容足够长，用来占位描述这一段落的实际含义与用途。

## 目标

这一节说明操作目标。

## 前置条件

这一节说明前置条件。
`
	outline := ParseOutline(md)
	require.NotNil(t, outline)
	assert.Equal(t, 3, outline.HeadingCount)
	assert.Equal(t, 2, outline.MaxDepth)
	require.Len(t, outline.Headings, 3)
	assert.Equal(t, "标题", outline.Headings[0].Text)
	assert.Equal(t, 1, outline.Headings[0].Level)
	assert.Equal(t, -1, outline.Headings[0].Parent)
	assert.Equal(t, 0, outline.Headings[1].Parent) // 目标 的父是 标题
	require.Len(t, outline.Sections, 3)
}

func TestParseOutlineHeadingSkip(t *testing.T) {
	md := "# A\n\n正文\n\n### C\n\n更多正文\n"
	outline := ParseOutline(md)
	require.Len(t, outline.Headings, 2)
	assert.Equal(t, 1, outline.Headings[0].Level)
	assert.Equal(t, 3, outline.Headings[1].Level) // 1→3 跳级
}

func TestParseOutlineEmptySection(t *testing.T) {
	md := "## 空章节\n\n## 有内容\n\n这里有足够多的内容用来判断非空章节存在性。\n"
	outline := ParseOutline(md)
	require.Len(t, outline.Sections, 2)
	assert.True(t, outline.Sections[0].IsEmpty, "空章节应判为空")
	assert.False(t, outline.Sections[1].IsEmpty)
}

func TestParseOutlineCodeFenceUnclosed(t *testing.T) {
	md := "# 标题\n\n```go\nfmt.Println(\"hi\")\n"
	outline := ParseOutline(md)
	require.Len(t, outline.CodeFences, 1)
	assert.False(t, outline.CodeFences[0].Closed)
	assert.Equal(t, "go", outline.CodeFences[0].Info)
}

func TestParseOutlinePlaceholderInCodeNotFlagged(t *testing.T) {
	md := "# 标题\n\n```\nTODO inside code\n```\n\n正文里有 TODO 占位。\n"
	outline := ParseOutline(md)
	require.Len(t, outline.Placeholders, 1, "代码块内的 TODO 不应计入")
	assert.Equal(t, 6, outline.Placeholders[0].Line)
}

func TestParseOutlineLinks(t *testing.T) {
	md := "# 标题\n\n[内链](#目标) [外链](https://x.com) [邮件](mailto:a@b.com) ![图](img.png)\n"
	outline := ParseOutline(md)
	require.Len(t, outline.Links, 4)
	assert.Equal(t, "anchor", outline.Links[0].Kind)
	assert.Equal(t, "external", outline.Links[1].Kind)
	assert.Equal(t, "mailto", outline.Links[2].Kind)
	assert.Equal(t, "image", outline.Links[3].Kind)
}

func TestParseOutlineFrontmatter(t *testing.T) {
	md := "---\ntype: how-to\ntitle: 配置单点登录\n---\n\n# 配置\n\n正文\n"
	outline := ParseOutline(md)
	assert.True(t, outline.HasFrontmatter)
	assert.Equal(t, "how-to", outline.Frontmatter["type"])
	assert.Equal(t, "配置单点登录", outline.Frontmatter["title"])
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/quality/ -run TestParseOutline -v`
Expected: FAIL — `undefined: ParseOutline`。

- [ ] **Step 3: 实现 `internal/quality/outline.go`**

```go
// Package quality implements the pure, IO-free document-quality rule engine.
// It parses a markdown document into a structural Outline and evaluates it
// against Diátaxis templates and metadata rules. It never touches the database
// or the network.
package quality

import (
	"bytes"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"gopkg.in/yaml.v3"
)

// emptySectionRuneThreshold is the trimmed rune count below which a section is
// treated as empty.
const emptySectionRuneThreshold = 20

var placeholderRegex = regexp.MustCompile(`(?i)\bTODO\b|\bTBD\b|待补充|待完善|lorem ipsum|\bxxx+\b`)

// ParseOutline walks the markdown once and records structural facts.
func ParseOutline(md string) *types.Outline {
	src := []byte(md)
	li := buildLineIndex(src)
	body, frontmatter, hasFM := splitFrontmatter(md)

	outline := &types.Outline{
		CharCount:      utf8.RuneCountInString(body),
		HasFrontmatter: hasFM,
		Frontmatter:    frontmatter,
	}

	doc := goldmark.DefaultParser().Parse(text.NewReader(src))

	// Headings + stack-based parent computation.
	var stack []int // indexes into outline.Headings
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if h, ok := node.(*ast.Heading); ok {
			off := firstTextOffset(h)
			idx := len(outline.Headings)
			parent := -1
			for len(stack) > 0 && outline.Headings[stack[len(stack)-1]].Level >= h.Level {
				stack = stack[:len(stack)-1]
			}
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			}
			outline.Headings = append(outline.Headings, types.Heading{
				Level:  h.Level,
				Text:   collectText(src, h),
				Line:   li.at(off),
				Parent: parent,
			})
			stack = append(stack, idx)
			if h.Level > outline.MaxDepth {
				outline.MaxDepth = h.Level
			}
		}
		return ast.WalkContinue, nil
	})
	outline.HeadingCount = len(outline.Headings)

	outline.Sections = buildSections(body, outline.Headings)

	// Links + images.
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Link:
			outline.Links = append(outline.Links, types.Link{
				Text:   collectText(src, n),
				Target: string(n.Destination),
				Line:   li.at(firstTextOffset(n)),
				Kind:   classifyLink(string(n.Destination), false),
			})
		case *ast.Image:
			outline.Links = append(outline.Links, types.Link{
				Text:   collectText(src, n),
				Target: string(n.Destination),
				Line:   li.at(firstTextOffset(n)),
				Kind:   "image",
			})
		}
		return ast.WalkContinue, nil
	})

	outline.CodeFences = scanFences(src)
	outline.Placeholders = scanPlaceholders(src, li, doc)
	return outline
}

// splitFrontmatter strips a leading YAML block delimited by --- lines.
func splitFrontmatter(md string) (body string, fm map[string]any, has bool) {
	if !strings.HasPrefix(md, "---") {
		return md, nil, false
	}
	rest := md[3:]
	if i := strings.IndexByte(rest, '\n'); i < 0 {
		return md, nil, false
	} else {
		rest = rest[i+1:]
	}
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return md, nil, false
	}
	block := rest[:end]
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(block), &parsed); err != nil {
		return md, nil, false
	}
	after := rest[end+4:]
	return strings.TrimPrefix(after, "\n"), parsed, true
}

func buildSections(body string, headings []types.Heading) []types.Section {
	if len(headings) == 0 {
		return nil
	}
	lines := strings.Split(body, "\n")
	sections := make([]types.Section, 0, len(headings))
	for i, h := range headings {
		start := h.Line // 1-based line of the heading itself
		end := len(lines) + 1
		for j := i + 1; j < len(headings); j++ {
			if headings[j].Level <= h.Level {
				end = headings[j].Line
				break
			}
		}
		text := sectionText(lines, start, end)
		charCount := utf8.RuneCountInString(text)
		sections = append(sections, types.Section{
			HeadingIndex: i,
			Title:        h.Text,
			Level:        h.Level,
			Line:         h.Line,
			CharCount:    charCount,
			IsEmpty:      charCount < emptySectionRuneThreshold,
		})
	}
	return sections
}

// sectionText returns the body strictly between the heading line (exclusive)
// and the next boundary line (exclusive), using 1-based line numbers.
func sectionText(lines []string, headingLine, nextLine int) string {
	from := headingLine // 0-based index of the line after the heading
	to := nextLine - 1
	if from < 0 {
		from = 0
	}
	if to > len(lines) {
		to = len(lines)
	}
	if from >= to {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[from:to], "\n"))
}

func scanFences(src []byte) []types.CodeFence {
	var fences []types.CodeFence
	lines := bytes.Split(src, []byte("\n"))
	inFence := false
	var cur types.CodeFence
	for i, ln := range lines {
		trimmed := bytes.TrimSpace(ln)
		if bytes.HasPrefix(trimmed, []byte("```")) || bytes.HasPrefix(trimmed, []byte("~~~")) {
			if !inFence {
				cur = types.CodeFence{Info: strings.TrimSpace(string(trimmed[3:])), Line: i + 1, Closed: false}
				inFence = true
			} else {
				cur.Closed = true
				fences = append(fences, cur)
				inFence = false
			}
		}
	}
	if inFence {
		fences = append(fences, cur) // unclosed
	}
	return fences
}

func scanPlaceholders(src []byte, li lineIndex, doc ast.Node) []types.Placeholder {
	var code []span
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			for i := 0; i < node.Lines().Len(); i++ {
				s := node.Lines().At(i)
				code = append(code, span{s.Start, s.Stop})
			}
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			for child := n.FirstChild(); child != nil; child = child.NextSibling() {
				if t, ok := child.(*ast.Text); ok {
					code = append(code, span{t.Segment.Start, t.Segment.Stop})
				}
			}
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})

	var out []types.Placeholder
	for _, m := range placeholderRegex.FindAllIndex(src, -1) {
		if insideAny(m[0], code) {
			continue
		}
		text := string(src[m[0]:m[1]])
		out = append(out, types.Placeholder{Text: text, Line: li.at(m[0]), Kind: placeholderKind(text)})
	}
	return out
}

func placeholderKind(text string) string {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "todo":
		return "todo"
	case "tbd":
		return "tbd"
	case "lorem ipsum":
		return "dummy"
	}
	if strings.HasPrefix(strings.ToLower(text), "xxx") {
		return "dummy"
	}
	return "fill-in"
}

type span struct{ start, stop int }

func insideAny(off int, spans []span) bool {
	for _, s := range spans {
		if off >= s.start && off < s.stop {
			return true
		}
	}
	return false
}

func classifyLink(target string, image bool) string {
	switch {
	case image:
		return "image"
	case strings.HasPrefix(target, "#"):
		return "anchor"
	case strings.HasPrefix(target, "http://"), strings.HasPrefix(target, "https://"):
		return "external"
	case strings.HasPrefix(target, "mailto:"):
		return "mailto"
	default:
		return "internal"
	}
}

func collectText(src []byte, n ast.Node) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
		case *ast.String:
			b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

func firstTextOffset(n ast.Node) int {
	best := -1
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if t, ok := c.(*ast.Text); ok {
			if best < 0 || t.Segment.Start < best {
				best = t.Segment.Start
			}
		}
		return ast.WalkContinue, nil
	})
	if best < 0 {
		return 0
	}
	return best
}

type lineIndex []int

func buildLineIndex(src []byte) lineIndex {
	idx := make(lineIndex, len(src)+1)
	line := 1
	for i := 0; i < len(src); i++ {
		idx[i] = line
		if src[i] == '\n' {
			line++
		}
	}
	idx[len(src)] = line
	return idx
}

func (li lineIndex) at(off int) int {
	if off < 0 {
		return 0
	}
	if off >= len(li) {
		return li[len(li)-1]
	}
	return li[off]
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/quality/ -run TestParseOutline -v`
Expected: PASS（如行号断言有偏差，以实际 `li.at` 结果为准修正测试期望——行号是 1-based）。

- [ ] **Step 5: Commit**

```bash
git add internal/quality/outline.go internal/quality/outline_test.go
git commit -m "feat(quality): parse markdown outline (headings/sections/links/fences/placeholders)"
```

---

### Task 4: 纯规则引擎 — 文档类型推断

**Files:**
- Create: `internal/quality/doctype.go`
- Create: `internal/quality/doctype_test.go`

**Interfaces:**
- Consumes: `types.Outline`。
- Produces: `type InferInput struct { UserType, ModelType, Title string }`；`func InferDocType(outline *types.Outline, in InferInput) (docType, source string)`。

- [ ] **Step 1: 写失败测试**

`internal/quality/doctype_test.go`：

```go
package quality

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestInferDocTypeUserOverride(t *testing.T) {
	got, src := InferDocType(&types.Outline{}, InferInput{UserType: "操作指南"})
	assert.Equal(t, types.QualityDocTypeHowTo, got)
	assert.Equal(t, types.QualityDocTypeSourceUser, src)
}

func TestInferDocTypeModelMapping(t *testing.T) {
	got, src := InferDocType(&types.Outline{}, InferInput{ModelType: "user manual"})
	assert.Equal(t, types.QualityDocTypeHowTo, got)
	assert.Equal(t, types.QualityDocTypeSourceModel, src)

	got, src = InferDocType(&types.Outline{}, InferInput{ModelType: "API reference"})
	assert.Equal(t, types.QualityDocTypeReference, got)
	assert.Equal(t, types.QualityDocTypeSourceModel, src)
}

func TestInferDocTypeHeuristic(t *testing.T) {
	outline := &types.Outline{Headings: []types.Heading{
		{Level: 1, Text: "学习目标"}, {Level: 1, Text: "环境准备"}, {Level: 1, Text: "示例步骤"},
	}}
	got, src := InferDocType(outline, InferInput{Title: "快速入门教程"})
	assert.Equal(t, types.QualityDocTypeTutorial, got)
	assert.Equal(t, types.QualityDocTypeSourceHeuristic, src)
}

func TestInferDocTypeGenericFallback(t *testing.T) {
	got, src := InferDocType(&types.Outline{}, InferInput{Title: "随便的笔记"})
	assert.Equal(t, types.QualityDocTypeGeneric, got)
	assert.Equal(t, types.QualityDocTypeSourceDefault, src)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/quality/ -run TestInferDocType -v`
Expected: FAIL — `undefined: InferDocType`。

- [ ] **Step 3: 实现 `internal/quality/doctype.go`**

```go
package quality

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// InferInput carries the signals used to resolve a document's Diátaxis type.
type InferInput struct {
	UserType  string // CustomMetadata.type
	ModelType string // Profile.DocType
	Title     string // Knowledge.Title
}

// InferDocType resolves the type in priority order: user override > model
// label > heuristic > generic.
func InferDocType(outline *types.Outline, in InferInput) (docType, source string) {
	if t := mapDocType(in.UserType); t != "" {
		return t, types.QualityDocTypeSourceUser
	}
	if t := mapDocType(in.ModelType); t != "" {
		return t, types.QualityDocTypeSourceModel
	}
	if t := heuristicDocType(outline, in.Title); t != "" {
		return t, types.QualityDocTypeSourceHeuristic
	}
	return types.QualityDocTypeGeneric, types.QualityDocTypeSourceDefault
}

// mapDocType normalizes an English/Chinese label onto a Diátaxis type.
func mapDocType(label string) string {
	s := strings.ToLower(strings.TrimSpace(label))
	if s == "" {
		return ""
	}
	contains := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(s, k) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("tutorial", "教程", "入门", "getting started"):
		return types.QualityDocTypeTutorial
	case contains("how-to", "howto", "操作指南", "操作", "guide", "manual", "手册", "步骤"):
		return types.QualityDocTypeHowTo
	case contains("reference", "api", "参数", "参考", "字段", "错误码"):
		return types.QualityDocTypeReference
	case contains("explanation", "concept", "概念", "原理", "背景", "说明", "概述", "overview"):
		return types.QualityDocTypeExplanation
	}
	return ""
}

// heuristicDocType guesses from the title and heading text. Only fires when a
// signal is unambiguous; otherwise returns "" so the caller falls back to generic.
func heuristicDocType(outline *types.Outline, title string) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(title))
	if outline != nil {
		for _, h := range outline.Headings {
			b.WriteString(" ")
			b.WriteString(strings.ToLower(h.Text))
		}
	}
	text := b.String()
	contains := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(text, k) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("学习目标", "适用读者", "环境准备", "示例步骤", "教程", "入门"):
		return types.QualityDocTypeTutorial
	case contains("前置条件", "操作步骤", "故障处理", "步骤", "配置", "安装"):
		return types.QualityDocTypeHowTo
	case contains("参数", "字段", "返回", "错误码", "定义", "api"):
		return types.QualityDocTypeReference
	case contains("背景", "核心概念", "工作原理", "使用场景", "原理", "概念"):
		return types.QualityDocTypeExplanation
	}
	return ""
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/quality/ -run TestInferDocType -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/quality/doctype.go internal/quality/doctype_test.go
git commit -m "feat(quality): infer Diataxis doc type (user/model/heuristic/generic)"
```

---

### Task 5: 纯规则引擎 — 规则集与评估

**Files:**
- Create: `internal/quality/ruleset.go`
- Create: `internal/quality/evaluate.go`
- Create: `internal/quality/evaluate_test.go`

**Interfaces:**
- Consumes: `types.Outline`、`InferDocType`。
- Produces:
  - `const RulesetVersion = 1`
  - `var defaultRequiredSections map[string][]string`
  - `func sectionSynonyms(required string) []string`
  - `type EvalInput struct { DocType, DocTypeSource string; RequiredSections map[string][]string; RequiredMetadata []string; FallbackTitle string; RulesetVersion int }`
  - `func Evaluate(outline *types.Outline, in EvalInput) *types.Report`
  - `func Score(errors, warnings int) int`

- [ ] **Step 1: 写失败测试**

`internal/quality/evaluate_test.go`：

```go
package quality

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func codes(r *types.Report) []string {
	out := make([]string, 0, len(r.Issues))
	for _, i := range r.Issues {
		out = append(out, i.Code)
	}
	return out
}

func TestEvaluatePassCompleteHowTo(t *testing.T) {
	md := `# 目标
内容内容内容内容内容内容内容内容内容内容。
## 前置条件
内容内容内容内容内容内容内容内容内容内容。
## 操作步骤
内容内容内容内容内容内容内容内容内容内容。
## 结果验证
内容内容内容内容内容内容内容内容内容内容。
## 故障处理
内容内容内容内容内容内容内容内容内容内容。
## 相关文档
内容内容内容内容内容内容内容内容内容内容。
## 适用范围
内容内容内容内容内容内容内容内容内容内容。
`
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{DocType: types.QualityDocTypeHowTo, DocTypeSource: types.QualityDocTypeSourceUser, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.Empty(t, codes(r), "完整 how-to 不应有 error/warning")
	assert.Equal(t, types.QualityStatusPass, r.Status)
	assert.Equal(t, 100, r.Score)
}

func TestEvaluateMissingSection(t *testing.T) {
	md := "# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{DocType: types.QualityDocTypeHowTo, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	require.Contains(t, codes(r), "structure.missing_section")
	assert.Equal(t, types.QualityStatusFail, r.Status)
	assert.Contains(t, codes(r), "metadata.missing_required") // 无 frontmatter 的 type 缺失
}

func TestEvaluateGenericSkipsSections(t *testing.T) {
	md := "# 笔记\n内容内容内容内容内容内容内容内容内容内容。\n"
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.NotContains(t, codes(r), "structure.missing_section", "generic 不查必需章节")
}

func TestEvaluatePlaceholderAndNoHeading(t *testing.T) {
	md := "这里是一段没有任何标题的很长的正文内容，并且包含 TODO 占位文本，内容内容内容内容内容内容内容内容内容内容内容内容内容内容内容内容内容内容。"
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	c := codes(r)
	assert.Contains(t, c, "structure.no_headings")
	assert.Contains(t, c, "structure.placeholder_text")
}

func TestEvaluateTitleFallbackSatisfiesTitle(t *testing.T) {
	md := "# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{
		DocType: types.QualityDocTypeGeneric, FallbackTitle: "文档标题", RulesetVersion: RulesetVersion,
		RequiredMetadata: []string{"title"},
	})
	assert.NotContains(t, codes(r), "metadata.missing_required", "FallbackTitle 应满足 title 要求")
}

func TestEvaluateBrokenAnchor(t *testing.T) {
	md := "# 目标\n[跳转](#不存在)\n内容内容内容内容内容内容内容内容内容内容。\n"
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.Contains(t, codes(r), "link.broken_anchor")
}

func TestScoreClamp(t *testing.T) {
	assert.Equal(t, 100, Score(0, 0))
	assert.Equal(t, 0, Score(10, 10))
	assert.Equal(t, 85, Score(1, 0))
	assert.Equal(t, 82, Score(0, 1))
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/quality/ -run TestEvaluate -v`
Expected: FAIL — `undefined: Evaluate`。

- [ ] **Step 3: 实现 `internal/quality/ruleset.go`**

```go
package quality

import "strings"

// RulesetVersion is bumped whenever rule semantics change so stale reports can
// be identified for re-evaluation.
const RulesetVersion = 1

// defaultRequiredSections is the built-in Diátaxis section template per type.
var defaultRequiredSections = map[string][]string{
	"tutorial":    {"学习目标", "适用读者", "环境准备", "示例步骤", "预期结果", "下一步"},
	"how-to":      {"目标", "适用范围", "前置条件", "操作步骤", "结果验证", "故障处理", "相关文档"},
	"reference":   {"定义", "参数", "约束", "示例", "错误码", "来源"},
	"explanation": {"背景", "核心概念", "工作原理", "使用场景", "限制", "相关概念"},
}

// sectionSynonyms maps a canonical required section to the headings that count
// as fulfilling it (lower-cased, matched by containment).
var sectionSynonyms = map[string][]string{
	"学习目标": {"学习目标", "学习目的", "learning objectives", "objectives"},
	"适用读者": {"适用读者", "目标读者", "读者", "audience"},
	"环境准备": {"环境准备", "准备工作", "环境要求", "prerequisites", "requirements"},
	"示例步骤": {"示例步骤", "示例", "步骤", "examples", "steps"},
	"预期结果": {"预期结果", "结果", "expected result"},
	"下一步":  {"下一步", "后续", "next steps"},
	"目标":   {"目标", "目的", "goal", "objective"},
	"适用范围": {"适用范围", "适用场景", "scope"},
	"前置条件": {"前置条件", "先决条件", "准备工作", "prerequisites"},
	"操作步骤": {"操作步骤", "步骤", "操作流程", "steps", "procedure"},
	"结果验证": {"结果验证", "验证", "verification"},
	"故障处理": {"故障处理", "常见问题", "排障", "troubleshooting"},
	"相关文档": {"相关文档", "参考资料", "相关", "related"},
	"定义":   {"定义", "概念", "definition"},
	"参数":   {"参数", "字段", "parameters", "fields"},
	"约束":   {"约束", "限制", "constraints"},
	"示例":   {"示例", "例子", "example"},
	"错误码":  {"错误码", "错误", "异常", "error codes", "errors"},
	"来源":   {"来源", "出处", "sources"},
	"背景":   {"背景", "概述", "background", "overview"},
	"核心概念": {"核心概念", "概念", "key concepts"},
	"工作原理": {"工作原理", "原理", "how it works"},
	"使用场景": {"使用场景", "应用场景", "use cases"},
	"限制":   {"限制", "注意事项", "limitations"},
	"相关概念": {"相关概念", "related concepts"},
}

// requiredSectionsFor returns the section template for docType, preferring a
// KB override when present.
func requiredSectionsFor(docType string, override map[string][]string) []string {
	if override != nil {
		if s, ok := override[docType]; ok && len(s) > 0 {
			return s
		}
	}
	return defaultRequiredSections[docType]
}

// sectionSatisfied reports whether any heading text matches the required
// section (by synonym, containment, case-insensitive).
func sectionSatisfied(headings []string, required string) bool {
	syns := sectionSynonyms[required]
	if len(syns) == 0 {
		syns = []string{required}
	}
	for _, h := range headings {
		lh := strings.ToLower(strings.TrimSpace(h))
		for _, syn := range syns {
			if strings.Contains(lh, strings.ToLower(syn)) {
				return true
			}
		}
	}
	return false
}
```

- [ ] **Step 4: 实现 `internal/quality/evaluate.go`**

```go
package quality

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// EvalInput is everything Evaluate needs beyond the outline.
type EvalInput struct {
	DocType          string
	DocTypeSource    string
	RequiredSections map[string][]string // KB override (nil = built-in)
	RequiredMetadata []string            // KB override (nil = default set)
	FallbackTitle    string              // Knowledge.Title, backs metadata.title
	RulesetVersion   int
}

var defaultRequiredMetadata = []string{"type", "title", "owner", "status"}

// Evaluate applies the rule set to an outline and returns a Report.
func Evaluate(outline *types.Outline, in EvalInput) *types.Report {
	if outline == nil {
		outline = &types.Outline{}
	}
	issues := make([]types.Issue, 0, 8)

	issues = append(issues, evaluateStructure(outline, in)...)
	issues = append(issues, evaluateMetadata(outline, in)...)
	issues = append(issues, evaluateLinks(outline)...)

	sortIssues(issues)

	report := &types.Report{
		DocType:        in.DocType,
		DocTypeSource:  in.DocTypeSource,
		Issues:         issues,
		RulesetVersion: in.RulesetVersion,
	}
	for _, iss := range issues {
		switch iss.Severity {
		case types.QualitySeverityError:
			report.ErrorCount++
		case types.QualitySeverityWarning:
			report.WarningCount++
		}
	}
	switch {
	case report.ErrorCount > 0:
		report.Status = types.QualityStatusFail
	case report.WarningCount > 0:
		report.Status = types.QualityStatusWarn
	default:
		report.Status = types.QualityStatusPass
	}
	report.Score = Score(report.ErrorCount, report.WarningCount)
	return report
}

// Score derives a display-only 0-100 value. Never a gate.
func Score(errors, warnings int) int {
	s := 100 - 15*errors - 3*warnings
	if s < 0 {
		return 0
	}
	if s > 100 {
		return 100
	}
	return s
}

func evaluateStructure(outline *types.Outline, in EvalInput) []types.Issue {
	var issues []types.Issue
	add := func(i types.Issue) { issues = append(issues, i) }

	if outline.HeadingCount == 0 && outline.CharCount > 500 {
		add(types.Issue{Code: "structure.no_headings", Severity: types.QualitySeverityError,
			Category: types.QualityCategoryStructure, Message: "文档没有标题层级", Suggestion: "添加标题层级"})
	}

	for i := 1; i < len(outline.Headings); i++ {
		if outline.Headings[i].Level-outline.Headings[i-1].Level > 1 {
			add(types.Issue{Code: "structure.heading_skip", Severity: types.QualitySeverityError,
				Category: types.QualityCategoryStructure, Line: outline.Headings[i].Line,
				Message: "标题层级跳跃", Detail: fmt.Sprintf("H%d → H%d", outline.Headings[i-1].Level, outline.Headings[i].Level),
				Suggestion: "修正标题层级"})
		}
	}

	for _, sec := range outline.Sections {
		if sec.IsEmpty {
			add(types.Issue{Code: "structure.empty_section", Severity: types.QualitySeverityError,
				Category: types.QualityCategoryStructure, Line: sec.Line,
				Message: fmt.Sprintf("章节『%s』为空", sec.Title), Suggestion: "补全或删除空章节"})
		}
	}

	if len(outline.Placeholders) > 0 {
		first := outline.Placeholders[0]
		add(types.Issue{Code: "structure.placeholder_text", Severity: types.QualitySeverityError,
			Category: types.QualityCategoryStructure, Line: first.Line,
			Message: fmt.Sprintf("存在占位文本（共 %d 处）", len(outline.Placeholders)), Detail: first.Text,
			Suggestion: "替换占位文本"})
	}

	for _, fence := range outline.CodeFences {
		if !fence.Closed {
			add(types.Issue{Code: "structure.unclosed_code_fence", Severity: types.QualitySeverityError,
				Category: types.QualityCategoryStructure, Line: fence.Line,
				Message: "代码块未闭合", Suggestion: "补全代码块闭合"})
		}
	}

	// Required sections — only when the type is concrete (not generic).
	if in.DocType != "" && in.DocType != types.QualityDocTypeGeneric {
		required := requiredSectionsFor(in.DocType, in.RequiredSections)
		headingTexts := make([]string, 0, len(outline.Headings))
		for _, h := range outline.Headings {
			headingTexts = append(headingTexts, h.Text)
		}
		for _, req := range required {
			if !sectionSatisfied(headingTexts, req) {
				add(types.Issue{Code: "structure.missing_section", Severity: types.QualitySeverityError,
					Category: types.QualityCategoryStructure,
					Message: fmt.Sprintf("缺少必需章节：%s", req),
					Suggestion: fmt.Sprintf("补充『%s』章节", req)})
			}
		}
	}

	if outline.CharCount < 200 {
		add(types.Issue{Code: "structure.too_short", Severity: types.QualitySeverityWarning,
			Category: types.QualityCategoryStructure, Message: "内容过短", Suggestion: "补充文档内容"})
	}
	return issues
}

func evaluateMetadata(outline *types.Outline, in EvalInput) []types.Issue {
	var issues []types.Issue
	fm := outline.Frontmatter
	required := in.RequiredMetadata
	if len(required) == 0 {
		required = defaultRequiredMetadata
	}
	has := func(key string) bool {
		v, ok := fm[key]
		if !ok {
			return false
		}
		s, _ := v.(string)
		return strings.TrimSpace(s) != ""
	}
	for _, key := range required {
		switch key {
		case "title":
			if !has("title") && strings.TrimSpace(in.FallbackTitle) != "" {
				continue // Knowledge.Title backs the title requirement
			}
		case "owner", "status":
			// Lenient: missing owner/status is a warning, not an error, unless
			// the KB explicitly lists it in RequiredMetadata.
		}
		if !has(key) {
			sev := types.QualitySeverityError
			if key == "owner" || key == "status" {
				sev = types.QualitySeverityWarning
			}
			issues = append(issues, types.Issue{Code: "metadata.missing_required", Severity: sev,
				Category: types.QualityCategoryMetadata, Message: fmt.Sprintf("缺少元数据：%s", key),
				Suggestion: fmt.Sprintf("补充 %s 元数据", key)})
		}
	}
	if has("type") {
		if t := mapDocType(stringValue(fm["type"])); t == "" {
			issues = append(issues, types.Issue{Code: "metadata.invalid_type", Severity: types.QualitySeverityError,
				Category: types.QualityCategoryMetadata, Message: "文档类型非法",
				Suggestion: "改为 tutorial/how-to/reference/explanation"})
		}
	}
	if !has("sources") {
		issues = append(issues, types.Issue{Code: "metadata.no_source", Severity: types.QualitySeverityWarning,
			Category: types.QualityCategoryMetadata, Message: "未记录来源", Suggestion: "记录来源"})
	}
	return issues
}

func evaluateLinks(outline *types.Outline) []types.Issue {
	var issues []types.Issue
	anchors := make(map[string]struct{}, len(outline.Headings))
	for _, h := range outline.Headings {
		anchors[slugify(h.Text)] = struct{}{}
	}
	for _, l := range outline.Links {
		if l.Kind == "anchor" {
			target := strings.TrimPrefix(l.Target, "#")
			if target == "" {
				issues = append(issues, types.Issue{Code: "link.empty_target", Severity: types.QualitySeverityError,
					Category: types.QualityCategoryLink, Line: l.Line, Message: "链接目标为空", Suggestion: "补全链接"})
				continue
			}
			if _, ok := anchors[slugify(target)]; !ok {
				issues = append(issues, types.Issue{Code: "link.broken_anchor", Severity: types.QualitySeverityError,
					Category: types.QualityCategoryLink, Line: l.Line,
					Message: fmt.Sprintf("锚点不存在：#%s", target), Suggestion: "修正锚点"})
			}
		}
	}
	return issues
}

func slugify(text string) string {
	s := strings.ToLower(strings.TrimSpace(text))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r >= 0x4e00 && r <= 0x9fff:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func stringValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func sortIssues(issues []types.Issue) {
	sevRank := func(s string) int {
		if s == types.QualitySeverityError {
			return 0
		}
		return 1
	}
	sort.SliceStable(issues, func(i, j int) bool {
		if sevRank(issues[i].Severity) != sevRank(issues[j].Severity) {
			return sevRank(issues[i].Severity) < sevRank(issues[j].Severity)
		}
		if issues[i].Category != issues[j].Category {
			return issues[i].Category < issues[j].Category
		}
		return issues[i].Line < issues[j].Line
	})
}
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./internal/quality/ -v`
Expected: PASS（全部 outline/doctype/evaluate 测试）。

- [ ] **Step 6: Commit**

```bash
git add internal/quality/ruleset.go internal/quality/evaluate.go internal/quality/evaluate_test.go
git commit -m "feat(quality): Diataxis rule set and evaluator"
```

---

## Phase P2 — 入库与报告

### Task 6: 仓库层 + 接口

**Files:**
- Create: `internal/application/repository/knowledge_quality.go`
- Create: `internal/application/repository/knowledge_quality_test.go`
- Modify: `internal/types/interfaces/knowledge.go`（文件末尾追加接口）

**Interfaces:**
- Consumes: `types.KnowledgeQualityReport`、`types.Outline`、`types.QualityReportFilter`。
- Produces:
  - `interfaces.KnowledgeQualityRepository`（6 方法）
  - `repository.NewKnowledgeQualityRepository(db *gorm.DB) interfaces.KnowledgeQualityRepository`

- [ ] **Step 1: 定义接口**

在 `internal/types/interfaces/knowledge.go` 文件末尾追加：

```go
// KnowledgeQualityRepository persists document-quality snapshots and reports.
type KnowledgeQualityRepository interface {
	// UpsertSnapshot stores the structural snapshot and resets the row to
	// "unknown" (the next evaluation will overwrite it).
	UpsertSnapshot(ctx context.Context, tenantID uint64, knowledgeID, kbID string, outline *types.Outline, version int) error
	// UpsertReport writes the evaluated report and, in the same transaction,
	// mirrors quality_status/quality_checked_at onto the knowledge row.
	UpsertReport(ctx context.Context, report *types.KnowledgeQualityReport) error
	// GetByKnowledgeID returns the current report, or nil when none exists.
	GetByKnowledgeID(ctx context.Context, knowledgeID string) (*types.KnowledgeQualityReport, error)
	// ListByKB returns reports for a KB filtered by status.
	ListByKB(ctx context.Context, kbID string, filter types.QualityReportFilter) ([]*types.KnowledgeQualityReport, error)
	// CountByStatus returns the number of reports per status for a KB.
	CountByStatus(ctx context.Context, kbID string) (map[string]int, error)
	// DeleteByKnowledgeID soft-deletes the report for a knowledge.
	DeleteByKnowledgeID(ctx context.Context, knowledgeID string) error
}
```

- [ ] **Step 2: 写失败测试**

`internal/application/repository/knowledge_quality_test.go`：

```go
package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const qualityTestDDL = `
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'unknown',
    score INTEGER NOT NULL DEFAULT 0,
    doc_type VARCHAR(32) NOT NULL DEFAULT '',
    doc_type_source VARCHAR(16) NOT NULL DEFAULT '',
    error_count INTEGER NOT NULL DEFAULT 0,
    warning_count INTEGER NOT NULL DEFAULT 0,
    issues TEXT NOT NULL DEFAULT '[]',
    snapshot TEXT NOT NULL DEFAULT '{}',
    snapshot_version INTEGER NOT NULL DEFAULT 1,
    ruleset_version INTEGER NOT NULL DEFAULT 1,
    checked_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    deleted_at DATETIME
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE TABLE IF NOT EXISTS knowledges (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    type VARCHAR(50) NOT NULL DEFAULT '',
    title VARCHAR(255) NOT NULL DEFAULT '',
    source VARCHAR(2048) NOT NULL DEFAULT '',
    quality_status VARCHAR(16) NOT NULL DEFAULT '',
    quality_checked_at DATETIME,
    deleted_at DATETIME
);
`

func setupQualityTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(qualityTestDDL).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func seedKnowledge(t *testing.T, db *gorm.DB, id, kbID string) {
	t.Helper()
	require.NoError(t, db.Exec(
		`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, type, title, source) VALUES (?, 1, ?, 'document', 'doc', 'manual')`,
		id, kbID,
	).Error)
}

func TestQualityRepoUpsertSnapshotThenReport(t *testing.T) {
	db := setupQualityTestDB(t)
	repo := NewKnowledgeQualityRepository(db)
	ctx := context.Background()
	kid, kbid := uuid.New().String(), uuid.New().String()
	seedKnowledge(t, db, kid, kbid)

	outline := &types.Outline{HeadingCount: 1, Headings: []types.Heading{{Level: 1, Text: "标题", Line: 1}}}
	require.NoError(t, repo.UpsertSnapshot(ctx, 1, kid, kbid, outline, 1))

	got, err := repo.GetByKnowledgeID(ctx, kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, types.QualityStatusUnknown, got.Status)
	require.NotNil(t, got.Snapshot)
	assert.Equal(t, 1, got.Snapshot.HeadingCount)

	report := &types.KnowledgeQualityReport{
		TenantID: 1, KnowledgeID: kid, KnowledgeBaseID: kbid,
		Status: types.QualityStatusFail, Score: 70, DocType: types.QualityDocTypeHowTo,
		DocTypeSource: types.QualityDocTypeSourceModel, ErrorCount: 1,
		Issues:    types.IssueList{{Code: "structure.missing_section", Severity: types.QualitySeverityError}},
		CheckedAt: time.Now(), RulesetVersion: 1,
	}
	require.NoError(t, repo.UpsertReport(ctx, report))

	got, err = repo.GetByKnowledgeID(ctx, kid)
	require.NoError(t, err)
	assert.Equal(t, types.QualityStatusFail, got.Status)
	assert.Equal(t, 1, got.ErrorCount)
	require.Len(t, got.Issues, 1)

	var qs string
	require.NoError(t, db.Raw(`SELECT quality_status FROM knowledges WHERE id = ?`, kid).Scan(&qs).Error)
	assert.Equal(t, types.QualityStatusFail, qs, "UpsertReport must mirror status onto knowledges")
}

func TestQualityRepoCountByStatus(t *testing.T) {
	db := setupQualityTestDB(t)
	repo := NewKnowledgeQualityRepository(db)
	ctx := context.Background()
	kbid := uuid.New().String()
	for _, status := range []string{types.QualityStatusPass, types.QualityStatusPass, types.QualityStatusFail} {
		kid := uuid.New().String()
		seedKnowledge(t, db, kid, kbid)
		require.NoError(t, repo.UpsertReport(ctx, &types.KnowledgeQualityReport{
			TenantID: 1, KnowledgeID: kid, KnowledgeBaseID: kbid, Status: status, CheckedAt: time.Now(),
		}))
	}
	counts, err := repo.CountByStatus(ctx, kbid)
	require.NoError(t, err)
	assert.Equal(t, 2, counts[types.QualityStatusPass])
	assert.Equal(t, 1, counts[types.QualityStatusFail])
}
```

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./internal/application/repository/ -run TestQualityRepo -v`
Expected: FAIL — `undefined: NewKnowledgeQualityRepository`。

- [ ] **Step 4: 实现 `internal/application/repository/knowledge_quality.go`**

```go
package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type knowledgeQualityRepository struct {
	db *gorm.DB
}

// NewKnowledgeQualityRepository constructs the quality-report repository.
func NewKnowledgeQualityRepository(db *gorm.DB) interfaces.KnowledgeQualityRepository {
	return &knowledgeQualityRepository{db: db}
}

func (r *knowledgeQualityRepository) UpsertSnapshot(
	ctx context.Context, tenantID uint64, knowledgeID, kbID string, outline *types.Outline, version int,
) error {
	now := time.Now()
	row := &types.KnowledgeQualityReport{
		ID: uuid.New().String(), TenantID: tenantID,
		KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
		Status: types.QualityStatusUnknown, Snapshot: outline,
		SnapshotVersion: version, CheckedAt: now,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "knowledge_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"snapshot": outline, "snapshot_version": version,
			"status": types.QualityStatusUnknown, "issues": types.IssueList{},
			"error_count": 0, "warning_count": 0, "updated_at": now,
		}),
	}).Create(row).Error
}

func (r *knowledgeQualityRepository) UpsertReport(ctx context.Context, report *types.KnowledgeQualityReport) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := report.CheckedAt
		if now.IsZero() {
			now = time.Now()
		}
		if report.ID == "" {
			report.ID = uuid.New().String()
		}
		row := &types.KnowledgeQualityReport{
			ID: report.ID, TenantID: report.TenantID,
			KnowledgeID: report.KnowledgeID, KnowledgeBaseID: report.KnowledgeBaseID,
			Status: report.Status, Score: report.Score,
			DocType: report.DocType, DocTypeSource: report.DocTypeSource,
			ErrorCount: report.ErrorCount, WarningCount: report.WarningCount,
			Issues: report.Issues, RulesetVersion: report.RulesetVersion,
			CheckedAt: now,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "knowledge_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"status": report.Status, "score": report.Score,
				"doc_type": report.DocType, "doc_type_source": report.DocTypeSource,
				"error_count": report.ErrorCount, "warning_count": report.WarningCount,
				"issues": report.Issues, "ruleset_version": report.RulesetVersion,
				"checked_at": now, "updated_at": now,
			}),
		}).Create(row).Error; err != nil {
			return err
		}
		return tx.Model(&types.Knowledge{}).Where("id = ?", report.KnowledgeID).
			Updates(map[string]interface{}{
				"quality_status":     report.Status,
				"quality_checked_at": now,
			}).Error
	})
}

func (r *knowledgeQualityRepository) GetByKnowledgeID(
	ctx context.Context, knowledgeID string,
) (*types.KnowledgeQualityReport, error) {
	var row types.KnowledgeQualityReport
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND deleted_at IS NULL", knowledgeID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *knowledgeQualityRepository) ListByKB(
	ctx context.Context, kbID string, filter types.QualityReportFilter,
) ([]*types.KnowledgeQualityReport, error) {
	q := r.db.WithContext(ctx).Where("knowledge_base_id = ? AND deleted_at IS NULL", kbID)
	if len(filter.Status) > 0 {
		q = q.Where("status IN ?", filter.Status)
	}
	if filter.Limit > 0 {
		q = q.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		q = q.Offset(filter.Offset)
	}
	var rows []*types.KnowledgeQualityReport
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *knowledgeQualityRepository) CountByStatus(
	ctx context.Context, kbID string,
) (map[string]int, error) {
	type row struct {
		Status string
		Count  int
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&types.KnowledgeQualityReport{}).
		Select("status, count(*) as count").
		Where("knowledge_base_id = ? AND deleted_at IS NULL", kbID).
		Group("status").Scan(&rows).Error
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Status] = r.Count
	}
	return out, err
}

func (r *knowledgeQualityRepository) DeleteByKnowledgeID(ctx context.Context, knowledgeID string) error {
	return r.db.WithContext(ctx).Model(&types.KnowledgeQualityReport{}).
		Where("knowledge_id = ? AND deleted_at IS NULL", knowledgeID).
		Update("deleted_at", time.Now()).Error
}
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./internal/application/repository/ -run TestQualityRepo -v`
Expected: PASS。

- [ ] **Step 6: 注册仓库到容器**

`internal/container/container.go`，在 `repository.NewKnowledgeRepository`（L175）之后追加一行：

```go
	must(container.Provide(repository.NewKnowledgeQualityRepository))
```

- [ ] **Step 7: Commit**

```bash
git add internal/application/repository/knowledge_quality.go internal/application/repository/knowledge_quality_test.go internal/types/interfaces/knowledge.go internal/container/container.go
git commit -m "feat(quality): repository for snapshots/reports + interface"
```

---

### Task 7: 任务类型 + payload + 队列

**Files:**
- Modify: `internal/types/task.go`（队列定义约 L75；任务类型常量约 L249；payload 约 L583 后）
- Modify: `internal/types/task_queue_test.go:80-108`

**Interfaces:**
- Produces:
  - `const TypeKnowledgeQuality = "knowledge:quality"`
  - `type KnowledgeQualityPayload struct { TracingContext; TenantID uint64; KnowledgeID, KnowledgeBaseID, Reason string; Attempt int }`
  - `QueueForTaskType(TypeKnowledgeQuality) == QueueSummary`

- [ ] **Step 1: 写失败测试**

在 `internal/types/task_queue_test.go` 的 `TestEveryAsynqTaskTypeHasADeclaredQueue` 的 `taskTypes` 切片里加 `TypeKnowledgeQuality`：

```go
		TypeImageMultimodal, TypeKnowledgePostProcess, TypeKnowledgeAutoTag, TypeKnowledgeBaseProfile,
		TypeManualProcess, TypeKnowledgeQuality,
```

并在文件末尾追加：

```go
func TestKnowledgeQualityUsesEnrichmentPool(t *testing.T) {
	queue, ok := QueueForTaskType(TypeKnowledgeQuality)
	if !ok || queue != QueueSummary {
		t.Fatalf("quality evaluation must use %q, got %q", QueueSummary, queue)
	}
	if QueueWeightsForPool(WorkerPoolPostProcess)[queue] != 0 {
		t.Fatalf("quality evaluation must not consume post-process orchestration capacity")
	}
	if QueueWeightsForPool(WorkerPoolEnrichment)[queue] <= 0 {
		t.Fatalf("quality evaluation queue must be consumed by the enrichment pool")
	}
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/types/ -run 'TestEveryAsynqTaskType|TestKnowledgeQualityUsesEnrichmentPool' -v`
Expected: FAIL — `undefined: TypeKnowledgeQuality`。

- [ ] **Step 3: 加常量、payload、队列条目**

`internal/types/task.go`：

在任务类型常量区（`TypeKnowledgeAutoTag` 约 L249 附近）追加：

```go
	TypeKnowledgeQuality         = "knowledge:quality"         // 文档质量评估（异步规则）
```

在 `QueueSummary` 的 `TaskTypes` 列表（约 L75-77）追加 `TypeKnowledgeQuality`：

```go
	{Name: QueueSummary, Pool: WorkerPoolEnrichment, Weight: 2, SharedWeight: 2, TaskTypes: []string{
		TypeSummaryGeneration, TypeDataTableSummary, TypeKnowledgeAutoTag, TypeKnowledgeBaseProfile,
		TypeKnowledgeQuality,
	}},
```

在 `KnowledgeAutoTagPayload`（约 L583）之后追加：

```go
// KnowledgeQualityPayload triggers an asynchronous quality evaluation for one
// document. Reason is ingest|recheck|retry for tracing only.
type KnowledgeQualityPayload struct {
	TracingContext
	TenantID        uint64 `json:"tenant_id"`
	KnowledgeID     string `json:"knowledge_id"`
	KnowledgeBaseID string `json:"knowledge_base_id"`
	Attempt         int    `json:"attempt,omitempty"`
	Reason          string `json:"reason,omitempty"`
}
```

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/types/ -run 'TestEveryAsynqTaskType|TestKnowledgeQualityUsesEnrichmentPool' -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/types/task.go internal/types/task_queue_test.go
git commit -m "feat(quality): add knowledge:quality task type and payload"
```

---

### Task 8: processChunks 快照采集 + DocumentMarkdown

**Files:**
- Modify: `internal/application/service/knowledge_process.go`（`ProcessChunksOptions` L221；processChunks 插桩 L601 后；`processOpts` L4514；passage 路径 L4322；manual 路径 `knowledge_create.go:1504`）
- Modify: `internal/application/service/knowledge.go`（struct L51；构造函数 L104）
- Modify: `internal/application/service/knowledge_create.go:1504`（manual opts 填 DocumentMarkdown）
- Modify: `internal/router/sync_task_transfer_test.go:79`（构造函数补 nil）
- Modify: `internal/container/container.go`（dig 自动注入，无需改）

**Interfaces:**
- Consumes: `quality.ParseOutline`、`interfaces.KnowledgeQualityRepository`。
- Produces:
  - `ProcessChunksOptions.DocumentMarkdown string`
  - `knowledgeService.qualityRepo interfaces.KnowledgeQualityRepository`
  - 包级 `qualityEnabled(kb *types.KnowledgeBase) bool`
  - `const qualitySnapshotVersion = 1`

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledge_quality_snapshot_test.go`：

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestQualityEnabled(t *testing.T) {
	assert.True(t, qualityEnabled(&types.KnowledgeBase{}), "nil config defaults to enabled")
	off := false
	assert.False(t, qualityEnabled(&types.KnowledgeBase{QualityConfig: &types.KnowledgeQualityConfig{Enabled: &off}}))
	on := true
	assert.True(t, qualityEnabled(&types.KnowledgeBase{QualityConfig: &types.KnowledgeQualityConfig{Enabled: &on}}))
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/application/service/ -run TestQualityEnabled -v`
Expected: FAIL — `undefined: qualityEnabled`。

- [ ] **Step 3: 加 `DocumentMarkdown` 字段**

`internal/application/service/knowledge_process.go`，`ProcessChunksOptions`（L221）末尾追加：

```go
	// DocumentMarkdown is the full source Markdown at the moment of chunking.
	// It is the ONLY place the full text exists for file/url docs (dropped
	// after chunking), so quality snapshotting must read it here. Empty for
	// passage imports, which have no document structure to assess.
	DocumentMarkdown string
```

- [ ] **Step 4: 在 processChunks 插入快照采集**

`internal/application/service/knowledge_process.go`，在 `// ========== DocReader 解析结果日志 ==========`（L672 附近，cleanup 完成、解析 embedder 之后、实际切块循环之前）之前插入：

```go
	// Quality snapshot: capture structural facts while the full Markdown is
	// still in hand (it is dropped after chunking for file/url docs). Failure
	// is advisory only and never blocks ingestion.
	if options.DocumentMarkdown != "" && qualityEnabled(kb) && s.qualityRepo != nil {
		outline := quality.ParseOutline(options.DocumentMarkdown)
		if err := s.qualityRepo.UpsertSnapshot(
			ctx, knowledge.TenantID, knowledge.ID, knowledge.KnowledgeBaseID, outline, qualitySnapshotVersion,
		); err != nil {
			logger.Warnf(ctx, "quality snapshot upsert failed for %s: %v", knowledge.ID, err)
		}
	}
```

- [ ] **Step 5: 在文件/URL 主路径填 DocumentMarkdown**

`internal/application/service/knowledge_process.go`，`processOpts := ProcessChunksOptions{...}`（L4514）之后、`if convertResult != nil` 之前追加：

```go
	if convertResult != nil {
		processOpts.DocumentMarkdown = convertResult.MarkdownContent
	}
```

（已有 `if convertResult != nil { processOpts.Metadata = convertResult.Metadata }`，把这两句合并到同一 if 内亦可，保持一次赋值即可。）

- [ ] **Step 6: passage 路径留空（不改，显式确认）**

`knowledge_process.go:4322` 的 `passageOpts` 不设 `DocumentMarkdown`（默认空串），无需改动——在 Step 7 测试里验证。

- [ ] **Step 7: manual 路径填 DocumentMarkdown**

`internal/application/service/knowledge_create.go`，`opts := ProcessChunksOptions{...}`（约 L1450-1470 区间构造 `opts` 处）之后、`if doSync {`（L1504）之前追加：

```go
	opts.DocumentMarkdown = clean
```

> 若 `opts` 构造点在更靠前（父/子切块分支之前），同样在切块后、`processChunks` 前赋值 `opts.DocumentMarkdown = clean` 即可。

- [ ] **Step 8: 注入 qualityRepo 到 knowledgeService**

`internal/application/service/knowledge.go`：

struct（L51）末尾加字段：

```go
	qualityRepo interfaces.KnowledgeQualityRepository
```

构造函数 `NewKnowledgeService`（L104）参数表末尾（`audit interfaces.AuditLogService,` 之后）加：

```go
	qualityRepo interfaces.KnowledgeQualityRepository,
```

返回体（`return &knowledgeService{...}`）里加：

```go
		qualityRepo:      qualityRepo,
```

- [ ] **Step 9: 加 `qualityEnabled` 包级函数**

在 `internal/application/service/knowledge_process.go` 文件顶部 import 区加 `"github.com/Tencent/WeKnora/internal/quality"`，并在文件末尾追加：

```go
// qualitySnapshotVersion tags the outline structure; bump on schema changes.
const qualitySnapshotVersion = 1

// qualityEnabled reports whether quality evaluation is on for a KB (nil config
// and nil Enabled both default to on).
func qualityEnabled(kb *types.KnowledgeBase) bool {
	if kb == nil {
		return false
	}
	return kb.QualityConfig.IsEnabled()
}
```

- [ ] **Step 10: 修正测试调用点**

`internal/router/sync_task_transfer_test.go:79-86` 的 `NewKnowledgeService(...)` 参数末尾追加一个 `nil,`（qualityRepo）。当前末尾是：

```go
		nil, nil, nil, nil, nil, nil, nil,
	)
```

改为：

```go
		nil, nil, nil, nil, nil, nil, nil,
		nil, // qualityRepo == nil (no quality evaluation in this transfer test)
	)
```

- [ ] **Step 11: 运行测试与编译**

Run: `go test ./internal/application/service/ -run TestQualityEnabled -v && go build ./internal/...`
Expected: 测试 PASS，整包编译通过（确认容器 dig 能解析新增的 `interfaces.KnowledgeQualityRepository` 参数——已由 Task 6 Step 6 提供）。

- [ ] **Step 12: Commit**

```bash
git add internal/application/service/knowledge_process.go internal/application/service/knowledge.go internal/application/service/knowledge_create.go internal/application/service/knowledge_quality_snapshot_test.go internal/router/sync_task_transfer_test.go
git commit -m "feat(quality): capture outline snapshot in processChunks"
```

---

### Task 9: 后处理 fan-out

**Files:**
- Modify: `internal/application/service/knowledge_post_process.go`（`willSpawn*` 定义 L216-222；enqueue 区 L383 附近；新增 `enqueueQualityTask` 方法 L565 附近）

**Interfaces:**
- Consumes: `types.TypeKnowledgeQuality`、`types.KnowledgeQualityPayload`、`qualityEnabled`。
- Produces: `func (s *KnowledgePostProcessService) enqueueQualityTask(ctx, payload, attempt) bool`（**不计入 `expectedSubtasks`**）。

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledge_post_process_quality_test.go`：

```go
package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type qualityEnqueuer struct{ tasks []*asynq.Task }

func (q *qualityEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{ID: "t"}, nil
}

func TestEnqueueQualityTaskBestEffort(t *testing.T) {
	enq := &qualityEnqueuer{}
	svc := &KnowledgePostProcessService{taskEnqueuer: enq}
	ok := svc.enqueueQualityTask(context.Background(), types.KnowledgePostProcessPayload{
		TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1",
	}, 0)
	require.True(t, ok)
	require.Len(t, enq.tasks, 1)
	assert.Equal(t, types.TypeKnowledgeQuality, enq.tasks[0].Type())
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/application/service/ -run TestEnqueueQualityTaskBestEffort -v`
Expected: FAIL — `undefined: enqueueQualityTask`。

- [ ] **Step 3: 实现 `enqueueQualityTask`**

在 `internal/application/service/knowledge_post_process.go` 的 `enqueueAutoTagTask` 方法之后追加：

```go
// enqueueQualityTask schedules a best-effort quality evaluation. Like auto-tag
// it owns no pending-subtask slot: a rule failure must never keep parsing in
// finalizing.
func (s *KnowledgePostProcessService) enqueueQualityTask(
	ctx context.Context,
	payload types.KnowledgePostProcessPayload,
	attempt int,
) bool {
	if s.taskEnqueuer == nil {
		return false
	}
	taskPayload := types.KnowledgeQualityPayload{
		TenantID:        payload.TenantID,
		KnowledgeBaseID: payload.KnowledgeBaseID,
		KnowledgeID:     payload.KnowledgeID,
		Attempt:         attempt,
		Reason:          "ingest",
	}
	langfuse.InjectTracing(ctx, &taskPayload)
	payloadBytes, err := json.Marshal(taskPayload)
	if err != nil {
		logger.Warnf(ctx, "[KnowledgePostProcess] Failed to marshal quality payload: %v", err)
		return false
	}
	task := asynq.NewTask(types.TypeKnowledgeQuality, payloadBytes,
		asynq.Queue(types.QueueSummary), asynq.MaxRetry(2), asynq.Timeout(2*time.Minute))
	if _, err := s.taskEnqueuer.Enqueue(task); err != nil {
		logger.Warnf(ctx, "[KnowledgePostProcess] Failed to enqueue quality assess for %s: %v", payload.KnowledgeID, err)
		return false
	}
	logger.Infof(ctx, "[KnowledgePostProcess] Enqueued quality assess for %s", payload.KnowledgeID)
	return true
}
```

- [ ] **Step 4: 在 fan-out 区触发**

在 `knowledge_post_process.go` 的 `if willSpawnAutoTag { enqueuedAutoTag = s.enqueueAutoTagTask(...) }`（L383-385）之后追加：

```go
	// Best-effort quality evaluation (no pending-subtask slot). Only for
	// document KBs with text content and quality enabled.
	if kb.Type == types.KnowledgeBaseTypeDocument && qualityEnabled(kb) && len(textChunks) > 0 {
		if !s.enqueueQualityTask(ctx, payload, attempt) {
			logger.Warnf(ctx, "[KnowledgePostProcess] Quality assess not enqueued for %s", payload.KnowledgeID)
		}
	}
```

- [ ] **Step 5: 运行测试确认通过**

Run: `go test ./internal/application/service/ -run 'TestEnqueueQualityTaskBestEffort|TestKnowledgePostProcess' -v`
Expected: PASS。

- [ ] **Step 6: Commit**

```bash
git add internal/application/service/knowledge_post_process.go internal/application/service/knowledge_post_process_quality_test.go
git commit -m "feat(quality): best-effort quality fan-out after ingest"
```

---

### Task 10: 质量服务（评估 handler + API 方法）+ worker 注册

**Files:**
- Create: `internal/application/service/knowledge_quality.go`
- Create: `internal/application/service/knowledge_quality_test.go`
- Modify: `internal/types/interfaces/knowledge.go`（追加 `KnowledgeQualityService` 接口）
- Modify: `internal/container/container.go`（注册服务 + dig name）
- Modify: `internal/router/task.go:46`（handler 字段 + 注册 L308 附近）
- Modify: `internal/router/sync_task.go:264`（字段 + 注册 L294 附近）

**Interfaces:**
- Consumes: `interfaces.KnowledgeRepository`、`interfaces.KnowledgeBaseRepository`、`interfaces.KnowledgeQualityRepository`、`interfaces.TaskEnqueuer`、`quality.InferDocType`、`quality.Evaluate`、`attemptSuperseded`。
- Produces:
  - `type KnowledgeQualityService struct{...}`，`func NewKnowledgeQualityService(...) *KnowledgeQualityService`
  - `func (s *KnowledgeQualityService) Handle(ctx, task *asynq.Task) error`（TypeKnowledgeQuality）
  - `func (s *KnowledgeQualityService) GetKnowledgeQuality(ctx, knowledgeID) (*types.KnowledgeQualityReport, error)`
  - `func (s *KnowledgeQualityService) RecheckKnowledgeQuality(ctx, knowledgeID) error`
  - `func (s *KnowledgeQualityService) GetKnowledgeBaseQualityOverview(ctx, kbID) (*types.KnowledgeBaseQualityOverview, error)`
  - `func (s *KnowledgeQualityService) ListQualityReports(ctx, kbID, filter) ([]*types.KnowledgeQualityReport, error)`
  - `func (s *KnowledgeQualityService) RecheckKnowledgeBaseQuality(ctx, kbID, ids []string) (int, error)`
  - `interfaces.KnowledgeQualityService`

- [ ] **Step 1: 定义 API 服务接口**

`internal/types/interfaces/knowledge.go` 末尾追加：

```go
// KnowledgeQualityService is the API-facing quality service (report read,
// recheck, KB overview and batch recheck).
type KnowledgeQualityService interface {
	GetKnowledgeQuality(ctx context.Context, knowledgeID string) (*types.KnowledgeQualityReport, error)
	RecheckKnowledgeQuality(ctx context.Context, knowledgeID string) error
	GetKnowledgeBaseQualityOverview(ctx context.Context, kbID string) (*types.KnowledgeBaseQualityOverview, error)
	ListQualityReports(ctx context.Context, kbID string, filter types.QualityReportFilter) ([]*types.KnowledgeQualityReport, error)
	RecheckKnowledgeBaseQuality(ctx context.Context, kbID string, ids []string) (int, error)
}
```

- [ ] **Step 2: 写失败测试**

`internal/application/service/knowledge_quality_test.go`：

```go
package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func setupQualitySvcDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL, status VARCHAR(16) DEFAULT 'unknown', score INTEGER DEFAULT 0,
    doc_type VARCHAR(32) DEFAULT '', doc_type_source VARCHAR(16) DEFAULT '', error_count INTEGER DEFAULT 0,
    warning_count INTEGER DEFAULT 0, issues TEXT DEFAULT '[]', snapshot TEXT DEFAULT '{}',
    snapshot_version INTEGER DEFAULT 1, ruleset_version INTEGER DEFAULT 1, checked_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE TABLE IF NOT EXISTS knowledges (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, knowledge_base_id VARCHAR(36) NOT NULL,
    type VARCHAR(50) DEFAULT '', title VARCHAR(255) DEFAULT '', source VARCHAR(2048) DEFAULT '',
    custom_metadata TEXT, profile TEXT, quality_status VARCHAR(16) DEFAULT '', quality_checked_at DATETIME,
    parse_status VARCHAR(50) DEFAULT 'completed', deleted_at DATETIME);
CREATE TABLE IF NOT EXISTS knowledge_bases (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) DEFAULT '',
    type VARCHAR(32) DEFAULT 'document', quality_config TEXT, deleted_at DATETIME);
`).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestQualityServiceEvaluateFromSnapshot(t *testing.T) {
	db := setupQualitySvcDB(t)
	kid, kbid := uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, '配置单点登录')`, kid, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	// Seed a snapshot directly.
	require.NoError(t, qualityRepo.UpsertSnapshot(context.Background(), 1, kid, kbid,
		&types.Outline{HeadingCount: 1, Headings: []types.Heading{{Level: 1, Text: "目标", Line: 1}}, CharCount: 300}, 1))

	svc := NewKnowledgeQualityService(repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db), qualityRepo, nil, nil)
	err := svc.evaluate(context.Background(), 1, kid, kbid, 0)
	require.NoError(t, err)

	got, err := qualityRepo.GetByKnowledgeID(context.Background(), kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.NotEqual(t, types.QualityStatusUnknown, got.Status, "评估后应有确定状态")
	assert.NotEmpty(t, got.DocType)
	assert.WithinDuration(t, time.Now(), got.CheckedAt, time.Minute)
}

func TestQualityServiceNoSnapshotWritesUnknown(t *testing.T) {
	db := setupQualitySvcDB(t)
	kid, kbid := uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, 'doc')`, kid, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	svc := NewKnowledgeQualityService(repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db), qualityRepo, nil, nil)
	require.NoError(t, svc.evaluate(context.Background(), 1, kid, kbid, 0))

	got, err := qualityRepo.GetByKnowledgeID(context.Background(), kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, types.QualityStatusUnknown, got.Status)
}
```

> 说明：测试直接调用内部 `evaluate`（非 `Handle`），避免构造 asynq.Task 的噪音；`Handle` 只是 unmarshal 后转调 `evaluate`。

- [ ] **Step 3: 运行测试确认失败**

Run: `go test ./internal/application/service/ -run TestQualityService -v`
Expected: FAIL — `undefined: NewKnowledgeQualityService`。

- [ ] **Step 4: 实现 `internal/application/service/knowledge_quality.go`**

```go
package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/quality"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// KnowledgeQualityService evaluates document quality from stored snapshots and
// serves the quality APIs. It is both an asynq task handler (Handle) and the
// interfaces.KnowledgeQualityService implementation.
type KnowledgeQualityService struct {
	knowledgeRepo interfaces.KnowledgeRepository
	kbRepo        interfaces.KnowledgeBaseRepository
	qualityRepo   interfaces.KnowledgeQualityRepository
	taskEnqueuer  interfaces.TaskEnqueuer
	spanTracker   SpanTracker
}

// NewKnowledgeQualityService constructs the service.
func NewKnowledgeQualityService(
	knowledgeRepo interfaces.KnowledgeRepository,
	kbRepo interfaces.KnowledgeBaseRepository,
	qualityRepo interfaces.KnowledgeQualityRepository,
	taskEnqueuer interfaces.TaskEnqueuer,
	spanTracker SpanTracker,
) *KnowledgeQualityService {
	return &KnowledgeQualityService{
		knowledgeRepo: knowledgeRepo,
		kbRepo:        kbRepo,
		qualityRepo:   qualityRepo,
		taskEnqueuer:  taskEnqueuer,
		spanTracker:   spanTracker,
	}
}

func (s *KnowledgeQualityService) tracker() SpanTracker {
	if s.spanTracker == nil {
		return noopSpanTracker{}
	}
	return s.spanTracker
}

// Handle implements the TypeKnowledgeQuality asynq task.
func (s *KnowledgeQualityService) Handle(ctx context.Context, task *asynq.Task) error {
	var payload types.KnowledgeQualityPayload
	if err := json.Unmarshal(task.Payload(), &payload); err != nil {
		return fmt.Errorf("unmarshal knowledge quality payload: %w", err)
	}
	ctx = types.WithExecutionTenant(ctx, payload.TenantID)
	return s.evaluate(ctx, payload.TenantID, payload.KnowledgeID, payload.KnowledgeBaseID, payload.Attempt)
}

// evaluate loads the snapshot, infers the doc type, runs the rules and writes
// the report. It is best-effort: a missing snapshot yields an "unknown" row
// rather than an error.
func (s *KnowledgeQualityService) evaluate(
	ctx context.Context, tenantID uint64, knowledgeID, kbID string, attempt int,
) error {
	if attemptSuperseded(ctx, s.tracker(), knowledgeID, attempt) {
		logger.Infof(ctx, "[Quality] skip superseded attempt for %s", knowledgeID)
		return nil
	}

	knowledge, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		return fmt.Errorf("get knowledge for quality: %w", err)
	}
	if knowledge == nil {
		return nil
	}
	kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
	if err != nil {
		return fmt.Errorf("get knowledge base for quality: %w", err)
	}
	if kb == nil {
		return nil
	}

	report, err := s.qualityRepo.GetByKnowledgeID(ctx, knowledgeID)
	if err != nil {
		return fmt.Errorf("load quality report: %w", err)
	}
	if report == nil || report.Snapshot == nil {
		// No snapshot: record "unknown" so the UI shows a checked-but-incomplete
		// state. Recheck triggers a reparse to produce a snapshot.
		return s.qualityRepo.UpsertReport(ctx, &types.KnowledgeQualityReport{
			TenantID: tenantID, KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
			Status: types.QualityStatusUnknown, CheckedAt: time.Now(),
			RulesetVersion: quality.RulesetVersion,
		})
	}

	userType := customMetadataString(knowledge.CustomMetadata, "type")
	modelType := ""
	if knowledge.Profile != nil {
		modelType = knowledge.Profile.DocType
	}
	docType, source := quality.InferDocType(report.Snapshot, quality.InferInput{
		UserType: userType, ModelType: modelType, Title: knowledge.Title,
	})

	cfg := kb.QualityConfig
	var requiredSections map[string][]string
	var requiredMeta []string
	if cfg != nil {
		requiredSections = cfg.RequiredSections
		requiredMeta = cfg.RequiredMetadata
	}

	res := quality.Evaluate(report.Snapshot, quality.EvalInput{
		DocType:          docType,
		DocTypeSource:    source,
		RequiredSections: requiredSections,
		RequiredMetadata: requiredMeta,
		FallbackTitle:    knowledge.Title,
		RulesetVersion:   quality.RulesetVersion,
	})

	return s.qualityRepo.UpsertReport(ctx, &types.KnowledgeQualityReport{
		TenantID: tenantID, KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
		Status: res.Status, Score: res.Score,
		DocType: res.DocType, DocTypeSource: res.DocTypeSource,
		ErrorCount: res.ErrorCount, WarningCount: res.WarningCount,
		Issues: res.Issues, RulesetVersion: res.RulesetVersion, CheckedAt: time.Now(),
	})
}

// GetKnowledgeQuality returns the current report (nil when never checked).
func (s *KnowledgeQualityService) GetKnowledgeQuality(
	ctx context.Context, knowledgeID string,
) (*types.KnowledgeQualityReport, error) {
	return s.qualityRepo.GetByKnowledgeID(ctx, knowledgeID)
}

// RecheckKnowledgeQuality enqueues a fresh evaluation.
func (s *KnowledgeQualityService) RecheckKnowledgeQuality(ctx context.Context, knowledgeID string) error {
	knowledge, err := s.knowledgeRepo.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if err != nil {
		return err
	}
	if knowledge == nil {
		return nil
	}
	return s.enqueue(ctx, knowledge.TenantID, knowledgeID, knowledge.KnowledgeBaseID, "recheck")
}

// GetKnowledgeBaseQualityOverview aggregates status distribution and top issues.
func (s *KnowledgeQualityService) GetKnowledgeBaseQualityOverview(
	ctx context.Context, kbID string,
) (*types.KnowledgeBaseQualityOverview, error) {
	counts, err := s.qualityRepo.CountByStatus(ctx, kbID)
	if err != nil {
		return nil, err
	}
	reports, err := s.qualityRepo.ListByKB(ctx, kbID, types.QualityReportFilter{})
	if err != nil {
		return nil, err
	}
	overview := &types.KnowledgeBaseQualityOverview{
		Pass:       counts[types.QualityStatusPass],
		Warn:       counts[types.QualityStatusWarn],
		Fail:       counts[types.QualityStatusFail],
		ByCategory: map[string]int{},
		GateMode:   "advisory",
	}
	issueCount := map[string]int{}
	for _, r := range reports {
		overview.Checked++
		for _, iss := range r.Issues {
			overview.ByCategory[iss.Category]++
			issueCount[iss.Code]++
		}
	}
	// total/unchecked come from the knowledge count for the KB.
	if kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID); err == nil && kb != nil {
		overview.GateMode = kb.QualityConfig.EffectiveGateMode()
		// CountKnowledgeByKnowledgeBaseID needs the tenant; the report rows
		// already carry it, so prefer the KB's tenant for a consistent scope.
		if total, cerr := s.knowledgeRepo.CountKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kbID); cerr == nil {
			overview.Total = int(total)
			overview.Unchecked = overview.Total - overview.Checked
			if overview.Unchecked < 0 {
				overview.Unchecked = 0
			}
		}
	}
	if overview.Checked > 0 {
		overview.PassRate = float64(overview.Pass) / float64(overview.Checked)
	}
	for code, n := range issueCount {
		overview.TopIssues = append(overview.TopIssues, types.NamedCount{Name: code, Count: n})
	}
	sort.Slice(overview.TopIssues, func(i, j int) bool {
		return overview.TopIssues[i].Count > overview.TopIssues[j].Count
	})
	if len(overview.TopIssues) > 5 {
		overview.TopIssues = overview.TopIssues[:5]
	}
	return overview, nil
}

// ListQualityReports returns reports for a KB under a filter.
func (s *KnowledgeQualityService) ListQualityReports(
	ctx context.Context, kbID string, filter types.QualityReportFilter,
) ([]*types.KnowledgeQualityReport, error) {
	return s.qualityRepo.ListByKB(ctx, kbID, filter)
}

// RecheckKnowledgeBaseQuality enqueues evaluation for the given documents, or
// every document when ids is empty. Documents with a snapshot get a fast
// re-evaluate; those without get a reparse to produce one. Returns the number
// enqueued.
func (s *KnowledgeQualityService) RecheckKnowledgeBaseQuality(
	ctx context.Context, kbID string, ids []string,
) (int, error) {
	if len(ids) == 0 {
		kb, err := s.kbRepo.GetKnowledgeBaseByID(ctx, kbID)
		if err != nil {
			return 0, err
		}
		listed, err := s.knowledgeRepo.ListKnowledgeByKnowledgeBaseID(ctx, kb.TenantID, kbID)
		if err != nil {
			return 0, err
		}
		for _, k := range listed {
			ids = append(ids, k.ID)
		}
	}
	enqueued := 0
	var reparseIDs []string
	for _, id := range ids {
		report, err := s.qualityRepo.GetByKnowledgeID(ctx, id)
		if err != nil {
			continue
		}
		if report != nil && report.Snapshot != nil {
			if err := s.enqueue(ctx, 0, id, kbID, "recheck"); err == nil {
				enqueued++
			}
		} else {
			reparseIDs = append(reparseIDs, id)
		}
	}
	if len(reparseIDs) > 0 {
		n, err := s.enqueueReparse(ctx, kbID, reparseIDs)
		if err != nil {
			return enqueued, err
		}
		enqueued += n
	}
	return enqueued, nil
}

func (s *KnowledgeQualityService) enqueue(
	ctx context.Context, tenantID uint64, knowledgeID, kbID, reason string,
) error {
	if s.taskEnqueuer == nil {
		return nil
	}
	payload := types.KnowledgeQualityPayload{
		TenantID: tenantID, KnowledgeID: knowledgeID, KnowledgeBaseID: kbID, Reason: reason,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	task := asynq.NewTask(types.TypeKnowledgeQuality, body,
		asynq.Queue(types.QueueSummary), asynq.MaxRetry(2), asynq.Timeout(2*time.Minute))
	_, err = s.taskEnqueuer.Enqueue(task)
	return err
}

// enqueueReparse reuses the existing batch-reparse task to regenerate snapshots
// for documents that never had one.
func (s *KnowledgeQualityService) enqueueReparse(
	ctx context.Context, kbID string, ids []string,
) (int, error) {
	if s.taskEnqueuer == nil {
		return 0, nil
	}
	payload := types.KnowledgeListReparsePayload{KnowledgeBaseID: kbID, KnowledgeIDs: ids}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	task := asynq.NewTask(types.TypeKnowledgeListReparse, body, asynq.Queue(types.QueuePostProcess))
	if _, err := s.taskEnqueuer.Enqueue(task); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// customMetadataString reads a top-level string field from CustomMetadata.
func customMetadataString(meta types.JSON, key string) string {
	if len(meta) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(meta, &m); err != nil {
		return ""
	}
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}
```

> 依赖说明：本任务复用**已存在**的仓库方法，无需新增：
> - `interfaces.KnowledgeBaseRepository.GetKnowledgeBaseByID(ctx, id)`（`interfaces/knowledgebase.go:188`）——取 KB 与其 `QualityConfig`/`TenantID`。
> - `interfaces.KnowledgeRepository.CountKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID)`（`interfaces/knowledge.go:347`）——概览的 total/unchecked。
> - `interfaces.KnowledgeRepository.ListKnowledgeByKnowledgeBaseID(ctx, tenantID, kbID)`（`interfaces/knowledge.go:259`）——全库重检时列出全部文档 id。
>
> 三者签名均需 `tenantID`；因此先 `GetKnowledgeBaseByID` 拿 `kb.TenantID` 再调用（已在上方代码体现）。无需改动仓库接口。

- [ ] **Step 5: 确认依赖方法签名**

Run: `grep -n "GetKnowledgeBaseByID(ctx\|CountKnowledgeByKnowledgeBaseID\|ListKnowledgeByKnowledgeBaseID" internal/types/interfaces/knowledgebase.go internal/types/interfaces/knowledge.go`
Expected: 三条签名与上方调用一致（`GetKnowledgeBaseByID(ctx, id)`；后两者 `(ctx, tenantID, kbID)`）。若签名有出入，以实际为准微调 `knowledge_quality.go`。

- [ ] **Step 6: 运行测试确认通过**

Run: `go test ./internal/application/service/ -run TestQualityService -v`
Expected: PASS。

- [ ] **Step 7: 注册服务 + worker**

`internal/container/container.go`，在 `NewKnowledgeBaseProfileService`（L309）附近追加：

```go
	must(container.Provide(service.NewKnowledgeQualityService))
	must(container.Provide(func(s *service.KnowledgeQualityService) interfaces.TaskHandler { return s },
		dig.Name("knowledgeQuality")))
	must(container.Provide(func(s *service.KnowledgeQualityService) interfaces.KnowledgeQualityService { return s }))
```

`internal/router/task.go`，在 `TaskParams` 结构（L46 附近）加字段：

```go
	KnowledgeQuality     interfaces.TaskHandler `name:"knowledgeQuality"`
```

并在 `mux.HandleFunc(types.TypeKnowledgeBaseProfile, ...)`（L309）之后加：

```go
	mux.HandleFunc(types.TypeKnowledgeQuality, params.KnowledgeQuality.Handle)
```

`internal/router/sync_task.go`，在 `SyncTaskParams` 结构（L264 附近）加同名字段，并在 `RegisterHandler(types.TypeKnowledgeBaseProfile, ...)`（L295）之后加：

```go
	params.Executor.RegisterHandler(types.TypeKnowledgeQuality, params.KnowledgeQuality.Handle)
```

- [ ] **Step 8: 编译 + 跑相关测试**

Run: `go build ./internal/... && go test ./internal/types/ -run TestEveryAsynqTaskType -v`
Expected: 编译通过；队列测试 PASS。

- [ ] **Step 9: Commit**

```bash
git add internal/application/service/knowledge_quality.go internal/application/service/knowledge_quality_test.go internal/types/interfaces/knowledge.go internal/container/container.go internal/router/task.go internal/router/sync_task.go internal/application/repository/knowledge.go internal/types/interfaces/knowledgebase.go
git commit -m "feat(quality): quality service (evaluate + API) and worker registration"
```

---

### Task 11: Handler 方法 + 路由 + 列表筛选

**Files:**
- Create: `internal/handler/knowledge_quality.go`
- Modify: `internal/handler/knowledge.go`（struct L32 加字段；构造函数 L88 加参数；ListKnowledge filter L1101 加 quality_status；末尾加 `parseCommaSeparatedQualityStatuses`）
- Modify: `internal/handler/knowledgebase.go`（UpdateKnowledgeBase 透传已在 Task 12 处理）
- Modify: `internal/router/routes_knowledge.go`（4 组路由）
- Modify: `internal/types/knowledge.go`（`KnowledgeListFilter` 加 `QualityStatus []string`）
- Modify: `internal/application/repository/knowledge.go`（`applyKnowledgeListFilter` 加 quality_status 过滤）
- Modify: `internal/router/sync_task_transfer_test.go:95`（KnowledgeHandler 构造补 nil）
- Modify: `internal/container/container.go`（dig 自动注入 KnowledgeQualityService 到 KnowledgeHandler）

**Interfaces:**
- Consumes: `interfaces.KnowledgeQualityService`。
- Produces: 5 个 handler 方法；`GET /knowledge/:id/quality`、`POST /knowledge/:id/quality/recheck`、`GET /knowledge-bases/:id/quality`、`GET /knowledge-bases/:id/quality/documents`、`POST /knowledge-bases/:id/quality/recheck`；`ListKnowledge` 支持 `quality_status` 查询参数。

- [ ] **Step 1: 写失败测试**

`internal/handler/knowledge_quality_filter_test.go`：

```go
package handler

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseCommaSeparatedQualityStatuses(t *testing.T) {
	assert.Nil(t, parseCommaSeparatedQualityStatuses(""))
	got := parseCommaSeparatedQualityStatuses("fail, warn, bogus")
	assert.Equal(t, []string{"fail", "warn"}, got)
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/handler/ -run TestParseCommaSeparatedQualityStatuses -v`
Expected: FAIL — `undefined: parseCommaSeparatedQualityStatuses`。

- [ ] **Step 3: 加 filter 字段 + 仓库过滤 + 解析函数**

`internal/types/knowledge.go`，`KnowledgeListFilter`（L127）末尾追加：

```go
	// QualityStatus, when non-empty, keeps only documents whose quality_status
	// is in this list. An empty list disables the quality dimension.
	QualityStatus []string
```

`internal/application/repository/knowledge.go`，`applyKnowledgeListFilter`（L184 lifecycle 块之后）追加：

```go
	if len(filter.QualityStatus) > 0 {
		query = query.Where("quality_status IN ?", filter.QualityStatus)
	}
```

`internal/handler/knowledge.go`，在 `parseCommaSeparatedLifecycleStatuses`（L3367）之后追加：

```go
// parseCommaSeparatedQualityStatuses splits the quality_status query value.
// Empty and unknown values are dropped; an empty result means "no filter".
func parseCommaSeparatedQualityStatuses(raw string) []string {
	if raw == "" {
		return nil
	}
	valid := map[string]struct{}{
		types.QualityStatusPass: {}, types.QualityStatusWarn: {},
		types.QualityStatusFail: {}, types.QualityStatusUnknown: {},
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if _, ok := valid[p]; ok {
			out = append(out, p)
		}
	}
	return out
}
```

在 `ListKnowledge` 的 `filter := types.KnowledgeListFilter{...}`（L1101）内加一行：

```go
		QualityStatus:   parseCommaSeparatedQualityStatuses(c.Query("quality_status")),
```

- [ ] **Step 4: 给 KnowledgeHandler 注入 quality service**

`internal/handler/knowledge.go`：

struct（L32）末尾加字段：

```go
	qualityService    interfaces.KnowledgeQualityService
```

构造函数 `NewKnowledgeHandler`（L88）参数末尾（`housekeeping *service.HousekeepingService,` 之后）加：

```go
	qualityService interfaces.KnowledgeQualityService,
```

返回体加：

```go
		qualityService:    qualityService,
```

`internal/router/sync_task_transfer_test.go:95-97` 的 `NewKnowledgeHandler(...)` 参数末尾补 `nil,`：

```go
	kgHandler := handler.NewKnowledgeHandler(
		cfg, kgService, kbService, nil, nil, chunkSvc, nil, nil, syncExec, nil, nil, nil,
	)
```

（原末尾是 `syncExec, nil, nil`，现补一个 `nil` 给 qualityService。）

- [ ] **Step 5: 写 handler 方法文件**

`internal/handler/knowledge_quality.go`：

```go
package handler

import (
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/gin-gonic/gin"
)

// GetKnowledgeQuality returns the current quality report for one document.
func (h *KnowledgeHandler) GetKnowledgeQuality(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	report, err := h.qualityService.GetKnowledgeQuality(ctx, id)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"knowledge_id": id})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(200, gin.H{"success": true, "data": report})
}

// RecheckKnowledgeQuality enqueues a fresh evaluation for one document.
func (h *KnowledgeHandler) RecheckKnowledgeQuality(c *gin.Context) {
	ctx := c.Request.Context()
	id := c.Param("id")
	if err := h.qualityService.RecheckKnowledgeQuality(ctx, id); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"knowledge_id": id})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(200, gin.H{"success": true})
}

// GetKnowledgeBaseQualityOverview returns the KB governance summary.
func (h *KnowledgeHandler) GetKnowledgeBaseQualityOverview(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := c.Param("id")
	overview, err := h.qualityService.GetKnowledgeBaseQualityOverview(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(200, gin.H{"success": true, "data": overview})
}

// ListKnowledgeQualityReports lists per-document reports for a KB.
func (h *KnowledgeHandler) ListKnowledgeQualityReports(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := c.Param("id")
	filter := types.QualityReportFilter{
		Status: parseCommaSeparatedQualityStatuses(c.Query("status")),
	}
	reports, err := h.qualityService.ListQualityReports(ctx, kbID, filter)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(200, gin.H{"success": true, "data": reports})
}

// RecheckKnowledgeBaseQuality enqueues batch evaluation for a KB.
func (h *KnowledgeHandler) RecheckKnowledgeBaseQuality(c *gin.Context) {
	ctx := c.Request.Context()
	kbID := c.Param("id")
	var body struct {
		KnowledgeIDs []string `json:"knowledge_ids"`
	}
	_ = c.ShouldBindJSON(&body) // empty body = whole KB
	n, err := h.qualityService.RecheckKnowledgeBaseQuality(ctx, kbID, body.KnowledgeIDs)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(200, gin.H{"success": true, "data": gin.H{"enqueued": n}})
}
```

> 若项目 handler 使用统一的 `successResponse`/`c.JSON` 封装，按相邻 handler 的实际写法替换 `gin.H{"success": true, ...}`，保持响应包络一致（核对 `internal/handler/knowledge.go` 里 `GetKnowledge` 的返回写法）。

- [ ] **Step 6: 注册路由**

`internal/router/routes_knowledge.go`，在 `RegisterKnowledgeRoutes` 内合适位置（`kRead`/`k` 定义之后）追加：

```go
	// Document quality: read (Viewer+) and recheck (OwnedKnowledgeKBOrAdmin).
	kRead.GET("/:id/quality", g.Viewer(), g.KBAccessReadFromKnowledgeIDParamWithUniversal("id"), handler.GetKnowledgeQuality)
	k.POST("/:id/quality/recheck", g.OwnedKnowledgeKBOrAdmin(), g.KBAccessWriteFromKnowledgeIDParam("id"), handler.RecheckKnowledgeQuality)

	// KB-level governance overview / report list (read) and batch recheck (write).
	kbQuality := g.apiKeyGroup(r.Group("/knowledge-bases/:id/quality"), apiKeyRetrieve(apiKeyFullAccess()))
	kbQuality.GET("", g.Viewer(), g.KBAccessRead("id"), handler.GetKnowledgeBaseQualityOverview)
	kbQuality.GET("/documents", g.Viewer(), g.KBAccessRead("id"), handler.ListKnowledgeQualityReports)
	kbQualityWrite := g.apiKeyGroup(r.Group("/knowledge-bases/:id/quality"), apiKeyIngest(apiKeyFullAccess()))
	kbQualityWrite.POST("/recheck", g.OwnedKBOrAdmin(), g.KBAccessWrite("id"), handler.RecheckKnowledgeBaseQuality)
```

> 核对 guard 方法名（`KBAccessRead`/`KBAccessWrite`/`OwnedKBOrAdmin`/`Viewer`）在 `rbacGuards` 上确实存在——参考同文件既有路由（L73-110）用的是 `g.OwnedKBOrAdmin()`、`g.KBAccessWrite("id")` 等，照抄即可。

- [ ] **Step 7: 运行测试 + 编译**

Run: `go test ./internal/handler/ -run TestParseCommaSeparatedQualityStatuses -v && go build ./internal/...`
Expected: PASS + 编译通过。

- [ ] **Step 8: Commit**

```bash
git add internal/handler/knowledge_quality.go internal/handler/knowledge_quality_filter_test.go internal/handler/knowledge.go internal/types/knowledge.go internal/application/repository/knowledge.go internal/router/routes_knowledge.go internal/router/sync_task_transfer_test.go
git commit -m "feat(quality): quality report/overview handlers, routes and list filter"
```

---

### Task 12: KB 配置更新合并（quality_config）

**Files:**
- Modify: `internal/application/service/knowledgebase.go`（`UpdateKnowledgeBase` config 合并区 L713 附近）

**Interfaces:**
- Consumes: `types.KnowledgeBaseConfig.QualityConfig`（Task 2）。
- Produces: `UpdateKnowledgeBase` 在 `config.QualityConfig != nil` 时替换 `kb.QualityConfig`。

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledgebase_quality_config_test.go`：

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestMergeQualityConfigReplaces(t *testing.T) {
	enabled := true
	kb := &types.KnowledgeBase{QualityConfig: nil}
	cfg := &types.KnowledgeBaseConfig{QualityConfig: &types.KnowledgeQualityConfig{Enabled: &enabled, GateMode: "enforce"}}
	mergeQualityConfig(kb, cfg)
	assert.NotNil(t, kb.QualityConfig)
	assert.Equal(t, "enforce", kb.QualityConfig.EffectiveGateMode())
}

func TestMergeQualityConfigNilKeepsExisting(t *testing.T) {
	kb := &types.KnowledgeBase{QualityConfig: &types.KnowledgeQualityConfig{GateMode: "enforce"}}
	mergeQualityConfig(kb, &types.KnowledgeBaseConfig{})
	assert.Equal(t, "enforce", kb.QualityConfig.EffectiveGateMode())
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/application/service/ -run TestMergeQualityConfig -v`
Expected: FAIL — `undefined: mergeQualityConfig`。

- [ ] **Step 3: 实现并接入**

`internal/application/service/knowledgebase.go`，在 `if config.ProfileConfig != nil { ... }`（L713-716）之后追加：

```go
		if config.QualityConfig != nil {
			kb.QualityConfig = config.QualityConfig
		}
```

并在文件末尾追加一个可测的提取函数（供测试直接调用；`UpdateKnowledgeBase` 内用等价逻辑）：

```go
// mergeQualityConfig applies a non-nil quality config from an update request.
func mergeQualityConfig(kb *types.KnowledgeBase, cfg *types.KnowledgeBaseConfig) {
	if cfg == nil || cfg.QualityConfig == nil {
		return
	}
	kb.QualityConfig = cfg.QualityConfig
}
```

> 为让测试与生产路径共用同一逻辑，可把 L713 附近的 `if config.QualityConfig != nil { kb.QualityConfig = config.QualityConfig }` 替换为 `mergeQualityConfig(kb, config)`。二选一，保持一致。

- [ ] **Step 4: 运行测试确认通过**

Run: `go test ./internal/application/service/ -run TestMergeQualityConfig -v`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/application/service/knowledgebase.go internal/application/service/knowledgebase_quality_config_test.go
git commit -m "feat(quality): merge quality_config on KB update"
```

---

## Phase P3 — 前端呈现

### Task 13: 前端 API + 类型 + 工具函数

**Files:**
- Modify: `frontend/src/api/knowledge-base/index.ts`（类型紧邻 `LifecycleStatus` L563；API 函数）
- Create: `frontend/src/utils/knowledgeQuality.ts`
- Create: `frontend/src/utils/knowledgeQuality.test.ts`
- Modify: `frontend/src/api/knowledge-base/index.ts`（`ListKnowledgeFilesParams` L565 加 `quality_status`；`KnowledgeItem` 类型加两字段）

**Interfaces:**
- Produces:
  - `type QualityStatus = '' | 'pass' | 'warn' | 'fail' | 'unknown'`
  - `interface QualityIssue`、`interface KnowledgeQualityReport`、`interface KbQualityOverview`
  - `getKnowledgeQuality`、`recheckKnowledgeQuality`、`getKbQualityOverview`、`listQualityReports`、`recheckKbQuality`
  - `qualityColor`、`qualityI18nKey`、`qualityIcon`、`qualityVisible`

- [ ] **Step 1: 写工具失败测试**

`frontend/src/utils/knowledgeQuality.test.ts`：

```ts
import assert from 'node:assert/strict';
import test from 'node:test';

import { qualityColor, qualityI18nKey, qualityIcon, qualityVisible } from './knowledgeQuality';

test('qualityColor 映射状态', () => {
  assert.equal(qualityColor('pass'), 'success');
  assert.equal(qualityColor('warn'), 'warning');
  assert.equal(qualityColor('fail'), 'danger');
  assert.equal(qualityColor('unknown'), 'default');
  assert.equal(qualityColor(''), 'default');
});

test('qualityI18nKey 返回状态作为 key', () => {
  assert.equal(qualityI18nKey('fail'), 'fail');
});

test('qualityIcon 映射图标名', () => {
  assert.equal(qualityIcon('pass'), 'check-circle');
  assert.equal(qualityIcon('fail'), 'close-circle');
  assert.equal(qualityIcon('warn'), 'error-circle');
});

test('qualityVisible 未检查不显示', () => {
  assert.equal(qualityVisible(''), false);
  assert.equal(qualityVisible('unknown'), false);
  assert.equal(qualityVisible('pass'), true);
  assert.equal(qualityVisible('fail'), true);
});
```

- [ ] **Step 2: 运行测试确认失败**

Run: `cd frontend && node --test src/utils/knowledgeQuality.test.ts`
Expected: FAIL — 模块不存在。

- [ ] **Step 3: 实现 `frontend/src/utils/knowledgeQuality.ts`**

```ts
import type { QualityStatus } from '@/api/knowledge-base';

/** TDesign theme token per quality status. */
export function qualityColor(status: QualityStatus): 'success' | 'warning' | 'danger' | 'default' {
  switch (status) {
    case 'pass': return 'success';
    case 'warn': return 'warning';
    case 'fail': return 'danger';
    default: return 'default';
  }
}

/** i18n key suffix under `knowledgeBase.quality.status.*`. */
export function qualityI18nKey(status: QualityStatus): string {
  return status === '' ? 'unchecked' : status;
}

/** TDesign icon name per quality status. */
export function qualityIcon(status: QualityStatus): string {
  switch (status) {
    case 'pass': return 'check-circle';
    case 'fail': return 'close-circle';
    case 'warn': return 'error-circle';
    default: return 'help-circle';
  }
}

/** Only checked, actionable states show a badge; '' and 'unknown' stay quiet. */
export function qualityVisible(status: QualityStatus): boolean {
  return status === 'pass' || status === 'warn' || status === 'fail';
}
```

- [ ] **Step 4: 加 API 类型与函数**

`frontend/src/api/knowledge-base/index.ts`，在 `export type LifecycleStatus = ...`（L563）之后追加：

```ts
export type QualityStatus = '' | 'pass' | 'warn' | 'fail' | 'unknown';

export interface QualityIssue {
  code: string;
  severity: 'error' | 'warning';
  category: string;
  message: string;
  suggestion?: string;
  line?: number;
}

export interface KnowledgeQualityReport {
  knowledge_id: string;
  status: QualityStatus;
  score: number;
  doc_type: string;
  doc_type_source: string;
  error_count: number;
  warning_count: number;
  checked_at: string;
  issues: QualityIssue[];
}

export interface KbQualityOverview {
  total: number;
  checked: number;
  unchecked: number;
  pass: number;
  warn: number;
  fail: number;
  pass_rate: number;
  by_category: Record<string, number>;
  top_issues: Array<{ name: string; count: number }>;
  gate_mode: 'advisory' | 'enforce';
}
```

在 `ListKnowledgeFilesParams`（L565）加：

```ts
  quality_status?: QualityStatus;
```

（`buildListKnowledgeFilesQuery` 若显式列字段，同步加 `quality_status` 透传；核对 `knowledgeFileListQuery.ts`。）

在文件末尾追加 API 函数：

```ts
export function getKnowledgeQuality(id: string): Promise<KnowledgeQualityReport> {
  return get(`/api/v1/knowledge/${id}/quality`);
}
export function recheckKnowledgeQuality(id: string): Promise<void> {
  return post(`/api/v1/knowledge/${id}/quality/recheck`, {});
}
export function getKbQualityOverview(kbId: string): Promise<KbQualityOverview> {
  return get(`/api/v1/knowledge-bases/${kbId}/quality`);
}
export function listQualityReports(kbId: string, params: { status?: string } = {}) {
  const q = params.status ? `?status=${encodeURIComponent(params.status)}` : '';
  return get(`/api/v1/knowledge-bases/${kbId}/quality/documents${q}`);
}
export function recheckKbQuality(kbId: string, ids?: string[]): Promise<{ enqueued: number }> {
  return post(`/api/v1/knowledge-bases/${kbId}/quality/recheck`, { knowledge_ids: ids ?? [] });
}
```

> 核对 `get`/`post` 是否从本文件已导入、以及响应解包约定（是否 `.data`）。与相邻函数（如 `listKnowledgeFiles`）保持一致。

- [ ] **Step 5: 在 `KnowledgeItem`/`KnowledgeCard` 加字段**

`frontend/src/views/knowledge/components/DocumentListView.vue`（`interface KnowledgeItem` L20 附近）与 `DocumentCardView.vue`（`interface KnowledgeCard` L16 附近）各加：

```ts
  quality_status?: QualityStatus;
  quality_checked_at?: string;
```

（在 `<script setup>` 顶部 `import type { LifecycleStatus } from '@/api/knowledge-base';` 里追加 `QualityStatus`。）

- [ ] **Step 6: 运行工具测试 + 类型检查**

Run: `cd frontend && node --test src/utils/knowledgeQuality.test.ts && npm run type-check`
Expected: 测试 PASS；type-check 通过（如报未使用导入，按提示修正）。

- [ ] **Step 7: Commit**

```bash
git add frontend/src/api/knowledge-base/index.ts frontend/src/utils/knowledgeQuality.ts frontend/src/utils/knowledgeQuality.test.ts frontend/src/views/knowledge/components/DocumentListView.vue frontend/src/views/knowledge/components/DocumentCardView.vue
git commit -m "feat(quality): frontend API, types and quality badge utils"
```

---

### Task 14: 前端徽标 + 操作菜单 + i18n

**Files:**
- Modify: `frontend/src/views/knowledge/components/DocumentCardView.vue`（lifecycle 徽标旁 L395）
- Modify: `frontend/src/views/knowledge/components/DocumentListView.vue`（标题行 L336-350）
- Modify: `frontend/src/views/knowledge/components/DocumentActionMenu.vue`（emit 加 `quality`，L29/L104）
- Modify: `frontend/src/views/knowledge/KnowledgeBase.vue`（action 透传 + 打开抽屉）
- Modify: 6 × `frontend/src/i18n/locales/*/knowledge.ts`（`knowledgeBase.quality.*`）

**Interfaces:**
- Consumes: `qualityColor`/`qualityI18nKey`/`qualityIcon`/`qualityVisible`。
- Produces: 卡片/列表质量徽标；文档菜单 `quality` 动作；i18n 文案。

- [ ] **Step 1: 卡片加徽标**

`DocumentCardView.vue`，在 lifecycle `t-tag`（L395-402）之后追加：

```vue
          <t-tag
            v-if="qualityVisible((item.quality_status || '') as QualityStatus)"
            :theme="qualityColor((item.quality_status || '') as QualityStatus)"
            size="small"
            variant="light"
            style="margin-left: 6px; flex-shrink: 0;"
          >
            {{ t(`knowledgeBase.quality.status.${qualityI18nKey((item.quality_status || '') as QualityStatus)}`) }}
          </t-tag>
```

并在 `<script setup>` import 区加：

```ts
import { qualityColor, qualityI18nKey, qualityVisible } from '@/utils/knowledgeQuality';
import type { QualityStatus } from '@/api/knowledge-base';
```

- [ ] **Step 2: 列表加徽标**

`DocumentListView.vue`，在标题行 lifecycle 标签（L344-350）之后追加同款 `t-tag`（复用上面的模板块，把 `item` 类型换成 `KnowledgeItem`）。并加同样的 import。

- [ ] **Step 3: 操作菜单加 quality 动作**

`DocumentActionMenu.vue`：

- emit 类型（L21-29）加 `'quality'`；
- 在 lifecycle 菜单项（L104-106）之后加：

```vue
  <div v-if="canMutateKnowledge" class="doc-action-menu-item" @click.stop="emit('quality')">
    <t-icon class="icon" name="check-circle" />
    <span>{{ $t('knowledgeBase.quality.viewReport') }}</span>
  </div>
```

**关键：`quality` 事件必须穿过卡片/列表组件透传到 `KnowledgeBase.vue`。** `DocumentActionMenu` 是子组件，它的 `emit('quality')` 只在 `DocumentCardView`/`DocumentListView` 里被绑定后才会冒泡到页面。两个组件各有三处要改，缺一不可：

`DocumentCardView.vue`：
1. `defineEmits` 的 action 联合类型（L83）末尾加 `'quality'`；
2. `handleAction` 参数联合类型（L331）末尾加 `'quality'`；
3. 模板里 `<DocumentActionMenu ...>`（L456-465）在 `@lifecycle="handleAction('lifecycle', item)"`（L463）之后加：

```vue
                  @quality="handleAction('quality', item)"
```

`DocumentListView.vue`：
1. `defineEmits` 的 action 联合类型（L81）末尾加 `'quality'`；
2. `handleAction` 参数联合类型（L267）末尾加 `'quality'`；
3. 模板里 `<DocumentActionMenu ...>` 在 `@lifecycle="handleAction('lifecycle', item)"`（L445）之后加同样的 `@quality="handleAction('quality', item)"`。

> 三处联合类型必须同步加 `'quality'`，否则 `handleAction('quality', item)` 类型不匹配、type-check 报错；模板里漏加 `@quality` 则菜单点击无反应。

- [ ] **Step 4: KnowledgeBase.vue 透传并打开抽屉**

`KnowledgeBase.vue`：

- 在 `handleCardAction`/`handleListAction` 的 action 联合类型里加 `'quality'`；
- 加状态：

```ts
const qualityDrawerVisible = ref(false);
const qualityKnowledgeId = ref('');
function openQualityReport(item: { id: string }) {
  qualityKnowledgeId.value = item.id;
  qualityDrawerVisible.value = true;
}
```

- 在 action 分发里加：

```ts
  if (action === 'quality') { openQualityReport(item); return; }
```

> 本步只准备状态与分发（`qualityDrawerVisible`/`qualityKnowledgeId`/`openQualityReport`），**不导入抽屉组件**。抽屉 `QualityReportDrawer` 由 Task 15 创建并在 `KnowledgeBase.vue` 模板里挂载、复用这两个状态。Task 14 结束时 `openQualityReport` 已被 action 分发引用，不会触发"未使用变量"告警；type-check 可正常通过。

- [ ] **Step 5: i18n 文案（6 locale）**

每个 `frontend/src/i18n/locales/<locale>/knowledge.ts` 的 `knowledgeBase: { ... }` 内加 `quality` 块。zh-CN 示例：

```ts
    quality: {
      status: {
        pass: '通过',
        warn: '警告',
        fail: '失败',
        unknown: '未知',
        unchecked: '未检查',
      },
      viewReport: '质量报告',
      reportTitle: '文档质量报告',
      score: '质量分',
      docType: '文档类型',
      docTypeSource: { user: '手动指定', model: '自动判定', heuristic: '结构推断', default: '通用' },
      checkedAt: '检查时间',
      issues: '问题清单',
      noIssues: '未发现问题',
      recheck: '重新检查',
      overview: '质量治理',
      overviewTitle: '知识库质量概览',
      passRate: '通过率',
      distribution: '状态分布',
      topIssues: '高频问题',
      toFix: '待整改',
      gateMode: '门禁模式',
      gateAdvisory: '仅报告（advisory）',
      gateEnforce: '硬门禁（enforce）',
      recheckAll: '全库重检',
      enqueued: '已入队 {count} 个重检任务',
      category: { structure: '结构', metadata: '元数据', link: '链接' },
      settings: '质量治理设置',
      enable: '启用入库质量评估',
      requiredMetadata: '必需元数据',
      requiredSections: '必需章节（JSON，高级）',
    },
```

en-US 示例（其余 4 个 locale 按同样结构翻译，`check-i18n` 会校验键齐全）：

```ts
    quality: {
      status: {
        pass: 'Pass',
        warn: 'Warning',
        fail: 'Fail',
        unknown: 'Unknown',
        unchecked: 'Unchecked',
      },
      viewReport: 'Quality report',
      reportTitle: 'Document quality report',
      score: 'Score',
      docType: 'Document type',
      docTypeSource: { user: 'Manual', model: 'Auto', heuristic: 'Inferred', default: 'Generic' },
      checkedAt: 'Checked at',
      issues: 'Issues',
      noIssues: 'No issues found',
      recheck: 'Recheck',
      overview: 'Quality',
      overviewTitle: 'Knowledge base quality',
      passRate: 'Pass rate',
      distribution: 'Distribution',
      topIssues: 'Top issues',
      toFix: 'To fix',
      gateMode: 'Gate mode',
      gateAdvisory: 'Report only (advisory)',
      gateEnforce: 'Enforce',
      recheckAll: 'Recheck all',
      enqueued: 'Enqueued {count} recheck tasks',
      category: { structure: 'Structure', metadata: 'Metadata', link: 'Links' },
      settings: 'Quality settings',
      enable: 'Enable quality evaluation on ingest',
      requiredMetadata: 'Required metadata',
      requiredSections: 'Required sections (JSON, advanced)',
    },
```

> 其余 `zh-TW`、`ja-JP`、`ko-KR`、`ru-RU` 按 zh-CN/en-US 结构逐键翻译。若项目提供 `npm run regenerate-i18n-locales` 可先补齐骨架再翻译。

- [ ] **Step 6: 运行 i18n 检查 + 类型检查**

Run: `cd frontend && npm run check-i18n && npm run type-check`
Expected: 6 locale 全绿；类型通过（本任务不导入抽屉组件，无未使用导入问题；`qualityDrawerVisible`/`qualityKnowledgeId` 在 `openQualityReport` 中被写入，视为已使用）。

- [ ] **Step 7: Commit**

```bash
git add frontend/src/views/knowledge/components/DocumentCardView.vue frontend/src/views/knowledge/components/DocumentListView.vue frontend/src/views/knowledge/components/DocumentActionMenu.vue frontend/src/views/knowledge/KnowledgeBase.vue frontend/src/i18n/locales/*/knowledge.ts
git commit -m "feat(quality): document quality badges, action and i18n copy"
```

---

### Task 15: 质量报告抽屉

**Files:**
- Create: `frontend/src/views/knowledge/components/QualityReportDrawer.vue`
- Modify: `frontend/src/views/knowledge/KnowledgeBase.vue`（挂载抽屉，接 Task 14 占位）
- Create: `frontend/src/views/knowledge/components/QualityReportDrawer.test.ts`（可选，纯逻辑抽离时加）

**Interfaces:**
- Consumes: `getKnowledgeQuality`、`recheckKnowledgeQuality`、`qualityColor`/`qualityIcon`/`qualityI18nKey`。
- Produces: `QualityReportDrawer` 组件，props `{ visible: boolean; knowledgeId: string }`，emit `update:visible`。

- [ ] **Step 1: 实现抽屉组件**

`frontend/src/views/knowledge/components/QualityReportDrawer.vue`（仿 `KbTagManageDrawer.vue`）：

```vue
<template>
  <t-drawer :visible="visible" :header="t('knowledgeBase.quality.reportTitle')" size="480px"
    :footer="false" @update:visible="(v: boolean) => emit('update:visible', v)">
    <div v-if="loading" class="q-loading"><t-loading /></div>
    <div v-else-if="report">
      <div class="q-header">
        <t-tag :theme="qualityColor(report.status)" variant="light">
          {{ t(`knowledgeBase.quality.status.${qualityI18nKey(report.status)}`) }}
        </t-tag>
        <span class="q-score">{{ t('knowledgeBase.quality.score') }}: {{ report.score }}</span>
        <span class="q-type">
          {{ t('knowledgeBase.quality.docType') }}: {{ report.doc_type }}
          ({{ t(`knowledgeBase.quality.docTypeSource.${report.doc_type_source || 'default'}`) }})
        </span>
      </div>
      <div v-if="!report.issues.length" class="q-empty">{{ t('knowledgeBase.quality.noIssues') }}</div>
      <div v-for="(group, sev) in groupedIssues" :key="sev" class="q-group">
        <div class="q-group-title">{{ sev }}</div>
        <div v-for="issue in group" :key="issue.code + (issue.line || 0)" class="q-issue">
          <t-icon :name="issue.severity === 'error' ? 'close-circle' : 'error-circle'" />
          <div class="q-issue-body">
            <div class="q-issue-msg">{{ issue.message }}<span v-if="issue.line"> · L{{ issue.line }}</span></div>
            <div v-if="issue.suggestion" class="q-issue-suggest">{{ issue.suggestion }}</div>
          </div>
        </div>
      </div>
      <t-button theme="primary" variant="outline" :loading="rechecking" @click="onRecheck">
        {{ t('knowledgeBase.quality.recheck') }}
      </t-button>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { getKnowledgeQuality, recheckKnowledgeQuality, type KnowledgeQualityReport } from '@/api/knowledge-base';
import { qualityColor, qualityI18nKey } from '@/utils/knowledgeQuality';

const props = defineProps<{ visible: boolean; knowledgeId: string }>();
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>();
const { t } = useI18n();

const loading = ref(false);
const rechecking = ref(false);
const report = ref<KnowledgeQualityReport | null>(null);

const groupedIssues = computed(() => {
  const groups: Record<string, NonNullable<KnowledgeQualityReport['issues']>> = { error: [], warning: [] };
  for (const issue of report.value?.issues ?? []) {
    (groups[issue.severity] ||= []).push(issue);
  }
  return Object.fromEntries(Object.entries(groups).filter(([, v]) => v.length));
});

async function load() {
  if (!props.knowledgeId) return;
  loading.value = true;
  try { report.value = await getKnowledgeQuality(props.knowledgeId); }
  finally { loading.value = false; }
}
async function onRecheck() {
  rechecking.value = true;
  try { await recheckKnowledgeQuality(props.knowledgeId); await load(); }
  finally { rechecking.value = false; }
}
watch(() => [props.visible, props.knowledgeId], ([v]) => { if (v) load(); }, { immediate: true });
</script>

<style scoped>
.q-header { display: flex; gap: 12px; align-items: center; margin-bottom: 16px; flex-wrap: wrap; }
.q-group-title { font-weight: 600; margin: 12px 0 6px; }
.q-issue { display: flex; gap: 8px; padding: 6px 0; }
.q-issue-msg { font-size: 14px; }
.q-issue-suggest { font-size: 12px; color: var(--td-text-color-secondary); }
.q-empty { color: var(--td-text-color-secondary); padding: 24px 0; }
</style>
```

- [ ] **Step 2: 在 KnowledgeBase.vue 挂载抽屉**

在模板末尾（其它抽屉旁）加：

```vue
  <QualityReportDrawer
    :visible="qualityDrawerVisible"
    :knowledge-id="qualityKnowledgeId"
    @update:visible="qualityDrawerVisible = $event"
  />
```

在 `<script setup>` import：

```ts
import QualityReportDrawer from './components/QualityReportDrawer.vue';
```

- [ ] **Step 3: 类型检查**

Run: `cd frontend && npm run type-check`
Expected: 通过。

- [ ] **Step 4: Commit**

```bash
git add frontend/src/views/knowledge/components/QualityReportDrawer.vue frontend/src/views/knowledge/KnowledgeBase.vue
git commit -m "feat(quality): quality report drawer"
```

---

### Task 16: KB 治理面板 + KB 设置区块

**Files:**
- Create: `frontend/src/views/knowledge/components/QualityOverviewDrawer.vue`
- Modify: `frontend/src/views/knowledge/KnowledgeBase.vue`（`kb-title-actions` 加"质量"按钮 + 挂载抽屉）
- Modify: `frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue`（`navItems` 加"质量治理"section + 表单）

**Interfaces:**
- Consumes: `getKbQualityOverview`、`recheckKbQuality`、`listQualityReports`；KB 更新走 `UpdateKnowledgeBase`（`Config.QualityConfig`）。
- Produces: `QualityOverviewDrawer` 组件。

- [ ] **Step 1: 实现治理抽屉**

`frontend/src/views/knowledge/components/QualityOverviewDrawer.vue`：

```vue
<template>
  <t-drawer :visible="visible" :header="t('knowledgeBase.quality.overviewTitle')" size="560px"
    :footer="false" @update:visible="(v: boolean) => emit('update:visible', v)">
    <div v-if="loading"><t-loading /></div>
    <div v-else-if="overview">
      <div class="ov-passrate">
        <span class="ov-big">{{ Math.round(overview.pass_rate * 100) }}%</span>
        <span>{{ t('knowledgeBase.quality.passRate') }}</span>
      </div>
      <div class="ov-dist">
        <span v-for="seg in distribution" :key="seg.status" class="ov-seg"
          :style="{ flex: seg.count, background: seg.color }" :title="`${seg.status}: ${seg.count}`" />
      </div>
      <div class="ov-actions">
        <t-tag>{{ t('knowledgeBase.quality.gateMode') }}: {{ overview.gate_mode }}</t-tag>
        <t-button size="small" theme="primary" variant="outline" :loading="rechecking" @click="onRecheckAll">
          {{ t('knowledgeBase.quality.recheckAll') }}
        </t-button>
      </div>
      <div class="ov-section">
        <div class="ov-title">{{ t('knowledgeBase.quality.topIssues') }}</div>
        <div v-for="issue in overview.top_issues" :key="issue.name" class="ov-row">
          <span>{{ issue.name }}</span><span>{{ issue.count }}</span>
        </div>
        <div v-if="!overview.top_issues.length" class="ov-empty">{{ t('knowledgeBase.quality.noIssues') }}</div>
      </div>
    </div>
  </t-drawer>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue';
import { useI18n } from 'vue-i18n';
import { getKbQualityOverview, recheckKbQuality, type KbQualityOverview } from '@/api/knowledge-base';

const props = defineProps<{ visible: boolean; kbId: string }>();
const emit = defineEmits<{ (e: 'update:visible', v: boolean): void }>();
const { t } = useI18n();

const loading = ref(false);
const rechecking = ref(false);
const overview = ref<KbQualityOverview | null>(null);

const distribution = computed(() => {
  const o = overview.value;
  if (!o) return [];
  return [
    { status: 'pass', count: o.pass, color: 'var(--td-success-color)' },
    { status: 'warn', count: o.warn, color: 'var(--td-warning-color)' },
    { status: 'fail', count: o.fail, color: 'var(--td-error-color)' },
  ].filter((s) => s.count > 0);
});

async function load() {
  if (!props.kbId) return;
  loading.value = true;
  try { overview.value = await getKbQualityOverview(props.kbId); }
  finally { loading.value = false; }
}
async function onRecheckAll() {
  rechecking.value = true;
  try { await recheckKbQuality(props.kbId); await load(); }
  finally { rechecking.value = false; }
}
watch(() => [props.visible, props.kbId], ([v]) => { if (v) load(); }, { immediate: true });
</script>

<style scoped>
.ov-passrate { display: flex; align-items: baseline; gap: 8px; margin-bottom: 12px; }
.ov-big { font-size: 32px; font-weight: 700; }
.ov-dist { display: flex; height: 10px; border-radius: 5px; overflow: hidden; margin-bottom: 16px; }
.ov-seg { height: 100%; }
.ov-actions { display: flex; gap: 12px; align-items: center; margin-bottom: 16px; }
.ov-title { font-weight: 600; margin-bottom: 8px; }
.ov-row { display: flex; justify-content: space-between; padding: 4px 0; }
.ov-empty { color: var(--td-text-color-secondary); }
</style>
```

- [ ] **Step 2: KnowledgeBase.vue 加"质量"按钮 + 挂载**

页面已有的 KB id 是 `const kbId = computed(() => (route.params as any).kbId as string || '')`（`KnowledgeBase.vue:94`），可直接用 `kbId`。按钮锚点是 `<div class="kb-title-actions">`（`KnowledgeBase.vue:2585`），里面已有 `KBInfoPopover` 与"设置"圆形按钮（`:2586-2592`）。在该 `<div>` 内、设置按钮之后加一个同款圆形按钮（与现有 `kb-settings-button` 一致，仅 `canManage` 可见）：

```vue
              <t-tooltip v-if="canManage" :content="$t('knowledgeBase.quality.overview')" placement="top">
                <button type="button" class="kb-settings-button" :aria-label="$t('knowledgeBase.quality.overview')"
                  :disabled="!kbId" @click="qualityOverviewVisible = true">
                  <t-icon name="check-circle" size="16px" />
                </button>
              </t-tooltip>
```

`<script setup>` 顶部（与其它组件 import 一起）加 import 与状态：

```ts
import QualityOverviewDrawer from './components/QualityOverviewDrawer.vue';
const qualityOverviewVisible = ref(false);
```

模板里（根节点内、与其它弹窗/抽屉同级）挂载抽屉：

```vue
  <QualityOverviewDrawer
    :visible="qualityOverviewVisible"
    :kb-id="kbId"
    @update:visible="qualityOverviewVisible = $event"
  />
```

- [ ] **Step 3: KB 设置模态加质量区块**

`KnowledgeBaseEditorModal.vue` 的真实结构（务必按此接入，不要臆造 `props.kb`/`activeSection`）：
- 左侧导航由 `navItems`（computed，`L829`）产出；section 面板用 `currentSection`（`ref('basic')`，`L732`）控制显隐，面板容器是 `<div v-if/v-show="currentSection === 'xxx'" class="section">`（不是 `kb-section`）。
- 表单数据是 `formData`（`ref<any>`，`L902`），编辑模式由 `loadKBData`（`L1096`）从 `getKnowledgeBaseById` 回填；提交时 `buildSubmitData`（`L~1600`）把 `formData` 拍平成 `data`，编辑模式在 `doSubmit`（`L1780`）里组装 `updateConfig` 后调 `updateKnowledgeBase`。
- `profileConfig`/`autoTagConfig` 的现有模式就是"`formData` 里一个子对象 + `buildSubmitData` 拍平 + `doSubmit` 的 `updateConfig` 带上"。质量配置照抄这个模式。

- `navItems`（`L829`）在非 FAQ 分支（`L841-849` 的 `items.push(...)`）里追加一项（与 `advanced` 同级）：

```ts
      { key: 'quality', icon: 'check-circle', label: t('knowledgeBase.quality.settings') },
```

- **`navGroups`（`L864`）也要加**，否则侧栏不显示：左侧导航是 `navGroups` 用 `pickItems([...])` 从 `navItems` 里挑，没被任何组挑中的 item 不渲染。在 `processing` 组的 `pickItems`（`L877`）里把 `'quality'` 加到 `'advanced'` 之后：

```ts
      items: pickItems(['parser', 'chunking', 'multimodal', 'asr', 'graph', 'advanced', 'quality']),
```

- 表单面板：在 `<div v-if="!isFAQ" v-show="currentSection === 'advanced'" class="section">`（`L552`）之后加一个面板，写法与该文件现有面板一致（`form-item`/`form-label` 而非 `t-form-item`）：

```vue
      <div v-if="!isFAQ && formData" v-show="currentSection === 'quality'" class="section">
        <div class="form-item">
          <label class="form-label">{{ t('knowledgeBase.quality.enable') }}</label>
          <t-switch v-model="formData.qualityConfig.enabled" />
        </div>
        <div class="form-item">
          <label class="form-label">{{ t('knowledgeBase.quality.gateMode') }}</label>
          <t-radio-group v-model="formData.qualityConfig.gateMode">
            <t-radio value="advisory">{{ t('knowledgeBase.quality.gateAdvisory') }}</t-radio>
            <t-radio value="enforce">{{ t('knowledgeBase.quality.gateEnforce') }}</t-radio>
          </t-radio-group>
        </div>
        <div class="form-item">
          <label class="form-label">{{ t('knowledgeBase.quality.requiredMetadata') }}</label>
          <t-tag-input v-model="formData.qualityConfig.requiredMetadata" />
        </div>
        <div class="form-item">
          <label class="form-label">{{ t('knowledgeBase.quality.requiredSections') }}</label>
          <t-textarea v-model="formData.qualityConfig.requiredSectionsJson" :autosize="{ minRows: 4 }" />
        </div>
      </div>
```

- `initFormData`（`L956`）里，与 `profileConfig`（`L1043`）并列加一个默认子对象：

```ts
    qualityConfig: {
      enabled: true,
      gateMode: 'advisory' as 'advisory' | 'enforce',
      requiredMetadata: [] as string[],
      requiredSectionsJson: '',
    },
```

- `loadKBData` 回填 `formData.value = {...}`（`L1124` 起）里，与 `profileConfig`（`L1216`）并列加：

```ts
      qualityConfig: {
        enabled: kb.quality_config?.enabled ?? true,
        gateMode: kb.quality_config?.gate_mode === 'enforce' ? 'enforce' : 'advisory',
        requiredMetadata: kb.quality_config?.required_metadata ?? [],
        requiredSectionsJson: kb.quality_config?.required_sections
          ? JSON.stringify(kb.quality_config.required_sections, null, 2)
          : '',
      },
```

（`kb` 来自 `getKnowledgeBaseById` 的 `data`；需在 `frontend/src/api/knowledge-base/index.ts` 的 KB 详情类型里补 `quality_config?: KnowledgeQualityConfigView`，见下。）

- `buildSubmitData` 里，与 `data.profile_config = {...}`（`L1674`）并列加拍平：

```ts
  data.quality_config = {
    enabled: formData.value.qualityConfig?.enabled ?? true,
    gate_mode: formData.value.qualityConfig?.gateMode || 'advisory',
    required_metadata: formData.value.qualityConfig?.requiredMetadata || [],
    required_sections: parseQualitySections(formData.value.qualityConfig?.requiredSectionsJson || ''),
  }
```

其中 `parseQualitySections` 是模块级小工具（解析失败/空返回 `undefined`，让后端保持默认模板）：

```ts
function parseQualitySections(text: string): Record<string, string[]> | undefined {
  if (!text.trim()) return undefined
  try { return JSON.parse(text) } catch { return undefined }
}
```

- `doSubmit` 编辑模式组装 `updateConfig`（`L1788` 起），在 `updateConfig.profile_config = data.profile_config`（`L1807`）旁加：

```ts
        updateConfig.quality_config = data.quality_config
```

> 创建模式：`createKnowledgeBase` 目前不接受 `quality_config`。质量配置是"后置治理"，新建时用默认值即可，无需在创建请求里传；用户建完 KB 再进设置调整。若想让创建即带配置，需同时改 `createKnowledgeBase` 的入参与后端 handler——超出本任务范围，不做。

- 补 API 类型：`frontend/src/api/knowledge-base/index.ts` 在 `KnowledgeBaseProfileConfig`（`L426`）附近加：

```ts
export interface KnowledgeQualityConfigView {
  enabled?: boolean;
  gate_mode?: 'advisory' | 'enforce';
  required_metadata?: string[];
  required_sections?: Record<string, string[]>;
}
```

并在 `updateKnowledgeBase` 的 `config` 入参类型（`L398-418`）里，`profile_config?`（`L411`）之后加：

```ts
    quality_config?: KnowledgeQualityConfigView;
```

（KB 详情返回类型若单独声明了 `quality_config`，同步补 `quality_config?: KnowledgeQualityConfigView`；`getKnowledgeBaseById` 当前返回宽松类型，`loadKBData` 里用 `kb.quality_config` 时按需 `as any` 收口。）

- [ ] **Step 4: 类型检查 + i18n**

Run: `cd frontend && npm run type-check && npm run check-i18n`
Expected: 通过。

- [ ] **Step 5: Commit**

```bash
git add frontend/src/views/knowledge/components/QualityOverviewDrawer.vue frontend/src/views/knowledge/KnowledgeBase.vue frontend/src/views/knowledge/KnowledgeBaseEditorModal.vue
git commit -m "feat(quality): KB quality overview drawer and settings section"
```

---

## Phase P4 — 门禁与存量治理

### Task 17: 读时门禁 `qualityAllowFilter`

**Files:**
- Modify: `internal/application/service/knowledgebase_search_results.go`（`lifecycleAllowFilter` 之后加 `qualityAllowFilter`；`processSearchResultsAtRevisions` 过滤循环 L76-89 加 quality 判定 + 批量取 KB 配置）
- Create: `internal/application/service/knowledgebase_quality_filter_test.go`

**Interfaces:**
- Consumes: `types.Knowledge.QualityStatus`、`types.KnowledgeBase.QualityConfig`。
- Produces:
  - `func qualityAllowFilter(enforced bool) func(*types.Knowledge) bool`
  - `processSearchResultsAtRevisions` 在 enforce KB 中过滤 `quality_status == "fail"`。

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledgebase_quality_filter_test.go`：

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestQualityAllowFilterDisabledAlwaysTrue(t *testing.T) {
	f := qualityAllowFilter(false)
	assert.True(t, f(&types.Knowledge{QualityStatus: types.QualityStatusFail}))
}

func TestQualityAllowFilterEnforcedBlocksFail(t *testing.T) {
	f := qualityAllowFilter(true)
	assert.False(t, f(&types.Knowledge{QualityStatus: types.QualityStatusFail}))
	assert.True(t, f(&types.Knowledge{QualityStatus: types.QualityStatusPass}))
	assert.True(t, f(&types.Knowledge{QualityStatus: ""}), "unchecked must never be blocked")
	assert.True(t, f(&types.Knowledge{QualityStatus: types.QualityStatusUnknown}))
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/application/service/ -run TestQualityAllowFilter -v`
Expected: FAIL — `undefined: qualityAllowFilter`。

- [ ] **Step 3: 实现过滤器**

`internal/application/service/knowledgebase_search_results.go`，在 `lifecycleAllowFilter`（L30）之后追加：

```go
// qualityAllowFilter returns a predicate deciding whether a document may be
// recalled under the KB's quality gate. When the gate is off it always allows;
// when on it blocks only documents whose quality_status is "fail". The empty
// string (never checked) and "unknown" (check failed) are always allowed.
func qualityAllowFilter(enforced bool) func(k *types.Knowledge) bool {
	if !enforced {
		return func(*types.Knowledge) bool { return true }
	}
	return func(k *types.Knowledge) bool {
		return k.QualityStatus != types.QualityStatusFail
	}
}
```

- [ ] **Step 4: 接入 `processSearchResultsAtRevisions`**

`knowledgebase_search_results.go`，在 `allow := lifecycleAllowFilter(includeStates)`（L76）之后，批量取涉及 KB 的门禁开关：

```go
	qualityEnforced, err := s.qualityEnforcedByKB(ctx, knowledgeMap)
	if err != nil {
		return nil, err
	}
```

在过滤循环（L79-89）里 `if !allow(knowledge, now) { continue }` 之后追加：

```go
		if !qualityAllowFilter(qualityEnforced[knowledge.KnowledgeBaseID])(knowledge) {
			continue
		}
```

并在文件末尾追加批量查询辅助：

```go
// qualityEnforcedByKB batch-loads which knowledge bases enforce the quality
// gate, keyed by KB id. Only KBs whose config sets gate_mode=enforce appear as
// true. One query per search.
func (s *knowledgeBaseService) qualityEnforcedByKB(
	ctx context.Context, knowledgeMap map[string]*types.Knowledge,
) (map[string]bool, error) {
	ids := make([]string, 0, len(knowledgeMap))
	seen := make(map[string]struct{}, len(knowledgeMap))
	for _, k := range knowledgeMap {
		if k == nil {
			continue
		}
		if _, ok := seen[k.KnowledgeBaseID]; !ok {
			seen[k.KnowledgeBaseID] = struct{}{}
			ids = append(ids, k.KnowledgeBaseID)
		}
	}
	out := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	// knowledgeBaseService holds its own repo (s.repo), not a kbService. Batch
	// load the KB rows directly.
	kbs, err := s.repo.GetKnowledgeBaseByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, kb := range kbs {
		if kb != nil && kb.QualityConfig.EffectiveGateMode() == "enforce" {
			out[kb.ID] = true
		}
	}
	return out, nil
}
```

> `knowledgeBaseService` 持有 `repo interfaces.KnowledgeBaseRepository`（`knowledgebase.go:49`），**没有** `kbService` 字段。`interfaces.KnowledgeBaseRepository.GetKnowledgeBaseByIDs(ctx, ids)`（`interfaces/knowledgebase.go:208`）存在，直接用它批量取 KB 行。

- [ ] **Step 5: 运行测试 + 回归**

Run: `go test ./internal/application/service/ -run 'TestQualityAllowFilter|TestSearchResults|TestRerank' -v`
Expected: 新测试 PASS；既有搜索/重排测试不回归（未开 enforce 时闭包恒 true，行为不变）。

- [ ] **Step 6: Commit**

```bash
git add internal/application/service/knowledgebase_search_results.go internal/application/service/knowledgebase_quality_filter_test.go
git commit -m "feat(quality): read-time quality gate in retrieval"
```

---

### Task 18: 更新元数据类型触发重评估

**Files:**
- Modify: `internal/handler/knowledge.go`（`UpdateKnowledge` 检测 `custom_metadata.type` 变化后入队 recheck）

**Interfaces:**
- Consumes: `interfaces.KnowledgeQualityService.RecheckKnowledgeQuality`。
- Produces: 改 `custom_metadata.type` 时异步重评估（不重解析）。

- [ ] **Step 1: 写失败测试**

`internal/application/service/knowledge_quality_typechange_test.go`（把「是否需重评估」抽成纯函数便于测）：

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestCustomMetadataTypeChanged(t *testing.T) {
	oldMeta := types.JSON(`{"type":"how-to"}`)
	assert.True(t, customMetadataTypeChanged(oldMeta, types.JSON(`{"type":"reference"}`)))
	assert.False(t, customMetadataTypeChanged(oldMeta, types.JSON(`{"type":"how-to"}`)))
	assert.False(t, customMetadataTypeChanged(oldMeta, nil))
}
```

- [ ] **Step 2: 运行测试确认失败**

Run: `go test ./internal/application/service/ -run TestCustomMetadataTypeChanged -v`
Expected: FAIL — `undefined: customMetadataTypeChanged`。

- [ ] **Step 3: 实现 + 接入**

在 `internal/application/service/knowledge_quality.go` 末尾追加两个函数（`customMetadataString` 已在 Task 10 定义于同文件末尾 `L2871`，**此处直接复用，不要重复定义**；只需新增下面两个）：

```go
// customMetadataTypeChanged reports whether the `type` key differs between two
// CustomMetadata blobs (nil/empty new means "no change").
func customMetadataTypeChanged(oldMeta, newMeta types.JSON) bool {
	if len(newMeta) == 0 {
		return false
	}
	return customMetadataString(oldMeta, "type") != customMetadataString(newMeta, "type")
}

// CustomMetadataTypeChanged is the exported wrapper for handler use.
func CustomMetadataTypeChanged(oldMeta, newMeta types.JSON) bool {
	return customMetadataTypeChanged(oldMeta, newMeta)
}
```

（该文件在 Task 10 已 `import "encoding/json"` 与 `"github.com/Tencent/WeKnora/internal/types"`，无需重复 import。）

在 `internal/handler/knowledge.go` 的 `UpdateKnowledge` 中接入。**注意：现有实现（`L2422-2489`）并不读取旧值**——它在 `L2444` 直接 `knowledge := types.Knowledge{ID: id, CustomMetadata: types.JSON(req.CustomMetadata)}` 后调 `h.kgService.UpdateKnowledge`。因此必须在更新前显式读旧值，且用租户作用域的 `effCtx`（不是 `ctx`）：

在 `var req UpdateKnowledgeRequest` 绑定成功之后、构造 `knowledge := ...` 之前，插入：

```go
	// Snapshot the old metadata before the update so we can detect a type change.
	var oldCustomMetadata types.JSON
	if h.qualityService != nil && len(req.CustomMetadata) > 0 {
		if old, gerr := h.kgService.GetKnowledgeByID(effCtx, id); gerr == nil && old != nil {
			oldCustomMetadata = old.CustomMetadata
		}
	}
```

然后在 `h.kgService.UpdateKnowledge(...)` 成功、`c.JSON` 返回之前（`L2483` 日志之后）加入触发：

```go
	// If the user changed custom_metadata.type, re-evaluate quality (no reparse).
	if h.qualityService != nil && len(req.CustomMetadata) > 0 &&
		service.CustomMetadataTypeChanged(oldCustomMetadata, types.JSON(req.CustomMetadata)) {
		if err := h.qualityService.RecheckKnowledgeQuality(effCtx, id); err != nil {
			logger.Warnf(ctx, "enqueue quality recheck after type change failed: %v", err)
		}
	}
```

> 读旧值必须用 `effCtx`（`resolveKnowledgeAndValidateKBAccess` 返回的租户上下文，`L2432`），与后续 `UpdateKnowledge`/`GetKnowledgeByID` 一致；否则跨租户读到空。`oldCustomMetadata` 为 `nil` 时 `CustomMetadataTypeChanged` 按"旧值无 type"处理（新值有 type 即视为变化），符合预期。

- [ ] **Step 4: 运行测试 + 编译**

Run: `go test ./internal/application/service/ -run TestCustomMetadataTypeChanged -v && go build ./internal/...`
Expected: PASS + 编译通过。

- [ ] **Step 5: Commit**

```bash
git add internal/application/service/knowledge_quality.go internal/application/service/knowledge_quality_typechange_test.go internal/handler/knowledge.go
git commit -m "feat(quality): re-evaluate on custom_metadata.type change"
```

---

### Task 19: 全量验证 + 验收

**Files:** 无新增；运行全量测试与人工验收。

- [ ] **Step 1: 后端全量相关测试**

Run:
```bash
CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" \
  go test ./internal/quality/... ./internal/application/repository/... ./internal/application/service/... \
  ./internal/handler/... ./internal/types/... ./internal/database/...
```
Expected: 全绿。若 MinGW 冲突，先把 `D:\Config\mingw64\bin` 放 PATH 最前。

- [ ] **Step 2: 迁移升降级可逆**

Run: `CGO_ENABLED=1 GOTOOLCHAIN=go1.26.0 CGO_LDFLAGS="-static-libstdc++ -static-libgcc" go test ./internal/database/... -run TestSQLiteMigrations -v`
Expected: PASS（fresh→59；v4/v16 升级→59）。

- [ ] **Step 3: 前端全量**

Run: `cd frontend && npm run test && npm run type-check && npm run check-i18n`
Expected: 全绿。

- [ ] **Step 4: 人工验收（对照 spec §7.6）**

逐条核对：
1. 上传结构完整 how-to → 徽标绿"通过"，报告无 error。
2. 上传缺"前置条件"的 how-to → 徽标红，报告含 `structure.missing_section` + 建议。
3. 上传无标题含 TODO 的文档 → 报告含 `structure.no_headings` + `structure.placeholder_text`。
4. KB 开 enforce + 文档 fail → 不出现在检索结果，但列表可见、可看报告。
5. KB 治理面板显示通过率/分布/Top 问题/待整改，"全库重检"异步执行。
6. 存量文档点"重检" → 无快照走重解析、有快照走快评估，最终出报告。
7. 所有测试通过；check-i18n 6 locale 全绿；双库迁移升降级可逆。

- [ ] **Step 5: 最终提交（如有收尾改动）**

```bash
git add -A
git commit -m "test(quality): end-to-end verification of document quality governance"
```

---

## Self-Review

**1. Spec coverage（对照 spec 各节）：**
- §3 数据模型 → Task 1（表/列）、Task 2（类型/字段）、Task 12（KB config 合并）。
- §4 规则引擎 → Task 3（Outline）、Task 4（类型推断）、Task 5（规则集/评估）。
- §5 入库集成与门禁 → Task 8（快照）、Task 9（fan-out）、Task 10（评估服务）、Task 17（门禁）、Task 18（type 变更重评估）。
- §6 接口与前端 → Task 11（接口/路由/列表筛选）、Task 13-16（前端）。
- §7 存量/测试/落地 → Task 10（批量重检分流）、Task 19（验收）。

**2. Placeholder scan：** 所有步骤含实际代码或明确命令；"核对实际方法名"处均给了 grep 命令与回退方案，不是空洞 TBD。

**3. Type consistency：**
- `QualityStatusUnknown/Pass/Warn/Fail` 全程一致；`''` 作为未检查零值未定义常量（与 spec §5.6 一致）。
- `KnowledgeQualityReport` 行类型（含 `IssueList`/`*Outline` Valuer）在 repo/service/API 复用。
- `ParseOutline`→`InferDocType`→`Evaluate` 签名与 `EvalInput`/`InferInput` 字段名在 Task 3-5、10 一致。
- 任务常量 `TypeKnowledgeQuality` 在 Task 7 定义，Task 9/10 使用一致。
- 前端 `QualityStatus`/`KnowledgeQualityReport`/`KbQualityOverview` 在 Task 13 定义，Task 14-16 使用一致。

**已完成现场核对并写入计划的适配点：**
- Task 10/17 仓库方法名：`GetKnowledgeBaseByID`、`CountKnowledgeByKnowledgeBaseID`、`ListKnowledgeByKnowledgeBaseID`、`GetKnowledgeBaseByIDs` 均已核对签名（含 tenant 作用域）并写入计划。
- Task 11 路由 guard：`Viewer`/`KBAccessRead`/`KBAccessWrite`/`OwnedKBOrAdmin`/`OwnedKnowledgeKBOrAdmin`/`KBAccessReadFromKnowledgeIDParamWithUniversal`/`KBAccessWriteFromKnowledgeIDParam` 及 `apiKeyGroup`/`apiKeyRetrieve`/`apiKeyIngest`/`apiKeyFullAccess` 均已在 `rbac.go` 核对存在且签名匹配。
- Task 16 前端接入：已核对 `KnowledgeBaseEditorModal.vue` 的真实结构——`formData`（`ref<any>`）+ `currentSection`（非 `activeSection`）+ `class="section"`（非 `kb-section`）+ `loadKBData` 回填 + `buildSubmitData`→`data`→`doSubmit` 的 `updateConfig` 保存链；`KnowledgeBase.vue` 的 KB id 是 `kbId`（`:94`），按钮锚点 `kb-title-actions`（`:2585`）。计划已按真实结构改写，并补齐 `KnowledgeQualityConfigView` API 类型。
- Task 18 类型变更触发：已核对 `UpdateKnowledge`（`knowledge.go:2422`）不读旧值（`L2444` 直接构造 `types.Knowledge{ID: id,...}`），计划改为在更新前用 `effCtx` 显式读旧 `CustomMetadata`；新增导出包装 `CustomMetadataTypeChanged` 供 handler 复用，底层 `customMetadataString` 复用 Task 10 已定义的版本（不重复定义）。
- 构造函数装配：`NewKnowledgeHandler`（`knowledge.go:88`，11 参）由 fx `Provide` 自动注入；新增 `qualityService` 参数后仅需 Task 10 在容器注册 `interfaces.KnowledgeQualityService` 绑定（已含）。测试调用点 `sync_task_transfer_test.go:95-97` 补一个 `nil` 已写入计划。
