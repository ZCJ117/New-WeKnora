package types

import (
	"reflect"
	"testing"
)

func strptr(s string) *string { return &s }

func TestFilterKnowledgeBaseIDsByProject(t *testing.T) {
	// kb-uni = 通用(nil); kb-a = 项目A; kb-b = 项目B
	projectByKB := map[string]*string{
		"kb-uni": nil,
		"kb-a":   strptr("A"),
		"kb-b":   strptr("B"),
	}
	tests := []struct {
		name        string
		requested   []string
		active      string
		wantAllow   []string
		wantDropped []string
	}{
		{
			name:        "empty context keeps only universal",
			requested:   []string{"kb-uni", "kb-a", "kb-b"},
			active:      "",
			wantAllow:   []string{"kb-uni"},
			wantDropped: []string{"kb-a", "kb-b"},
		},
		{
			name:        "project A keeps A and universal, drops B",
			requested:   []string{"kb-uni", "kb-a", "kb-b"},
			active:      "A",
			wantAllow:   []string{"kb-uni", "kb-a"},
			wantDropped: []string{"kb-b"},
		},
		{
			name:        "unknown kb dropped",
			requested:   []string{"kb-unknown", "kb-a"},
			active:      "A",
			wantAllow:   []string{"kb-a"},
			wantDropped: []string{"kb-unknown"},
		},
		{
			name:        "all out of scope",
			requested:   []string{"kb-b"},
			active:      "A",
			wantAllow:   nil,
			wantDropped: []string{"kb-b"},
		},
		{
			name:        "empty request",
			requested:   nil,
			active:      "A",
			wantAllow:   nil,
			wantDropped: nil,
		},
		{
			name:        "order preserved",
			requested:   []string{"kb-a", "kb-uni", "kb-b"},
			active:      "A",
			wantAllow:   []string{"kb-a", "kb-uni"},
			wantDropped: []string{"kb-b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			allowed, dropped := FilterKnowledgeBaseIDsByProject(tt.requested, projectByKB, tt.active)
			if !reflect.DeepEqual(allowed, tt.wantAllow) {
				t.Fatalf("allowed = %v, want %v", allowed, tt.wantAllow)
			}
			if !reflect.DeepEqual(dropped, tt.wantDropped) {
				t.Fatalf("dropped = %v, want %v", dropped, tt.wantDropped)
			}
		})
	}
}
