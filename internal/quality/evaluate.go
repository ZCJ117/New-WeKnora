package quality

import (
	"fmt"
	"sort"
	"strings"
	"time"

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
	// Now drives the metadata.stale rule. A zero value disables the check
	// entirely, keeping Evaluate pure and existing callers unaffected.
	Now time.Time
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
		// A missing required section is a hard error only when the user pinned
		// the type (CustomMetadata.type). When the type came from the model or a
		// heuristic guess, the template is advisory: we may simply have guessed
		// the wrong Diátaxis category for a freely-structured document, so a
		// "missing" section is a warning, never a gate.
		missingSeverity := types.QualitySeverityWarning
		if in.DocTypeSource == types.QualityDocTypeSourceUser {
			missingSeverity = types.QualitySeverityError
		}
		required := requiredSectionsFor(in.DocType, in.RequiredSections)
		headingTexts := make([]string, 0, len(outline.Headings))
		for _, h := range outline.Headings {
			headingTexts = append(headingTexts, h.Text)
		}
		allPresent := true
		positions := make([]int, 0, len(required))
		for _, req := range required {
			idx := sectionFirstMatch(headingTexts, req)
			if idx < 0 {
				allPresent = false
				add(types.Issue{Code: "structure.missing_section", Severity: missingSeverity,
					Category:   types.QualityCategoryStructure,
					Message:    fmt.Sprintf("缺少必需章节：%s", req),
					Suggestion: fmt.Sprintf("补充『%s』章节", req)})
				continue
			}
			positions = append(positions, idx)
		}
		// Order check only when every required section is present; otherwise the
		// missing_section errors above already explain the gap.
		if allPresent {
			outOfOrder := false
			for i := 1; i < len(positions); i++ {
				if positions[i] < positions[i-1] {
					outOfOrder = true
					break
				}
			}
			if outOfOrder {
				add(types.Issue{Code: "structure.section_order", Severity: types.QualitySeverityWarning,
					Category: types.QualityCategoryStructure, Message: "必需章节顺序异常", Suggestion: "建议按模板顺序"})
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
	kbOverride := len(required) > 0
	// Frontmatter is a hand-authored Markdown convention. Imported sources
	// (docx/pdf/txt/…) never carry a YAML block, so holding them to the default
	// frontmatter contract would fail every imported document on `type` alone.
	// When the document has no frontmatter and the KB did not explicitly opt in
	// via RequiredMetadata, the default metadata rules simply do not apply.
	if !outline.HasFrontmatter && !kbOverride {
		return nil
	}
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
	// Owner is handled separately: an explicit KB requirement is an error (the
	// KB opted in), otherwise a missing owner is only a warning (metadata.no_owner).
	ownerExplicitlyRequired := kbOverride && containsString(required, "owner")
	for _, key := range required {
		if key == "owner" {
			continue
		}
		if key == "title" && !has("title") && strings.TrimSpace(in.FallbackTitle) != "" {
			continue // Knowledge.Title backs the title requirement
		}
		if !has(key) {
			// status is intentionally lenient (warning) so legacy docs don't all
			// fail; other keys (type/title) are errors.
			sev := types.QualitySeverityError
			if key == "status" {
				sev = types.QualitySeverityWarning
			}
			issues = append(issues, types.Issue{Code: "metadata.missing_required", Severity: sev,
				Category: types.QualityCategoryMetadata, Message: fmt.Sprintf("缺少元数据：%s", key),
				Suggestion: fmt.Sprintf("补充 %s 元数据", key)})
		}
	}
	if !has("owner") {
		if ownerExplicitlyRequired {
			issues = append(issues, types.Issue{Code: "metadata.missing_required", Severity: types.QualitySeverityError,
				Category: types.QualityCategoryMetadata, Message: "缺少元数据：owner",
				Suggestion: "补充 owner 元数据"})
		} else {
			issues = append(issues, types.Issue{Code: "metadata.no_owner", Severity: types.QualitySeverityWarning,
				Category: types.QualityCategoryMetadata, Message: "未指定责任人", Suggestion: "指定责任人"})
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
	if !in.Now.IsZero() {
		if t, ok := staleAfterTime(fm); ok && in.Now.After(t) {
			issues = append(issues, types.Issue{Code: "metadata.stale", Severity: types.QualitySeverityWarning,
				Category: types.QualityCategoryMetadata, Message: "文档已过期", Suggestion: "复审文档"})
		}
	}
	return issues
}

// staleAfterTime parses the frontmatter stale_after field. yaml.v3 resolves an
// unquoted date to time.Time, while a quoted value stays a string, so both are
// accepted; strings try "2006-01-02" first, then RFC3339. ok is false when the
// field is absent or unparseable.
func staleAfterTime(fm map[string]any) (time.Time, bool) {
	switch v := fm["stale_after"].(type) {
	case time.Time:
		return v, true
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return time.Time{}, false
		}
		if t, err := time.Parse("2006-01-02", s); err == nil {
			return t, true
		}
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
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
