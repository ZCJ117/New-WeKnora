package quality

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestInferDocTypeUserOverride(t *testing.T) {
	got, src := InferDocType(&types.Outline{}, InferInput{UserType: "操作指南"})
	assert.Equal(t, types.QualityDocTypeHowTo, got)
	assert.Equal(t, types.QualityDocTypeSourceUser, src)
}

func TestInferDocTypeModelMapping(t *testing.T) {
	got, src := InferDocType(&types.Outline{}, InferInput{ModelType: "user manual"})
	assert.Equal(t, types.QualityDocTypeHowTo, got)
	assert.Equal(t, types.QualityDocTypeSourceModel, src)

	got, src = InferDocType(&types.Outline{}, InferInput{ModelType: "API reference"})
	assert.Equal(t, types.QualityDocTypeReference, got)
	assert.Equal(t, types.QualityDocTypeSourceModel, src)
}

func TestInferDocTypeHeuristic(t *testing.T) {
	outline := &types.Outline{Headings: []types.Heading{
		{Level: 1, Text: "学习目标"}, {Level: 1, Text: "环境准备"}, {Level: 1, Text: "示例步骤"},
	}}
	got, src := InferDocType(outline, InferInput{Title: "快速入门教程"})
	assert.Equal(t, types.QualityDocTypeTutorial, got)
	assert.Equal(t, types.QualityDocTypeSourceHeuristic, src)
}

func TestInferDocTypeGenericFallback(t *testing.T) {
	got, src := InferDocType(&types.Outline{}, InferInput{Title: "随便的笔记"})
	assert.Equal(t, types.QualityDocTypeGeneric, got)
	assert.Equal(t, types.QualityDocTypeSourceDefault, src)
}
