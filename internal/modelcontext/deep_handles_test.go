package modelcontext

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveEvidenceHandlesUsesCurrentTurnEvidence(t *testing.T) {
	registry := NewRegistry(true)
	handle := registry.RegisterChunk(ChunkReference{ChunkID: "chunk-real", KnowledgeID: "doc-1"})
	require.NotEmpty(t, handle)

	resolved := registry.ResolveEvidenceHandles(`answer <ref id="` + handle + `"/> and <ref id="chunk://999"/>`)
	require.Equal(t, map[string]string{handle: "chunk-real"}, resolved)
}

func TestResolveEvidenceHandlesIgnoresHistoricalRegistration(t *testing.T) {
	registry := NewRegistry(true)
	// Historical replay registers a handle without marking it as evidence.
	handle := registry.sources.registerChunk(ChunkReference{ChunkID: "chunk-real"}, false)
	require.NotEmpty(t, handle)
	require.Empty(t, registry.ResolveEvidenceHandles(handle))
}
