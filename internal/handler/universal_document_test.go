package handler

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path"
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
	listView        []*types.UniversalDocBatchView
	batch           *types.UniversalDocBatch
	batchPermission types.OrgMemberRole
	docs            []*types.UniversalDocDocumentView
	createErr       error
}

func (s *stubUniversalDocService) ListBatches(
	_ context.Context, _ types.Caller,
) ([]*types.UniversalDocBatchView, error) {
	return s.listView, nil
}

func (s *stubUniversalDocService) GetVisibleBatch(
	_ context.Context, _ types.Caller, _ string,
) (*types.UniversalDocBatch, types.OrgMemberRole, error) {
	permission := s.batchPermission
	if !permission.IsValid() {
		permission = types.OrgRoleAdmin
	}
	return s.batch, permission, nil
}

func (s *stubUniversalDocService) ListBatchDocuments(
	_ context.Context, _ types.Caller, _ string,
) ([]*types.UniversalDocDocumentView, error) {
	return s.docs, nil
}

func (s *stubUniversalDocService) CreateFileBatch(
	_ context.Context, _ uint64, _ string, _ *multipart.FileHeader, _ string,
) (*types.UniversalDocBatch, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}
	return &types.UniversalDocBatch{ID: "b1", BatchKind: types.UniversalDocBatchKindFile}, nil
}

func TestUniversalDocHandler_ListBatches(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewUniversalDocHandler(&stubUniversalDocService{
		listView: []*types.UniversalDocBatchView{{ID: "b1", DisplayName: "a.md", BatchKind: "file"}},
	}, nil, nil, nil)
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
	h := NewUniversalDocHandler(&stubUniversalDocService{}, nil, nil, nil)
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

	h := NewUniversalDocHandler(&stubUniversalDocService{}, nil, nil, nil)
	r := newUniversalDocErrorRouter(http.MethodPost, "/universal-docs/folder", h.UploadFolder)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/universal-docs/folder", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUniversalDocHandler_SetBindings_InvalidJSONIs400(t *testing.T) {
	h := NewUniversalDocHandler(&stubUniversalDocService{}, nil, nil, nil)
	r := newUniversalDocErrorRouter(http.MethodPut, "/universal-docs/:batchId/bindings", h.SetBindings)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(
		http.MethodPut, "/universal-docs/b1/bindings", strings.NewReader("{not json"),
	)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}

// newUniversalDocDownloadRouter mounts DownloadBatch under ErrorHandler with a
// tenant on both the gin context and the request context (the handler pins the
// execution tenant the same way in production).
func newUniversalDocDownloadRouter(t *testing.T, svc *stubUniversalDocService, kg interfaces.KnowledgeService) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := NewUniversalDocHandler(svc, kg, nil, nil)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.GET("/universal-docs/:batchId/download", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		h.DownloadBatch(c)
	})
	return r
}

func TestUniversalDocHandler_DownloadBatch_FolderZIPKeepsStructure(t *testing.T) {
	svc := &stubUniversalDocService{
		batch: &types.UniversalDocBatch{
			ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder, DisplayName: "资料",
		},
		docs: []*types.UniversalDocDocumentView{
			{ID: "a", FileName: "a.md", RelativePath: "a.md"},
			{ID: "b", FileName: "b.md", RelativePath: path.Join("sub", "b.md")},
		},
	}
	// The knowledge stub is the one the KB batch-download tests already use, so
	// the archive is produced by exactly the 本空间 helpers.
	kg := &downloadKnowledgeStub{names: map[string]string{"a": "a.md", "b": "b.md"}}
	r := newUniversalDocDownloadRouter(t, svc, kg)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/universal-docs/b1/download", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "application/zip", w.Header().Get("Content-Type"))
	require.Contains(t, w.Header().Get("Content-Disposition"), "attachment")

	reader, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	require.NoError(t, err)
	names := make([]string, 0, len(reader.File))
	for _, entry := range reader.File {
		names = append(names, entry.Name)
	}
	// The hidden batch root (a UUID) must not leak into the archive; entries are
	// relative to the uploaded folder.
	require.Equal(t, []string{"a.md", "sub/b.md"}, names)
	require.Equal(t, []string{"a", "b"}, kg.opened)
}

