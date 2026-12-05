package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// --- fakes -------------------------------------------------------------

type fakeChat struct {
	replies  []string
	i        int
	err      error // when set, every Chat call fails
	errAfter int   // when > 0, Chat fails once i has reached this many successes
}

func (f *fakeChat) next() string {
	if f.i >= len(f.replies) {
		return `{"done":true,"question":""}`
	}
	r := f.replies[f.i]
	f.i++
	return r
}
func (f *fakeChat) Chat(_ context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.errAfter > 0 && f.i >= f.errAfter {
		return nil, errors.New("模型调用失败")
	}
	return &types.ChatResponse{Content: f.next()}, nil
}
func (f *fakeChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, nil
}
func (f *fakeChat) GetModelName() string { return "fake" }
func (f *fakeChat) GetModelID() string   { return "fake" }

type fakeModelResolver struct{ m chat.Chat }

func (f fakeModelResolver) GetChatModel(context.Context, string) (chat.Chat, error) { return f.m, nil }

type fakeKnowledgeGetter struct{ k *types.Knowledge }

func (f fakeKnowledgeGetter) GetKnowledgeByID(context.Context, string) (*types.Knowledge, error) {
	return f.k, nil
}

type fakeKBGetter struct{ kb *types.KnowledgeBase }

func (f fakeKBGetter) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return f.kb, nil
}

type fakeChunkLister struct{ chunks []*types.Chunk }

func (f fakeChunkLister) ListChunksByKnowledgeID(context.Context, uint64, string) ([]*types.Chunk, error) {
	return f.chunks, nil
}

type fakeManualCreator struct {
	last *types.ManualKnowledgePayload
	kbID string
}

func (f *fakeManualCreator) CreateKnowledgeFromManual(_ context.Context, kbID string, p *types.ManualKnowledgePayload, _ string) (*types.Knowledge, error) {
	f.last = p
	f.kbID = kbID
	return &types.Knowledge{ID: "gen-1", Title: p.Title, FolderPath: p.FolderPath}, nil
}

type memSKSRepo struct{ rows map[string]*types.SituationalKnowledgeSession }

func newMemSKSRepo() *memSKSRepo {
	return &memSKSRepo{rows: map[string]*types.SituationalKnowledgeSession{}}
}
func (r *memSKSRepo) Create(_ context.Context, s *types.SituationalKnowledgeSession) error {
	r.rows[s.ID] = s
	return nil
}
func (r *memSKSRepo) GetByID(_ context.Context, _ uint64, id string) (*types.SituationalKnowledgeSession, error) {
	return r.rows[id], nil
}
func (r *memSKSRepo) GetLatestByKnowledgeID(context.Context, uint64, string) (*types.SituationalKnowledgeSession, error) {
	for _, s := range r.rows {
		return s, nil
	}
	return nil, nil
}
func (r *memSKSRepo) Update(_ context.Context, s *types.SituationalKnowledgeSession) error {
	r.rows[s.ID] = s
	return nil
}
func (r *memSKSRepo) SoftDelete(context.Context, uint64, string) error { return nil }

// ClaimForExtraction mirrors the SQL CAS: it wins only when the row is
// finalizable (active/completed, nothing generated) or its extracting claim is
// stale, and always transitions to extracting on success.
func (r *memSKSRepo) ClaimForExtraction(
	_ context.Context, _ uint64, id string, staleAfter time.Duration,
) (bool, error) {
	s := r.rows[id]
	if s == nil || s.GeneratedKnowledgeID != "" {
		return false, nil
	}
	switch s.Status {
	case types.SKSStatusActive, types.SKSStatusCompleted:
		s.Status = types.SKSStatusExtracting
		return true, nil
	case types.SKSStatusExtracting:
		if time.Since(s.UpdatedAt) > staleAfter {
			s.Status = types.SKSStatusExtracting
			return true, nil
		}
		return false, nil
	default:
		return false, nil
	}
}

// --- helpers -----------------------------------------------------------

