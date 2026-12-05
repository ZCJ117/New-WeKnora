package types

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSituationalSessionMessageRoundTrip(t *testing.T) {
	s := &SituationalKnowledgeSession{}
	msgs := []SessionMessage{
		{Role: "assistant", Content: "为什么这样配？", Kind: SKSKindQuestion, Turn: 1},
		{Role: "user", Content: "因为旧网关只支持 TLS1.2", Kind: SKSKindAnswer, Turn: 1},
	}
	require.NoError(t, s.SetMessages(msgs))
	got, err := s.GetMessages()
	require.NoError(t, err)
	require.Equal(t, msgs, got)
}

func TestSituationalSessionEmptyMessages(t *testing.T) {
	s := &SituationalKnowledgeSession{}
	got, err := s.GetMessages()
	require.NoError(t, err)
	require.Nil(t, got)
}
