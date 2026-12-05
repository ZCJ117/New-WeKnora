package types

import (
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// Session status values for a situational-knowledge extraction run.
const (
	SKSStatusActive     = "active"
	SKSStatusExtracting = "extracting"
	SKSStatusCompleted  = "completed"
	SKSStatusCancelled  = "cancelled"
	SKSStatusFailed     = "failed"
)

// Message kinds inside a session's message list.
const (
	SKSKindQuestion = "question"
	SKSKindAnswer   = "answer"
	SKSKindNotice   = "notice"
)

// SKSDefaultMaxTurns is the hard cap on AI questions per session.
const SKSDefaultMaxTurns = 5

// SKSChannelSituational is the Knowledge.channel value stamped on the entries
// this feature generates. It lets the frontend (and list filters) tell an
// AI-generated situational doc apart from a user upload, so the upload trigger
// does not fire recursively on its own output.
const SKSChannelSituational = "situational"

// SKSMaxAnswerLength bounds a single user answer, in runes. Answers are
// persisted verbatim and replayed to the model each turn, so an unbounded
// answer is both a storage and a token-cost vector.
const SKSMaxAnswerLength = 4000

// SessionMessage is one turn item in a situational-knowledge conversation.
type SessionMessage struct {
	Role    string `json:"role"` // assistant|user
	Content string `json:"content"`
	Kind    string `json:"kind"` // question|answer|notice
	Turn    int    `json:"turn"`
}

// SituationalKnowledgeSession is the persisted state of one extraction run.
type SituationalKnowledgeSession struct {
	ID                   string         `json:"id"                     gorm:"primaryKey;type:varchar(36)"`
	TenantID             uint64         `json:"tenant_id"              gorm:"column:tenant_id;not null"`
	KnowledgeID          string         `json:"knowledge_id"           gorm:"column:knowledge_id;not null"`
	KnowledgeBaseID      string         `json:"knowledge_base_id"      gorm:"column:knowledge_base_id;not null"`
	Status               string         `json:"status"                 gorm:"column:status;not null;default:'active'"`
	TurnCount            int            `json:"turn_count"             gorm:"column:turn_count;not null;default:0"`
	MaxTurns             int            `json:"max_turns"              gorm:"column:max_turns;not null;default:5"`
	Messages             JSON           `json:"messages"               gorm:"column:messages;type:json"`
	GeneratedKnowledgeID string         `json:"generated_knowledge_id" gorm:"column:generated_knowledge_id"`
	CreatedBy            uint64         `json:"created_by"             gorm:"column:created_by"`
	ErrorMessage         string         `json:"error_message"          gorm:"column:error_message"`
	CreatedAt            time.Time      `json:"created_at"             gorm:"column:created_at"`
	UpdatedAt            time.Time      `json:"updated_at"             gorm:"column:updated_at"`
	DeletedAt            gorm.DeletedAt `json:"-"                      gorm:"column:deleted_at;index"`
}

// GetMessages decodes the JSON message list.
func (s *SituationalKnowledgeSession) GetMessages() ([]SessionMessage, error) {
	if len(s.Messages) == 0 {
		return nil, nil
	}
	var out []SessionMessage
	if err := json.Unmarshal([]byte(s.Messages), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// SetMessages encodes the message list into the JSON column.
func (s *SituationalKnowledgeSession) SetMessages(msgs []SessionMessage) error {
	if msgs == nil {
		msgs = []SessionMessage{}
	}
	raw, err := json.Marshal(msgs)
	if err != nil {
		return err
	}
	s.Messages = JSON(raw)
	return nil
}

// SituationalSessionDTO is the API response for a session.
type SituationalSessionDTO struct {
	SessionID   string           `json:"session_id"`
	Status      string           `json:"status"`
	TurnCount   int              `json:"turn_count"`
	MaxTurns    int              `json:"max_turns"`
	CanFinalize bool             `json:"can_finalize"`
	Messages    []SessionMessage `json:"messages"`
}

// SituationalFinalizeResult is returned after the knowledge entry is created.
type SituationalFinalizeResult struct {
	KnowledgeID string `json:"knowledge_id"`
	Title       string `json:"title"`
}
