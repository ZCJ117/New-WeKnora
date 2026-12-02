package service

import (
	"context"
	"fmt"
	"mime/multipart"
	"path"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

type universalDocService struct {
	repo             interfaces.UniversalDocRepository
	kbService        interfaces.KnowledgeBaseService
	knowledgeService interfaces.KnowledgeService
	modelService     interfaces.ModelService
	db               *gorm.DB
	ensureGroup      singleflight.Group
}

// NewUniversalDocService constructs the universal-document service.
func NewUniversalDocService(
	repo interfaces.UniversalDocRepository,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	modelService interfaces.ModelService,
	db *gorm.DB,
) interfaces.UniversalDocService {
	return &universalDocService{
		repo:             repo,
		kbService:        kbService,
		knowledgeService: knowledgeService,
		modelService:     modelService,
		db:               db,
	}
}

// ensureUniversalDocsKB returns the tenant's hidden universal-docs KB, creating
// it on first use. Singleflight serializes concurrent first-use calls so two
// uploads cannot both create the KB.
func (s *universalDocService) ensureUniversalDocsKB(ctx context.Context, tenantID uint64) (*types.KnowledgeBase, error) {
	if kb := s.findUniversalDocsKB(ctx, tenantID); kb != nil {
		return kb, nil
	}
	key := fmt.Sprintf("universal-kb-%d", tenantID)
	v, err, _ := s.ensureGroup.Do(key, func() (interface{}, error) {
		if kb := s.findUniversalDocsKB(ctx, tenantID); kb != nil {
			return kb, nil
		}
		embeddingModelID := s.resolveDefaultEmbeddingModelID(types.WithExecutionTenant(ctx, tenantID))
		kb, createErr := s.kbService.CreateKnowledgeBase(types.WithExecutionTenant(ctx, tenantID), &types.KnowledgeBase{
			TenantID:         tenantID,
			Name:             types.UniversalDocsKBName,
			Type:             types.KnowledgeBaseTypeDocument,
			IsTemporary:      true,
			Description:      "Auto-managed knowledge base for universal documents",
			EmbeddingModelID: embeddingModelID,
		})
		if createErr != nil {
			// Another replica may have won the unique-index race; adopt its row.
			if existing := s.findUniversalDocsKB(ctx, tenantID); existing != nil {
				return existing, nil
			}
			return nil, createErr
		}
		return kb, nil
	})
	if err != nil {
		return nil, err
	}
	return v.(*types.KnowledgeBase), nil
}

// resolveDefaultEmbeddingModelID resolves the workspace's default embedding
// model the same way evaluation.go does: workspace default (DefaultSettings is
// projected onto model flags by ListModels), then deployment default, then the
// first active embedding model. Empty means the tenant has no usable embedding
// model; the hidden KB is still created (uploads succeed) but its documents
// cannot be vectorized, matching any KB created without an embedding model.
func (s *universalDocService) resolveDefaultEmbeddingModelID(ctx context.Context) string {
	if s.modelService == nil {
		return ""
	}
	if _, ok := types.TenantIDFromContext(ctx); !ok {
		return "" // ListModels requires a tenant in ctx; uploads from such callers stay unchanged.
	}
	models, err := s.modelService.ListModels(ctx)
	if err != nil {
		logger.Warnf(ctx, "list models for universal docs KB: %v", err)
		return ""
	}
	if m := types.PickDefaultModel(models, types.ModelTypeEmbedding); m != nil {
		return m.ID
	}
	return ""
}

func (s *universalDocService) findUniversalDocsKB(ctx context.Context, tenantID uint64) *types.KnowledgeBase {
	// ListKnowledgeBasesByTenantID excludes temporary KBs, so query directly.
	var kb types.KnowledgeBase
	err := s.db.WithContext(ctx).
		Where("tenant_id = ? AND name = ? AND is_temporary = ?", tenantID, types.UniversalDocsKBName, true).
		First(&kb).Error
	if err != nil {
		return nil
	}
	return &kb
}

func (s *universalDocService) CreateFileBatch(ctx context.Context, tenantID uint64, creatorID string, file *multipart.FileHeader, customFileName string) (*types.UniversalDocBatch, error) {
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	k, err := s.knowledgeService.CreateKnowledgeFromFile(ctx, kb.ID, file, nil, nil, customFileName, nil, "web", nil)
	if err != nil {
		return nil, err
	}
	name := customFileName
	if name == "" {
		name = file.Filename
	}
	batch := &types.UniversalDocBatch{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		BatchKind:   types.UniversalDocBatchKindFile,
		DisplayName: path.Base(name),
		CreatorID:   creatorID,
	}
	if err := s.repo.CreateBatch(ctx, batch); err != nil {
		return nil, err
	}
	if err := s.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: batch.ID, KnowledgeID: k.ID, TenantID: tenantID},
	}); err != nil {
		return nil, err
	}
	return batch, nil
}

