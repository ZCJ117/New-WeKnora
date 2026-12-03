package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultRewritePromptRequestsSubQueries(t *testing.T) {
	path := filepath.Join("..", "..", "config", "prompt_templates", "rewrite.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	content := string(b)
	for _, want := range []string{"Task 4", `"sub_queries"`, "self-contained"} {
		if !strings.Contains(content, want) {
			t.Fatalf("default_rewrite missing %q", want)
		}
	}
}
