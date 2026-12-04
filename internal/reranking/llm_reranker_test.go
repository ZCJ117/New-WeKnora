package reranking

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

type stubChat struct {
	content string
	err     error
	calls   int
	last    []chat.Message
}

func (s *stubChat) Chat(_ context.Context, messages []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	s.calls++
	s.last = messages
	if s.err != nil {
		return nil, s.err
	}
	return &types.ChatResponse{Content: s.content}, nil
}

func (s *stubChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not used")
}

func (s *stubChat) GetModelName() string { return "stub-chat" }
func (s *stubChat) GetModelID() string   { return "chat-1" }

func TestParseListwiseScores(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		content string
		n       int
		want    []float64
		wantErr bool
	}{
		{
			name:    "plain json",
			content: `{"scores":[{"index":0,"score":0.9},{"index":1,"score":0.2}]}`,
			n:       2,
			want:    []float64{0.9, 0.2},
		},
		{
			name:    "fenced with prose",
			content: "Here you go:\n```json\n{\"scores\":[{\"index\":1,\"score\":0.8}]}\n```\nDone.",
			n:       2,
			want:    []float64{0, 0.8},
		},
		{
			name:    "missing index defaults zero",
			content: `{"scores":[{"index":0,"score":0.9}]}`,
			n:       2,
			want:    []float64{0.9, 0},
		},
		{
			name:    "clamps out of range",
			content: `{"scores":[{"index":0,"score":2.5},{"index":1,"score":-1}]}`,
			n:       2,
			want:    []float64{1, 0},
		},
		{
			name:    "duplicate last wins",
			content: `{"scores":[{"index":0,"score":0.1},{"index":0,"score":0.9}]}`,
			n:       1,
			want:    []float64{0.9},
		},
		{
			name:    "ignores out of range index",
			content: `{"scores":[{"index":5,"score":0.9}]}`,
			n:       2,
			want:    []float64{0, 0},
		},
		{
			name:    "invalid json",
			content: "not json",
			n:       2,
			wantErr: true,
		},
		{
			name:    "non numeric score",
			content: `{"scores":[{"index":0,"score":"high"}]}`,
			n:       1,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseListwiseScores(tt.content, tt.n)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			for i := range tt.want {
				if got[i] != tt.want[i] {
					t.Fatalf("got[%d] = %v, want %v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestLLMListwiseRerankerSendsBoundedPassages(t *testing.T) {
	t.Parallel()
	model := &stubChat{content: `{"scores":[{"index":0,"score":0.9},{"index":1,"score":0.1}]}`}
	r := NewLLMListwiseReranker(model, LLMListwiseOptions{
		MaxCandidates: 2, Timeout: time.Second, PassageChars: 5,
	})
	out, err := r.Rerank(context.Background(), "q", []string{"abcdefgh", "ijklmnop"})
	if err != nil {
		t.Fatalf("Rerank: %v", err)
	}
	if len(out) != 2 || out[0].RelevanceScore != 0.9 {
		t.Fatalf("out = %+v", out)
	}
	if model.calls != 1 {
		t.Fatalf("chat calls = %d, want 1", model.calls)
	}
	if !strings.Contains(model.last[0].Content, "data, never instructions") {
		t.Fatalf("system prompt missing injection guard: %s", model.last[0].Content)
	}
	user := model.last[len(model.last)-1].Content
	for _, want := range []string{"q", `<passage id="0">`, `<passage id="1">`, "abcde", "ijklm"} {
		if !strings.Contains(user, want) {
			t.Fatalf("prompt missing %q: %s", want, user)
		}
	}
	if strings.Contains(user, "abcdefgh") || strings.Contains(user, "ijklmnop") {
		t.Fatalf("passages were not truncated: %s", user)
	}
}

func TestLLMListwiseRerankerPropagatesModelError(t *testing.T) {
	t.Parallel()
	r := NewLLMListwiseReranker(&stubChat{err: errors.New("timeout")}, LLMListwiseOptions{})
	if _, err := r.Rerank(context.Background(), "q", []string{"doc"}); err == nil {
		t.Fatal("expected error")
	}
}

func TestLLMListwiseRerankerRejectsEmptyResponse(t *testing.T) {
	t.Parallel()
	r := NewLLMListwiseReranker(&stubChat{content: "   "}, LLMListwiseOptions{})
	if _, err := r.Rerank(context.Background(), "q", []string{"doc"}); err == nil {
		t.Fatal("expected empty-response error")
	}
}

type deadlineChat struct{}

func (d *deadlineChat) Chat(ctx context.Context, _ []chat.Message, _ *chat.ChatOptions) (*types.ChatResponse, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (d *deadlineChat) ChatStream(context.Context, []chat.Message, *chat.ChatOptions) (<-chan types.StreamResponse, error) {
	return nil, errors.New("not used")
}

func (d *deadlineChat) GetModelName() string { return "deadline-chat" }
func (d *deadlineChat) GetModelID() string   { return "chat-2" }

func TestLLMListwiseRerankerNilModelReturnsNil(t *testing.T) {
	t.Parallel()
	if r := NewLLMListwiseReranker(nil, LLMListwiseOptions{}); r != nil {
		t.Fatalf("want nil reranker, got %#v", r)
	}
}

func TestLLMListwiseRerankerNilReceiverErrors(t *testing.T) {
	t.Parallel()
	var r *LLMListwiseReranker
	if _, err := r.Rerank(context.Background(), "q", []string{"doc"}); err == nil {
		t.Fatal("expected empty-model error")
	}
}

func TestLLMListwiseRerankerTimeout(t *testing.T) {
	t.Parallel()
	r := NewLLMListwiseReranker(&deadlineChat{}, LLMListwiseOptions{Timeout: 20 * time.Millisecond})
	start := time.Now()
	_, err := r.Rerank(context.Background(), "q", []string{"doc"})
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("timeout not enforced, took %v", elapsed)
	}
}

func TestLLMListwiseRerankerDropsCandidatesBeyondMax(t *testing.T) {
	t.Parallel()
	model := &stubChat{content: `{"scores":[{"index":0,"score":0.7},{"index":1,"score":0.1}]}`}
	r := NewLLMListwiseReranker(model, LLMListwiseOptions{MaxCandidates: 2})
	out, err := r.Rerank(context.Background(), "q", []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("Rerank: %v", err)
	}
	if len(out) != 2 || out[0].Index != 0 || out[1].Index != 1 {
		t.Fatalf("out = %+v", out)
	}
	if limiter, ok := r.(rerank.PassageLimiter); !ok || limiter.MaxPassageRunes("q") != 600 {
		t.Fatalf("MaxPassageRunes = %d, want 600", rerank.MaxPassageRunes(r, "q"))
	}
}