// sanitizeFolderRelativePath normalizes a client-supplied folder-relative path
// and rejects anything that could escape the batch root.
func sanitizeFolderRelativePath(rel string) (string, error) {
	rel = strings.ReplaceAll(rel, "\\", "/")
	rel = strings.TrimLeft(rel, "/")
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", apperrors.NewBadRequestError("invalid folder file path: " + rel)
	}
	return cleaned, nil
}

func (s *universalDocService) CreateFolderBatch(ctx context.Context, tenantID uint64, creatorID string, files []*multipart.FileHeader, relativePaths []string, folderName string) (*types.UniversalDocBatch, error) {
	if len(files) == 0 {
		return nil, apperrors.NewBadRequestError("no files in folder upload")
	}
	if len(files) != len(relativePaths) {
		return nil, apperrors.NewBadRequestError("files and relativePaths length mismatch")
	}
	rels := make([]string, len(relativePaths))
	for i, rel := range relativePaths {
		cleaned, err := sanitizeFolderRelativePath(rel)
		if err != nil {
			return nil, err
		}
		rels[i] = cleaned
	}
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	batchID := uuid.New().String()
	rootPath := batchID // unique per batch so same-named folders never collide

	createdIDs := make([]string, 0, len(files))
	for i, f := range files {
		rel := rels[i]
		customName := path.Join(rootPath, rel)
		k, err := s.knowledgeService.CreateKnowledgeFromFile(ctx, kb.ID, f, nil, nil, customName, nil, "web", nil)
		if err != nil {
			// Best-effort cleanup of already-created docs.
			for _, id := range createdIDs {
				_ = s.knowledgeService.DeleteKnowledge(ctx, id)
			}
			return nil, err
		}
		createdIDs = append(createdIDs, k.ID)
	}

	batch := &types.UniversalDocBatch{
		ID:          batchID,
		TenantID:    tenantID,
		BatchKind:   types.UniversalDocBatchKindFolder,
		DisplayName: folderName,
		FolderPath:  rootPath,
		CreatorID:   creatorID,
	}
	if err := s.repo.CreateBatch(ctx, batch); err != nil {
		return nil, err
	}
	return batch, nil
}

func (s *universalDocService) SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error {
	if _, err := s.repo.GetBatchByIDAndTenant(ctx, batchID, tenantID); err != nil {
		return apperrors.NewNotFoundError("universal document batch not found")
	}
	for _, kbID := range targetKBIDs {
		if kbID == "" {
			continue
		}
		// GetKnowledgeBaseByIDOnly is the tenant-agnostic service getter; the
		// tenant + temporary checks below provide the scoping the repository's
		// GetKnowledgeBaseByIDAndTenant would, without adding a new interface
		// method.
		kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
		if err != nil || kb == nil || kb.TenantID != tenantID || kb.IsTemporary {
			return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
		}
	}
	return s.repo.ReplaceBindings(ctx, tenantID, batchID, targetKBIDs)
}

