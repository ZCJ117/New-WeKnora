package deepretrieval

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// EvidenceSource identifies how a chunk entered the ledger.
type EvidenceSource string

const (
	SourceSearch       EvidenceSource = "search"
	SourceReadQuery    EvidenceSource = "read_query"
	SourceReadPage     EvidenceSource = "read_page"
	SourceReadNeighbor EvidenceSource = "read_neighbor"
)

// Evidence is one chunk's best observed support in this turn.
type Evidence struct {
	ChunkID string
	Score   float64
	Source  EvidenceSource
	Round   int
}

// RoundObservation reports what one tool round contributed.
type RoundObservation struct {
	RetrievalCalls int
	MetadataCalls  int
	UnknownCalls   int
	FailedCalls    int
	ZeroCalls      int
	ResultCalls    int
	TopScore       float64
	LastQuery      string
	AllFailed      bool
	AllZero        bool
	NewEvidence    bool
}

// Ledger accumulates per-turn retrieval evidence. It is not safe for
// concurrent use; the engine calls it after all parallel tool results land.
type Ledger struct {
	roundsWithRetrieval  int
	retrievalCalls       int
	wallStart            time.Time
	evidence             map[string]Evidence
	directReads          map[string]bool
	bestScore            float64
	lastNewEvidenceRound int
	zeroStreak           int
	failedStreak         int
	lastQuery            string
	queries              []string
}

func NewLedger() *Ledger {
	return &Ledger{
		evidence:    map[string]Evidence{},
		directReads: map[string]bool{},
	}
}

func (l *Ledger) Reset() {
	*l = *NewLedger()
}

// Observe folds one completed tool round into the ledger. Calls without
// retrieval_meta are counted as unknown, not as evidence.
func (l *Ledger) Observe(
	step types.AgentStep, cfg types.DeepRetrievalConfig, now time.Time,
) RoundObservation {
	var obs RoundObservation
	for _, call := range step.ToolCalls {
		if call.Name != "search_knowledge" && call.Name != "read_document" {
			continue
		}
		obs.RetrievalCalls++
		l.retrievalCalls++
		if call.Result == nil || !call.Result.Success {
			obs.FailedCalls++
			continue
		}
		meta := parseRetrievalMeta(call.Result.Data)
		if meta == nil || meta.Kind == "" || meta.Kind == "list" {
			obs.UnknownCalls++
			continue
		}
		obs.MetadataCalls++
		if meta.Query != "" {
			obs.LastQuery = meta.Query
			l.lastQuery = meta.Query
			if !slices.Contains(l.queries, meta.Query) {
				l.queries = append(l.queries, meta.Query)
			}
		}
		if meta.Failed {
			obs.FailedCalls++
			continue
		}
		if meta.ResultCount == 0 {
			obs.ZeroCalls++
			continue
		}
		obs.ResultCalls++
		if meta.TopScore > obs.TopScore {
			obs.TopScore = meta.TopScore
		}
		if meta.TopScore > l.bestScore {
			l.bestScore = meta.TopScore
		}
		round := l.roundsWithRetrieval + 1
		if meta.Kind == "search" {
			for _, id := range meta.ChunkIDs {
				existing, ok := l.evidence[id]
				if !ok || meta.TopScore > existing.Score {
					l.evidence[id] = Evidence{ChunkID: id, Score: meta.TopScore, Source: SourceSearch, Round: round}
				}
				if meta.TopScore >= cfg.MinEvidenceScore && (!ok || meta.TopScore > existing.Score) {
					obs.NewEvidence = true
				}
			}
			continue
		}
		// read_query / read_page / read_neighbor: a successful read is direct
		// evidence even when the rerank score is unknown.
		if meta.DocID != "" {
			l.directReads[meta.DocID] = true
			obs.NewEvidence = true
		}
		for _, id := range meta.ChunkIDs {
			if _, ok := l.evidence[id]; !ok {
				l.evidence[id] = Evidence{
					ChunkID: id, Score: cfg.MinEvidenceScore,
					Source: EvidenceSource(meta.Kind), Round: round,
				}
				obs.NewEvidence = true
			}
		}
	}
	if obs.RetrievalCalls == 0 {
		return obs
	}
	l.roundsWithRetrieval++
	if l.wallStart.IsZero() {
		l.wallStart = now
	}
	obs.AllFailed = obs.FailedCalls == obs.RetrievalCalls
	obs.AllZero = obs.FailedCalls == 0 && obs.ZeroCalls == obs.RetrievalCalls
	if obs.AllFailed {
		l.failedStreak++
	} else {
		l.failedStreak = 0
	}
	if obs.AllZero {
		l.zeroStreak++
	} else {
		l.zeroStreak = 0
	}
	if obs.NewEvidence {
		l.lastNewEvidenceRound = l.roundsWithRetrieval
	}
	return obs
}

func (l *Ledger) SufficientFor(cfg types.DeepRetrievalConfig) bool {
	return l.bestScore >= cfg.MinEvidenceScore || len(l.directReads) > 0
}

func (l *Ledger) StrongFor(cfg types.DeepRetrievalConfig) bool {
	if l.bestScore < cfg.MinEvidenceScore {
		return false
	}
	scored := 0
	for _, ev := range l.evidence {
		if ev.Source == SourceSearch && ev.Score >= cfg.MinEvidenceScore {
			scored++
		}
	}
	return scored >= 2
}

func (l *Ledger) Sufficient() bool { return l.SufficientFor(types.DefaultDeepRetrievalConfig()) }
func (l *Ledger) Strong() bool     { return l.StrongFor(types.DefaultDeepRetrievalConfig()) }

func (l *Ledger) BestScore() float64        { return l.bestScore }
func (l *Ledger) UniqueEvidence() int       { return len(l.evidence) }
func (l *Ledger) RetrievalCalls() int       { return l.retrievalCalls }
func (l *Ledger) RoundsWithRetrieval() int  { return l.roundsWithRetrieval }
func (l *Ledger) ZeroStreak() int           { return l.zeroStreak }
func (l *Ledger) FailedStreak() int         { return l.failedStreak }
func (l *Ledger) LastQuery() string         { return l.lastQuery }
func (l *Ledger) Queries() []string         { return append([]string(nil), l.queries...) }
func (l *Ledger) WallStart() time.Time      { return l.wallStart }
func (l *Ledger) LastNewEvidenceRound() int { return l.lastNewEvidenceRound }

func (l *Ledger) HasEvidence(key string) bool {
	if key == "" {
		return false
	}
	if _, ok := l.evidence[key]; ok {
		return true
	}
	return l.directReads[key]
}

// EvidenceChunkIDs lists the durable chunk IDs currently in the ledger.
func (l *Ledger) EvidenceChunkIDs() []string {
	ids := make([]string, 0, len(l.evidence))
	for id := range l.evidence {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// DirectReadDocIDs lists documents read directly in this turn.
func (l *Ledger) DirectReadDocIDs() []string {
	ids := make([]string, 0, len(l.directReads))
	for id := range l.directReads {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (l *Ledger) Evidence(chunkID string) Evidence {
	return l.evidence[chunkID]
}

func parseRetrievalMeta(data map[string]interface{}) *types.DeepRetrievalMeta {
	if data == nil {
		return nil
	}
	raw, ok := data["retrieval_meta"]
	if !ok {
		return nil
	}
	switch value := raw.(type) {
	case types.DeepRetrievalMeta:
		return &value
	case *types.DeepRetrievalMeta:
		return value
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var meta types.DeepRetrievalMeta
	if err := json.Unmarshal(encoded, &meta); err != nil {
		return nil
	}
	return &meta
}
