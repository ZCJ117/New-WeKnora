package types

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func ts(t time.Time) *time.Time { return &t }

func TestEffectiveLifecycleStatus(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	past := now.Add(-24 * time.Hour)
	future := now.Add(24 * time.Hour)

	require.Equal(t, LifecycleStatusHistorical, (&Knowledge{LifecycleStatus: LifecycleStatusHistorical}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusPending, (&Knowledge{LifecycleStatus: LifecycleStatusPending}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusSuperseded, (&Knowledge{LifecycleStatus: LifecycleStatusSuperseded}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusActive, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(future)}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusActive, (&Knowledge{LifecycleStatus: LifecycleStatusActive}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusExpired, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(now)}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusExpired, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(past)}).EffectiveLifecycleStatus(now))
	require.Equal(t, LifecycleStatusActive, (&Knowledge{}).EffectiveLifecycleStatus(now))
}

func TestIsSearchableAt(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	past := now.Add(-24 * time.Hour)
	future := now.Add(24 * time.Hour)

	require.True(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive}).IsSearchableAt(now))
	require.True(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(future)}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidTo: ts(past)}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusHistorical}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusPending}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusSuperseded}).IsSearchableAt(now))
	require.False(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidFrom: ts(future)}).IsSearchableAt(now))
	require.True(t, (&Knowledge{LifecycleStatus: LifecycleStatusActive, ValidFrom: ts(past)}).IsSearchableAt(now))
}

func TestIsValidLifecycleStatus(t *testing.T) {
	for _, s := range LifecycleStatuses {
		require.True(t, IsValidLifecycleStatus(s))
	}
	require.False(t, IsValidLifecycleStatus(""))
	require.False(t, IsValidLifecycleStatus("bogus"))
}
