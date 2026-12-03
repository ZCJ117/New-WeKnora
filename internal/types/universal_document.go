package types

import "time"

const (
	// UniversalDocBatchKindFile marks a batch created from a single file upload.
	UniversalDocBatchKindFile = "file"
	// UniversalDocBatchKindFolder marks a batch created from a folder upload.
	UniversalDocBatchKindFolder = "folder"
	// UniversalDocsKBName is the name of the hidden per-tenant knowledge base
	// that stores every universal document. It is is_temporary so user-facing
	// KB lists exclude it.
	UniversalDocsKBName = "__universal_docs__"
)

// UniversalDocBatch is one upload unit ("file" or "folder"). Every universal
// document belongs to exactly one batch; a batch can be bound to many KBs.
type UniversalDocBatch struct {
	ID          string `json:"id"          gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64 `json:"tenant_id"   gorm:"index;not null"`
	BatchKind   string `json:"batch_kind"  gorm:"type:varchar(16);not null"`
	DisplayName string `json:"display_name" gorm:"type:varchar(512);not null"`
	// FolderPath is the unique root path inside the hidden KB for folder
	// batches (equal to the batch ID); empty for file batches.
	FolderPath string    `json:"folder_path" gorm:"type:varchar(1024);not null;default:''"`
	CreatorID  string    `json:"creator_id"  gorm:"type:varchar(36);index"`
	CreatedAt  time.Time `json:"created_at"`

	// SkippedDuplicates is response-only: folder uploads tolerate files whose
	// content already lives in a live batch, and report how many were left out.
	SkippedDuplicates int `json:"skipped_duplicates,omitempty" gorm:"-"`
}

func (UniversalDocBatch) TableName() string { return "universal_doc_batches" }

// UniversalDocBatchItem links a file batch to its explicit knowledge IDs.
// Folder batches do NOT write items; their membership is resolved by folder
// path prefix at query time.
type UniversalDocBatchItem struct {
	BatchID     string `json:"batch_id"     gorm:"type:varchar(36);primaryKey"`
	KnowledgeID string `json:"knowledge_id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64 `json:"tenant_id"    gorm:"index;not null"`
}

func (UniversalDocBatchItem) TableName() string { return "universal_doc_batch_items" }

// UniversalDocBinding maps a batch to one target knowledge base.
type UniversalDocBinding struct {
	ID         string    `json:"id"           gorm:"type:varchar(36);primaryKey"`
	TenantID   uint64    `json:"tenant_id"    gorm:"index;not null"`
	BatchID    string    `json:"batch_id"     gorm:"type:varchar(36);not null;uniqueIndex:uq_universal_batch_kb"`
	TargetKBID string    `json:"target_kb_id" gorm:"type:varchar(36);not null;uniqueIndex:uq_universal_batch_kb"`
	CreatedAt  time.Time `json:"created_at"`
}

func (UniversalDocBinding) TableName() string { return "universal_doc_bindings" }

// UniversalDocBatchView is the list projection returned to the UI.
type UniversalDocBatchView struct {
	ID            string    `json:"id"`
	BatchKind     string    `json:"batch_kind"`
	DisplayName   string    `json:"display_name"`
	DocumentCount int       `json:"document_count"`
	BoundKBIDs    []string  `json:"bound_kb_ids"`
	CreatedAt     time.Time `json:"created_at"`
	// DocumentIDs carries the explicit members of a file batch so the UI can
	// download the original file without a second round trip. Folder batches
	// resolve membership by prefix and leave this empty.
	DocumentIDs []string `json:"document_ids,omitempty"`
	// CreatorID / CreatorName identify who uploaded the batch; CreatorName is
	// filled by the handler at read time and stays empty when unresolvable.
	CreatorID   string `json:"creator_id,omitempty"`
	CreatorName string `json:"creator_name,omitempty"`
	// OwnerTenantID / OwnerTenantName identify the workspace that owns the
	// batch; OwnerTenantName is filled by the handler at read time.
	OwnerTenantID   uint64 `json:"owner_tenant_id"`
	OwnerTenantName string `json:"owner_tenant_name,omitempty"`
	// FromShared marks a batch owned by another workspace and published
	// through a bound KB; such batches are read-only.
	FromShared bool `json:"from_shared,omitempty"`
}

// UniversalDocResolve carries, per source tenant, the hidden universal KB id
// and the per-target-KB bound document IDs to inject into search targets.
type UniversalDocResolve struct {
	ByTenant map[uint64]*UniversalDocTenantResolve
}

// UniversalDocTenantResolve is one source tenant's contribution: its hidden
// universal KB and the target-KB -> document-ID mapping its bindings produce.
type UniversalDocTenantResolve struct {
	UniversalKBID string
	ByTargetKB    map[string][]string
}

// UniversalDocDocumentView is one document inside a universal-doc batch,
// returned by the batch preview endpoint. RelativePath is the document's path
// inside the uploaded folder for folder batches, or its file name for file
// batches; the frontend shows it as the card subtitle.
type UniversalDocDocumentView struct {
	ID              string    `json:"id"`
	KnowledgeBaseID string    `json:"knowledge_base_id"`
	Title           string    `json:"title"`
	FileName        string    `json:"file_name"`
	FileType        string    `json:"file_type"`
	FileSize        int64     `json:"file_size"`
	ParseStatus     string    `json:"parse_status"`
	EnableStatus    string    `json:"enable_status"`
	RelativePath    string    `json:"relative_path"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	// UploaderID is empty for documents uploaded before uploader tracking;
	// UploaderName is filled by the handler at read time and stays empty when
	// unresolvable.
	UploaderID   string `json:"uploader_id,omitempty"`
	UploaderName string `json:"uploader_name,omitempty"`
}
