package handler

import (
	"context"
	"fmt"
	"net/http"
	"path"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// UniversalDocHandler exposes universal-document batch endpoints.
type UniversalDocHandler struct {
	svc interfaces.UniversalDocService
}

// NewUniversalDocHandler constructs a UniversalDocHandler.
func NewUniversalDocHandler(svc interfaces.UniversalDocService) *UniversalDocHandler {
	return &UniversalDocHandler{svc: svc}
}

func (h *UniversalDocHandler) tenantID(c *gin.Context) uint64 {
	return c.GetUint64(types.TenantIDContextKey.String())
}

func (h *UniversalDocHandler) userID(c *gin.Context) string {
	return c.GetString(types.UserIDContextKey.String())
}

// ctx pins the execution tenant so CreateKnowledgeFromFile (which reads
// TenantIDContextKey + TenantInfoContextKey) and DeleteKnowledge resolve
// storage/tenant exactly like the KB upload handler does.
func (h *UniversalDocHandler) ctx(c *gin.Context) context.Context {
	return types.WithExecutionTenant(c.Request.Context(), h.tenantID(c))
}

func (h *UniversalDocHandler) ListBatches(c *gin.Context) {
	views, err := h.svc.ListBatches(h.ctx(c), h.tenantID(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

func (h *UniversalDocHandler) UploadFile(c *gin.Context) {
	file, err := c.FormFile("file")
	if err != nil {
		_ = c.Error(err)
		return
	}
	batch, err := h.svc.CreateFileBatch(h.ctx(c), h.tenantID(c), h.userID(c), file, c.PostForm("fileName"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": batch})
}

func (h *UniversalDocHandler) UploadFolder(c *gin.Context) {
	form, err := c.MultipartForm()
	if err != nil {
		_ = c.Error(err)
		return
	}
	files := form.File["file"]
	relPaths := form.Value["relativePath"]
	if len(files) == 0 {
		_ = c.Error(fmt.Errorf("no files in folder upload"))
		return
	}
	if len(relPaths) != len(files) {
		_ = c.Error(fmt.Errorf("relativePath count mismatch"))
		return
	}
	folderName := c.PostForm("folderName")
	if folderName == "" && len(relPaths) > 0 {
		folderName = path.Base(path.Dir(relPaths[0]))
	}
	batch, err := h.svc.CreateFolderBatch(h.ctx(c), h.tenantID(c), h.userID(c), files, relPaths, folderName)
	if err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": batch})
}

type setBindingsBody struct {
	TargetKBIDs []string `json:"target_kb_ids"`
}

func (h *UniversalDocHandler) SetBindings(c *gin.Context) {
	var body setBindingsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(err)
		return
	}
	if err := h.svc.SetBindings(h.ctx(c), h.tenantID(c), c.Param("batchId"), body.TargetKBIDs); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *UniversalDocHandler) DeleteBatch(c *gin.Context) {
	if err := h.svc.DeleteBatch(h.ctx(c), h.tenantID(c), c.Param("batchId")); err != nil {
		_ = c.Error(err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
