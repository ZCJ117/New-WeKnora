package interfaces

import (
	"context"
	"mime/multipart"

	"github.com/Tencent/WeKnora/internal/types"
)

// UniversalDocRepository persists universal-document batches, their file
// members, and their bindings to target knowledge bases.
type UniversalDocRepository interface {
	CreateBatch(ctx context.Context, batch *types.UniversalDocBatch) error
	GetBatchByID(ctx context.Context, id string) (*types.UniversalDocBatch, error)
	GetBatchByIDAndTenant(ctx context.Context, id string, tenantID uint64) (*types.UniversalDocBatch, error)
	ListBatchesByTenant(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatch, error)
	DeleteBatch(ctx context.Context, id string) error

	CreateBatchItems(ctx context.Context, items []*types.UniversalDocBatchItem) error
	ListBatchItems(ctx context.Context, batchID string) ([]*types.UniversalDocBatchItem, error)
	DeleteBatchItems(ctx context.Context, batchID string) error

	// ReplaceBindings deletes the batch's current bindings and inserts the new
	// set atomically.
	ReplaceBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error
	ListBindingsByBatch(ctx context.Context, batchID string) ([]*types.UniversalDocBinding, error)
	// ListBindingsByTargetKBsAllTenants returns bindings to the given target KBs
	// across every source tenant. Callers must pass only KBs the caller can
	// already access; the lookup itself applies no tenant filter.
	ListBindingsByTargetKBsAllTenants(ctx context.Context, targetKBIDs []string) ([]*types.UniversalDocBinding, error)
	DeleteBindingsByBatch(ctx context.Context, batchID string) error

	// ListKnowledgeIDsByFolderPrefix returns the IDs of documents in kbID whose
	// folder_path equals folderPrefix or lives under it. An empty folderPrefix
	// never matches (there is no whole-KB fallback).
	ListKnowledgeIDsByFolderPrefix(ctx context.Context, tenantID uint64, kbID string, folderPrefix string) ([]string, error)

	// IsKnowledgeReferencedByBatch reports whether a knowledge row already
	// belongs to a universal-doc batch — explicitly (file batch item) or by
	// folder prefix (folder batch). Rows with no reference are orphans left
	// behind by an interrupted upload and may be adopted by a retry.
	IsKnowledgeReferencedByBatch(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) (bool, error)

	// ListBatchesByKnowledge returns the batches that contain a document: file
	// batches through their item rows, folder batches when the document's
	// folder root equals the batch ID.
	ListBatchesByKnowledge(ctx context.Context, tenantID uint64, knowledgeID, folderRoot string) ([]*types.UniversalDocBatch, error)
}

// UniversalDocService manages universal-document batches and their bindings.
type UniversalDocService interface {
	ListBatches(ctx context.Context, tenantID uint64) ([]*types.UniversalDocBatchView, error)
	CreateFileBatch(ctx context.Context, tenantID uint64, creatorID string, file *multipart.FileHeader, customFileName string) (*types.UniversalDocBatch, error)
	CreateFolderBatch(ctx context.Context, tenantID uint64, creatorID string, files []*multipart.FileHeader, relativePaths []string, folderName string) (*types.UniversalDocBatch, error)
	SetBindings(ctx context.Context, tenantID uint64, batchID string, targetKBIDs []string) error
	DeleteBatch(ctx context.Context, tenantID uint64, batchID string) error
	// ResolveBoundKnowledgeIDs returns, per source tenant, the hidden universal
	// KB id and the knowledge IDs bound to the given (already authorized)
	// target KBs.
	ResolveBoundKnowledgeIDs(ctx context.Context, targetKBIDs []string) (*types.UniversalDocResolve, error)
	// ListBatchDocuments returns the documents inside one batch so the UI can
	// preview them through the same knowledge detail/chunk endpoints the KB
	// list uses.
	ListBatchDocuments(ctx context.Context, tenantID uint64, batchID string) ([]*types.UniversalDocDocumentView, error)
	// GetBatch returns one batch owned by the tenant, or a not-found error.
	GetBatch(ctx context.Context, tenantID uint64, batchID string) (*types.UniversalDocBatch, error)
}
