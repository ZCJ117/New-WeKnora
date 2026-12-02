package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
)

var ErrProjectNotFound = errors.New("project not found")

type projectRepository struct {
	db *gorm.DB
}

// NewProjectRepository creates a project repository.
func NewProjectRepository(db *gorm.DB) interfaces.ProjectRepository {
	return &projectRepository{db: db}
}

func (r *projectRepository) CreateProject(ctx context.Context, p *types.Project) error {
	return r.db.WithContext(ctx).Create(p).Error
}

func (r *projectRepository) GetProjectByID(ctx context.Context, id string) (*types.Project, error) {
	var p types.Project
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *projectRepository) GetProjectByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.Project, error) {
	var p types.Project
	if err := r.db.WithContext(ctx).Where("id = ? AND tenant_id = ?", id, tenantID).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProjectNotFound
		}
		return nil, err
	}
	return &p, nil
}

func (r *projectRepository) ListProjectsByTenant(ctx context.Context, tenantID uint64) ([]*types.Project, error) {
	var ps []*types.Project
	if err := r.db.WithContext(ctx).Where("tenant_id = ?", tenantID).
		Order("created_at DESC").Find(&ps).Error; err != nil {
		return nil, err
	}
	return ps, nil
}

func (r *projectRepository) UpdateProject(ctx context.Context, p *types.Project) error {
	return r.db.WithContext(ctx).Save(p).Error
}

func (r *projectRepository) DeleteProject(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&types.Project{}).Error
}

func (r *projectRepository) NameExists(ctx context.Context, tenantID uint64, name, excludeID string) (bool, error) {
	q := r.db.WithContext(ctx).Model(&types.Project{}).Where("tenant_id = ? AND name = ?", tenantID, name)
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}
