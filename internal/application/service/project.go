package service

import (
	"context"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type projectService struct {
	repo interfaces.ProjectRepository
	db   *gorm.DB
}

// NewProjectService constructs the project service.
func NewProjectService(repo interfaces.ProjectRepository, db *gorm.DB) interfaces.ProjectService {
	return &projectService{repo: repo, db: db}
}

func (s *projectService) CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("project name is required")
	}
	exists, err := s.repo.NameExists(ctx, tenantID, name, "")
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, apperrors.NewBadRequestError("a project with this name already exists")
	}
	p := &types.Project{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		Name:        name,
		Description: strings.TrimSpace(description),
		Color:       color,
		CreatedBy:   createdBy,
	}
	if err := s.repo.CreateProject(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *projectService) GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error) {
	p, err := s.repo.GetProjectByIDAndTenant(ctx, id, tenantID)
	if err != nil {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	return p, nil
}

func (s *projectService) ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error) {
	return s.repo.ListProjectsByTenant(ctx, tenantID)
}

func (s *projectService) UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error) {
	p, err := s.repo.GetProjectByIDAndTenant(ctx, id, tenantID)
	if err != nil {
		return nil, apperrors.NewNotFoundError("project not found")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, apperrors.NewBadRequestError("project name is required")
	}
	exists, err := s.repo.NameExists(ctx, tenantID, name, id)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, apperrors.NewBadRequestError("a project with this name already exists")
	}
	p.Name = name
	p.Description = strings.TrimSpace(description)
	p.Color = color
	if err := s.repo.UpdateProject(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *projectService) DeleteProject(ctx context.Context, id string, tenantID uint64) error {
	if _, err := s.repo.GetProjectByIDAndTenant(ctx, id, tenantID); err != nil {
		return apperrors.NewNotFoundError("project not found")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// KBs fall back to universal (project_id=NULL) rather than being deleted.
		if err := tx.Exec("UPDATE knowledge_bases SET project_id = NULL WHERE project_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Where("id = ?", id).Delete(&types.Project{}).Error
	})
}
