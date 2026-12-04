package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
)

func TestQualityAllowFilterDisabledAlwaysTrue(t *testing.T) {
	f := qualityAllowFilter(false)
	assert.True(t, f(&types.Knowledge{QualityStatus: types.QualityStatusFail}))
}

func TestQualityAllowFilterEnforcedBlocksFail(t *testing.T) {
	f := qualityAllowFilter(true)
	assert.False(t, f(&types.Knowledge{QualityStatus: types.QualityStatusFail}))
	assert.True(t, f(&types.Knowledge{QualityStatus: types.QualityStatusPass}))
	assert.True(t, f(&types.Knowledge{QualityStatus: ""}), "unchecked must never be blocked")
	assert.True(t, f(&types.Knowledge{QualityStatus: types.QualityStatusUnknown}))
}
