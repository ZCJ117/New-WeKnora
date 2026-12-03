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

func (s *stubUniversalResolver) ResolveBoundKnowledgeIDs(_ context.Context, _ uint64, targetKBIDs []string) (*types.UniversalDocResolve, error) {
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
			UniversalKBID: "ukb",
			ByTargetKB:    map[string][]string{"kb1": {"ud1", "ud2"}},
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
			assert.Equal(t, "ukb", tg.KnowledgeBaseID) // hidden KB carries the embedding model
			assert.ElementsMatch(t, []string{"ud1", "ud2"}, tg.KnowledgeIDs)
			// The target must record which user KB it serves so agent tools can
			// retain it when the model narrows the search to that KB.
			assert.Equal(t, map[string][]string{"kb1": {"ud1", "ud2"}}, tg.UniversalDocsByKB)
		}
	}
	assert.Equal(t, 1, full)
	assert.Equal(t, 1, scoped)
}

func TestBuildSearchTargets_NoBindingsNoInjection(t *testing.T) {
	svc := &sessionService{
		cfg: &config.Config{},
		knowledgeBaseService: &tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{
				"kb1": {ID: "kb1", TenantID: 100, Type: types.KnowledgeBaseTypeDocument},
			},
		},
		universalDocService: &stubUniversalResolver{res: &types.UniversalDocResolve{ByTargetKB: map[string][]string{}}},
	}

	targets, err := svc.buildSearchTargets(tagTargetContext(), 100, []string{"kb1"}, nil, nil)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	assert.Equal(t, types.SearchTargetTypeKnowledgeBase, targets[0].Type)
}

func TestBuildSearchTargets_InjectionOnlyForFullySearchedKBs(t *testing.T) {
	svc := newTagTargetSessionService()
	stub := &stubUniversalResolver{res: &types.UniversalDocResolve{ByTargetKB: map[string][]string{}}}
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
