package chunker

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	artifactLineMaxRunes = 80
	artifactMinRepeats   = 5
	artifactEdgeLines    = 3
)

// pageNumberLine matches conservative full-line page-number patterns. Bare
// numeric lines are deliberately excluded: a line that is only a number is
// often a real list value, and deleting it silently corrupts content.
var pageNumberLine = regexp.MustCompile(
	`^\s*(?:第\s*\d+\s*页(?:\s*[/／]\s*共\s*\d+\s*页)?|Page\s+\d+\s+(?:of|/)\s+\d+|-\s*\d+\s*-)\s*$`)

// CleanPageArtifacts blanks page numbers and repeated short lines (headers,
// footers, watermarks, promo lines) that pollute embeddings and rerank scores.
// The first and last three lines are protected so titles and signatures
// survive. Blanking replaces runes with spaces and keeps newlines, so rune
// offsets into the original text remain valid and source locators built
// before or after the call stay aligned.
func CleanPageArtifacts(text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return text
	}

	type lineSpan struct {
		start, end int
		trimmed    string
	}
	spans := make([]lineSpan, 0, len(runes)/32+1)
	start := 0
	for i, r := range runes {
		if r != '\n' {
			continue
		}
		end := i
		if end > start && runes[end-1] == '\r' {
			end--
		}
		spans = append(spans, lineSpan{start: start, end: end,
			trimmed: strings.TrimSpace(string(runes[start:end]))})
		start = i + 1
	}
	if start < len(runes) {
		spans = append(spans, lineSpan{start: start, end: len(runes),
			trimmed: strings.TrimSpace(string(runes[start:]))})
	}
	if len(spans) <= artifactEdgeLines*2 {
		return text
	}

	counts := make(map[string]int)
	last := len(spans) - artifactEdgeLines
	for i := artifactEdgeLines; i < last; i++ {
		line := spans[i].trimmed
		if line == "" || utf8.RuneCountInString(line) > artifactLineMaxRunes {
			continue
		}
		counts[line]++
	}

	for i := artifactEdgeLines; i < last; i++ {
		line := spans[i].trimmed
		if line == "" {
			continue
		}
		repeated := utf8.RuneCountInString(line) <= artifactLineMaxRunes &&
			counts[line] >= artifactMinRepeats
		if !repeated && !pageNumberLine.MatchString(line) {
			continue
		}
		for j := spans[i].start; j < spans[i].end; j++ {
			runes[j] = ' '
		}
	}
	return string(runes)
}
