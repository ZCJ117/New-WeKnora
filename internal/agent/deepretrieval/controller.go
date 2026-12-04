package deepretrieval

import (
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

type ActionKind int

const (
	ActionNone ActionKind = iota
	ActionNudge
	ActionStopRetrieval
)

type Action struct {
	Kind   ActionKind
	Nudge  string
	Reason string
}

type GateDecision int

const (
	GateAllow GateDecision = iota
	GateRequireMore
	GateDegrade
)

type NudgeKind string

const (
	NudgeZero       NudgeKind = "zero"
	NudgeLowScore   NudgeKind = "low_score"
	NudgeNoCitation NudgeKind = "no_citation"
	NudgeFailed     NudgeKind = "failed"
)

type Controller struct {
	cfg              types.DeepRetrievalConfig
	citationsEnabled bool
	ledger           *Ledger
	now              func() time.Time

	nudgeCount    map[NudgeKind]int
	gateRetries   int
	halted        bool
	degraded      bool
	gateDisabled  bool
	lastGateNudge string
}

func NewController(cfg types.DeepRetrievalConfig, citationsEnabled bool) *Controller {
	normalized := types.NormalizeDeepRetrievalConfig(&cfg)
	return &Controller{
		cfg:              *normalized,
		citationsEnabled: citationsEnabled,
		ledger:           NewLedger(),
		now:              time.Now,
		nudgeCount:       map[NudgeKind]int{},
	}
}

func (c *Controller) Reset() {
	c.ledger.Reset()
	c.nudgeCount = map[NudgeKind]int{}
	c.gateRetries = 0
	c.halted = false
	c.degraded = false
	c.gateDisabled = false
	c.lastGateNudge = ""
}

// ShouldHoldAnswer reports whether this round's plain answer text must be
// buffered instead of streamed live.
func (c *Controller) ShouldHoldAnswer() bool {
	if c == nil || c.gateDisabled || c.halted || c.degraded || !c.citationsEnabled {
		return false
	}
	if c.ledger.SufficientFor(c.cfg) {
		return false
	}
	if exceeded, _ := c.budgetExceeded(); exceeded {
		return false
	}
	return true
}

// AfterRound updates the ledger and returns at most one action.
func (c *Controller) AfterRound(step types.AgentStep) Action {
	if c == nil {
		return Action{}
	}
	obs := c.ledger.Observe(step, c.cfg, c.now())
	if obs.RetrievalCalls == 0 {
		return Action{}
	}
	if obs.UnknownCalls == obs.RetrievalCalls {
		c.gateDisabled = true
	}
	if obs.AllFailed {
		if c.ledger.FailedStreak() >= consecutiveStopStreak {
			return c.stop("retrieval_failed")
		}
		return c.nudge(NudgeFailed, failedNudge(c.ledger.LastQuery()), "retrieval_failed")
	}
	if obs.AllZero {
		if c.ledger.ZeroStreak() >= consecutiveStopStreak {
			return c.stop("zero_results")
		}
		return c.nudge(NudgeZero, zeroNudge(c.ledger.LastQuery()), "zero_results")
	}
	if exceeded, reason := c.budgetExceeded(); exceeded {
		return c.stop(reason)
	}
	if c.stale() {
		return c.stop("stale")
	}
	if obs.ResultCalls > 0 &&
		c.ledger.BestScore() < c.cfg.MinEvidenceScore &&
		!c.ledger.SufficientFor(c.cfg) {
		return c.nudge(
			NudgeLowScore,
			lowScoreNudge(c.ledger.LastQuery(), c.ledger.BestScore(), c.cfg.MinEvidenceScore),
			"low_score",
		)
	}
	return Action{}
}

// Gate inspects a buffered draft. validHandles maps model-facing handles to
// this turn's evidence keys. A nil map means the mapping is unavailable and
// triggers the conservative fallback.
func (c *Controller) Gate(draft string, validHandles map[string]string) GateDecision {
	if c == nil || !c.citationsEnabled || c.gateDisabled || c.degraded || c.halted {
		return GateAllow
	}
	handles := extractChunkHandles(draft)
	if len(handles) == 0 {
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "no_handle")
	}
	if validHandles == nil {
		if c.ledger.SufficientFor(c.cfg) {
			return GateAllow
		}
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "unmapped_handle")
	}
	matched := 0
	for _, handle := range handles {
		key, ok := validHandles[handle]
		if ok && c.ledger.HasEvidence(key) {
			matched++
		}
	}
	if matched == 0 {
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "unresolved_handle")
	}
	if !c.ledger.SufficientFor(c.cfg) {
		return c.requireMore(NudgeNoCitation, noCitationNudge(), "insufficient_evidence")
	}
	return GateAllow
}

