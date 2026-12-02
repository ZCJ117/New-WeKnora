package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFilterKBIDsByProjectScopeHelper(t *testing.T) {
	a := "A"
	kbs := []*types.KnowledgeBase{
		{ID: "kb-uni", ProjectID: nil},
		{ID: "kb-a", ProjectID: &a},
		{ID: "kb-other", ProjectID: strPtrHelper("B")},
	}
	// active project A
	ctx := types.WithProjectScope(context.Background(), "A")
	allowed, dropped := filterKBIDsByProjectScope(ctx, kbs, []string{"kb-uni", "kb-a", "kb-other"})
	require.Equal(t, []string{"kb-uni", "kb-a"}, allowed)
	require.Equal(t, []string{"kb-other"}, dropped)

	// universal-only context
	ctxU := types.WithProjectScope(context.Background(), "")
	allowed, dropped = filterKBIDsByProjectScope(ctxU, kbs, []string{"kb-uni", "kb-a"})
	require.Equal(t, []string{"kb-uni"}, allowed)
	require.Equal(t, []string{"kb-a"}, dropped)

	// absent scope key → treat as universal-only
	allowed, _ = filterKBIDsByProjectScope(context.Background(), kbs, []string{"kb-uni", "kb-a"})
	require.Equal(t, []string{"kb-uni"}, allowed)
}

func strPtrHelper(s string) *string { return &s }

func TestKBInScope(t *testing.T) {
	a := "A"
	// universal KB is always in scope
	require.True(t, kbInScope(&types.KnowledgeBase{ProjectID: nil}, "A"))
	require.True(t, kbInScope(&types.KnowledgeBase{ProjectID: nil}, ""))
	// matching project in scope
	require.True(t, kbInScope(&types.KnowledgeBase{ProjectID: &a}, "A"))
	// other project out of scope
	require.False(t, kbInScope(&types.KnowledgeBase{ProjectID: &a}, "B"))
	// project-bound KB is out of scope in a universal-only context
	require.False(t, kbInScope(&types.KnowledgeBase{ProjectID: &a}, ""))
	// missing metadata is left in scope for the legacy fallback path
	require.True(t, kbInScope(nil, "A"))
}
