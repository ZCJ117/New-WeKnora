package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/errors"
	middleware "github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type stubSKS struct {
	start    func(ctx context.Context, kbID, kid string) (*types.SituationalSessionDTO, error)
	answer   func(ctx context.Context, kbID, kid, sid, a string) (*types.SituationalSessionDTO, error)
	finalize func(ctx context.Context, kbID, kid, sid string) (*types.SituationalFinalizeResult, error)
	cancel   func(ctx context.Context, kbID, kid, sid string) error
	get      func(ctx context.Context, kbID, kid, sid string) (*types.SituationalSessionDTO, error)
}

func (s *stubSKS) Start(ctx context.Context, kbID, kid string) (*types.SituationalSessionDTO, error) {
	return s.start(ctx, kbID, kid)
}
func (s *stubSKS) Answer(ctx context.Context, kbID, kid, sid, a string) (*types.SituationalSessionDTO, error) {
	return s.answer(ctx, kbID, kid, sid, a)
}
func (s *stubSKS) Finalize(ctx context.Context, kbID, kid, sid string) (*types.SituationalFinalizeResult, error) {
	return s.finalize(ctx, kbID, kid, sid)
}
func (s *stubSKS) Cancel(ctx context.Context, kbID, kid, sid string) error {
	return s.cancel(ctx, kbID, kid, sid)
}
func (s *stubSKS) Get(ctx context.Context, kbID, kid, sid string) (*types.SituationalSessionDTO, error) {
	return s.get(ctx, kbID, kid, sid)
}

func newSKSRouter(svc *stubSKS) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) { c.Set(types.TenantIDContextKey.String(), uint64(1)); c.Next() })
	h := &KnowledgeHandler{situationalService: svc}
	base := "/knowledge-bases/:id/knowledge/situational-knowledge/:knowledge_id"
	r.POST(base+"/start", h.StartSituationalSession)
	r.POST(base+"/:session_id/answer", h.AnswerSituationalQuestion)
	r.POST(base+"/:session_id/finalize", h.FinalizeSituationalSession)
	r.DELETE(base+"/:session_id", h.CancelSituationalSession)
	r.GET(base, h.GetSituationalSession)
	return r
}

func TestSKSHandlerStartOK(t *testing.T) {
	svc := &stubSKS{start: func(_ context.Context, kbID, kid string) (*types.SituationalSessionDTO, error) {
		return &types.SituationalSessionDTO{SessionID: "s1", Status: "active", TurnCount: 1, MaxTurns: 5}, nil
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb1/knowledge/situational-knowledge/k1/start", nil)
	newSKSRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"session_id":"s1"`) {
		t.Fatalf("got %d body=%s", w.Code, w.Body.String())
	}
}

func TestSKSHandlerStartMapsConflict(t *testing.T) {
	svc := &stubSKS{start: func(context.Context, string, string) (*types.SituationalSessionDTO, error) {
		return nil, errors.NewConflictError("文档尚未解析完成")
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/knowledge-bases/kb1/knowledge/situational-knowledge/k1/start", nil)
	newSKSRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestSKSHandlerAnswerRequiresBody(t *testing.T) {
	svc := &stubSKS{answer: func(_ context.Context, _, _, _, a string) (*types.SituationalSessionDTO, error) {
		if a != "因为历史原因" {
			t.Fatalf("answer not parsed: %q", a)
		}
		return &types.SituationalSessionDTO{SessionID: "s1", Status: "completed"}, nil
	}}
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost,
		"/knowledge-bases/kb1/knowledge/situational-knowledge/k1/s1/answer",
		strings.NewReader(`{"answer":"因为历史原因"}`))
	req.Header.Set("Content-Type", "application/json")
	newSKSRouter(svc).ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("got %d body=%s", w.Code, w.Body.String())
	}
}
