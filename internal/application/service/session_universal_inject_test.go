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
	res *types.UniversalDocResolve
}

func (s *stubUniversalResolver) ResolveBoundKnowledgeIDs(_ context.Context, _ uint64, _ []string) (*types.UniversalDocResolve, error) {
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