func newTestSKS(t *testing.T, replies []string, chunks []*types.Chunk) (*SituationalKnowledgeService, *fakeManualCreator) {
	t.Helper()
	creator := &fakeManualCreator{}
	svc := NewSituationalKnowledgeService(
		newMemSKSRepo(),
		fakeKnowledgeGetter{k: &types.Knowledge{ID: "k1", KnowledgeBaseID: "kb1", Title: "部署手册.md", FileName: "部署手册.md", FolderPath: "ops", ParseStatus: types.ParseStatusCompleted}},
		fakeKBGetter{kb: &types.KnowledgeBase{ID: "kb1", TenantID: 1, SummaryModelID: "m1"}},
		fakeChunkLister{chunks: chunks},
		fakeModelResolver{m: &fakeChat{replies: replies}},
		creator,
	)
	return svc, creator
}

func textChunks(parts ...string) []*types.Chunk {
	out := make([]*types.Chunk, 0, len(parts))
	for i, p := range parts {
		out = append(out, &types.Chunk{Content: p, ChunkIndex: i, ChunkType: types.ChunkTypeText})
	}
	return out
}

// --- tests -------------------------------------------------------------

func TestSKSStartReturnsFirstQuestion(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"为什么这个服务要先启动依赖？"}, textChunks("启动步骤：先启动数据库"))
	ctx := context.Background()
	ctx = types.WithExecutionTenant(ctx, 1)

	dto, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusActive, dto.Status)
	require.Equal(t, 1, dto.TurnCount)
	require.Len(t, dto.Messages, 1)
	require.Equal(t, types.SKSKindQuestion, dto.Messages[0].Kind)
	require.False(t, dto.CanFinalize)
}

func TestSKSStartRejectsUnparsed(t *testing.T) {
	creator := &fakeManualCreator{}
	svc := NewSituationalKnowledgeService(
		newMemSKSRepo(),
		fakeKnowledgeGetter{k: &types.Knowledge{ID: "k1", KnowledgeBaseID: "kb1", ParseStatus: types.ParseStatusProcessing}},
		fakeKBGetter{kb: &types.KnowledgeBase{ID: "kb1", TenantID: 1, SummaryModelID: "m1"}},
		fakeChunkLister{chunks: textChunks("x")},
		fakeModelResolver{m: &fakeChat{}},
		creator,
	)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	_, err := svc.Start(ctx, "kb1", "k1")
	require.Error(t, err)
	require.Contains(t, err.Error(), "尚未解析完成")
}

func TestSKSAnswerCompletesWhenModelSaysDone(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"问题一？", `{"done":true,"question":""}`}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)

	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)

	dto, err := svc.Answer(ctx, "kb1", "k1", started.SessionID, "因为历史原因")
	require.NoError(t, err)
	require.Equal(t, types.SKSStatusCompleted, dto.Status)
	require.True(t, dto.CanFinalize)
	// last message must be the completion notice
	last := dto.Messages[len(dto.Messages)-1]
	require.Equal(t, types.SKSKindNotice, last.Kind)
	require.Contains(t, last.Content, "提取完成")
}

func TestSKSAnswerHardCapAtMaxTurns(t *testing.T) {
	// Model always wants to keep asking; the server must stop at 5.
	replies := []string{"q1", "q2", "q3", "q4", "q5", "q6", "q7"}
	svc, _ := newTestSKS(t, replies, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)
	require.Equal(t, 1, started.TurnCount)

	dto := started
	for dto.Status == types.SKSStatusActive {
		dto, err = svc.Answer(ctx, "kb1", "k1", dto.SessionID, "回答")
		require.NoError(t, err)
	}
	require.Equal(t, types.SKSStatusCompleted, dto.Status)
	require.Equal(t, 5, dto.TurnCount)
}

