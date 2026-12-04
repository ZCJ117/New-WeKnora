package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type qualityEnqueuer struct{ tasks []*asynq.Task }

func (q *qualityEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{ID: "t"}, nil
}

func TestEnqueueQualityTaskBestEffort(t *testing.T) {
	enq := &qualityEnqueuer{}
	svc := &KnowledgePostProcessService{taskEnqueuer: enq}
	ok := svc.enqueueQualityTask(context.Background(), types.KnowledgePostProcessPayload{
		TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb1",
	}, 0)
	require.True(t, ok)
	require.Len(t, enq.tasks, 1)
	assert.Equal(t, types.TypeKnowledgeQuality, enq.tasks[0].Type())
}
