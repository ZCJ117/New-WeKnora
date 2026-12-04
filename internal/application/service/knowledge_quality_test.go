package service

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// recordingEnqueuer captures enqueued tasks so tests can assert counts/types.
type recordingEnqueuer struct {
	mu    sync.Mutex
	tasks []*asynq.Task
}

var _ interfaces.TaskEnqueuer = (*recordingEnqueuer)(nil)

func (e *recordingEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{Type: task.Type()}, nil
}

func (e *recordingEnqueuer) recorded() []*asynq.Task {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]*asynq.Task(nil), e.tasks...)
}

func setupQualitySvcDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + uuid.New().String() + "?mode=memory&cache=shared&_busy_timeout=5000"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`
CREATE TABLE IF NOT EXISTS knowledge_quality_reports (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL, status VARCHAR(16) DEFAULT 'unknown', score INTEGER DEFAULT 0,
    doc_type VARCHAR(32) DEFAULT '', doc_type_source VARCHAR(16) DEFAULT '', error_count INTEGER DEFAULT 0,
    warning_count INTEGER DEFAULT 0, issues TEXT DEFAULT '[]', snapshot TEXT DEFAULT '{}',
    snapshot_version INTEGER DEFAULT 1, ruleset_version INTEGER DEFAULT 1, checked_at DATETIME,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
CREATE UNIQUE INDEX IF NOT EXISTS uq_quality_reports_knowledge ON knowledge_quality_reports(knowledge_id);
CREATE TABLE IF NOT EXISTS knowledges (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, knowledge_base_id VARCHAR(36) NOT NULL,
    type VARCHAR(50) DEFAULT '', title VARCHAR(255) DEFAULT '', source VARCHAR(2048) DEFAULT '',
    custom_metadata TEXT, profile TEXT, quality_status VARCHAR(16) DEFAULT '', quality_checked_at DATETIME,
    parse_status VARCHAR(50) DEFAULT 'completed',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
CREATE TABLE IF NOT EXISTS knowledge_bases (
    id VARCHAR(36) PRIMARY KEY, tenant_id INTEGER NOT NULL, name VARCHAR(255) DEFAULT '',
    type VARCHAR(32) DEFAULT 'document', quality_config TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP, updated_at DATETIME DEFAULT CURRENT_TIMESTAMP, deleted_at DATETIME);
`).Error)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return db
}

