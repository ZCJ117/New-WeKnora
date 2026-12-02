package service

import (
	"context"
	"encoding/json"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// filterKBIDsByProjectScope applies the project-scope filter to requested KB
// IDs using the KBs' ProjectID. When the ctx has no project-scope key, it is
// treated as universal-only (safe default).
func filterKBIDsByProjectScope(
	ctx context.Context, kbs []*types.KnowledgeBase, requested []string,
) (allowed, dropped []string) {
	projectByKB := make(map[string]*string, len(kbs))
	for _, kb := range kbs {
		if kb != nil {
			projectByKB[kb.ID] = kb.ProjectID
		}
	}
	active, ok := types.ProjectScopeFromContext(ctx)
	if !ok {
		active = "" // absent → universal only
	}
	return types.FilterKnowledgeBaseIDsByProject(requested, projectByKB, active)
}

// kbInScope reports whether kb belongs to the active project scope. A nil KB
// (metadata not loaded) is treated as in-scope so the caller's legacy fallback
// path still runs; only a KB known to belong to a different project is
// excluded. A universal KB (ProjectID nil) is always in scope.
func kbInScope(kb *types.KnowledgeBase, activeProjectID string) bool {
	if kb == nil || kb.ProjectID == nil {
		return true
	}
	return activeProjectID != "" && *kb.ProjectID == activeProjectID
}

// auditProjectScopeDrop records dropped KBs. Best-effort: audit failure never
// breaks the request.
func auditProjectScopeDrop(
	ctx context.Context, audit interfaces.AuditLogService, tenantID uint64,
	projectID string, requested, dropped []string,
) {
	if audit == nil || len(dropped) == 0 {
		return
	}
	actor := types.CallerFromContext(ctx)
	details, _ := json.Marshal(map[string]any{
		"project_id":       projectID,
		"requested_kb_ids": requested,
		"dropped_kb_ids":   dropped,
	})
	_ = audit.Log(ctx, &types.AuditLog{
		TenantID:    tenantID,
		ActorUserID: actor.UserID,
		ActorRole:   string(actor.Role),
		Action:      types.AuditActionProjectScopeDropKB,
		ScopeType:   "project",
		ScopeID:     projectID,
		TargetType:  "knowledge_base",
		Outcome:     types.AuditOutcomeSuccess,
		Details:     types.JSON(details),
	})
}
