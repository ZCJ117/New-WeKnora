package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUniversalResolver struct {
	interfaces.UniversalDocService
	res      *types.UniversalDocResolve
	gotKBIDs []string
}

func (s *stubUniversalResolver) ResolveBoundKnowledgeIDs(
	_ context.Context, targetKBIDs []string,
) (*types.UniversalDocResolve, error) {
	s.gotKBIDs = append([]string(nil), targetKBIDs...)
	return s.res, nil
}

func TestBuildSearchTargets_InjectsBoundUniversalDocs(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
				"ukb": {ID: "ukb", TenantID: 100, Type: types.KnowledgeBaseTypeDocument, IsTemporary: true},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{
			ByTenant: map[uint64]*types.UniversalDocTenantResolve{
				100: {
					UniversalKBID: "ukb",
					ByTargetKB:    map[string][]string{"kb1": {"ud1", "ud2"}},
				},
			},
		}},
	}

	targets, err := svc.buildSearchTargets(
		tagTargetContext(), 100, []string{"kb1"}, nil, nil,
	)
	require.NoError(t, err)

	// One full-KB target (kb1) plus one knowledge-scoped target on the hidden
	// universal KB (ukb) carrying the bound doc IDs.
	var full, scoped int
	for _, tg := range targets {
		switch tg.Type {
		case types.SearchTargetTypeKnowledgeBase:
			full++
			assert.Equal(t, "kb1", tg.KnowledgeBaseID)
		case types.SearchTargetTypeKnowledge:
			scoped++
			assert.Equal(t, "ukb", tg.KnowledgeBaseID)
			assert.Equal(t, uint64(100), tg.TenantID)
			assert.ElementsMatch(t, []string{"ud1", "ud2"}, tg.KnowledgeIDs)
			assert.Equal(t, map[string][]string{"kb1": {"ud1", "ud2"}}, tg.UniversalDocsByKB)
		}
	}
	assert.Equal(t, 1, full)
	assert.Equal(t, 1, scoped)
}

func TestBuildSearchTargets_InjectsUniversalDocsPerSourceTenant(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
				"kb2": {ID: "kb2", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{
			ByTenant: map[uint64]*types.UniversalDocTenantResolve{
				100: {UniversalKBID: "ukb-100", ByTargetKB: map[string][]string{"kb1": {"ud1"}}},
				200: {UniversalKBID: "ukb-200", ByTargetKB: map[string][]string{"kb2": {"ud2", "ud3"}}},
			},
		}},
	}

	targets, err := svc.buildSearchTargets(tagTargetContext(), 100, []string{"kb1", "kb2"}, nil, nil)
	require.NoError(t, err)

	scoped := map[uint64]*types.SearchTarget{}
	for _, tg := range targets {
		if tg.Type == types.SearchTargetTypeKnowledge {
			scoped[tg.TenantID] = tg
		}
	}
	require.Contains(t, scoped, uint64(100))
	require.Contains(t, scoped, uint64(200))
	assert.Equal(t, "ukb-100", scoped[100].KnowledgeBaseID)
	assert.Equal(t, map[string][]string{"kb1": {"ud1"}}, scoped[100].UniversalDocsByKB)
	assert.Equal(t, "ukb-200", scoped[200].KnowledgeBaseID)
	assert.ElementsMatch(t, []string{"ud2", "ud3"}, scoped[200].KnowledgeIDs)
	assert.Equal(t, map[string][]string{"kb2": {"ud2", "ud3"}}, scoped[200].UniversalDocsByKB)
}

func TestBuildSearchTargets_NoBindingsNoInjection(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{ByTenant: map[uint64]*types.UniversalDocTenantResolve{}}},
	}

	targets, err := svc.buildSearchTargets(tagTargetContext(), 100, []string{"kb1"}, nil, nil)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, types.SearchTargetTypeKnowledgeBase, targets[0].Type)
}

func TestBuildSearchTargets_InjectionOnlyForFullySearchedKBs(t *testing.T) {
	svc := newTagTargetSessionService()
	stub := &stubUniversalResolver{res: &types.UniversalDocResolve{ByTenant: map[uint64]*types.UniversalDocTenantResolve{}}}
	svc.universalDocService = stub

	targets, err := svc.buildSearchTargets(tagTargetContext(), 100,
		[]string{"doc-kb", "faq-kb", "ghost-kb"}, nil,
		[]types.TagScope{{KnowledgeBaseID: "doc-kb", TagIDs: []string{"tag-a"}}})
	require.NoError(t, err)
	require.NotNil(t, targets)
	// doc-kb is tag-scoped (partial) and ghost-kb is unfetchable, so only the
	// fully-searched faq-kb is handed to the universal-doc resolver.
	assert.Equal(t, []string{"faq-kb"}, stub.gotKBIDs)
}
