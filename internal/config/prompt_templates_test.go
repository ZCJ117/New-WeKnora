package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readRepoConfig(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, parts...)...)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestDefaultKBPromptEnforcesGroundingAndConcision(t *testing.T) {
	content := readRepoConfig(t, "config", "prompt_templates", "system_prompt.yaml")
	for _, want := range []string{
		"Answer factual questions only from the reference materials",
		"Do not use outside knowledge to fill gaps",
		"shortest response that fully answers the question",
		"When sources disagree, prefer the source that updates, corrects, or replaces",
		"Cite each factual claim",
		// Concision guard: long, table-heavy answers dilute factual precision.
		"Do not add tables, analogies, multi-level headings, code samples",
		"roughly 150 words or fewer",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("default_kb missing %q", want)
		}
	}
}

func TestDefaultFallbackPromptRefusesWithoutWorldKnowledge(t *testing.T) {
	content := readRepoConfig(t, "config", "prompt_templates", "fallback.yaml")
	for _, want := range []string{
		"knowledge-base search returned no relevant content",
		"Do not answer the question with detailed factual claims from your general knowledge",
		"does not contain material that answers this question",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("default_fallback_prompt missing %q", want)
		}
	}
}

func TestConversationSummaryTemperatureIsPointTwo(t *testing.T) {
	content := readRepoConfig(t, "config", "config.yaml")
	if !strings.Contains(content, "temperature: 0.2") {
		t.Fatal("config.yaml summary.temperature is not 0.2")
	}
}
