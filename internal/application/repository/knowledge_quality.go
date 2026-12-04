package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type knowledgeQualityRepository struct {
	db *gorm.DB
}

// NewKnowledgeQualityRepository constructs the quality-report repository.
func NewKnowledgeQualityRepository(db *gorm.DB) interfaces.KnowledgeQualityRepository {
	return &knowledgeQualityRepository{db: db}
}

func (r *knowledgeQualityRepository) UpsertSnapshot(
	ctx context.Context, tenantID uint64, knowledgeID, kbID string, outline *types.Outline, version int,
) error {
	now := time.Now()
	row := &types.KnowledgeQualityReport{
		ID: uuid.New().String(), TenantID: tenantID,
		KnowledgeID: knowledgeID, KnowledgeBaseID: kbID,
		Status: types.QualityStatusUnknown, Snapshot: outline,
		SnapshotVersion: version, CheckedAt: now,
	}
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "knowledge_id"}},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"snapshot": outline, "snapshot_version": version,
			"status": types.QualityStatusUnknown, "issues": types.IssueList{},
			"error_count": 0, "warning_count": 0, "updated_at": now,
		}),
	}).Create(row).Error
}

func (r *knowledgeQualityRepository) UpsertReport(ctx context.Context, report *types.KnowledgeQualityReport) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := report.CheckedAt
		if now.IsZero() {
			now = time.Now()
		}
		if report.ID == "" {
			report.ID = uuid.New().String()
		}
		row := &types.KnowledgeQualityReport{
			ID: report.ID, TenantID: report.TenantID,
			KnowledgeID: report.KnowledgeID, KnowledgeBaseID: report.KnowledgeBaseID,
			Status: report.Status, Score: report.Score,
			DocType: report.DocType, DocTypeSource: report.DocTypeSource,
			ErrorCount: report.ErrorCount, WarningCount: report.WarningCount,
			Issues: report.Issues, RulesetVersion: report.RulesetVersion,
			CheckedAt: now,
		}
		// report carries no snapshot; omit the column on insert so the
		// NOT NULL DEFAULT '{}' applies (an explicit NULL would violate it),
		// and never overwrite the snapshot captured by UpsertSnapshot.
		if err := tx.Omit("snapshot").Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "knowledge_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"status": report.Status, "score": report.Score,
				"doc_type": report.DocType, "doc_type_source": report.DocTypeSource,
				"error_count": report.ErrorCount, "warning_count": report.WarningCount,
				"issues": report.Issues, "ruleset_version": report.RulesetVersion,
				"checked_at": now, "updated_at": now,
			}),
		}).Create(row).Error; err != nil {
			return err
		}
		return tx.Model(&types.Knowledge{}).Where("id = ?", report.KnowledgeID).
			Updates(map[string]interface{}{
				"quality_status":     report.Status,
				"quality_checked_at": now,
			}).Error
	})
}

func (r *knowledgeQualityRepository) GetByKnowledgeID(
	ctx context.Context, knowledgeID string,
) (*types.KnowledgeQualityReport, error) {
	var row types.KnowledgeQualityReport
	err := r.db.WithContext(ctx).
		Where("knowledge_id = ? AND deleted_at IS NULL", knowledgeID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *knowledgeQualityRepository) ListByKB(
	ctx context.Context, kbID string, filter types.QualityReportFilter,
) ([]*types.KnowledgeQualityReport, error) {
	q := r.db.WithContext(ctx).Where("knowledge_base_id = ? AND deleted_at IS NULL", kbID)
	if len(filter.Status) > 0 {
		q = q.Where("status IN ?", filter.Status)
	}
	q = q.Order("checked_at DESC")
	if filter.Limit > 0 {
		q = q.Limit(filter.Limit)
	}
	if filter.Offset > 0 {
		q = q.Offset(filter.Offset)
	}
	var rows []*types.KnowledgeQualityReport
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func (r *knowledgeQualityRepository) CountByStatus(
	ctx context.Context, kbID string,
) (map[string]int, error) {
	type row struct {
		Status string
		Count  int
	}
	var rows []row
	err := r.db.WithContext(ctx).Model(&types.KnowledgeQualityReport{}).
		Select("status, count(*) as count").
		Where("knowledge_base_id = ? AND deleted_at IS NULL", kbID).
		Group("status").Scan(&rows).Error
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Status] = r.Count
	}
	return out, err
}

func (r *knowledgeQualityRepository) DeleteByKnowledgeID(ctx context.Context, knowledgeID string) error {
	return r.db.WithContext(ctx).Model(&types.KnowledgeQualityReport{}).
		Where("knowledge_id = ? AND deleted_at IS NULL", knowledgeID).
		Update("deleted_at", time.Now()).Error
}
