package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

type situationalKnowledgeRepository struct {
	db *gorm.DB
}

// NewSituationalKnowledgeRepository constructs the session repository.
func NewSituationalKnowledgeRepository(db *gorm.DB) interfaces.SituationalKnowledgeRepository {
	return &situationalKnowledgeRepository{db: db}
}

func (r *situationalKnowledgeRepository) Create(ctx context.Context, s *types.SituationalKnowledgeSession) error {
	// The messages column is NOT NULL with a '[]' default, but GORM writes an
	// explicit NULL for a nil JSON value, bypassing the DB default. Normalize
	// an unset message list to an empty JSON array so the insert succeeds.
	if len(s.Messages) == 0 {
		s.Messages = types.JSON("[]")
	}
	return r.db.WithContext(ctx).Create(s).Error
}

func (r *situationalKnowledgeRepository) GetByID(
	ctx context.Context, tenantID uint64, id string,
) (*types.SituationalKnowledgeSession, error) {
	var row types.SituationalKnowledgeSession
	err := r.db.WithContext(ctx).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *situationalKnowledgeRepository) GetLatestByKnowledgeID(
	ctx context.Context, tenantID uint64, knowledgeID string,
) (*types.SituationalKnowledgeSession, error) {
	var row types.SituationalKnowledgeSession
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND tenant_id = ? AND deleted_at IS NULL", knowledgeID, tenantID).
		Order("created_at DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *situationalKnowledgeRepository) Update(ctx context.Context, s *types.SituationalKnowledgeSession) error {
	s.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Model(&types.SituationalKnowledgeSession{}).
		Where("id = ? AND tenant_id = ?", s.ID, s.TenantID).
		Updates(map[string]interface{}{
			"status":                 s.Status,
			"turn_count":             s.TurnCount,
			"messages":               s.Messages,
			"generated_knowledge_id": s.GeneratedKnowledgeID,
			"error_message":          s.ErrorMessage,
			"updated_at":             s.UpdatedAt,
		}).Error
}

func (r *situationalKnowledgeRepository) SoftDelete(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Model(&types.SituationalKnowledgeSession{}).
		Where("id = ? AND tenant_id = ? AND deleted_at IS NULL", id, tenantID).
		Update("deleted_at", time.Now()).Error
}

// ClaimForExtraction atomically transitions a session to extracting. The WHERE
// clause admits only rows that are still finalizable (active/completed, no
// generated entry) or whose previous extracting claim has gone stale, so two
// concurrent callers cannot both win. RowsAffected tells the caller whether it
// won the claim.
func (r *situationalKnowledgeRepository) ClaimForExtraction(
	ctx context.Context, tenantID uint64, id string, staleAfter time.Duration,
) (bool, error) {
	now := time.Now()
	cutoff := now.Add(-staleAfter)
	res := r.db.WithContext(ctx).Model(&types.SituationalKnowledgeSession{}).
		Where(
			"id = ? AND tenant_id = ? AND deleted_at IS NULL AND generated_knowledge_id = '' AND "+
				"(status IN ? OR (status = ? AND updated_at < ?))",
			id, tenantID,
			[]string{types.SKSStatusActive, types.SKSStatusCompleted},
			types.SKSStatusExtracting, cutoff,
		).
		Updates(map[string]interface{}{
			"status":     types.SKSStatusExtracting,
			"updated_at": now,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}
