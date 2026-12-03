package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploaderIDFromContext(t *testing.T) {
	assert.Empty(t, uploaderIDFromContext(context.Background()))
	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "user-9")
	assert.Equal(t, "user-9", uploaderIDFromContext(ctx))

	// Synthetic principals (API-key "system-<tenant>" / embed / IM) must not be
	// recorded as an uploader: they cannot be resolved to a display name.
	syntheticCtx := context.WithValue(context.Background(), types.UserIDContextKey, "system-7")
	assert.Empty(t, uploaderIDFromContext(syntheticCtx))
}

func TestCreateKnowledgeFromFile_WritesUploaderID(t *testing.T) {
	repo := &createKnowledgeFileRepoStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   &createKnowledgeFileServiceStub{},
		task:      &createKnowledgeTaskEnqueuerStub{},
	}
	ctx := context.WithValue(newCreateKnowledgeFileContext(), types.UserIDContextKey, "user-9")

	_, err := svc.CreateKnowledgeFromFile(
		ctx, "kb-1", newMultipartFileHeader(t, "doc.txt", "hello"), nil, nil, "", nil, "", nil,
	)
	require.NoError(t, err)
	require.NotNil(t, repo.createdKnowledge)
	assert.Equal(t, "user-9", repo.createdKnowledge.UploaderID)
}

func TestAdoptOrphanKnowledge_UpdatesUploaderID(t *testing.T) {
	svc, db, _ := newUniversalDocServiceForTest(t)
	ukb, err := svc.ensureUniversalDocsKB(context.Background(), 7)
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "k-orphan", TenantID: 7, KnowledgeBaseID: ukb.ID,
	}).Error)

	ctx := context.WithValue(context.Background(), types.UserIDContextKey, "user-9")
	claimable, err := svc.adoptOrphanKnowledge(ctx, 7, ukb.ID, &types.Knowledge{
		ID: "k-orphan", TenantID: 7, KnowledgeBaseID: ukb.ID,
	}, "")
	require.NoError(t, err)
	assert.True(t, claimable)

	var stored types.Knowledge
	require.NoError(t, db.Where("id = ?", "k-orphan").First(&stored).Error)
	assert.Equal(t, "user-9", stored.UploaderID)
}
