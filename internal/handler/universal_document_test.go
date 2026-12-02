package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/middleware"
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

// newUniversalDocErrorRouter mounts the given handler on ErrorHandler so an
// AppError surfaces as its HTTP status instead of a bare 200.
func newUniversalDocErrorRouter(method, route string, h gin.HandlerFunc) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.Handle(method, route, func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		h(c)
	})
	return r
}

func TestUniversalDocHandler_UploadFile_MissingFileIs400(t *testing.T) {
	h := NewUniversalDocHandler(&stubUniversalDocService{})
	r := newUniversalDocErrorRouter(http.MethodPost, "/universal-docs/file", h.UploadFile)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/universal-docs/file", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUniversalDocHandler_UploadFolder_NoFilesIs400(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(t, mw.WriteField("folderName", "docs"))
	require.NoError(t, mw.Close())

	h := NewUniversalDocHandler(&stubUniversalDocService{})
	r := newUniversalDocErrorRouter(http.MethodPost, "/universal-docs/folder", h.UploadFolder)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/universal-docs/folder", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUniversalDocHandler_SetBindings_InvalidJSONIs400(t *testing.T) {
	h := NewUniversalDocHandler(&stubUniversalDocService{})
	r := newUniversalDocErrorRouter(http.MethodPut, "/universal-docs/:batchId/bindings", h.SetBindings)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut, "/universal-docs/b1/bindings", strings.NewReader("{not json"),
	)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}
