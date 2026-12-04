package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestMergeQualityConfigReplaces(t *testing.T) {
	enabled := true
	kb := &types.KnowledgeBase{QualityConfig: nil}
	cfg := &types.KnowledgeBaseConfig{QualityConfig: &types.KnowledgeQualityConfig{Enabled: &enabled, GateMode: "enforce"}}
	mergeQualityConfig(kb, cfg)
	assert.NotNil(t, kb.QualityConfig)
	assert.Equal(t, "enforce", kb.QualityConfig.EffectiveGateMode())
}

func TestMergeQualityConfigNilKeepsExisting(t *testing.T) {
	kb := &types.KnowledgeBase{QualityConfig: &types.KnowledgeQualityConfig{GateMode: "enforce"}}
	mergeQualityConfig(kb, &types.KnowledgeBaseConfig{})
	assert.Equal(t, "enforce", kb.QualityConfig.EffectiveGateMode())
}
