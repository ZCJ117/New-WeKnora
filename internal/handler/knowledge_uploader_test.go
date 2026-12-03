package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUploaderKGService struct {
	interfaces.KnowledgeService
	rows []*types.Knowledge
}

func (s *stubUploaderKGService) ListPagedKnowledgeByKnowledgeBaseID(
	_ context.Context, _ string, page *types.Pagination, _ types.KnowledgeListFilter,
) (*types.PageResult, error) {
	return types.NewPageResult(int64(len(s.rows)), page, s.rows), nil
}

type stubUploaderUserService struct {
	interfaces.UserService
	users map[string]*types.User
}

func (s *stubUploaderUserService) GetUsersByIDs(
	_ context.Context, ids []string,
) (map[string]*types.User, error) {
	out := map[string]*types.User{}
	for _, id := range ids {
		if u := s.users[id]; u != nil {
			out[id] = u
		}
	}
	return out, nil
}

func TestListKnowledge_FillsUploaderName(t *testing.T) {
	gin.SetMode(gin.TestMode)
	kg := &stubUploaderKGService{rows: []*types.Knowledge{
		{ID: "k1", TenantID: 1, KnowledgeBaseID: "kb-1", FileName: "a.md", UploaderID: "u1"},
		{ID: "k2", TenantID: 1, KnowledgeBaseID: "kb-1", FileName: "b.md"},
	}}
	h := &KnowledgeHandler{
		kbService: &stubFolderKBService{},
		kgService: kg,
		userSvc: &stubUploaderUserService{users: map[string]*types.User{
			"u1": {ID: "u1", Username: "alice"},
		}},
	}
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Use(func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(1))
		c.Set(types.UserIDContextKey.String(), "u-test")
		c.Next()
	})
	r.GET("/knowledge-bases/:id/knowledge", h.ListKnowledge)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge-bases/kb-1/knowledge", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []*types.Knowledge `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 2)
	assert.Equal(t, "alice", body.Data[0].UploaderName)
	assert.Empty(t, body.Data[1].UploaderName)
}