func TestSKSAnswerPersistsBeforeNextQuestionFails(t *testing.T) {
	// The first Chat (askFirstQuestion) succeeds; the second (askNext) fails.
	repo := newMemSKSRepo()
	creator := &fakeManualCreator{}
	model := &fakeChat{replies: []string{"第一个问题？"}, errAfter: 1}
	svc := NewSituationalKnowledgeService(
		repo,
		fakeKnowledgeGetter{k: &types.Knowledge{ID: "k1", KnowledgeBaseID: "kb1", Title: "部署手册.md", FileName: "部署手册.md", FolderPath: "ops", ParseStatus: types.ParseStatusCompleted}},
		fakeKBGetter{kb: &types.KnowledgeBase{ID: "kb1", TenantID: 1, SummaryModelID: "m1"}},
		fakeChunkLister{chunks: textChunks("正文")},
		fakeModelResolver{m: model},
		creator,
	)
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)

	// The next-question call fails, so Answer returns an error...
	_, err = svc.Answer(ctx, "kb1", "k1", started.SessionID, "因为历史原因")
	require.Error(t, err)

	// ...but the answer is already persisted and the session is still active.
	row := repo.rows[started.SessionID]
	require.NotNil(t, row)
	require.Equal(t, types.SKSStatusActive, row.Status)
	msgs, gerr := row.GetMessages()
	require.NoError(t, gerr)
	require.Equal(t, types.SKSKindAnswer, msgs[len(msgs)-1].Kind)
	require.Equal(t, "因为历史原因", msgs[len(msgs)-1].Content)

	// A retry overwrites the trailing answer instead of duplicating it.
	answerCount := 0
	for _, m := range msgs {
		if m.Kind == types.SKSKindAnswer {
			answerCount++
		}
	}
	require.Equal(t, 1, answerCount)
	_, _ = svc.Answer(ctx, "kb1", "k1", started.SessionID, "因为历史原因（补充）")
	msgs2, _ := repo.rows[started.SessionID].GetMessages()
	answerCount = 0
	for _, m := range msgs2 {
		if m.Kind == types.SKSKindAnswer {
			answerCount++
			require.Equal(t, "因为历史原因（补充）", m.Content)
		}
	}
	require.Equal(t, 1, answerCount, "retry must not duplicate the answer message")
}

func TestSKSAnswerRejectsOverlongText(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"q1"}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)

	long := strings.Repeat("啊", types.SKSMaxAnswerLength+1)
	_, err = svc.Answer(ctx, "kb1", "k1", started.SessionID, long)
	require.Error(t, err)
	require.Contains(t, err.Error(), "过长")
}

func TestSKSGetRejectsSessionFromAnotherKB(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"q1"}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)

	// The session belongs to kb1; asking for it under a different KB must 404.
	_, err = svc.Get(ctx, "other-kb", "k1", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "会话不存在")

	// The correct KB still restores it.
	dto, err := svc.Get(ctx, "kb1", "k1", "")
	require.NoError(t, err)
	require.Equal(t, started.SessionID, dto.SessionID)
}

func TestSKSFinalizeCreatesManualEntryInSameFolder(t *testing.T) {
	svc, creator := newTestSKS(t, []string{"q1", `{"done":true,"question":""}`, "## 情境背景\n因为历史原因"}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, err := svc.Start(ctx, "kb1", "k1")
	require.NoError(t, err)
	_, err = svc.Answer(ctx, "kb1", "k1", started.SessionID, "回答")
	require.NoError(t, err)

	res, err := svc.Finalize(ctx, "kb1", "k1", started.SessionID)
	require.NoError(t, err)
	require.Equal(t, "gen-1", res.KnowledgeID)
	require.Equal(t, "部署手册情境判断知识", res.Title)
	require.Equal(t, "ops", creator.last.FolderPath)
	require.Equal(t, "publish", creator.last.Status)
	require.Contains(t, creator.last.Content, "情境背景")
}

func TestSKSFinalizeIdempotent(t *testing.T) {
	svc, _ := newTestSKS(t, []string{"q1", `{"done":true,"question":""}`, "整理稿"}, textChunks("正文"))
	ctx := types.WithExecutionTenant(context.Background(), 1)
	started, _ := svc.Start(ctx, "kb1", "k1")
	_, _ = svc.Answer(ctx, "kb1", "k1", started.SessionID, "回答")
	first, err := svc.Finalize(ctx, "kb1", "k1", started.SessionID)
	require.NoError(t, err)
	second, err := svc.Finalize(ctx, "kb1", "k1", started.SessionID)
	require.NoError(t, err)
	require.Equal(t, first.KnowledgeID, second.KnowledgeID)
}

func TestParseAnswerDecisionFallback(t *testing.T) {
	done, q := parseAnswerDecision("这不是JSON\n第二行")
	require.False(t, done)
	require.Equal(t, "这不是JSON", q)
	done, q = parseAnswerDecision("```json\n{\"done\":true,\"question\":\"\"}\n```")
	require.True(t, done)
	require.Equal(t, "", q)
}

func TestSituationalTitle(t *testing.T) {
	require.Equal(t, "部署手册情境判断知识", situationalTitle("部署手册.md"))
	require.Equal(t, "文档情境判断知识", situationalTitle(""))
	require.True(t, strings.HasSuffix(situationalTitle("a.tar.gz"), "情境判断知识"))
}