func (c *Controller) requireMore(kind NudgeKind, text, reason string) GateDecision {
	if c.gateRetries < c.cfg.MaxGateRetries {
		if exceeded, _ := c.budgetExceeded(); !exceeded {
			c.gateRetries++
			c.lastGateNudge = text
			return GateRequireMore
		}
	}
	c.degraded = true
	c.halted = true
	return GateDegrade
}

func (c *Controller) nudge(kind NudgeKind, text, reason string) Action {
	if text == "" || c.nudgeCount[kind] > 0 {
		return Action{}
	}
	total := 0
	for _, count := range c.nudgeCount {
		total += count
	}
	if total >= c.cfg.MaxRetrievalRounds {
		return Action{}
	}
	c.nudgeCount[kind]++
	return Action{Kind: ActionNudge, Nudge: text, Reason: reason}
}

func (c *Controller) stop(reason string) Action {
	c.halted = true
	return Action{Kind: ActionStopRetrieval, Reason: reason}
}

func (c *Controller) budgetExceeded() (bool, string) {
	if c.ledger.RoundsWithRetrieval() >= c.cfg.MaxRetrievalRounds {
		return true, "round_budget"
	}
	if c.ledger.RetrievalCalls() >= c.cfg.MaxRetrievalCalls {
		return true, "call_budget"
	}
	start := c.ledger.WallStart()
	if !start.IsZero() && c.now().Sub(start) >= time.Duration(c.cfg.RetrievalTimeoutSec)*time.Second {
		return true, "wall_clock"
	}
	return false, ""
}

func (c *Controller) stale() bool {
	rounds := c.ledger.RoundsWithRetrieval()
	return rounds > 0 && rounds-c.ledger.LastNewEvidenceRound() >= c.cfg.StaleRounds
}

func (c *Controller) EvidenceSufficient() bool { return c.ledger.SufficientFor(c.cfg) }

// EvidenceChunkIDs exposes the ledger's evidence set for resume.
func (c *Controller) EvidenceChunkIDs() []string {
	if c == nil {
		return nil
	}
	return c.ledger.EvidenceChunkIDs()
}

// DirectReadDocIDs exposes the ledger's direct-read documents for resume.
func (c *Controller) DirectReadDocIDs() []string {
	if c == nil {
		return nil
	}
	return c.ledger.DirectReadDocIDs()
}

func (c *Controller) GateNudge() string { return c.lastGateNudge }
func (c *Controller) Halted() bool      { return c.halted }
func (c *Controller) Degraded() bool    { return c.degraded }

func (c *Controller) MarkDegraded() {
	c.degraded = true
	c.halted = true
}

func (c *Controller) DegradeInstruction() string { return degradeInstruction }

func (c *Controller) StopInstruction() string { return stopInstruction }

// TemplateDegrade is the no-LLM fallback used when a degraded synthesis comes
// back empty. It lists what was searched and why retrieval stopped.
func (c *Controller) TemplateDegrade() string {
	return templateDegrade(c.ledger.Queries())
}

func (c *Controller) ProgressSummary() string {
	return fmt.Sprintf(
		"Deep retrieval %d/%d · %d evidence · best %.2f · %s",
		c.ledger.RoundsWithRetrieval(), c.cfg.MaxRetrievalRounds,
		c.ledger.UniqueEvidence(), c.ledger.BestScore(), c.stateLabel(),
	)
}

func (c *Controller) stateLabel() string {
	switch {
	case c.degraded:
		return "insufficient evidence, synthesizing gaps"
	case c.halted:
		return "retrieval stopped"
	default:
		return "continuing"
	}
}

// Snapshot is the log/telemetry view of one controller state.
type Snapshot struct {
	Round          int
	RetrievalCalls int
	UniqueEvidence int
	BestScore      float64
	ZeroStreak     int
	FailedStreak   int
	WallMillis     int64
	HoldAnswer     bool
	GateRetries    int
	Halted         bool
	Degraded       bool
}

func (c *Controller) Snapshot() Snapshot {
	wall := int64(0)
	if start := c.ledger.WallStart(); !start.IsZero() {
		wall = c.now().Sub(start).Milliseconds()
	}
	return Snapshot{
		Round:          c.ledger.RoundsWithRetrieval(),
		RetrievalCalls: c.ledger.RetrievalCalls(),
		UniqueEvidence: c.ledger.UniqueEvidence(),
		BestScore:      c.ledger.BestScore(),
		ZeroStreak:     c.ledger.ZeroStreak(),
		FailedStreak:   c.ledger.FailedStreak(),
		WallMillis:     wall,
		HoldAnswer:     c.ShouldHoldAnswer(),
		GateRetries:    c.gateRetries,
		Halted:         c.halted,
		Degraded:       c.degraded,
	}
}
