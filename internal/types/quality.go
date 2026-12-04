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
