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
	body, bodyOffset, frontmatter, hasFM := splitFrontmatter(md)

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
			// goldmark parses the leading `---` ... `---` frontmatter delimiters
			// as a setext H2 heading whose text is the joined YAML. Any heading
			// that starts inside the frontmatter byte range is that phantom and
			// must not count toward HeadingCount/MaxDepth/Headings/Sections.
			if hasFM && off < bodyOffset {
				return ast.WalkContinue, nil
			}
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

	// Section slicing must share the heading line-number coordinate space, which
	// is built over the full src (frontmatter included). Passing `md` keeps both
	// aligned; headings inside the frontmatter block were dropped above, so no
	// phantom section is built and frontmatter bytes never leak into a section.
	outline.Sections = buildSections(md, outline.Headings)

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

// splitFrontmatter strips a leading YAML block delimited by --- lines. It also
// returns the byte offset in md at which the body begins (immediately after the
// closing --- line), so callers can exclude AST nodes that live inside the
// frontmatter range.
func splitFrontmatter(md string) (body string, bodyOffset int, fm map[string]any, has bool) {
	if !strings.HasPrefix(md, "---") {
		return md, 0, nil, false
	}
	rest := md[3:]
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 {
		return md, 0, nil, false
	}
	rest = rest[nl+1:]
	base := 3 + nl + 1 // offset in md where rest begins
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return md, 0, nil, false
	}
	block := rest[:end]
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(block), &parsed); err != nil {
		return md, 0, nil, false
	}
	after := rest[end+4:]
	offset := base + end + 4
	// after begins immediately after the closing ---; skip the newline that
	// terminates that delimiter line so offset points at the first body byte.
	if strings.HasPrefix(after, "\n") {
		after = after[1:]
		offset++
	}
	return after, offset, parsed, true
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