func TestUniversalDocHandler_DownloadBatch_EmptyBatchIs400(t *testing.T) {
	svc := &stubUniversalDocService{
		batch: &types.UniversalDocBatch{
			ID: "b1", TenantID: 7, BatchKind: types.UniversalDocBatchKindFolder, DisplayName: "资料",
		},
	}
	r := newUniversalDocDownloadRouter(t, svc, &downloadKnowledgeStub{})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/universal-docs/b1/download", nil)
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
}

// A duplicate upload must surface as the 409 the UI explains, not the generic
// 500 the ErrorHandler would produce for an unmapped error.
func TestUniversalDocHandler_UploadFile_DuplicateIs409(t *testing.T) {
	existing := &types.Knowledge{ID: "k1", FileName: "a.md"}
	svc := &stubUniversalDocService{createErr: types.NewDuplicateFileError(existing)}
	h := NewUniversalDocHandler(svc, nil, nil, nil)
	r := newUniversalDocErrorRouter(http.MethodPost, "/universal-docs/file", h.UploadFile)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "a.md")
	require.NoError(t, err)
	_, err = fw.Write([]byte("# hi"))
	require.NoError(t, err)
	require.NoError(t, mw.Close())

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/universal-docs/file", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "a.md")
}

type stubUniversalUserService struct {
	interfaces.UserService
	users map[string]*types.User
}

func (s *stubUniversalUserService) GetUsersByIDs(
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

type stubUniversalTenantService struct {
	interfaces.TenantService
	tenants map[uint64]*types.Tenant
}

func (s *stubUniversalTenantService) GetTenantsByIDs(
	_ context.Context, ids []uint64,
) (map[uint64]*types.Tenant, error) {
	out := map[uint64]*types.Tenant{}
	for _, id := range ids {
		if tenant := s.tenants[id]; tenant != nil {
			out[id] = tenant
		}
	}
	return out, nil
}

func newUniversalDocListRouter(h *UniversalDocHandler) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.ErrorHandler())
	r.GET("/universal-docs", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "u-7")
		h.ListBatches(c)
	})
	r.GET("/universal-docs/:batchId/documents", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "u-7")
		h.ListBatchDocuments(c)
	})
	return r
}

func TestUniversalDocHandler_ListBatches_FillsNames(t *testing.T) {
	svc := &stubUniversalDocService{listView: []*types.UniversalDocBatchView{{
		ID: "b1", DisplayName: "a.md", CreatorID: "u1", OwnerTenantID: 2,
	}}}
	h := NewUniversalDocHandler(svc, nil,
		&stubUniversalUserService{users: map[string]*types.User{
			"u1": {ID: "u1", Username: "alice"},
		}},
		&stubUniversalTenantService{tenants: map[uint64]*types.Tenant{
			2: {ID: 2, Name: "Beta"},
		}},
	)
	r := newUniversalDocListRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/universal-docs", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []*types.UniversalDocBatchView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	assert.Equal(t, "alice", body.Data[0].CreatorName)
	assert.Equal(t, "Beta", body.Data[0].OwnerTenantName)
}

func TestUniversalDocHandler_ListBatchDocuments_FillsUploaderName(t *testing.T) {
	svc := &stubUniversalDocService{docs: []*types.UniversalDocDocumentView{
		{ID: "ud1", FileName: "a.md", UploaderID: "u1"},
	}}
	h := NewUniversalDocHandler(svc, nil,
		&stubUniversalUserService{users: map[string]*types.User{
			"u1": {ID: "u1", Username: "alice"},
		}}, nil,
	)
	r := newUniversalDocListRouter(h)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/universal-docs/b1/documents", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var body struct {
		Data []*types.UniversalDocDocumentView `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Data, 1)
	assert.Equal(t, "alice", body.Data[0].UploaderName)
}

func TestUniversalDocHandler_DownloadBatch_ForeignViewerForbidden(t *testing.T) {
	svc := &stubUniversalDocService{
		batch: &types.UniversalDocBatch{
			ID: "b1", TenantID: 9, BatchKind: types.UniversalDocBatchKindFile, DisplayName: "a.md",
		},
		batchPermission: types.OrgRoleViewer,
	}
	r := newUniversalDocDownloadRouter(t, svc, nil)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/universal-docs/b1/download", nil))

	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}
