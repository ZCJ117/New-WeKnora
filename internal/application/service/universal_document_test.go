package service

import (
	"context"
	"errors"
	"mime/multipart"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// fakeKBService satisfies just enough of KnowledgeBaseService for these tests.
// CreateKnowledgeBase persists to the same DB so findUniversalDocsKB (which
// queries the DB directly) sees the row on subsequent ensure calls.
type fakeKBService struct {
	interfaces.KnowledgeBaseService
	db      *gorm.DB
	created []*types.KnowledgeBase
	byID    map[string]*types.KnowledgeBase
}

func (f *fakeKBService) ListKnowledgeBasesByTenantID(_ context.Context, tenantID uint64) ([]*types.KnowledgeBase, error) {
	var out []*types.KnowledgeBase
	for _, kb := range f.created {
		if kb.TenantID == tenantID {
			out = append(out, kb)
		}
	}
	return out, nil
}

func (f *fakeKBService) CreateKnowledgeBase(_ context.Context, kb *types.KnowledgeBase) (*types.KnowledgeBase, error) {
	if kb.ID == "" {
		kb.ID = "ukb-" + kb.Name
	}
	f.created = append(f.created, kb)
	if f.byID == nil {
		f.byID = map[string]*types.KnowledgeBase{}
	}
	f.byID[kb.ID] = kb
	if f.db != nil {
		_ = f.db.Create(kb).Error
	}
	return kb, nil
}

func (f *fakeKBService) GetKnowledgeBaseByIDOnly(_ context.Context, id string) (*types.KnowledgeBase, error) {
	if kb := f.byID[id]; kb != nil {
		return kb, nil
	}
	// Fall back to the DB so bindings validated against real rows resolve too.
	var kb types.KnowledgeBase
	if err := f.db.Where("id = ?", id).First(&kb).Error; err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	return &kb, nil
}

// GetKnowledgeBaseByID satisfies access.KBGetter for the universal resolver.
func (f *fakeKBService) GetKnowledgeBaseByID(ctx context.Context, id string) (*types.KnowledgeBase, error) {
	return f.GetKnowledgeBaseByIDOnly(ctx, id)
}

// fakeUniversalKBShare records organization shares as a fixed map.
type fakeUniversalKBShare struct {
	interfaces.KBShareService
	shared map[string]types.OrgMemberRole
	listed []*types.SharedKnowledgeBaseInfo
}

func (f *fakeUniversalKBShare) CheckTenantKBPermission(
	_ context.Context, kbID string, _ uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	role, ok := f.shared[kbID]
	return role, ok, nil
}

func (f *fakeUniversalKBShare) ListSharedKnowledgeBases(
	_ context.Context, _ uint64, _ types.TenantRole,
) ([]*types.SharedKnowledgeBaseInfo, error) {
	return f.listed, nil
}

func newUniversalDocRepoForTest(db *gorm.DB) interfaces.UniversalDocRepository {
	return repository.NewUniversalDocRepository(db)
}

type fakeKnowledgeServiceForUniversal struct {
	interfaces.KnowledgeService
	db       *gorm.DB
	tenantID uint64
	// duplicates maps the uploaded file name to a pre-existing row that the
	// fake reports as a duplicate, mirroring CreateKnowledgeFromFile's
	// (existingKnowledge, DuplicateKnowledgeError) contract.
	duplicates map[string]*types.Knowledge
	// failNames injects a non-duplicate creation failure for one upload name.
	failNames map[string]error
}

func (f *fakeKnowledgeServiceForUniversal) CreateKnowledgeFromFile(_ context.Context, kbID string, file *multipart.FileHeader, _ map[string]string, _ *bool, customName string, _ []string, _ string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	if err := f.failNames[file.Filename]; err != nil {
		return nil, err
	}
	if existing := f.duplicates[file.Filename]; existing != nil {
		return existing, types.NewDuplicateFileError(existing)
	}
	// Keep the real split semantics: the directory part of a path-qualified
	// custom name becomes folder_path, so prefix queries work like production.
	folderPath, fileName := types.SplitKnowledgeRelativePath(customName)
	k := &types.Knowledge{
		ID: uuid.New().String(), TenantID: f.tenantID, KnowledgeBaseID: kbID,
		FileName: fileName, Title: fileName, FolderPath: folderPath,
	}
	_ = f.db.Create(k).Error
	return k, nil
}

func (f *fakeKnowledgeServiceForUniversal) DeleteKnowledge(_ context.Context, id string) error {
	return f.db.Where("id = ?", id).Delete(&types.Knowledge{}).Error
}

func (f *fakeKnowledgeServiceForUniversal) GetKnowledgeBatch(
	_ context.Context, tenantID uint64, ids []string,
) ([]*types.Knowledge, error) {
	var out []*types.Knowledge
	if err := f.db.Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// fakeModelServiceForUniversal returns a fixed model list for
// resolveDefaultEmbeddingModelID.
type fakeModelServiceForUniversal struct {
	interfaces.ModelService
	models []*types.Model
	err    error
}

func (f *fakeModelServiceForUniversal) ListModels(_ context.Context) ([]*types.Model, error) {
	return f.models, f.err
}

// raceCreateKBService simulates a concurrent replica that persists the KB row
// but then loses the unique-index race and reports an error, so the caller must
// re-find and adopt the row.
type raceCreateKBService struct {
	*fakeKBService
}

func (f *raceCreateKBService) CreateKnowledgeBase(_ context.Context, kb *types.KnowledgeBase) (*types.KnowledgeBase, error) {
	if kb.ID == "" {
		kb.ID = "ukb-race"
	}
	if f.db != nil {
		_ = f.db.Create(kb).Error
	}
	return nil, errors.New("simulated unique race")
}

func newUniversalDocServiceForTest(t *testing.T) (*universalDocService, *gorm.DB, *fakeKBService) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&types.UniversalDocBatch{}, &types.UniversalDocBatchItem{},
		&types.UniversalDocBinding{}, &types.Knowledge{}, &types.KnowledgeBase{},
	))
	kbSvc := &fakeKBService{db: db}
	svc := &universalDocService{
		repo:             newUniversalDocRepoForTest(db),
		kbService:        kbSvc,
		db:               db,
		knowledgeService: &fakeKnowledgeServiceForUniversal{db: db, tenantID: 7},
	}
	return svc, db, kbSvc
}