func TestQualityServiceEvaluateFromSnapshot(t *testing.T) {
	db := setupQualitySvcDB(t)
	kid, kbid := uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, '配置单点登录')`, kid, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	// Seed a snapshot directly.
	require.NoError(t, qualityRepo.UpsertSnapshot(context.Background(), 1, kid, kbid,
		&types.Outline{HeadingCount: 1, Headings: []types.Heading{{Level: 1, Text: "目标", Line: 1}}, CharCount: 300}, 1))

	svc := NewKnowledgeQualityService(repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db), qualityRepo, nil, nil)
	err := svc.evaluate(context.Background(), 1, kid, kbid, 0)
	require.NoError(t, err)

	got, err := qualityRepo.GetByKnowledgeID(context.Background(), kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.NotEqual(t, types.QualityStatusUnknown, got.Status, "评估后应有确定状态")
	assert.NotEmpty(t, got.DocType)
	assert.WithinDuration(t, time.Now(), got.CheckedAt, time.Minute)
}

func TestQualityServiceNoSnapshotWritesUnknown(t *testing.T) {
	db := setupQualitySvcDB(t)
	kid, kbid := uuid.New().String(), uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	require.NoError(t, db.Exec(`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, 'doc')`, kid, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	svc := NewKnowledgeQualityService(repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db), qualityRepo, nil, nil)
	require.NoError(t, svc.evaluate(context.Background(), 1, kid, kbid, 0))

	got, err := qualityRepo.GetByKnowledgeID(context.Background(), kid)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, types.QualityStatusUnknown, got.Status)
}

func TestQualityServiceRecheckBatchesReparse(t *testing.T) {
	db := setupQualitySvcDB(t)
	kbid := uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)
	ids := make([]string, 150)
	for i := range ids {
		ids[i] = uuid.New().String()
		require.NoError(t, db.Exec(
			`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, 'doc')`,
			ids[i], kbid).Error)
	}

	enq := &recordingEnqueuer{}
	svc := NewKnowledgeQualityService(
		repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db),
		repository.NewKnowledgeQualityRepository(db), enq, nil)

	n, err := svc.RecheckKnowledgeBaseQuality(context.Background(), kbid, ids)
	require.NoError(t, err)
	assert.Equal(t, 150, n)

	tasks := enq.recorded()
	require.Len(t, tasks, 2, "150 ids should split into 2 reparse tasks")
	for _, task := range tasks {
		assert.Equal(t, types.TypeKnowledgeListReparse, task.Type())
	}
}

func TestChunkStrings(t *testing.T) {
	assert.Empty(t, chunkStrings(nil, 100))
	assert.Equal(t, [][]string{{"a"}}, chunkStrings([]string{"a"}, 100))
	got := chunkStrings([]string{"a", "b", "c", "d", "e"}, 2)
	assert.Equal(t, [][]string{{"a", "b"}, {"c", "d"}, {"e"}}, got)
	big := make([]string, 250)
	chunks := chunkStrings(big, reparseBatchSize)
	require.Len(t, chunks, 3)
	assert.Len(t, chunks[0], 100)
	assert.Len(t, chunks[2], 50)
}

func TestQualityServiceReparseTaskOpts(t *testing.T) {
	opts := reparseTaskOpts()
	queue := ""
	maxRetry := -1
	var timeout time.Duration
	for _, opt := range opts {
		switch opt.Type() {
		case asynq.QueueOpt:
			queue = opt.Value().(string)
		case asynq.MaxRetryOpt:
			maxRetry = opt.Value().(int)
		case asynq.TimeoutOpt:
			timeout = opt.Value().(time.Duration)
		}
	}
	assert.Equal(t, types.QueueMaintenance, queue)
	assert.Equal(t, 3, maxRetry)
	assert.Equal(t, time.Hour, timeout)
}

func TestQualityServiceOverviewExcludesUnknown(t *testing.T) {
	db := setupQualitySvcDB(t)
	kbid := uuid.New().String()
	require.NoError(t, db.Exec(`INSERT INTO knowledge_bases (id, tenant_id, name, type) VALUES (?, 1, 'kb', 'document')`, kbid).Error)

	qualityRepo := repository.NewKnowledgeQualityRepository(db)
	statuses := []string{
		types.QualityStatusPass, types.QualityStatusPass,
		types.QualityStatusWarn,
		types.QualityStatusFail,
		types.QualityStatusUnknown, types.QualityStatusUnknown,
	}
	for _, st := range statuses {
		kid := uuid.New().String()
		require.NoError(t, db.Exec(
			`INSERT INTO knowledges (id, tenant_id, knowledge_base_id, title) VALUES (?, 1, ?, 'doc')`,
			kid, kbid).Error)
		require.NoError(t, qualityRepo.UpsertReport(context.Background(), &types.KnowledgeQualityReport{
			TenantID: 1, KnowledgeID: kid, KnowledgeBaseID: kbid,
			Status: st, CheckedAt: time.Now(),
		}))
	}

	svc := NewKnowledgeQualityService(
		repository.NewKnowledgeRepository(db), repository.NewKnowledgeBaseRepository(db),
		qualityRepo, nil, nil)
	ov, err := svc.GetKnowledgeBaseQualityOverview(context.Background(), kbid)
	require.NoError(t, err)

	assert.Equal(t, 2, ov.Pass)
	assert.Equal(t, 1, ov.Warn)
	assert.Equal(t, 1, ov.Fail)
	assert.Equal(t, 4, ov.Checked, "unknown rows must not count as checked")
	assert.Equal(t, 6, ov.Total)
	assert.Equal(t, 2, ov.Unchecked)
	assert.InDelta(t, 0.5, ov.PassRate, 1e-9)
}
