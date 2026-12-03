package access

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// UniversalDocBatchLookup finds the universal-document batches a knowledge row
// belongs to and the knowledge bases those batches are bound to.
type UniversalDocBatchLookup interface {
	ListBatchesByKnowledge(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) ([]*types.UniversalDocBatch, error)
	ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error)
}

// KBGetter loads the metadata of a binding's target knowledge base.
type KBGetter interface {
	GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error)
}

// ResolveUniversalKnowledge authorizes a document stored in a workspace's
// hidden universal-docs KB. Access is granted by publication: at least one
// batch containing the document is bound to a KB the caller can reach (own KB,
// or organization share at the effective permission). The effective tenant is
// always the batch owner's tenant because the vectors live in that tenant's
// hidden KB. This never authorizes a non-universal KB, so it cannot be used to
// bypass ordinary KB isolation.
func ResolveUniversalKnowledge(
	ctx context.Context,
	request KBRequest,
	knowledge *types.Knowledge,
	kb *types.KnowledgeBase,
	required types.OrgMemberRole,
	batches UniversalDocBatchLookup,
	kbLookup KBGetter,
	shares KBShareLookup,
) (*KBAccess, error) {
	if request.Caller.TenantID == 0 {
		return nil, ErrUnauthorized
	}
	if knowledge == nil || kb == nil || kb.ID == "" ||
		kb.ID != knowledge.KnowledgeBaseID || kb.TenantID == 0 ||
		kb.TenantID != knowledge.TenantID || !kb.IsTemporary ||
		kb.Name != types.UniversalDocsKBName {
		return nil, ErrForbidden
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID); err != nil {
		return nil, err
	}
	caller := request.Caller.Normalize()
	if existing, ok := ctx.Value(types.CallerContextKey).(types.Caller); ok && existing != caller {
		return nil, ErrForbidden
	}
	if batches == nil || kbLookup == nil || !required.IsValid() {
		return nil, ErrForbidden
	}

	folderRoot := ""
	if knowledge.FolderPath != "" {
		folderRoot = strings.SplitN(knowledge.FolderPath, "/", 2)[0]
	}
	owned, err := batches.ListBatchesByKnowledge(ctx, kb.TenantID, knowledge.ID, folderRoot)
	if err != nil {
		return nil, err
	}
	permission := types.OrgMemberRole("")
	for _, batch := range owned {
		if batch == nil || batch.TenantID != kb.TenantID {
			continue
		}
		bindings, err := batches.ListBindingsByBatch(ctx, batch.ID)
		if err != nil {
			return nil, err
		}
		for _, binding := range bindings {
			if binding == nil || binding.TargetKBID == "" {
				continue
			}
			target, err := kbLookup.GetKnowledgeBaseByID(ctx, binding.TargetKBID)
			if err != nil || target == nil {
				continue
			}
			role := types.OrgMemberRole("")
			if target.TenantID == caller.TenantID {
				role = types.OrgRoleAdmin
			} else if shares != nil {
				granted, shared, err := shares.CheckTenantKBPermission(
					ctx, target.ID, caller.TenantID, caller.Role,
				)
				if err == nil && shared && granted.IsValid() {
					role = granted
				}
			}
			if role.IsValid() && (!permission.IsValid() || role.HasPermission(permission)) {
				permission = role
			}
		}
	}
	if !permission.IsValid() || !permission.HasPermission(required) {
		return nil, ErrForbidden
	}
	return &KBAccess{
		KnowledgeBase: kb, Caller: caller, EffectiveTenantID: kb.TenantID,
		Permission: permission, operationPermission: required,
	}, nil
}