func TestEnsureUniversalDocsKB_CreatesOnceThenReuses(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()

	kb1, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)
	kb2, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)
	assert.Equal(t, kb1.ID, kb2.ID)
	assert.Len(t, kbSvc.created, 1)
	assert.Equal(t, types.UniversalDocsKBName, kb1.Name)
	assert.True(t, kb1.IsTemporary)
}

func TestResolveBoundKnowledgeIDs_MultiTenantGroups(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb7, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)
	// fakeKBService names every hidden KB "ukb-<name>" regardless of tenant, so
	// pre-seed tenant 8's hidden KB under a distinct id (production calls
	// kbService.CreateKnowledgeBase, which assigns a uuid).
	ukb8 := &types.KnowledgeBase{
		ID: "ukb-tenant-8", TenantID: 8, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	require.NoError(t, db.Create(ukb8).Error)

	// Tenant 7: file batch bound to kb1.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "bf", KnowledgeID: "kf1", TenantID: 7},
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 7, "bf", []string{"kb1"}))

	// Tenant 8: folder batch bound to kb2, membership resolved by prefix.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bd", TenantID: 8, BatchKind: types.UniversalDocBatchKindFolder,
		DisplayName: "docs", FolderPath: "bd",
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 8, "bd", []string{"kb2"}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kd1", TenantID: 8, KnowledgeBaseID: ukb8.ID, FolderPath: "bd/sub",
	}).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kd2", TenantID: 8, KnowledgeBaseID: ukb8.ID, FolderPath: "bd",
	}).Error)

	got, err := svc.ResolveBoundKnowledgeIDs(ctx, []string{"kb1", "kb2", "kb3"})
	require.NoError(t, err)
	require.Contains(t, got.ByTenant, uint64(7))
	require.Contains(t, got.ByTenant, uint64(8))
	assert.Equal(t, ukb7.ID, got.ByTenant[7].UniversalKBID)
	assert.ElementsMatch(t, []string{"kf1"}, got.ByTenant[7].ByTargetKB["kb1"])
	assert.Equal(t, ukb8.ID, got.ByTenant[8].UniversalKBID)
	assert.ElementsMatch(t, []string{"kd1", "kd2"}, got.ByTenant[8].ByTargetKB["kb2"])
	_, leaked := got.ByTenant[7].ByTargetKB["kb2"]
	assert.False(t, leaked)

	empty, err := svc.ResolveBoundKnowledgeIDs(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, empty.ByTenant)
}

