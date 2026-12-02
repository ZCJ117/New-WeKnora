package session

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestResolveEffectiveProjectID(t *testing.T) {
	sp := "sess-proj"
	session := &types.Session{ProjectID: &sp}

	// request explicit wins
	require.Equal(t, "req-proj", resolveEffectiveProjectID("req-proj", session))
	// fallback to session
	require.Equal(t, "sess-proj", resolveEffectiveProjectID("", session))
	// no session
	require.Equal(t, "", resolveEffectiveProjectID("", nil))
	// session with nil project
	require.Equal(t, "", resolveEffectiveProjectID("", &types.Session{}))
}
