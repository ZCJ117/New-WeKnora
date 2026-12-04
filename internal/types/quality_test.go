package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeQualityConfigDefaults(t *testing.T) {
	var nilCfg *KnowledgeQualityConfig
	assert.True(t, nilCfg.IsEnabled(), "nil config must default to enabled")
	assert.Equal(t, "advisory", nilCfg.EffectiveGateMode())

	disabled := false
	off := &KnowledgeQualityConfig{Enabled: &disabled}
	assert.False(t, off.IsEnabled())

	enforce := &KnowledgeQualityConfig{GateMode: "enforce"}
	assert.Equal(t, "enforce", enforce.EffectiveGateMode())
	assert.True(t, enforce.IsEnabled())
}

func TestKnowledgeQualityConfigValueScan(t *testing.T) {
	enabled := true
	original := KnowledgeQualityConfig{
		Enabled:          &enabled,
		GateMode:         "enforce",
		RequiredMetadata: []string{"type", "owner"},
		RequiredSections: map[string][]string{"how-to": {"目标", "步骤"}},
	}
	v, err := original.Value()
	require.NoError(t, err)

	var restored KnowledgeQualityConfig
	require.NoError(t, restored.Scan(v))
	require.NotNil(t, restored.Enabled, "Enabled must survive the round-trip")
	assert.Equal(t, *original.Enabled, *restored.Enabled)
	assert.Equal(t, original.GateMode, restored.GateMode)
	assert.Equal(t, original.RequiredMetadata, restored.RequiredMetadata)
	assert.Equal(t, original.RequiredSections, restored.RequiredSections)
}

func TestOutlineValueScanRoundTrip(t *testing.T) {
	outline := &Outline{
		HeadingCount: 2,
		Headings:     []Heading{{Level: 1, Text: "标题", Line: 1}},
		CharCount:    120,
	}
	v, err := outline.Value()
	require.NoError(t, err)

	var restored Outline
	require.NoError(t, restored.Scan(v))
	assert.Equal(t, outline.HeadingCount, restored.HeadingCount)
	assert.Equal(t, outline.Headings[0].Text, restored.Headings[0].Text)
}

func TestNilOutlineValueIsNull(t *testing.T) {
	var outline *Outline
	v, err := outline.Value()
	require.NoError(t, err)
	assert.Nil(t, v)
}

func TestKnowledgeQualityReportJSONShape(t *testing.T) {
	row := KnowledgeQualityReport{
		KnowledgeID: "k1", Status: QualityStatusFail, Score: 62,
		DocType: QualityDocTypeHowTo, DocTypeSource: QualityDocTypeSourceModel,
		ErrorCount: 1, Issues: IssueList{{Code: "structure.missing_section", Severity: QualitySeverityError}},
	}
	raw, err := json.Marshal(row)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	assert.Equal(t, "fail", decoded["status"])
	assert.Equal(t, "k1", decoded["knowledge_id"])
	assert.NotContains(t, decoded, "snapshot")
	issues, ok := decoded["issues"].([]any)
	require.True(t, ok, "issues must serialize as a JSON array")
	assert.Len(t, issues, 1)
}