func TestSetBindings_RejectsUnknownTargetKB(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	kbSvc.byID = map[string]*types.KnowledgeBase{"kb1": {ID: "kb1", TenantID: 7}}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))

	err := svc.SetBindings(ctx, 7, "b1", []string{"kb1", "ghost"})
	require.Error(t, err)
}

func TestEnsureUniversalDocsKB_SetsDefaultEmbeddingAndSummaryModels(t *testing.T) {
	svc, _, _ := newUniversalDocServiceForTest(t)
	svc.modelService = &fakeModelServiceForUniversal{models: []*types.Model{
		{ID: "emb-inactive", Type: types.ModelTypeEmbedding, Status: types.ModelStatusDownloading},
		{ID: "emb-1", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive},
		{ID: "chat-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
	}}

	kb1, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, "emb-1", kb1.EmbeddingModelID)
	// Universal documents inherit the workspace dialogue model so summary
	// generation works without per-KB configuration.
	assert.Equal(t, "chat-1", kb1.SummaryModelID)
}

func TestEnsureUniversalDocsKB_BackfillsSummaryModel(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	svc.modelService = &fakeModelServiceForUniversal{models: []*types.Model{
		{ID: "chat-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
	}}
	// Hidden KB created by an older build: embedding assigned, summary missing.
	require.NoError(t, db.Create(&types.KnowledgeBase{
		ID: "ukb-old", TenantID: 7, Name: types.UniversalDocsKBName, IsTemporary: true,
		EmbeddingModelID: "emb-old",
	}).Error)

	kb, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, "chat-1", kb.SummaryModelID)

	var stored types.KnowledgeBase
	require.NoError(t, db.Where("id = ?", "ukb-old").First(&stored).Error)
	assert.Equal(t, "chat-1", stored.SummaryModelID)
}

func TestEnsureUniversalDocsKB_NoEmbeddingModelLeavesEmpty(t *testing.T) {
	svc, _, _ := newUniversalDocServiceForTest(t)
	svc.modelService = &fakeModelServiceForUniversal{models: []*types.Model{
		{ID: "chat-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
	}}

	kb1, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	assert.Empty(t, kb1.EmbeddingModelID)
}

func TestEnsureUniversalDocsKB_AdoptsRowCreatedByConcurrentReplica(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	svc.kbService = &raceCreateKBService{fakeKBService: kbSvc}

	kb1, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	require.NotNil(t, kb1)
	assert.Equal(t, "ukb-race", kb1.ID)

	// A second call finds and reuses the adopted row without touching the racer.
	kb2, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, "ukb-race", kb2.ID)
}

func TestCreateFolderBatch_RejectsEscapingRelativePaths(t *testing.T) {
	rejected := []string{"../evil.md", "a/../../evil.md", "..", "..\\evil.md", "/../evil.md"}
	for _, rel := range rejected {
		t.Run("reject "+rel, func(t *testing.T) {
			svc, _, kbSvc := newUniversalDocServiceForTest(t)
			_, err := svc.CreateFolderBatch(context.Background(), 7, "creator",
				[]*multipart.FileHeader{{Filename: "a.md"}}, []string{rel}, "folder")
			require.Error(t, err)
			assert.Empty(t, kbSvc.created)
		})
	}

	accepted := map[string]string{
		"folder/sub/a.md":   "folder/sub/a.md",
		"folder\\sub\\a.md": "folder/sub/a.md",
	}
	for in, want := range accepted {
		got, err := sanitizeFolderRelativePath(in)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
}

func TestListBatches_DoesNotCreateHiddenKB(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "bf", KnowledgeID: "k1", TenantID: 7},
	}))

	views, err := svc.ListBatches(ctx, types.Caller{TenantID: 7})
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, 1, views[0].DocumentCount)
	assert.Empty(t, kbSvc.created)
}

