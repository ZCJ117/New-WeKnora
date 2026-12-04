package service

import (
	"context"
	stderrors "errors"
	"fmt"
	"mime/multipart"
	"path"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/application/access"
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
	kbShareService   interfaces.KBShareService
	db               *gorm.DB
	ensureGroup      singleflight.Group
}

// NewUniversalDocService constructs the universal-document service.
func NewUniversalDocService(
	repo interfaces.UniversalDocRepository,
	kbService interfaces.KnowledgeBaseService,
	knowledgeService interfaces.KnowledgeService,
	modelService interfaces.ModelService,
	kbShareService interfaces.KBShareService,
	db *gorm.DB,
) interfaces.UniversalDocService {
	return &universalDocService{
		repo:             repo,
		kbService:        kbService,
		knowledgeService: knowledgeService,
		modelService:     modelService,
		kbShareService:   kbShareService,
		db:               db,
	}
}

// ensureUniversalDocsKB returns the tenant's hidden universal-docs KB, creating
// it on first use. Singleflight serializes concurrent first-use calls so two
// uploads cannot both create the KB.
func (s *universalDocService) ensureUniversalDocsKB(ctx context.Context, tenantID uint64) (*types.KnowledgeBase, error) {
	if kb := s.findUniversalDocsKB(ctx, tenantID); kb != nil {
		return s.ensureUniversalDocsSummaryModel(ctx, tenantID, kb), nil
	}
	key := fmt.Sprintf("universal-kb-%d", tenantID)
	v, err, _ := s.ensureGroup.Do(key, func() (interface{}, error) {
		if kb := s.findUniversalDocsKB(ctx, tenantID); kb != nil {
			return s.ensureUniversalDocsSummaryModel(ctx, tenantID, kb), nil
		}
		embeddingModelID := s.resolveDefaultEmbeddingModelID(types.WithExecutionTenant(ctx, tenantID))
		summaryModelID := s.resolveDefaultSummaryModelID(types.WithExecutionTenant(ctx, tenantID))
		kb, createErr := s.kbService.CreateKnowledgeBase(types.WithExecutionTenant(ctx, tenantID), &types.KnowledgeBase{
			TenantID:         tenantID,
			Name:             types.UniversalDocsKBName,
			Type:             types.KnowledgeBaseTypeDocument,
			IsTemporary:      true,
			Description:      "Auto-managed knowledge base for universal documents",
			EmbeddingModelID: embeddingModelID,
			SummaryModelID:   summaryModelID,
		})
		if createErr != nil {
			// Another replica may have won the unique-index race; adopt its row.
			if existing := s.findUniversalDocsKB(ctx, tenantID); existing != nil {
				return s.ensureUniversalDocsSummaryModel(ctx, tenantID, existing), nil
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

// resolveDefaultSummaryModelID resolves the workspace's default dialogue model
// for generated document summaries. Universal documents are shared reference
// material with no KB-specific model settings of their own, so their summaries
// inherit the same chat model the workspace uses for conversations.
func (s *universalDocService) resolveDefaultSummaryModelID(ctx context.Context) string {
	if s.modelService == nil {
		return ""
	}
	if _, ok := types.TenantIDFromContext(ctx); !ok {
		return ""
	}
	models, err := s.modelService.ListModels(ctx)
	if err != nil {
		logger.Warnf(ctx, "list models for universal docs KB summary: %v", err)
		return ""
	}
	if m := types.PickDefaultModel(models, types.ModelTypeKnowledgeQA); m != nil {
		return m.ID
	}
	return ""
}

// ensureUniversalDocsSummaryModel backfills the summary model on a hidden KB
// created before universal documents inherited the workspace dialogue model.
// The KB is auto-managed and never user-editable, so repairing the column in
// place is safe; without it, "regenerate summary" fails with
// "summary model is not configured".
func (s *universalDocService) ensureUniversalDocsSummaryModel(
	ctx context.Context, tenantID uint64, kb *types.KnowledgeBase,
) *types.KnowledgeBase {
	if kb == nil || strings.TrimSpace(kb.SummaryModelID) != "" {
		return kb
	}
	modelID := s.resolveDefaultSummaryModelID(types.WithExecutionTenant(ctx, tenantID))
	if modelID == "" {
		return kb
	}
	if err := s.db.WithContext(ctx).Model(&types.KnowledgeBase{}).
		Where("id = ?", kb.ID).
		Update("summary_model_id", modelID).Error; err != nil {
		logger.Warnf(ctx, "assign summary model to universal docs KB: %v", err)
		return kb
	}
	kb.SummaryModelID = modelID
	return kb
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
	name := customFileName
	if name == "" {
		name = file.Filename
	}
	k, err := s.knowledgeService.CreateKnowledgeFromFile(ctx, kb.ID, file, nil, nil, customFileName, nil, "web", nil)
	adopted := false
	if err != nil {
		// Re-uploading identical bytes normally means "already uploaded" and the
		// duplicate error is returned as-is (the handler maps it to 409 like the
		// 本空间 upload path). The exception is an orphaned row — one whose batch
		// never landed because an earlier request was interrupted — which would
		// otherwise stay unreachable and make this upload unretryable. Adopting
		// it into the new batch heals that state.
		dup, ok := asDuplicateKnowledgeError(err)
		if !ok || dup.Knowledge == nil {
			return nil, err
		}
		claimable, aerr := s.adoptOrphanKnowledge(ctx, tenantID, kb.ID, dup.Knowledge, "")
		if aerr != nil {
			return nil, aerr
		}
		if !claimable {
			return nil, err
		}
		k = dup.Knowledge
		adopted = true
	}
	batch := &types.UniversalDocBatch{
		ID:          uuid.New().String(),
		TenantID:    tenantID,
		BatchKind:   types.UniversalDocBatchKindFile,
		DisplayName: path.Base(name),
		CreatorID:   creatorID,
	}
	if err := s.repo.CreateBatch(ctx, batch); err != nil {
		if !adopted {
			s.deleteKnowledgeBestEffort(ctx, k.ID)
		}
		return nil, fmt.Errorf("create universal doc batch: %w", err)
	}
	if err := s.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: batch.ID, KnowledgeID: k.ID, TenantID: tenantID},
	}); err != nil {
		_ = s.repo.DeleteBatch(ctx, batch.ID)
		if !adopted {
			s.deleteKnowledgeBestEffort(ctx, k.ID)
		}
		return nil, fmt.Errorf("create universal doc batch item: %w", err)
	}
	return batch, nil
}

// asDuplicateKnowledgeError normalizes the duplicate signal raised by
// CreateKnowledgeFromFile. The error is a concrete *types.DuplicateKnowledgeError
// today; errors.As keeps this working if it ever gains a wrapper.
func asDuplicateKnowledgeError(err error) (*types.DuplicateKnowledgeError, bool) {
	var dup *types.DuplicateKnowledgeError
	if stderrors.As(err, &dup) {
		return dup, true
	}
	return nil, false
}

// adoptOrphanKnowledge claims a knowledge row that no batch references yet by
// moving it under the caller's new batch root (folder uploads) so the folder
// view — which lists documents by path prefix — picks it up. newFolderPath is
// empty for file batches, whose membership is explicit.
//
// Returns false when the row already belongs to a live batch: two batches must
// never share a knowledge row, or deleting one would silently empty the other.
func (s *universalDocService) adoptOrphanKnowledge(
	ctx context.Context, tenantID uint64, kbID string, existing *types.Knowledge, newFolderPath string,
) (bool, error) {
	if existing == nil || existing.TenantID != tenantID || existing.KnowledgeBaseID != kbID {
		return false, nil
	}
	folderRoot := ""
	if existing.FolderPath != "" {
		folderRoot = strings.SplitN(existing.FolderPath, "/", 2)[0]
	}
	referenced, err := s.repo.IsKnowledgeReferencedByBatch(ctx, tenantID, existing.ID, folderRoot)
	if err != nil || referenced {
		return false, err
	}
	updates := map[string]interface{}{}
	if existing.FolderPath != newFolderPath {
		updates["folder_path"] = newFolderPath
	}
	// Adopting an interrupted upload makes the retrying user the uploader, so
	// the batch and its files agree on who uploaded them.
	if uploaderID := uploaderIDFromContext(ctx); uploaderID != "" && existing.UploaderID != uploaderID {
		updates["uploader_id"] = uploaderID
	}
	if len(updates) > 0 {
		if err := s.db.WithContext(ctx).Model(&types.Knowledge{}).
			Where("id = ?", existing.ID).
			Updates(updates).Error; err != nil {
			return false, fmt.Errorf("claim universal doc %s: %w", existing.ID, err)
		}
		if v, ok := updates["folder_path"].(string); ok {
			existing.FolderPath = v
		}
		if v, ok := updates["uploader_id"].(string); ok {
			existing.UploaderID = v
		}
	}
	return true, nil
}

// deleteKnowledgeBestEffort removes a knowledge row created by a failed batch
// attempt. Cleanup runs on a context detached from the request so a canceled
// or timed-out upload still leaves no unreachable rows behind.
func (s *universalDocService) deleteKnowledgeBestEffort(ctx context.Context, id string) {
	if err := s.knowledgeService.DeleteKnowledge(context.WithoutCancel(ctx), id); err != nil {
		logger.Warnf(ctx, "cleanup universal doc %s failed: %v", id, err)
	}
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

	// Mirror the 本空间 folder upload's per-file tolerance: one file that is
	// already present must not abort the whole folder. Duplicates that no batch
	// references yet (leftovers of an interrupted request) are instead adopted
	// under this batch's root; duplicates of live entries are skipped and
	// reported through SkippedDuplicates.
	createdIDs := make([]string, 0, len(files))
	claimed := make(map[string]bool, len(files))
	skippedDuplicates := 0
	var firstDuplicate *types.DuplicateKnowledgeError
	for i, f := range files {
		rel := rels[i]
		customName := path.Join(rootPath, rel)
		k, err := s.knowledgeService.CreateKnowledgeFromFile(ctx, kb.ID, f, nil, nil, customName, nil, "web", nil)
		if err != nil {
			dup, ok := asDuplicateKnowledgeError(err)
			if !ok {
				for _, id := range createdIDs {
					s.deleteKnowledgeBestEffort(ctx, id)
				}
				return nil, err
			}
			if firstDuplicate == nil {
				firstDuplicate = dup
			}
			if dup.Knowledge == nil || claimed[dup.Knowledge.ID] {
				skippedDuplicates++
				continue
			}
			destDir := rootPath
			if dir := path.Dir(rel); dir != "." && dir != "" {
				destDir = path.Join(rootPath, dir)
			}
			adopted, aerr := s.adoptOrphanKnowledge(ctx, tenantID, kb.ID, dup.Knowledge, destDir)
			if aerr != nil {
				for _, id := range createdIDs {
					s.deleteKnowledgeBestEffort(ctx, id)
				}
				return nil, aerr
			}
			if !adopted {
				skippedDuplicates++
				continue
			}
			claimed[dup.Knowledge.ID] = true
			continue
		}
		createdIDs = append(createdIDs, k.ID)
		claimed[k.ID] = true
	}

	if len(claimed) == 0 {
		// Nothing new landed: every file was a duplicate of a live universal
		// entry. Surface the duplicate like a single-file upload so the UI can
		// explain it; re-uploading a deleted batch never lands here because
		// deleting a batch deletes its documents.
		if firstDuplicate != nil {
			return nil, firstDuplicate
		}
		return nil, apperrors.NewBadRequestError("no files could be uploaded")
	}

	batch := &types.UniversalDocBatch{
		ID:                batchID,
		TenantID:          tenantID,
		BatchKind:         types.UniversalDocBatchKindFolder,
		DisplayName:       folderName,
		FolderPath:        rootPath,
		CreatorID:         creatorID,
		SkippedDuplicates: skippedDuplicates,
	}
	if err := s.repo.CreateBatch(ctx, batch); err != nil {
		// Without this cleanup the created documents would stay in the hidden
		// KB with no batch referencing them, invisible to every subsequent
		// retry (which then only sees them as duplicates) — the exact state
		// this feature must never leave behind again.
		for _, id := range createdIDs {
			s.deleteKnowledgeBestEffort(ctx, id)
		}
		logger.Errorf(ctx, "create universal folder batch failed: %v (cleaned %d docs)", err, len(createdIDs))
		return nil, fmt.Errorf("create universal doc batch: %w", err)
	}
	return batch, nil
}

func (s *universalDocService) SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error {
	if _, err := s.repo.GetBatchByIDAndTenant(ctx, batchID, tenantID); err != nil {
		return apperrors.NewNotFoundError("universal document batch not found")
	}
	caller := types.CallerFromContext(ctx).Normalize()
	if caller.TenantID == 0 {
		caller.TenantID = tenantID
	}
	for _, kbID := range targetKBIDs {
		if kbID == "" {
			continue
		}
		// GetKnowledgeBaseByIDOnly is the tenant-agnostic service getter; the
		// temporary check and tenant/share checks below provide the scoping the
		// repository's GetKnowledgeBaseByIDAndTenant would, without adding a new
		// interface method.
		kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
		if err != nil || kb == nil || kb.IsTemporary {
			return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
		}
		if kb.TenantID == tenantID {
			continue
		}
		// Cross-tenant targets are allowed only when the owner itself can edit
		// the KB through an organization share; binding is the publication act.
		permission := types.OrgMemberRole("")
		if s.kbShareService != nil && caller.TenantID == tenantID {
			permission, _, err = s.kbShareService.CheckTenantKBPermission(
				ctx, kbID, caller.TenantID, caller.Role,
			)
			if err != nil {
				return apperrors.NewBadRequestError("target knowledge base not found or invalid: " + kbID)
			}
		}
		if !permission.HasPermission(types.OrgRoleEditor) {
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

func (s *universalDocService) ListBatches(
	ctx context.Context, caller types.Caller,
) ([]*types.UniversalDocBatchView, error) {
	caller = caller.Normalize()
	if caller.TenantID == 0 {
		return []*types.UniversalDocBatchView{}, nil
	}
	batches, err := s.repo.ListBatchesByTenant(ctx, caller.TenantID)
	if err != nil {
		return nil, err
	}
	// Repair the hidden KB's summary model on every panel load so documents
	// uploaded by an older build can regenerate their summaries too.
	hiddenKB := s.ensureUniversalDocsSummaryModel(
		ctx, caller.TenantID, s.findUniversalDocsKB(ctx, caller.TenantID),
	)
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
		view, err := s.buildBatchView(ctx, b, boundIDs, hiddenKB)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	accessible, err := s.accessibleKBIDs(ctx, caller)
	if err != nil {
		return nil, err
	}
	if len(accessible) > 0 {
		shared, err := s.listSharedBatchViews(ctx, caller, accessible)
		if err != nil {
			return nil, err
		}
		views = append(views, shared...)
	}
	return views, nil
}

// buildBatchView projects one batch for the panel. Folder membership is
// resolved by prefix; file batches also expose their document IDs so the UI
// can stream the original file without another round trip.
func (s *universalDocService) buildBatchView(
	ctx context.Context, b *types.UniversalDocBatch, boundKBIDs []string,
	hiddenKB *types.KnowledgeBase,
) (*types.UniversalDocBatchView, error) {
	var docIDs []string
	if b.BatchKind == types.UniversalDocBatchKindFolder {
		if hiddenKB != nil {
			ids, err := s.repo.ListKnowledgeIDsByFolderPrefix(
				ctx, b.TenantID, hiddenKB.ID, b.FolderPath,
			)
			if err != nil {
				return nil, err
			}
			docIDs = ids
		}
	} else {
		items, err := s.repo.ListBatchItems(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		docIDs = make([]string, 0, len(items))
		for _, it := range items {
			docIDs = append(docIDs, it.KnowledgeID)
		}
	}
	if boundKBIDs == nil {
		boundKBIDs = []string{}
	}
	view := &types.UniversalDocBatchView{
		ID:            b.ID,
		BatchKind:     b.BatchKind,
		DisplayName:   b.DisplayName,
		DocumentCount: len(docIDs),
		BoundKBIDs:    boundKBIDs,
		CreatedAt:     b.CreatedAt,
		CreatorID:     b.CreatorID,
		OwnerTenantID: b.TenantID,
	}
	if b.BatchKind == types.UniversalDocBatchKindFile {
		view.DocumentIDs = docIDs
	}
	return view, nil
}

// accessibleKBIDs is the caller's view of knowledge it may read: own
// non-temporary KBs plus organization-shared KBs with an effective role.
func (s *universalDocService) accessibleKBIDs(
	ctx context.Context, caller types.Caller,
) ([]string, error) {
	seen := map[string]bool{}
	ids := make([]string, 0)
	own, err := s.kbService.ListKnowledgeBasesByTenantID(ctx, caller.TenantID)
	if err != nil {
		return nil, err
	}
	for _, kb := range own {
		if kb == nil || kb.ID == "" || kb.IsTemporary || seen[kb.ID] {
			continue
		}
		seen[kb.ID] = true
		ids = append(ids, kb.ID)
	}
	if s.kbShareService == nil {
		return ids, nil
	}
	shared, err := s.kbShareService.ListSharedKnowledgeBases(ctx, caller.TenantID, caller.Role)
	if err != nil {
		return nil, err
	}
	for _, info := range shared {
		if info == nil || info.KnowledgeBase == nil {
			continue
		}
		kbID := info.KnowledgeBase.ID
		if kbID == "" || seen[kbID] || !info.Permission.IsValid() {
			continue
		}
		seen[kbID] = true
		ids = append(ids, kbID)
	}
	return ids, nil
}

// listSharedBatchViews lists batches owned by other workspaces that are
// published (bound) to any KB in the caller's accessible set. Only the
// accessible subset of each batch's bindings is exposed.
func (s *universalDocService) listSharedBatchViews(
	ctx context.Context, caller types.Caller, accessible []string,
) ([]*types.UniversalDocBatchView, error) {
	accessibleSet := make(map[string]bool, len(accessible))
	for _, id := range accessible {
		accessibleSet[id] = true
	}
	bindings, err := s.repo.ListBindingsByTargetKBsAllTenants(ctx, accessible)
	if err != nil {
		return nil, err
	}
	handled := map[string]bool{}
	hiddenCache := map[uint64]*types.KnowledgeBase{}
	views := make([]*types.UniversalDocBatchView, 0)
	for _, binding := range bindings {
		if binding == nil || binding.TenantID == caller.TenantID || handled[binding.BatchID] {
			continue
		}
		handled[binding.BatchID] = true
		batch, err := s.repo.GetBatchByID(ctx, binding.BatchID)
		if err != nil || batch.TenantID != binding.TenantID {
			continue
		}
		hiddenKB, cached := hiddenCache[batch.TenantID]
		if !cached {
			hiddenKB = s.findUniversalDocsKB(ctx, batch.TenantID)
			hiddenCache[batch.TenantID] = hiddenKB
		}
		batchBindings, err := s.repo.ListBindingsByBatch(ctx, batch.ID)
		if err != nil {
			return nil, err
		}
		boundIDs := make([]string, 0, len(batchBindings))
		for _, bd := range batchBindings {
			if accessibleSet[bd.TargetKBID] {
				boundIDs = append(boundIDs, bd.TargetKBID)
			}
		}
		view, err := s.buildBatchView(ctx, batch, boundIDs, hiddenKB)
		if err != nil {
			return nil, err
		}
		view.FromShared = true
		views = append(views, view)
	}
	sort.SliceStable(views, func(i, j int) bool {
		return views[i].CreatedAt.After(views[j].CreatedAt)
	})
	return views, nil
}

// effectiveReadPermission resolves the caller's read role on one KB. Missing
// KBs and shares resolve to no permission rather than an error so one stale
// binding never hides an otherwise visible batch.
func (s *universalDocService) effectiveReadPermission(
	ctx context.Context, caller types.Caller, kbID string,
) (types.OrgMemberRole, error) {
	if kbID == "" || caller.TenantID == 0 {
		return "", nil
	}
	kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil || kb == nil {
		return "", nil
	}
	if kb.TenantID == caller.TenantID {
		if kb.IsTemporary {
			return "", nil
		}
		return types.OrgRoleAdmin, nil
	}
	if s.kbShareService == nil {
		return "", nil
	}
	permission, shared, err := s.kbShareService.CheckTenantKBPermission(
		ctx, kbID, caller.TenantID, caller.Role,
	)
	if err != nil {
		return "", err
	}
	if !shared || !permission.IsValid() {
		return "", nil
	}
	return permission, nil
}

// visibleBatchPermission returns the best effective permission across the
// batch's bound target KBs.
func (s *universalDocService) visibleBatchPermission(
	ctx context.Context, caller types.Caller, batchID string,
) (types.OrgMemberRole, error) {
	bindings, err := s.repo.ListBindingsByBatch(ctx, batchID)
	if err != nil {
		return "", err
	}
	best := types.OrgMemberRole("")
	for _, binding := range bindings {
		permission, err := s.effectiveReadPermission(ctx, caller, binding.TargetKBID)
		if err != nil {
			return "", err
		}
		if permission.IsValid() && (!best.IsValid() || permission.HasPermission(best)) {
			best = permission
		}
	}
	return best, nil
}

// GetVisibleBatch returns a batch the caller may read. Own batches grant
// admin; foreign batches grant the best effective permission on their bound
// target KBs. Foreign batches with no such binding are reported as not found
// so their existence does not leak.
func (s *universalDocService) GetVisibleBatch(
	ctx context.Context, caller types.Caller, batchID string,
) (*types.UniversalDocBatch, types.OrgMemberRole, error) {
	caller = caller.Normalize()
	batch, err := s.repo.GetBatchByID(ctx, batchID)
	if err != nil || batch == nil {
		return nil, "", apperrors.NewNotFoundError("universal document batch not found")
	}
	if caller.TenantID != 0 && batch.TenantID == caller.TenantID {
		return batch, types.OrgRoleAdmin, nil
	}
	permission, err := s.visibleBatchPermission(ctx, caller, batchID)
	if err != nil {
		return nil, "", err
	}
	if !permission.IsValid() {
		return nil, "", apperrors.NewNotFoundError("universal document batch not found")
	}
	return batch, permission, nil
}

// ListBatchDocuments returns the documents inside one visible batch for the
// preview surface. The rows are plain knowledge records of the hidden
// universal KB, so the UI can open them through the same knowledge
// detail/chunk endpoints the 本空间 list uses.
func (s *universalDocService) ListBatchDocuments(
	ctx context.Context, caller types.Caller, batchID string,
) ([]*types.UniversalDocDocumentView, error) {
	batch, _, err := s.GetVisibleBatch(ctx, caller, batchID)
	if err != nil {
		return nil, err
	}
	return s.listBatchDocuments(ctx, batch)
}

// listBatchDocuments renders one already-authorized batch. All lookups run in
// the batch owner's tenant; the caller's tenant is never substituted.
func (s *universalDocService) listBatchDocuments(
	ctx context.Context, batch *types.UniversalDocBatch,
) ([]*types.UniversalDocDocumentView, error) {
	kb := s.ensureUniversalDocsSummaryModel(
		ctx, batch.TenantID, s.findUniversalDocsKB(ctx, batch.TenantID),
	)
	if kb == nil {
		return []*types.UniversalDocDocumentView{}, nil
	}
	var docIDs []string
	var err error
	if batch.BatchKind == types.UniversalDocBatchKindFolder {
		docIDs, err = s.repo.ListKnowledgeIDsByFolderPrefix(
			ctx, batch.TenantID, kb.ID, batch.FolderPath,
		)
		if err != nil {
			return nil, err
		}
	} else {
		items, ierr := s.repo.ListBatchItems(ctx, batch.ID)
		if ierr != nil {
			return nil, ierr
		}
		for _, it := range items {
			docIDs = append(docIDs, it.KnowledgeID)
		}
	}
	docIDs = uniqueNonEmptyStrings(docIDs)
	if len(docIDs) == 0 {
		return []*types.UniversalDocDocumentView{}, nil
	}
	docs, err := s.knowledgeService.GetKnowledgeBatch(ctx, batch.TenantID, docIDs)
	if err != nil {
		return nil, err
	}
	views := make([]*types.UniversalDocDocumentView, 0, len(docs))
	for _, k := range docs {
		if k == nil || k.KnowledgeBaseID != kb.ID {
			continue
		}
		relativePath := k.FileName
		if batch.BatchKind == types.UniversalDocBatchKindFolder {
			rel := strings.TrimPrefix(strings.TrimPrefix(k.FolderPath, batch.FolderPath), "/")
			if rel != "" {
				relativePath = path.Join(rel, k.FileName)
			}
		}
		// Documents uploaded before per-file attribution existed have no
		// uploader_id. A batch is produced by one upload operation, so its
		// creator is the uploader of every file in it; without this fallback
		// legacy universal files would show no uploader at all.
		uploaderID := k.UploaderID
		if uploaderID == "" {
			uploaderID = batch.CreatorID
		}
		views = append(views, &types.UniversalDocDocumentView{
			ID:              k.ID,
			KnowledgeBaseID: k.KnowledgeBaseID,
			Title:           k.Title,
			FileName:        k.FileName,
			FileType:        k.FileType,
			FileSize:        k.FileSize,
			ParseStatus:     k.ParseStatus,
			EnableStatus:    k.EnableStatus,
			RelativePath:    relativePath,
			UploaderID:      uploaderID,
			CreatedAt:       k.CreatedAt,
			UpdatedAt:       k.UpdatedAt,
		})
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].RelativePath != views[j].RelativePath {
			return views[i].RelativePath < views[j].RelativePath
		}
		return views[i].ID < views[j].ID
	})
	return views, nil
}

// ResolveKnowledgeAccess is the middleware/lookup fallback for documents in a
// hidden universal KB. It returns the effective (batch owner) tenant and the
// caller's highest permission on a bound target KB.
func (s *universalDocService) ResolveKnowledgeAccess(
	ctx context.Context, caller types.Caller, knowledge *types.Knowledge,
	kb *types.KnowledgeBase, required types.OrgMemberRole,
) (uint64, types.OrgMemberRole, error) {
	grant, err := access.ResolveUniversalKnowledge(
		ctx, access.KBRequest{Caller: caller}, knowledge, kb, required,
		s.repo, s.kbService, s.kbShareService,
	)
	if err != nil {
		return 0, "", err
	}
	return grant.EffectiveTenantID, grant.Permission, nil
}


// ResolveBoundKnowledgeIDs groups bound universal documents by their source
// tenant. Each tenant's vectors live in that tenant's hidden KB, so callers
// must emit one search target per tenant instead of one merged target.
func (s *universalDocService) ResolveBoundKnowledgeIDs(
	ctx context.Context, targetKBIDs []string,
) (*types.UniversalDocResolve, error) {
	out := &types.UniversalDocResolve{ByTenant: map[uint64]*types.UniversalDocTenantResolve{}}
	if len(targetKBIDs) == 0 {
		return out, nil
	}
	bindings, err := s.repo.ListBindingsByTargetKBsAllTenants(ctx, targetKBIDs)
	if err != nil {
		return nil, err
	}
	if len(bindings) == 0 {
		return out, nil
	}

	type batchRef struct {
		tenantID    uint64
		targetKBIDs []string
	}
	byBatch := map[string]*batchRef{}
	order := make([]string, 0, len(bindings))
	for _, bd := range bindings {
		ref := byBatch[bd.BatchID]
		if ref == nil {
			ref = &batchRef{tenantID: bd.TenantID}
			byBatch[bd.BatchID] = ref
			order = append(order, bd.BatchID)
		}
		ref.targetKBIDs = append(ref.targetKBIDs, bd.TargetKBID)
	}

	hiddenCache := map[uint64]*types.KnowledgeBase{}
	for _, batchID := range order {
		ref := byBatch[batchID]
		hiddenKB, cached := hiddenCache[ref.tenantID]
		if !cached {
			hiddenKB = s.findUniversalDocsKB(ctx, ref.tenantID)
			hiddenCache[ref.tenantID] = hiddenKB
		}
		if hiddenKB == nil {
			continue
		}
		batch, err := s.repo.GetBatchByID(ctx, batchID)
		if err != nil || batch.TenantID != ref.tenantID {
			continue
		}
		docIDs, err := s.resolveBatchDocIDs(ctx, batch, hiddenKB.ID)
		if err != nil {
			return nil, err
		}
		if len(docIDs) == 0 {
			continue
		}
		resolved := out.ByTenant[ref.tenantID]
		if resolved == nil {
			resolved = &types.UniversalDocTenantResolve{
				UniversalKBID: hiddenKB.ID,
				ByTargetKB:    map[string][]string{},
			}
			out.ByTenant[ref.tenantID] = resolved
		}
		for _, targetKBID := range ref.targetKBIDs {
			resolved.ByTargetKB[targetKBID] = append(resolved.ByTargetKB[targetKBID], docIDs...)
		}
	}
	for _, resolved := range out.ByTenant {
		for kbID, ids := range resolved.ByTargetKB {
			resolved.ByTargetKB[kbID] = uniqueNonEmptyStrings(ids)
		}
	}
	return out, nil
}

// resolveBatchDocIDs returns the documents a batch currently contains: file
// batches use their explicit items, folder batches match the folder prefix.
func (s *universalDocService) resolveBatchDocIDs(
	ctx context.Context, batch *types.UniversalDocBatch, universalKBID string,
) ([]string, error) {
	if batch.BatchKind == types.UniversalDocBatchKindFolder {
		return s.repo.ListKnowledgeIDsByFolderPrefix(ctx, batch.TenantID, universalKBID, batch.FolderPath)
	}
	items, err := s.repo.ListBatchItems(ctx, batch.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.KnowledgeID)
	}
	return ids, nil
}
