package types

import (
	"context"
	"testing"
)

func TestProjectScopeContext(t *testing.T) {
	// 未注入
	if pid, ok := ProjectScopeFromContext(context.Background()); ok || pid != "" {
		t.Fatalf("absent: got (%q,%v), want (\"\",false)", pid, ok)
	}
	// 注入项目
	ctx := WithProjectScope(context.Background(), "proj-1")
	if pid, ok := ProjectScopeFromContext(ctx); !ok || pid != "proj-1" {
		t.Fatalf("project: got (%q,%v), want (\"proj-1\",true)", pid, ok)
	}
	// 注入空串（显式仅通用）
	ctxEmpty := WithProjectScope(context.Background(), "")
	if pid, ok := ProjectScopeFromContext(ctxEmpty); !ok || pid != "" {
		t.Fatalf("universal: got (%q,%v), want (\"\",true)", pid, ok)
	}
}
