package quality

import (
	"testing"
	"time"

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
	// A truly "complete" how-to must also satisfy the default required metadata
	// (type/title/owner/status + sources); otherwise metadata.missing_required
	// and metadata.no_source fire and the document cannot pass. The brief's
	// fixture omitted frontmatter, which is inconsistent with its own
	// TestEvaluateMissingSection (same frontmatter-less shape expecting
	// metadata.missing_required). Frontmatter is added here to make the fixture
	// a complete, passing document without weakening the rule semantics.
	md := `---
type: how-to
title: 完整操作指南
owner: docs-team
status: active
sources: manual
---
# 目标
内容内容内容内容内容内容内容内容内容内容。
## 适用范围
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
	// User pinned the type: the Diátaxis template is a contract, so a missing
	// required section is an error and the document fails.
	r := Evaluate(outline, EvalInput{
		DocType: types.QualityDocTypeHowTo, DocTypeSource: types.QualityDocTypeSourceUser,
		FallbackTitle: "t", RulesetVersion: RulesetVersion,
	})
	require.Contains(t, codes(r), "structure.missing_section")
	iss := findIssue(r, "structure.missing_section")
	require.NotNil(t, iss)
	assert.Equal(t, types.QualitySeverityError, iss.Severity)
	assert.Equal(t, types.QualityStatusFail, r.Status)
	// No frontmatter and no KB override: the default metadata rules do not apply,
	// so an imported document is not failed on `type` alone.
	assert.NotContains(t, codes(r), "metadata.missing_required")
}

// A freely-structured document whose type was only guessed must not be failed
// for not matching the guessed template; missing sections are advisory.
func TestEvaluateHeuristicTypeMissingSectionWarns(t *testing.T) {
	md := "# 概述\n内容内容内容内容内容内容内容内容内容内容。\n"
	r := Evaluate(ParseOutline(md), EvalInput{
		DocType: types.QualityDocTypeHowTo, DocTypeSource: types.QualityDocTypeSourceHeuristic,
		FallbackTitle: "t", RulesetVersion: RulesetVersion,
	})
	iss := findIssue(r, "structure.missing_section")
	require.NotNil(t, iss)
	assert.Equal(t, types.QualitySeverityWarning, iss.Severity)
	assert.Equal(t, types.QualityStatusWarn, r.Status, "heuristic-type missing sections must not fail")
}

// An imported (frontmatter-less) generic document with clean structure passes:
// the metadata contract is skipped and generic skips required sections.
func TestEvaluateNoFrontmatterCleanPasses(t *testing.T) {
	md := "# 场景\n" + repeatRunes("内容", 120) + "。\n"
	r := Evaluate(ParseOutline(md), EvalInput{
		DocType: types.QualityDocTypeGeneric, DocTypeSource: types.QualityDocTypeSourceDefault,
		FallbackTitle: "t", RulesetVersion: RulesetVersion,
	})
	assert.Empty(t, codes(r), "clean imported generic doc must have no issues")
	assert.Equal(t, types.QualityStatusPass, r.Status)
}

// A KB that explicitly requires metadata still enforces it even without
// frontmatter — the opt-in overrides the import-skip.
func TestEvaluateExplicitMetadataStillEnforcedWithoutFrontmatter(t *testing.T) {
	md := "# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	r := Evaluate(ParseOutline(md), EvalInput{
		DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion,
		RequiredMetadata: []string{"type", "title", "owner", "status"},
	})
	assert.Contains(t, codes(r), "metadata.missing_required", "KB-required metadata must fire despite no frontmatter")
}

func TestEvaluateGenericSkipsSections(t *testing.T) {
	md := "# 笔记\n内容内容内容内容内容内容内容内容内容内容。\n"
	outline := ParseOutline(md)
	r := Evaluate(outline, EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.NotContains(t, codes(r), "structure.missing_section", "generic 不查必需章节")
}

func TestEvaluatePlaceholderAndNoHeading(t *testing.T) {
	// structure.no_headings only fires when CharCount > 500 (short docs are
	// exempt). The brief's fixture was 72 runes, so the rule could never fire;
	// it is lengthened here past 500 runes while keeping the two triggering
	// facts: no headings and a TODO placeholder.
	md := "这里是一段没有任何标题的很长的正文内容，并且包含 TODO 占位文本，" + repeatRunes("内容", 250) + "。"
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
	// Score = clamp(100 - 15*errors - 3*warnings, 0, 100); one warning => 97.
	// The brief printed 82 here, which is the value for (1 error + 1 warning)
	// and contradicts both the formula it specifies and the design spec.
	assert.Equal(t, 97, Score(0, 1))
}

// warnOutline is a generic document with no errors but at least one warning
// (missing sources + missing owner both warn under the lenient metadata rules).
func warnOutline() *types.Outline {
	md := "---\ntype: explanation\ntitle: t\nstatus: active\n---\n# 笔记\n" + repeatRunes("内容", 120) + "。\n"
	return ParseOutline(md)
}

func TestEvaluateWarnStateNeverFails(t *testing.T) {
	r := Evaluate(warnOutline(), EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	require.Equal(t, 0, r.ErrorCount, "fixture should have zero errors")
	require.Greater(t, r.WarningCount, 0, "fixture should have warnings")
	assert.Equal(t, types.QualityStatusWarn, r.Status)
	assert.NotEqual(t, types.QualityStatusFail, r.Status, "warnings must never produce fail")
}

func TestEvaluateRequiredSectionsOverride(t *testing.T) {
	// Override keeps only 目标 + 操作步骤. A document with those two must not be
	// asked for any default-template section (e.g. 相关文档), proving the override
	// wins. Then remove 操作步骤 to prove the override section is required.
	md := "---\ntype: how-to\ntitle: t\nowner: o\nstatus: active\nsources: s\n---\n# 目标\n内容内容内容内容内容内容内容内容内容内容。\n## 操作步骤\n内容内容内容内容内容内容内容内容内容内容。\n"
	outline := ParseOutline(md)
	in := EvalInput{
		DocType:          types.QualityDocTypeHowTo,
		FallbackTitle:    "t",
		RulesetVersion:   RulesetVersion,
		RequiredSections: map[string][]string{"how-to": {"目标", "操作步骤"}},
	}
	r := Evaluate(outline, in)
	assert.NotContains(t, codes(r), "structure.missing_section", "override satisfied; default-only sections must not be required")

	mdMissing := "---\ntype: how-to\ntitle: t\nowner: o\nstatus: active\nsources: s\n---\n# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	r2 := Evaluate(ParseOutline(mdMissing), in)
	assert.Contains(t, codes(r2), "structure.missing_section", "section listed in override must be required")
}

func TestEvaluateRuleCoverage(t *testing.T) {
	cases := []struct {
		name string
		md   string
		in   EvalInput
		code string
	}{
		{
			name: "heading_skip",
			md:   "# 一级\n内容内容内容内容内容内容内容内容内容内容。\n### 三级\n内容内容内容内容内容内容内容内容内容内容。\n",
			code: "structure.heading_skip",
		},
		{
			name: "empty_section",
			md:   "# 空章节\n# 下一个\n内容内容内容内容内容内容内容内容内容内容。\n",
			code: "structure.empty_section",
		},
		{
			name: "unclosed_code_fence",
			md:   "# 标题\n```go\nfmt.Println(\"x\")\n",
			code: "structure.unclosed_code_fence",
		},
		{
			name: "invalid_type",
			md:   "---\ntype: bogus\ntitle: t\nowner: o\nstatus: active\nsources: s\n---\n# 标题\n内容内容内容内容内容内容内容内容内容内容。\n",
			code: "metadata.invalid_type",
		},
		{
			name: "empty_target",
			md:   "# 标题\n[空](#)\n内容内容内容内容内容内容内容内容内容内容。\n",
			code: "link.empty_target",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in
			in.DocType = types.QualityDocTypeGeneric
			in.FallbackTitle = "t"
			in.RulesetVersion = RulesetVersion
			r := Evaluate(ParseOutline(tc.md), in)
			assert.Contains(t, codes(r), tc.code)
		})
	}
}

