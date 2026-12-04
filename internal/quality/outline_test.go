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
	assert.Equal(t, 7, outline.Placeholders[0].Line)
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
	// Body is intentionally longer than emptySectionRuneThreshold so the "配置"
	// section can be asserted non-empty; the brief's bare "正文" is < 20 runes
	// and would be legitimately empty regardless of the frontmatter bug.
	md := "---\ntype: how-to\ntitle: 配置单点登录\n---\n\n# 配置\n\n这是配置单点登录的正文内容，包含足够的字符以超过空章节阈值。\n"
	outline := ParseOutline(md)
	assert.True(t, outline.HasFrontmatter)
	assert.Equal(t, "how-to", outline.Frontmatter["type"])
	assert.Equal(t, "配置单点登录", outline.Frontmatter["title"])

	// goldmark parses the leading `---` ... `---` as a setext H2 heading whose
	// text is the joined YAML. That phantom heading must be excluded from the
	// outline facts, otherwise every frontmatter doc reports HeadingCount=2,
	// MaxDepth=2, and an IsEmpty section that trips structure.empty_section.
	assert.Equal(t, 1, outline.HeadingCount, "frontmatter 不应产生幽灵标题")
	assert.Equal(t, 1, outline.MaxDepth, "frontmatter 不应抬高最大标题层级")
	require.Len(t, outline.Headings, 1)
	assert.Equal(t, 1, outline.Headings[0].Level)
	assert.Equal(t, "配置", outline.Headings[0].Text)

	require.Len(t, outline.Sections, 1, "frontmatter 不应产生幽灵章节")
	assert.Equal(t, "配置", outline.Sections[0].Title)
	assert.False(t, outline.Sections[0].IsEmpty, "正文章节不应为空")
	for _, s := range outline.Sections {
		assert.False(t, s.IsEmpty, "不应存在空章节: %q", s.Title)
	}
}

// TestParseOutlineFrontmatterSectionNotEmpty guards against a coordinate-space
// mismatch: heading.Line is numbered against the full document (frontmatter
// included), so section text must be sliced from that same source. Slicing the
// frontmatter-stripped body with full-document line numbers yields an empty
// section and a bogus "empty section" warning.
func TestParseOutlineFrontmatterSectionNotEmpty(t *testing.T) {
	// Body is intentionally longer than emptySectionRuneThreshold so a correct
	// slice is judged non-empty; the point is the slice must find the text at
	// all. (The brief's "正文" alone is < 20 runes, so it cannot assert IsEmpty.)
	md := "---\ntype: how-to\ntitle: 配置单点登录\n---\n\n# 配置\n\n这是配置单点登录的正文内容，包含足够的字符以超过空章节阈值。\n"
	outline := ParseOutline(md)

	var found bool
	var charCount int
	var isEmpty bool
	for _, s := range outline.Sections {
		if s.Level == 1 && s.Title == "配置" {
			found, charCount, isEmpty = true, s.CharCount, s.IsEmpty
			break
		}
	}
	require.True(t, found, "应找到 `# 配置` 对应的章节")
	assert.False(t, isEmpty, "frontmatter 后的章节不应被误判为空")
	assert.Greater(t, charCount, 0, "章节应切到正文，而非空字符串")
}
