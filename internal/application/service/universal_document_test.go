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

func newUniversalDocRepoForTest(db *gorm.DB) interfaces.UniversalDocRepository {
	return repository.NewUniversalDocRepository(db)
}

type fakeKnowledgeServiceForUniversal struct {
	interfaces.KnowledgeService
	db *gorm.DB
}

func (f *fakeKnowledgeServiceForUniversal) CreateKnowledgeFromFile(_ context.Context, kbID string, file *multipart.FileHeader, _ map[string]string, _ *bool, customName string, _ []string, _ string, _ *types.KnowledgeProcessOverrides) (*types.Knowledge, error) {
	k := &types.Knowledge{ID: uuid.New().String(), KnowledgeBaseID: kbID, FileName: customName}
	_ = f.db.Create(k).Error
	return k, nil
}

func (f *fakeKnowledgeServiceForUniversal) DeleteKnowledge(_ context.Context, id string) error {
	return f.db.Where("id = ?", id).Delete(&types.Knowledge{}).Error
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
		knowledgeService: &fakeKnowledgeServiceForUniversal{db: db},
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

func TestResolveBoundKnowledgeIDs_FileBatchAndFolderBatch(t *testing.T) {
	svc, db, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()

	// Seed the hidden universal KB so findUniversalDocsKB resolves its id.
	ukb, err := svc.ensureUniversalDocsKB(ctx, 7)
	require.NoError(t, err)

	// file batch bound to kb1
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "bf", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))
	require.NoError(t, svc.repo.CreateBatchItems(ctx, []*types.UniversalDocBatchItem{{BatchID: "bf", KnowledgeID: "kf1", TenantID: 7}}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 7, "bf", []string{"kb1"}))

	// folder batch bound to kb2
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "bd", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder, DisplayName: "docs", FolderPath: "bd"}))
	require.NoError(t, svc.repo.ReplaceBindings(ctx, 7, "bd", []string{"kb2"}))
	require.NoError(t, db.Create(&types.Knowledge{ID: "kd1", TenantID: 7, KnowledgeBaseID: ukb.ID, FolderPath: "bd/sub"}).Error)
	require.NoError(t, db.Create(&types.Knowledge{ID: "kd2", TenantID: 7, KnowledgeBaseID: ukb.ID, FolderPath: "bd"}).Error)
	_ = kbSvc

	got, err := svc.ResolveBoundKnowledgeIDs(ctx, 7, []string{"kb1", "kb2", "kb3"})
	require.NoError(t, err)
	assert.Equal(t, ukb.ID, got.UniversalKBID)
	assert.ElementsMatch(t, []string{"kf1"}, got.ByTargetKB["kb1"])
	assert.ElementsMatch(t, []string{"kd1", "kd2"}, got.ByTargetKB["kb2"])
	_, hasKb3 := got.ByTargetKB["kb3"]
	assert.False(t, hasKb3)
}

func TestSetBindings_RejectsUnknownTargetKB(t *testing.T) {
	svc, _, kbSvc := newUniversalDocServiceForTest(t)
	ctx := context.Background()
	kbSvc.byID = map[string]*types.KnowledgeBase{"kb1": {ID: "kb1", TenantID: 7}}
	require.NoError(t, svc.repo.CreateBatch(ctx, &types.UniversalDocBatch{ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md"}))

	err := svc.SetBindings(ctx, 7, "b1", []string{"kb1", "ghost"})
	require.Error(t, err)
}

func TestEnsureUniversalDocsKB_SetsDefaultEmbeddingModel(t *testing.T) {
	svc, _, _ := newUniversalDocServiceForTest(t)
	svc.modelService = &fakeModelServiceForUniversal{models: []*types.Model{
		{ID: "emb-inactive", Type: types.ModelTypeEmbedding, Status: types.ModelStatusDownloading},
		{ID: "emb-1", Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive},
		{ID: "chat-1", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
	}}

	kb1, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	assert.Equal(t, "emb-1", kb1.EmbeddingModelID)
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

	views, err := svc.ListBatches(ctx, 7)
	require.NoError(t, err)
	require.Len(t, views, 1)
	assert.Equal(t, 1, views[0].DocumentCount)
	assert.Empty(t, kbSvc.created)
}
