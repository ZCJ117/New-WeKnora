package deepretrieval

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func sufficientController(t *testing.T) *Controller {
	t.Helper()
	ctrl := NewController(types.DefaultDeepRetrievalConfig(), true)
	ctrl.now = func() time.Time { return time.Unix(1000, 0) }
	ctrl.AfterRound(searchStep([]string{"c1"}, 0.9, "q"))
	return ctrl
}

func TestGateAllowsWhenCitationsDisabled(t *testing.T) {
	ctrl := NewController(types.DefaultDeepRetrievalConfig(), false)
	require.Equal(t, GateAllow, ctrl.Gate("no citations", nil))
}

func TestGateRequiresMoreWhenDraftHasNoHandle(t *testing.T) {
	ctrl := sufficientController(t)
	require.Equal(t, GateRequireMore, ctrl.Gate("unsupported answer", nil))
}

func TestGateRequiresMoreWhenHandleIsNotCurrentEvidence(t *testing.T) {
	ctrl := sufficientController(t)
	decision := ctrl.Gate(`answer <ref id="chunk://99"/>`, map[string]string{"chunk://99": "other"})
	require.Equal(t, GateRequireMore, decision)
}

func TestGateAllowsWithSufficientEvidenceAndValidHandle(t *testing.T) {
	ctrl := sufficientController(t)
	decision := ctrl.Gate(`answer <ref id="chunk://1"/>`, map[string]string{"chunk://1": "c1"})
	require.Equal(t, GateAllow, decision)
}

func TestGateDegradesAfterRetryBudget(t *testing.T) {
	ctrl := newTestController(types.DefaultDeepRetrievalConfig())
	require.Equal(t, GateRequireMore, ctrl.Gate("no handle", nil))
	require.Equal(t, GateDegrade, ctrl.Gate("no handle", nil))
	require.True(t, ctrl.Degraded())
}

func TestGateConservativeFallbackWithoutHandleMap(t *testing.T) {
	ctrl := sufficientController(t)
	require.Equal(t, GateAllow, ctrl.Gate(`answer <ref id="chunk://1"/>`, nil))
}
