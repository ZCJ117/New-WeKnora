package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// UniversalDocRepository persists universal-document batches, their file
// members, and their bindings to target knowledge bases.
type UniversalDocRepository interface {
	CreateBatch(ctx context.Context, batch *types.UniversalDocBatch) error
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
	ListBindingsByTargetKBs(ctx context.Context, tenantID uint64, targetKBIDs []string) ([]*types.UniversalDocBinding, error)
	DeleteBindingsByBatch(ctx context.Context, batchID string) error

	// ListKnowledgeIDsByFolderPrefix returns the IDs of documents in kbID whose
	// folder_path equals folderPrefix or lives under it.
	ListKnowledgeIDsByFolderPrefix(ctx context.Context, tenantID uint64, kbID string, folderPrefix string) ([]string, error)
}