func TestListBatches_BackfillsSummaryModelOnHiddenKB(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	svc.modelService = &fakeModelServiceForUniversal{models: []*types.Model{
		{ID: "chat-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
	}}
	// Hidden KB created by an older build has no summary model; opening the
	// universal panel must repair it so "regenerate summary" can run.
	require.NoError(t, db.Create(&types.KnowledgeBase{
		ID: "ukb-old", TenantID: 7, Name: types.UniversalDocsKBName, IsTemporary: true,
	}).Error)
	require.NoError(t, svc.repo.CreateBatch(context.Background(), &types.UniversalDocBatch{
		ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))

	_, err := svc.ListBatches(context.Background(), types.Caller{TenantID: 7})
	require.NoError(t, err)

	var stored types.KnowledgeBase
	require.NoError(t, db.Where("id = ?", "ukb-old").First(&stored).Error)
	assert.Equal(t, "chat-1", stored.SummaryModelID)
}

func TestCreateFolderBatch_SkipsDuplicateFilesOfLiveBatches(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	// A live folder batch already owns a document with this content; a
	// re-upload must not abort the whole folder nor steal that document.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "live-root", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder,
		DisplayName: "old", FolderPath: "live-root",
	}))
	existing := &types.Knowledge{
		ID: "k-live", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "dup.md", FolderPath: "live-root",
	}
	require.NoError(t, db.Create(existing).Error)
	ks := svc.knowledgeService.(*fakeKnowledgeServiceForUniversal)
	ks.duplicates = map[string]*types.Knowledge{"dup.md": existing}

	batch, err := svc.CreateFolderBatch(ctx, 7, "creator",
		[]*multipart.FileHeader{{Filename: "dup.md"}, {Filename: "new.md"}},
		[]string{"f/dup.md", "f/new.md"}, "f")
	require.NoError(t, err)
	assert.Equal(t, 1, batch.SkippedDuplicates)

	ids, err := svc.repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, ukb.ID, batch.FolderPath)
	require.NoError(t, err)
	require.Len(t, ids, 1)

	var stored types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-live").First(&stored).Error)
	assert.Equal(t, "live-root", stored.FolderPath, "live batch's document must not move")
}

func TestCreateFolderBatch_AdoptsOrphanedDuplicate(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	// Leftover of an interrupted upload: the document exists but no batch
	// references its old root, so a retry may claim it.
	orphan := &types.Knowledge{
		ID: "k-orphan", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "a.md",
		FolderPath: "failed-root/docs/sub",
	}
	require.NoError(t, db.Create(orphan).Error)
	ks := svc.knowledgeService.(*fakeKnowledgeServiceForUniversal)
	ks.duplicates = map[string]*types.Knowledge{"a.md": orphan}

	batch, err := svc.CreateFolderBatch(ctx, 7, "creator",
		[]*multipart.FileHeader{{Filename: "a.md"}}, []string{"docs/sub/a.md"}, "docs")
	require.NoError(t, err)
	assert.Equal(t, 0, batch.SkippedDuplicates)

	var stored types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-orphan").First(&stored).Error)
	assert.Equal(t, batch.ID+"/docs/sub", stored.FolderPath)

	ids, err := svc.repo.ListKnowledgeIDsByFolderPrefix(ctx, 7, ukb.ID, batch.FolderPath)
	require.NoError(t, err)
	assert.Equal(t, []string{"k-orphan"}, ids)
}

func TestCreateFolderBatch_AllDuplicatesOfLiveBatchesReturnsDuplicate(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "live-root", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder,
		DisplayName: "old", FolderPath: "live-root",
	}))
	existing := &types.Knowledge{
		ID: "k-live", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "a.md", FolderPath: "live-root",
	}
	require.NoError(t, db.Create(existing).Error)
	ks := svc.knowledgeService.(*fakeKnowledgeServiceForUniversal)
	ks.duplicates = map[string]*types.Knowledge{"a.md": existing}

	_, err = svc.CreateFolderBatch(ctx, 7, "creator",
		[]*multipart.FileHeader{{Filename: "a.md"}}, []string{"docs/a.md"}, "docs")
	var dup *types.DuplicateKnowledgeError
	require.ErrorAs(t, err, &dup)
}

