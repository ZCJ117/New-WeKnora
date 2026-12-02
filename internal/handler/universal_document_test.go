package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUniversalDocService struct {
	interfaces.UniversalDocService
	listView []*types.UniversalDocBatchView
}

func (s *stubUniversalDocService) ListBatches(_ context.Context, _ uint64) ([]*types.UniversalDocBatchView, error) {
	return s.listView, nil
}

func TestUniversalDocHandler_ListBatches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUniversalDocHandler(&stubUniversalDocService{
		listView: []*types.UniversalDocBatchView{{ID: "b1", DisplayName: "a.md", BatchKind: "file"}},
	})
	r := gin.New()
	r.GET("/universal-docs", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		h.ListBatches(c)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/universal-docs", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Success bool                           `json:"success"`
		Data    []*types.UniversalDocBatchView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.True(t, body.Success)
	assert.Len(t, body.Data, 1)
}
