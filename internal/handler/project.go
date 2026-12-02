package handler

import (
	"net/http"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// ProjectHandler exposes project CRUD endpoints.
type ProjectHandler struct {
	svc interfaces.ProjectService
}

// NewProjectHandler constructs a ProjectHandler.
func NewProjectHandler(svc interfaces.ProjectService) *ProjectHandler {
	return &ProjectHandler{svc: svc}
}

type projectBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

func (h *ProjectHandler) tenantID(c *gin.Context) uint64 {
	return c.GetUint64(types.TenantIDContextKey.String())
}

func (h *ProjectHandler) callerUserID(c *gin.Context) string {
	return c.GetString(types.UserIDContextKey.String())
}

func (h *ProjectHandler) CreateProject(c *gin.Context) {
	var body projectBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		return
	}
	p, err := h.svc.CreateProject(c.Request.Context(), h.tenantID(c), h.callerUserID(c),
		body.Name, body.Description, body.Color)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": p})
}

func (h *ProjectHandler) ListProjects(c *gin.Context) {
	ps, err := h.svc.ListProjects(c.Request.Context(), h.tenantID(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": ps})
}

func (h *ProjectHandler) GetProject(c *gin.Context) {
	p, err := h.svc.GetProject(c.Request.Context(), c.Param("id"), h.tenantID(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": p})
}

func (h *ProjectHandler) UpdateProject(c *gin.Context) {
	var body projectBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		return
	}
	p, err := h.svc.UpdateProject(c.Request.Context(), c.Param("id"), h.tenantID(c),
		body.Name, body.Description, body.Color)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": p})
}

func (h *ProjectHandler) DeleteProject(c *gin.Context) {
	if err := h.svc.DeleteProject(c.Request.Context(), c.Param("id"), h.tenantID(c)); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
