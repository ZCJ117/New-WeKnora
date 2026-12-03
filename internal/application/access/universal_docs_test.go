package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUniversalBatches struct {
	byKnowledge map[string][]*types.UniversalDocBatch
	byFolder    map[string][]*types.UniversalDocBatch
	bindings    map[string][]*types.UniversalDocBinding
}

func (f *fakeUniversalBatches) ListBatchesByKnowledge(
	_ context.Context, _ uint64, knowledgeID, folderRoot string,
) ([]*types.UniversalDocBatch, error) {
	out := append([]*types.UniversalDocBatch{}, f.byKnowledge[knowledgeID]...)
	if folderRoot != "" {
		out = append(out, f.byFolder[folderRoot]...)
	}
	return out, nil
}

func (f *fakeUniversalBatches) ListBindingsByBatch(
	_ context.Context, batchID string,
) ([]*types.UniversalDocBinding, error) {
	return f.bindings[batchID], nil
}

type fakeUniversalKBGetter struct {
	kbs map[string]*types.KnowledgeBase
}

func (f *fakeUniversalKBGetter) GetKnowledgeBaseByID(
	_ context.Context, id string,
) (*types.KnowledgeBase, error) {
	if kb := f.kbs[id]; kb != nil {
		return kb, nil
	}
	return nil, errors.New("not found")
}

type fakeUniversalShares struct {
	roles map[string]types.OrgMemberRole
}

func (f *fakeUniversalShares) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	role, ok := f.roles[kbID]
	return role, ok, nil
}

func universalAccessFixture(role types.OrgMemberRole) (
	*types.Knowledge, *types.KnowledgeBase, *fakeUniversalBatches, *fakeUniversalKBGetter, *fakeUniversalShares,
) {
	kb := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	knowledge := &types.Knowledge{ID: "ud1", TenantID: 2, KnowledgeBaseID: "ukb"}
	batches := &fakeUniversalBatches{
		byKnowledge: map[string][]*types.UniversalDocBatch{
			"ud1": {{ID: "b1", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile}},
		},
		bindings: map[string][]*types.UniversalDocBinding{
			"b1": {{BatchID: "b1", TargetKBID: "kb-target"}},
		},
	}
	getter := &fakeUniversalKBGetter{kbs: map[string]*types.KnowledgeBase{
		"kb-target": {ID: "kb-target", TenantID: 3},
	}}
	shares := &fakeUniversalShares{roles: map[string]types.OrgMemberRole{"kb-target": role}}
	return knowledge, kb, batches, getter, shares
}

func TestResolveUniversalKnowledge_SharedBindingGrantsViewer(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	grant, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, UserID: "u1", Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), grant.EffectiveTenantID)
	assert.Equal(t, types.OrgRoleViewer, grant.Permission)
}

func TestResolveUniversalKnowledge_ViewerCannotDownload(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleEditor, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestResolveUniversalKnowledge_OwnTargetKBGrantsAdmin(t *testing.T) {
	knowledge, kb, batches, getter, _ := universalAccessFixture("")
	// Install a fresh owned-KB row: the shared map value is a single pointer,
	// so mutating the fixture's kb-target would leak into every other fixture
	// call in the same test run.
	getter.kbs["kb-target"] = &types.KnowledgeBase{ID: "kb-target", TenantID: 1}
	grant, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleEditor, batches, getter, nil,
	)
	require.NoError(t, err)
	assert.Equal(t, types.OrgRoleAdmin, grant.Permission)
}

func TestResolveUniversalKnowledge_FolderBatchResolvesByRoot(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	batches.byKnowledge = map[string][]*types.UniversalDocBatch{}
	knowledge.FolderPath = "folder-root/sub/a.md"
	batches.byFolder = map[string][]*types.UniversalDocBatch{
		"folder-root": {{ID: "folder-root", TenantID: 2, BatchKind: types.UniversalDocBatchKindFolder}},
	}
	batches.bindings = map[string][]*types.UniversalDocBinding{
		"folder-root": {{BatchID: "folder-root", TargetKBID: "kb-target"}},
	}

	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.NoError(t, err)
}

func TestResolveUniversalKnowledge_NonUniversalKBNeverFallsBack(t *testing.T) {
	knowledge, _, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	plain := &types.KnowledgeBase{ID: "ukb", TenantID: 2}
	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, plain, types.OrgRoleViewer, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestResolveUniversalKnowledge_UnboundKnowledgeForbidden(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	batches.byKnowledge = map[string][]*types.UniversalDocBatch{}
	_, err := ResolveUniversalKnowledge(
		context.Background(),
		KBRequest{Caller: types.Caller{TenantID: 1, Role: types.TenantRoleViewer}},
		knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestResolveUniversalKnowledge_UnauthorizedWithoutTenant(t *testing.T) {
	knowledge, kb, batches, getter, shares := universalAccessFixture(types.OrgRoleViewer)
	_, err := ResolveUniversalKnowledge(
		context.Background(), KBRequest{}, knowledge, kb, types.OrgRoleViewer, batches, getter, shares,
	)
	require.ErrorIs(t, err, ErrUnauthorized)
}