func TestCreateFolderBatch_CleansUpCreatedDocsWhenFileFails(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()

	ks := svc.knowledgeService.(*fakeKnowledgeServiceForUniversal)
	ks.failNames = map[string]error{"boom.md": errors.New("disk full")}

	_, err := svc.CreateFolderBatch(ctx, 7, "creator",
		[]*multipart.FileHeader{{Filename: "ok.md"}, {Filename: "boom.md"}},
		[]string{"f/ok.md", "f/boom.md"}, "f")
	require.Error(t, err)

	var count int64
	require.NoError(t, db.Model(&types.Knowledge{}).Count(&count).Error)
	assert.Zero(t, count, "documents created before the failure must be cleaned up")
}

func TestCreateFileBatch_AdoptsOrphanedDuplicate(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	orphan := &types.Knowledge{ID: "k-orphan", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "a.md"}
	require.NoError(t, db.Create(orphan).Error)
	ks := svc.knowledgeService.(*fakeKnowledgeServiceForUniversal)
	ks.duplicates = map[string]*types.Knowledge{"a.md": orphan}

	batch, err := svc.CreateFileBatch(ctx, 7, "creator", &multipart.FileHeader{Filename: "a.md"}, "a.md")
	require.NoError(t, err)

	items, err := svc.repo.ListBatchItems(ctx, batch.ID)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "k-orphan", items[0].KnowledgeID)
}

func TestCreateFileBatch_DuplicateOfLiveBatchReturnsError(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "live", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "live", KnowledgeID: "k-live", TenantID: 7},
	}))
	existing := &types.Knowledge{ID: "k-live", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "a.md"}
	require.NoError(t, db.Create(existing).Error)
	ks := svc.knowledgeService.(*fakeKnowledgeServiceForUniversal)
	ks.duplicates = map[string]*types.Knowledge{"a.md": existing}

	_, err = svc.CreateFileBatch(ctx, 7, "creator", &multipart.FileHeader{Filename: "a.md"}, "a.md")
	var dup *types.DuplicateKnowledgeError
	require.ErrorAs(t, err, &dup)
}

func TestListBatchDocuments_FileAndFolderBatches(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	// File batch: membership comes from universal_doc_batch_items.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "bf", KnowledgeID: "kf1", TenantID: 7},
	}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kf1", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "a.md", Title: "a.md",
		FileType: "md", ParseStatus: "completed", EnableStatus: "enabled",
	}).Error)

	// Folder batch: membership and relative paths come from folder_path prefix.
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "bd", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder, DisplayName: "docs", FolderPath: "bd",
	}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kd1", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "x.md", FolderPath: "bd/sub",
		ParseStatus: "completed",
	}).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "kd2", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "y.md", FolderPath: "bd",
		ParseStatus: "pending",
	}).Error)
	// A document in another KB must never leak into the batch.
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "other", TenantID: 7, KnowledgeBaseID: "some-other-kb", FileName: "z.md", FolderPath: "bd",
	}).Error)

	fileDocs, err := svc.ListBatchDocuments(ctx, types.Caller{TenantID: 7}, "bf")
	require.NoError(t, err)
	require.Len(t, fileDocs, 1)
	assert.Equal(t, "kf1", fileDocs[0].ID)
	assert.Equal(t, "a.md", fileDocs[0].RelativePath)

	folderDocs, err := svc.ListBatchDocuments(ctx, types.Caller{TenantID: 7}, "bd")
	require.NoError(t, err)
	require.Len(t, folderDocs, 2)
	assert.Equal(t, "kd1", folderDocs[0].ID)
	assert.Equal(t, "sub/x.md", folderDocs[0].RelativePath)
	assert.Equal(t, "kd2", folderDocs[1].ID)
	assert.Equal(t, "y.md", folderDocs[1].RelativePath)
}

// Legacy documents (uploaded before uploader tracking) have no uploader_id of
// their own; the batch creator uploaded every file in the batch, so the panel
// must still attribute them per file instead of rendering an empty uploader.
func TestListBatchDocuments_LegacyDocsInheritBatchCreatorUploader(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "legacy", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder,
		DisplayName: "docs", FolderPath: "legacy", CreatorID: "creator-1",
	}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "old", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "a.md",
		FolderPath: "legacy", ParseStatus: "completed",
	}).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "new", TenantID: 7, KnowledgeBaseID: ukb.ID, FileName: "b.md",
		FolderPath: "legacy", ParseStatus: "completed", UploaderID: "user-2",
	}).Error)

	docs, err := svc.ListBatchDocuments(ctx, types.Caller{TenantID: 7}, "legacy")
	require.NoError(t, err)
	require.Len(t, docs, 2)
	assert.Equal(t, "old", docs[0].ID)
	assert.Equal(t, "creator-1", docs[0].UploaderID)
	assert.Equal(t, "new", docs[1].ID)
	assert.Equal(t, "user-2", docs[1].UploaderID, "a recorded uploader always wins")
}

