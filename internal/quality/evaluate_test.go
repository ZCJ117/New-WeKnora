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

func repeatRunes(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		out = append(out, s...)
	}
	return string(out)
}
