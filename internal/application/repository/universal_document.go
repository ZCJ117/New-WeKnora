package repository

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type universalDocRepository struct {
	db *gorm.DB
}

// NewUniversalDocRepository creates a universal-document repository.
func NewUniversalDocRepository(db *gorm.DB) interfaces.UniversalDocRepository {
	return &universalDocRepository{db: db}
}

func (r *universalDocRepository) CreateBatch(ctx context.Context, batch *types.UniversalDocBatch) error {
	return r.db.WithContext(ctx).Create(batch).Error
}

func (r *universalDocRepository) GetBatchByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.UniversalDocBatch, error) {
	var b types.UniversalDocBatch
	if err := r.db.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *universalDocRepository) GetBatchByID(ctx context.Context, id string) (*types.UniversalDocBatch, error) {
	var b types.UniversalDocBatch
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&b).Error; err != nil {
		return nil, err
	}
	return &b, nil
}

func (r *universalDocRepository) ListBatchesByTenant(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatch, error) {
	var bs []*types.UniversalDocBatch
	if err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).Order("created_at DESC").Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) DeleteBatch(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.UniversalDocBatch{}).Error
}

func (r *universalDocRepository) CreateBatchItems(ctx context.Context, items []*types.UniversalDocBatchItem) error {
	if len(items) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Create(&items).Error
}

func (r *universalDocRepository) ListBatchItems(ctx context.Context, batchID string) ([]*types.UniversalDocBatchItem, error) {
	var items []*types.UniversalDocBatchItem
	if err := r.db.WithContext(ctx).Where("batch_id = ?", batchID).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func (r *universalDocRepository) DeleteBatchItems(ctx context.Context, batchID string) error {
	return r.db.WithContext(ctx).Where("batch_id = ?", batchID).Delete(&types.UniversalDocBatchItem{}).Error
}

func (r *universalDocRepository) ReplaceBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("batch_id = ?", batchID).Delete(&types.UniversalDocBinding{}).Error; err != nil {
			return err
		}
		seen := make(map[string]bool, len(targetKBIDs))
		rows := make([]*types.UniversalDocBinding, 0, len(targetKBIDs))
		for _, kbID := range targetKBIDs {
			if kbID == "" || seen[kbID] {
				continue
			}
			seen[kbID] = true
			rows = append(rows, &types.UniversalDocBinding{
				ID:         uuid.New().String(),
				TenantID:   tenantID,
				BatchID:    batchID,
				TargetKBID: kbID,
			})
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
}

func (r *universalDocRepository) ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error) {
	var bs []*types.UniversalDocBinding
	if err := r.db.WithContext(ctx).Where("batch_id = ?", batchID).Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) ListBindingsByTargetKBsAllTenants(
	ctx context.Context, targetKBIDs []string,
) ([]*types.UniversalDocBinding, error) {
	if len(targetKBIDs) == 0 {
		return nil, nil
	}
	var bs []*types.UniversalDocBinding
	if err := r.db.WithContext(ctx).
		Where("target_kb_id IN ?", targetKBIDs).
		Order("batch_id").
		Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) DeleteBindingsByBatch(ctx context.Context, batchID string) error {
	return r.db.WithContext(ctx).Where("batch_id = ?", batchID).Delete(&types.UniversalDocBinding{}).Error
}

// IsKnowledgeReferencedByBatch checks both membership styles: an explicit item
// row (file batches) and a folder root that belongs to a live folder batch
// (folder batches store the batch ID as the folder root).
func (r *universalDocRepository) IsKnowledgeReferencedByBatch(
	ctx context.Context, tenantID uint64, knowledgeID, folderRoot string,
) (bool, error) {
	var count int64
	if err := r.db.WithContext(ctx).Model(&types.UniversalDocBatchItem{}).
		Where("tenant_id = ? AND knowledge_id = ?", tenantID, knowledgeID).
		Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	if folderRoot == "" {
		return false, nil
	}
	if err := r.db.WithContext(ctx).Model(&types.UniversalDocBatch{}).
		Where("tenant_id = ? AND id = ?", tenantID, folderRoot).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ListBatchesByKnowledge returns the batches a knowledge row belongs to. File
// batches hold membership explicitly (batch_items); folder batches are implicit
// and membership is defined by the batch ID being the FIRST path segment of the
// row's FolderPath ("<branchID>/..."), i.e. the folder root. folderRoot is that
// root, split by the caller. Matching is exact — a root sharing only a prefix
// ("bdx") never matches another batch ("bd"). Because a folder batch is
// identified by its root, orphan rows left behind by a partially failed folder
// delete stay addressable by (and can be re-adopted into) a later folder upload
// with the same root — never widen this to a LIKE/prefix match or that
// invariant (and tenant isolation of stray rows) would break.
func (r *universalDocRepository) ListBatchesByKnowledge(
	ctx context.Context, tenantID uint64, knowledgeID, folderRoot string,
) ([]*types.UniversalDocBatch, error) {
	itemBatch := r.db.Model(&types.UniversalDocBatchItem{}).
		Select("batch_id").
		Where("tenant_id = ? AND knowledge_id = ?", tenantID, knowledgeID)
	query := r.db.WithContext(ctx).Model(&types.UniversalDocBatch{}).
		Where("tenant_id = ?", tenantID)
	if folderRoot == "" {
		query = query.Where("id IN (?)", itemBatch)
	} else {
		query = query.Where("(id IN (?) OR id = ?)", itemBatch, folderRoot)
	}
	var bs []*types.UniversalDocBatch
	if err := query.Find(&bs).Error; err != nil {
		return nil, err
	}
	return bs, nil
}

func (r *universalDocRepository) ListKnowledgeIDsByFolderPrefix(ctx context.Context, tenantID uint64, kbID string, folderPrefix string) ([]string, error) {
	if folderPrefix == "" {
		return nil, nil
	}
	var ids []string
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID)
	query = query.Where(
		"(folder_path = ? OR folder_path LIKE ? ESCAPE ?)",
		folderPrefix,
		escapeLikeKeyword(folderPrefix)+"/%",
		likeEscapeChar,
	)
	if err := query.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}
