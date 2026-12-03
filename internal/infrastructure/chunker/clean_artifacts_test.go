package chunker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanPageArtifactsBlanksRepeatedLinesAndPageNumbers(t *testing.T) {
	doc := strings.Join([]string{
		"# 标题",
		"开头段落",
		"第二行开头",
		"第 1 页 / 共 5 页",
		"github.com/example/watermark",
		"正文一",
		"第 2 页 / 共 5 页",
		"github.com/example/watermark",
		"正文二",
		"第 3 页 / 共 5 页",
		"github.com/example/watermark",
		"正文三",
		"第 4 页 / 共 5 页",
		"github.com/example/watermark",
		"正文四",
		"第 5 页 / 共 5 页",
		"github.com/example/watermark",
		"结尾一",
		"结尾二",
		"结尾三",
	}, "\n")

	got := CleanPageArtifacts(doc)
	if utf8.RuneCountInString(got) != utf8.RuneCountInString(doc) {
		t.Fatalf("rune length changed: %d -> %d",
			utf8.RuneCountInString(doc), utf8.RuneCountInString(got))
	}
	for _, gone := range []string{"第 1 页", "第 4 页", "github.com/example/watermark"} {
		if strings.Contains(got, gone) {
			t.Fatalf("artifact %q still present", gone)
		}
	}
	for _, kept := range []string{"# 标题", "正文一", "正文四", "结尾三"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("content %q was removed", kept)
		}
	}
}

func TestCleanPageArtifactsKeepsMidLineMentions(t *testing.T) {
	doc := "前文\n详见第 3 页 / 共 9 页的表格\n后文"
	got := CleanPageArtifacts(doc)
	if !strings.Contains(got, "详见第 3 页 / 共 9 页的表格") {
		t.Fatalf("mid-line page mention removed: %q", got)
	}
}

func TestCleanPageArtifactsLeavesBareNumberLines(t *testing.T) {
	doc := "第一行\n第二行\n第三行\n1\n2\n第四行\n第五行\n第六行"
	got := CleanPageArtifacts(doc)
	if !strings.Contains(got, "\n1\n") || !strings.Contains(got, "\n2\n") {
		t.Fatalf("bare numeric lines should be preserved: %q", got)
	}
}
