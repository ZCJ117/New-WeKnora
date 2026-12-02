package handler

import (
	"context"
	"fmt"
	"net/http"
	"path"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
)

// universalBindingsJSONMaxBytes caps a SetBindings body; the payload is just a
// list of knowledge-base IDs, so 64 KiB is far above any legal request.
const universalBindingsJSONMaxBytes = 64 << 10

// universalFolderBodyMultiplier sizes the pre-parse body cap for folder
// uploads. A folder request carries many individually-capped files, so the
// single-file budget is multiplied by a bounded factor instead of applying a
// per-file cap after the whole body has already been buffered.
const universalFolderBodyMultiplier = 10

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
	// Cap the body before multipart parsing; see limitUploadBody for why the
	// check cannot live after FormFile.
	maxSizeMB := utils.GetMaxFileSizeMB()
	maxSize := maxSizeMB * 1024 * 1024
	limitUploadBody(c, maxSize)

	file, err := c.FormFile("file")
	if err != nil {
		if isRequestBodyTooLarge(err) {
			_ = c.Error(errors.NewBadRequestError(fmt.Sprintf("File size cannot exceed %dMB", maxSizeMB)))
			return
		}
		_ = c.Error(errors.NewBadRequestError("File upload failed").WithDetails(err.Error()))
		return
	}
	if file.Size > maxSize {
		_ = c.Error(errors.NewBadRequestError(fmt.Sprintf("File size cannot exceed %dMB", maxSizeMB)))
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
	// Cap the body before multipart parsing; see limitUploadBody for why the
	// check cannot live after MultipartForm. A folder carries many files, so
	// the body cap is the per-file budget times the folder multiplier.
	maxSizeMB := utils.GetMaxFileSizeMB()
	maxSize := maxSizeMB * 1024 * 1024
	limitUploadBody(c, maxSize*universalFolderBodyMultiplier)

	form, err := c.MultipartForm()
	if err != nil {
		if isRequestBodyTooLarge(err) {
			_ = c.Error(errors.NewBadRequestError("Folder upload exceeds the allowed size"))
			return
		}
		_ = c.Error(errors.NewBadRequestError("Folder upload failed").WithDetails(err.Error()))
		return
	}
	files := form.File["file"]
	relPaths := form.Value["relativePath"]
	if len(files) == 0 {
		_ = c.Error(errors.NewBadRequestError("No files in folder upload"))
		return
	}
	if len(relPaths) != len(files) {
		_ = c.Error(errors.NewBadRequestError("relativePath count mismatch"))
		return
	}
	for _, file := range files {
		if file.Size > maxSize {
			_ = c.Error(errors.NewBadRequestError(fmt.Sprintf("File size cannot exceed %dMB", maxSizeMB)))
			return
		}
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
	limitJSONBody(c, universalBindingsJSONMaxBytes)
	var body setBindingsBody
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(errors.NewBadRequestError("Invalid request body").WithDetails(err.Error()))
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
