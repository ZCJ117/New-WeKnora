package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestBuildSplitterConfigFromChunkingDefaultsEmptyStrategy(t *testing.T) {
	cfg := buildSplitterConfigFromChunking(types.ChunkingConfig{}, chunker.StrategyAuto)
	if cfg.Strategy != chunker.StrategyAuto {
		t.Fatalf("strategy = %q, want auto", cfg.Strategy)
	}
}

func TestBuildSplitterConfigFromChunkingPreservesExplicitStrategy(t *testing.T) {
	cfg := buildSplitterConfigFromChunking(
		types.ChunkingConfig{Strategy: chunker.StrategyLegacy}, chunker.StrategyAuto)
	if cfg.Strategy != chunker.StrategyLegacy {
		t.Fatalf("strategy = %q, want legacy", cfg.Strategy)
	}
}