func TestListBatches_IncludesBatchSharedThroughAccessibleKB(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	hidden, err := svc.ensureUniversalDocsKB(ctx, 2)
	require.NoError(t, err)
	svc.kbShareService = &fakeUniversalKBShare{
		shared: map[string]types.OrgMemberRole{"kb-shared": types.OrgRoleViewer},
		listed: []*types.SharedKnowledgeBaseInfo{{
			KnowledgeBase: &types.KnowledgeBase{ID: "kb-shared", TenantID: 2},
			Permission:    types.OrgRoleViewer,
		}},
	}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b2", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "shared.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "b2", KnowledgeID: "k2", TenantID: 2},
	}))
	// kb-hidden is bound but not accessible; the view must only expose kb-shared.
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 2, "b2", []string{"kb-shared", "kb-hidden"}))
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k2", TenantID: 2, KnowledgeBaseID: hidden.ID, FileName: "shared.md",
	}).Error)

	views, err := svc.ListBatches(ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer})
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.True(t, views[0].FromShared)
	assert.Equal(t, uint64(2), views[0].OwnerTenantID)
	assert.Equal(t, []string{"kb-shared"}, views[0].BoundKBIDs)
	assert.Equal(t, 1, views[0].DocumentCount)
}

func TestSetBindings_AllowsSharedEditorKBAndRejectsViewer(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	kbSvc.byID = map[string]*types.KnowledgeBase{
		"kb-shared": {ID: "kb-shared", TenantID: 8},
	}
	ctx = types.WithCaller(ctx, types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})

	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleEditor,
	}}
	require.NoError(t, svc.SetBindings(ctx, 7, "b1", []string{"kb-shared"}))

	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleViewer,
	}}
	require.Error(t, svc.SetBindings(ctx, 7, "b1", []string{"kb-shared"}))
}

func TestGetVisibleBatch_ForeignBatchReturnsEffectivePermission(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b2", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "x",
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 2, "b2", []string{"kb-shared"}))
	kbSvc.byID = map[string]*types.KnowledgeBase{"kb-shared": {ID: "kb-shared", TenantID: 2}}
	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleViewer,
	}}

	batch, permission, err := svc.GetVisibleBatch(
		ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer}, "b2",
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), batch.TenantID)
	assert.Equal(t, types.OrgRoleViewer, permission)

	svc.kbShareService = &fakeUniversalKBShare{}
	_, _, err = svc.GetVisibleBatch(ctx, types.Caller{TenantID: 3}, "b2")
	require.Error(t, err)
}

func TestResolveKnowledgeAccess_ViewerViaSharedBinding(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	ukb := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	kbSvc.byID = map[string]*types.KnowledgeBase{
		"ukb":       ukb,
		"kb-shared": {ID: "kb-shared", TenantID: 2},
	}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{
		ID: "b1", TenantID: 2, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
	}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{
		{BatchID: "b1", KnowledgeID: "ud1", TenantID: 2},
	}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 2, "b1", []string{"kb-shared"}))
	svc.kbShareService = &fakeUniversalKBShare{shared: map[string]types.OrgMemberRole{
		"kb-shared": types.OrgRoleViewer,
	}}
	knowledge := &types.Knowledge{ID: "ud1", TenantID: 2, KnowledgeBaseID: "ukb"}

	tenantID, permission, err := svc.ResolveKnowledgeAccess(
		ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer},
		knowledge, ukb, types.OrgRoleViewer,
	)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), tenantID)
	assert.Equal(t, types.OrgRoleViewer, permission)

	_, _, err = svc.ResolveKnowledgeAccess(
		ctx, types.Caller{TenantID: 1, Role: types.TenantRoleViewer},
		knowledge, ukb, types.OrgRoleEditor,
	)
	require.Error(t, err)
}
