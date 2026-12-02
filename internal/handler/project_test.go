package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeProjectService struct {
	created *types.Project
}

func (f *fakeProjectService) CreateProject(ctx context.Context, tenantID uint64, createdBy, name, description, color string) (*types.Project, error) {
	f.created = &types.Project{ID: "p1", TenantID: tenantID, Name: name}
	return f.created, nil
}
func (f *fakeProjectService) GetProject(ctx context.Context, id string, tenantID uint64) (*types.Project, error) {
	return &types.Project{ID: id, TenantID: tenantID}, nil
}
func (f *fakeProjectService) ListProjects(ctx context.Context, tenantID uint64) ([]*types.Project, error) {
	return []*types.Project{{ID: "p1", TenantID: tenantID}}, nil
}
func (f *fakeProjectService) UpdateProject(ctx context.Context, id string, tenantID uint64, name, description, color string) (*types.Project, error) {
	return &types.Project{ID: id, TenantID: tenantID, Name: name}, nil
}
func (f *fakeProjectService) DeleteProject(ctx context.Context, id string, tenantID uint64) error { return nil }

func TestCreateProjectHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &fakeProjectService{}
	h := NewProjectHandler(svc)
	r := gin.New()
	r.POST("/projects", func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
		c.Set(types.UserIDContextKey.String(), "user-1")
		h.CreateProject(c)
	})
	body, _ := json.Marshal(map[string]string{"name": "Alpha"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/projects", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "Alpha", svc.created.Name)
	require.Equal(t, uint64(7), svc.created.TenantID)
}
