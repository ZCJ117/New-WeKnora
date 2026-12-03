package config

import "testing"

func TestEffectiveContextMaxChars(t *testing.T) {
	if got := (&ConversationConfig{}).EffectiveContextMaxChars(); got != DefaultContextMaxChars {
		t.Fatalf("default = %d, want %d", got, DefaultContextMaxChars)
	}
	if got := (&ConversationConfig{ContextMaxChars: 32000}).EffectiveContextMaxChars(); got != 32000 {
		t.Fatalf("explicit = %d, want 32000", got)
	}
	if got := (&ConversationConfig{ContextMaxChars: -1}).EffectiveContextMaxChars(); got != 0 {
		t.Fatalf("disabled = %d, want 0", got)
	}
}