func TestEvaluateNoOwnerWarning(t *testing.T) {
	md := "---\ntype: how-to\ntitle: t\nstatus: active\nsources: s\n---\n# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	r := Evaluate(ParseOutline(md), EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.Contains(t, codes(r), "metadata.no_owner", "missing owner, not required -> warning")
	iss := findIssue(r, "metadata.no_owner")
	require.NotNil(t, iss)
	assert.Equal(t, types.QualitySeverityWarning, iss.Severity)
}

func TestEvaluateOwnerRequiredIsError(t *testing.T) {
	md := "---\ntype: how-to\ntitle: t\nstatus: active\nsources: s\n---\n# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	r := Evaluate(ParseOutline(md), EvalInput{
		DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion,
		RequiredMetadata: []string{"type", "title", "owner", "status"},
	})
	assert.NotContains(t, codes(r), "metadata.no_owner", "owner explicitly required -> no_owner must not fire")
	iss := findIssue(r, "metadata.missing_required")
	require.NotNil(t, iss)
	assert.Equal(t, types.QualitySeverityError, iss.Severity)
	assert.Equal(t, "缺少元数据：owner", iss.Message)
}

func TestEvaluateStale(t *testing.T) {
	md := "---\ntype: how-to\ntitle: t\nowner: o\nstatus: active\nsources: s\nstale_after: 2020-01-01\n---\n# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	r := Evaluate(ParseOutline(md), EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion, Now: now})
	assert.Contains(t, codes(r), "metadata.stale", "past stale_after + Now set -> warning")

	// Zero Now disables the check entirely.
	r2 := Evaluate(ParseOutline(md), EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.NotContains(t, codes(r2), "metadata.stale", "zero Now must skip stale check")

	// Not yet stale.
	mdFuture := "---\ntype: how-to\ntitle: t\nowner: o\nstatus: active\nsources: s\nstale_after: 2030-01-01\n---\n# 目标\n内容内容内容内容内容内容内容内容内容内容。\n"
	r3 := Evaluate(ParseOutline(mdFuture), EvalInput{DocType: types.QualityDocTypeGeneric, FallbackTitle: "t", RulesetVersion: RulesetVersion, Now: now})
	assert.NotContains(t, codes(r3), "metadata.stale", "future stale_after -> no warning")
}

func TestEvaluateSectionOrder(t *testing.T) {
	fm := "---\ntype: how-to\ntitle: t\nowner: o\nstatus: active\nsources: s\n---\n"
	body := "内容内容内容内容内容内容内容内容内容内容。\n"
	outOfOrder := fm + "# 操作步骤\n" + body + "## 目标\n" + body + "## 适用范围\n" + body + "## 前置条件\n" + body + "## 结果验证\n" + body + "## 故障处理\n" + body + "## 相关文档\n" + body
	r := Evaluate(ParseOutline(outOfOrder), EvalInput{DocType: types.QualityDocTypeHowTo, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.Contains(t, codes(r), "structure.section_order", "all sections present but out of order -> warning")
	iss := findIssue(r, "structure.section_order")
	require.NotNil(t, iss)
	assert.Equal(t, types.QualitySeverityWarning, iss.Severity)

	inOrder := fm + "# 目标\n" + body + "## 适用范围\n" + body + "## 前置条件\n" + body + "## 操作步骤\n" + body + "## 结果验证\n" + body + "## 故障处理\n" + body + "## 相关文档\n" + body
	r2 := Evaluate(ParseOutline(inOrder), EvalInput{DocType: types.QualityDocTypeHowTo, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.NotContains(t, codes(r2), "structure.section_order", "in order -> no warning")

	// A missing required section must NOT produce section_order (missing_section handles it).
	missing := fm + "# 目标\n" + body + "## 操作步骤\n" + body
	r3 := Evaluate(ParseOutline(missing), EvalInput{DocType: types.QualityDocTypeHowTo, FallbackTitle: "t", RulesetVersion: RulesetVersion})
	assert.NotContains(t, codes(r3), "structure.section_order")
	assert.Contains(t, codes(r3), "structure.missing_section")
}

func findIssue(r *types.Report, code string) *types.Issue {
	for i := range r.Issues {
		if r.Issues[i].Code == code {
			return &r.Issues[i]
		}
	}
	return nil
}

func repeatRunes(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}