func (s *universalDocService) DeleteBatch(ctx context.Context, tenantID uint64, batchID string) error {
	batch, err := s.repo.GetBatchByIDAndTenant(ctx, batchID, tenantID)
	if err != nil {
		return apperrors.NewNotFoundError("universal document batch not found")
	}
	kb, err := s.ensureUniversalDocsKB(ctx, tenantID)
	if err != nil {
		return err
	}
	var docIDs []string
	if batch.BatchKind == types.UniversalDocBatchKindFolder {
		docIDs, err = s.repo.ListKnowledgeIDsByFolderPrefix(ctx, tenantID, kb.ID, batch.FolderPath)
	} else {
		items, ierr := s.repo.ListBatchItems(ctx, batchID)
		if ierr != nil {
			return ierr
		}
		for _, it := range items {
			docIDs = append(docIDs, it.KnowledgeID)
		}
	}
	if err != nil {
		return err
	}
	for _, id := range docIDs {
		if err := s.knowledgeService.DeleteKnowledge(ctx, id); err != nil {
			logger.Warnf(ctx, "delete universal doc %s failed: %v", id, err)
		}
	}
	if err := s.repo.DeleteBatchItems(ctx, batchID); err != nil {
		return err
	}
	if err := s.repo.DeleteBindingsByBatch(ctx, batchID); err != nil {
		return err
	}
	return s.repo.DeleteBatch(ctx, batchID)
}

func (s *universalDocService) ListBatches(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatchView, error) {
	batches, err := s.repo.ListBatchesByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	kb := s.findUniversalDocsKB(ctx, tenantID)
	views := make([]*types.UniversalDocBatchView, 0, len(batches))
	for _, b := range batches {
		bindings, err := s.repo.ListBindingsByBatch(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		boundIDs := make([]string, 0, len(bindings))
		for _, bd := range bindings {
			boundIDs = append(boundIDs, bd.TargetKBID)
		}
		var docCount int
		if b.BatchKind == types.UniversalDocBatchKindFolder {
			if kb != nil {
				ids, err := s.repo.ListKnowledgeIDsByFolderPrefix(ctx, tenantID, kb.ID, b.FolderPath)
				if err != nil {
					return nil, err
				}
				docCount = len(ids)
			}
		} else {
			items, err := s.repo.ListBatchItems(ctx, b.ID)
			if err != nil {
				return nil, err
			}
			docCount = len(items)
		}
		views = append(views, &types.UniversalDocBatchView{
			ID:            b.ID,
			BatchKind:     b.BatchKind,
			DisplayName:   b.DisplayName,
			DocumentCount: docCount,
			BoundKBIDs:    boundIDs,
			CreatedAt:     b.CreatedAt,
		})
	}
	return views, nil
}

func (s *universalDocService) ResolveBoundKnowledgeIDs(ctx context.Context, tenantID uint64, targetKBIDs []string) (*types.UniversalDocResolve, error) {
	empty := &types.UniversalDocResolve{ByTargetKB: map[string][]string{}}
	if len(targetKBIDs) == 0 {
		return empty, nil
	}
	bindings, err := s.repo.ListBindingsByTargetKBs(ctx, tenantID, targetKBIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return empty, nil
	}
	kb := s.findUniversalDocsKB(ctx, tenantID)
	if kb == nil {
		// No universal KB means nothing was ever uploaded; nothing to resolve.
		return empty, nil
	}
	batchCache := make(map[string]*types.UniversalDocBatch)
	out := map[string][]string{}
	for _, bd := range bindings {
		batch := batchCache[bd.BatchID]
		if batch == nil {
			b, gerr := s.repo.GetBatchByIDAndTenant(ctx, bd.BatchID, tenantID)
			if gerr != nil {
				continue
			}
			batch = b
			batchCache[bd.BatchID] = b
		}
		var ids []string
		if batch.BatchKind == types.UniversalDocBatchKindFolder {
			ids, err = s.repo.ListKnowledgeIDsByFolderPrefix(ctx, tenantID, kb.ID, batch.FolderPath)
			if err != nil {
				return nil, err
			}
		} else {
			items, ierr := s.repo.ListBatchItems(ctx, bd.BatchID)
			if ierr != nil {
				return nil, ierr
			}
			for _, it := range items {
				ids = append(ids, it.KnowledgeID)
			}
		}
		if len(ids) > 0 {
			out[bd.TargetKBID] = append(out[bd.TargetKBID], ids...)
		}
	}
	for kbID, ids := range out {
		out[kbID] = uniqueNonEmptyStrings(ids)
	}
	return &types.UniversalDocResolve{UniversalKBID: kb.ID, ByTargetKB: out}, nil
}
