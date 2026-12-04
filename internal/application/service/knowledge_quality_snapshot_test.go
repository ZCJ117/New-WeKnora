package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestQualityEnabled(t *testing.T) {
	assert.True(t, qualityEnabled(&types.KnowledgeBase{}), "nil config defaults to enabled")
	off := false
	assert.False(t, qualityEnabled(&types.KnowledgeBase{QualityConfig: &types.KnowledgeQualityConfig{Enabled: &off}}))
	on := true
	assert.True(t, qualityEnabled(&types.KnowledgeBase{QualityConfig: &types.KnowledgeQualityConfig{Enabled: &on}}))
}
