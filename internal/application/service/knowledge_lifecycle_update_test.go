package service

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestValidateLifecycleUpdate(t *testing.T) {
	now := time.Now()
	future := now.Add(24 * time.Hour)
	past := now.Add(-24 * time.Hour)

	_, err := validateLifecycleUpdate("bogus", nil, nil, "")
	require.Error(t, err)

	_, err = validateLifecycleUpdate(types.LifecycleStatusActive, &future, &past, "")
	require.Error(t, err)

	status, err := validateLifecycleUpdate(types.LifecycleStatusActive, &past, &future, "note")
	require.NoError(t, err)
	require.Equal(t, types.LifecycleStatusActive, status)

	status, err = validateLifecycleUpdate("", nil, nil, "")
	require.NoError(t, err)
	require.Equal(t, "", status)

	long := make([]rune, 501)
	for i := range long {
		long[i] = 'x'
	}
	_, err = validateLifecycleUpdate("", nil, nil, string(long))
	require.Error(t, err)
}
