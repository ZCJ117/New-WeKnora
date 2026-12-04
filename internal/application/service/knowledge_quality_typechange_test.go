package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestCustomMetadataTypeChanged(t *testing.T) {
	oldMeta := types.JSON(`{"type":"how-to"}`)
	assert.True(t, customMetadataTypeChanged(oldMeta, types.JSON(`{"type":"reference"}`)))
	assert.False(t, customMetadataTypeChanged(oldMeta, types.JSON(`{"type":"how-to"}`)))
	assert.False(t, customMetadataTypeChanged(oldMeta, nil))
}
