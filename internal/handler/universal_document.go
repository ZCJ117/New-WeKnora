package handler

import (
	"context"
	stderrors "errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/filetransport"
	"github.com/Tencent/WeKnora/internal/logger"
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
	// knowledgeService backs the batch download: the archive helper streams the
	// original stored files of the hidden universal KB the same way the
	// knowledge-base batch download does.
	knowledgeService interfaces.KnowledgeService
	// userSvc / tenantService fill creator, uploader and owner-workspace names
	// on list responses; both are optional (nil leaves the names empty).
	userSvc       interfaces.UserService
	tenantService interfaces.TenantService
}

// NewUniversalDocHandler constructs a UniversalDocHandler.
func NewUniversalDocHandler(
	svc interfaces.UniversalDocService,
	knowledgeService interfaces.KnowledgeService,
	userSvc interfaces.UserService,
	tenantService interfaces.TenantService,
) *UniversalDocHandler {
	return &UniversalDocHandler{
		svc: svc, knowledgeService: knowledgeService,
		userSvc: userSvc, tenantService: tenantService,
	}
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

// caller reconstructs the authenticated caller. Production middleware stores
// it on the request context; direct handler tests only seed gin keys, so fall
// back to those.
func (h *UniversalDocHandler) caller(c *gin.Context) types.Caller {
	caller := types.CallerFromContext(c.Request.Context())
	if caller.TenantID == 0 {
		caller.TenantID = h.tenantID(c)
	}
	if caller.UserID == "" {
		caller.UserID = h.userID(c)
	}
	return caller.Normalize()
}

func (h *UniversalDocHandler) ListBatches(c *gin.Context) {
	ctx := h.ctx(c)
	views, err := h.svc.ListBatches(ctx, h.caller(c))
	if err != nil {
		_ = c.Error(err)
		return
	}
	h.fillBatchNames(ctx, views)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": views})
}

// ListBatchDocuments returns the documents of one visible batch so the UI can
// preview them through the same knowledge endpoints as the knowledge-base
// list.
func (h *UniversalDocHandler) ListBatchDocuments(c *gin.Context) {
	ctx := h.ctx(c)
	docs, err := h.svc.ListBatchDocuments(ctx, h.caller(c), c.Param("batchId"))
	if err != nil {
		_ = c.Error(err)
		return
	}
	h.fillDocumentUploaders(ctx, docs)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": docs})
}

// resolveUserNames batch-fetches user display names; failures are logged and
// left empty so lists stay usable.
func (h *UniversalDocHandler) resolveUserNames(ctx context.Context, ids []string) map[string]*types.User {
	users := map[string]*types.User{}
	if h.userSvc == nil || len(ids) == 0 {
		return users
	}
	resolved, err := h.userSvc.GetUsersByIDs(ctx, ids)
	if err != nil {
		logger.Warnf(ctx, "resolve universal doc user names failed: %v", err)
		return users
	}
	return resolved
}

// fillBatchNames attaches creator and owner-workspace display names. It only
// runs on batches the caller could already read, so the names are never an
// information leak beyond the batch's visibility.
func (h *UniversalDocHandler) fillBatchNames(ctx context.Context, views []*types.UniversalDocBatchView) {
	if len(views) == 0 {
		return
	}
	userIDs := make([]string, 0, len(views))
	userSeen := map[string]bool{}
	tenantIDs := make([]uint64, 0, len(views))
	tenantSeen := map[uint64]bool{}
	for _, view := range views {
		if view == nil {
			continue
		}
		if view.CreatorID != "" && !userSeen[view.CreatorID] {
			userSeen[view.CreatorID] = true
			userIDs = append(userIDs, view.CreatorID)
		}
		if view.OwnerTenantID != 0 && !tenantSeen[view.OwnerTenantID] {
			tenantSeen[view.OwnerTenantID] = true
			tenantIDs = append(tenantIDs, view.OwnerTenantID)
		}
	}
	users := h.resolveUserNames(ctx, userIDs)
	tenants := map[uint64]*types.Tenant{}
	if h.tenantService != nil && len(tenantIDs) > 0 {
		resolved, err := h.tenantService.GetTenantsByIDs(ctx, tenantIDs)
		if err != nil {
			logger.Warnf(ctx, "resolve universal doc owner workspaces failed: %v", err)
		} else {
			tenants = resolved
		}
	}
	for _, view := range views {
		if view == nil {
			continue
		}
		if u := users[view.CreatorID]; u != nil {
			view.CreatorName = u.Username
		}
		if tenant := tenants[view.OwnerTenantID]; tenant != nil {
			view.OwnerTenantName = tenant.Name
		}
	}
}

func (h *UniversalDocHandler) fillDocumentUploaders(
	ctx context.Context, docs []*types.UniversalDocDocumentView,
) {
	if len(docs) == 0 {
		return
	}
	ids := make([]string, 0, len(docs))
	seen := map[string]bool{}
	for _, doc := range docs {
		if doc == nil || doc.UploaderID == "" || seen[doc.UploaderID] {
			continue
		}
		seen[doc.UploaderID] = true
		ids = append(ids, doc.UploaderID)
	}
	users := h.resolveUserNames(ctx, ids)
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		if u := users[doc.UploaderID]; u != nil {
			doc.UploaderName = u.Username
		}
	}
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
		h.writeUploadError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": batch})
}

// writeUploadError maps upload failures onto the same shapes the 本空间 upload
// path uses: a duplicate is a 409 the UI can explain, a storage-quota rejection
// is a user-facing 400, and anything else keeps the shared error mapping. The
// mapping itself lives here (not in the service) so the service keeps returning
// typed domain errors.
func (h *UniversalDocHandler) writeUploadError(c *gin.Context, err error) {
	var dup *types.DuplicateKnowledgeError
	if stderrors.As(err, &dup) {
		message := "文件已存在"
		if dup.Knowledge != nil && dup.Knowledge.FileName != "" {
			message = fmt.Sprintf("文件已存在：%s", dup.Knowledge.FileName)
		}
		_ = c.Error(errors.NewConflictError(message))
		return
	}
	var quota *types.StorageQuotaExceededError
	if stderrors.As(err, &quota) {
		_ = c.Error(errors.NewBadRequestError(quota.Message))
		return
	}
	_ = c.Error(err)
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
		h.writeUploadError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": batch})
}

// DownloadBatch streams one batch as a ZIP. Folder batches keep their inner
// directory structure (relative to the uploaded folder, so the hidden KB's
// per-batch root prefix never leaks into the archive); file batches contain
// their single file. The archive reuses the knowledge-base batch-download
// helpers, so size limits, name sanitising and concurrency guarding match the
// 本空间 download exactly.
func (h *UniversalDocHandler) DownloadBatch(c *gin.Context) {
	ctx := h.ctx(c)
	caller := h.caller(c)
	batchID := c.Param("batchId")

	batch, permission, err := h.svc.GetVisibleBatch(ctx, caller, batchID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	// Original-file download stays editor-level even for published batches;
	// viewers preview through the knowledge endpoints instead.
	if batch.TenantID != caller.TenantID &&
		(!permission.IsValid() || !permission.HasPermission(types.OrgRoleEditor)) {
		_ = c.Error(errors.NewForbiddenError("Permission denied to download this universal document"))
		return
	}
	docs, err := h.svc.ListBatchDocuments(ctx, caller, batchID)
	if err != nil {
		_ = c.Error(err)
		return
	}
	entries := make([]knowledgeDownloadEntry, 0, len(docs))
	for _, doc := range docs {
		folder := ""
		if dir := path.Dir(doc.RelativePath); dir != "." && dir != "/" {
			folder = dir
		}
		entries = append(entries, knowledgeDownloadEntry{ID: doc.ID, FolderPath: folder})
	}
	if len(entries) == 0 {
		_ = c.Error(errors.NewBadRequestError("没有可下载的文件"))
		return
	}
	if !tryAcquireBatchDownloadSlot() {
		_ = c.Error(errors.NewTooManyRequestsError("当前下载任务过多，请稍后重试"))
		return
	}
	defer releaseBatchDownloadSlot()

	// Build the archive in a temp file first so a read failure never returns a
	// truncated ZIP, mirroring BatchDownloadKnowledge.
	archive, err := os.CreateTemp("", "weknora-universal-download-*.zip")
	if err != nil {
		_ = c.Error(errors.NewInternalServerError("无法创建下载压缩包，请稍后重试"))
		return
	}
	archivePath := archive.Name()
	defer func() {
		_ = archive.Close()
		_ = os.Remove(archivePath)
	}()
	if err := writeKnowledgeDownloadArchive(
		types.WithExecutionTenant(ctx, batch.TenantID),
		archive, entries, h.knowledgeService.GetKnowledgeFile, maxBatchDownloadBytes,
	); err != nil {
		mapped := mapKnowledgeDownloadError(err)
		if appErr, ok := errors.IsAppError(mapped); !ok || appErr.HTTPCode >= 500 {
			logger.ErrorWithFields(ctx, err, nil)
		}
		_ = c.Error(mapped)
		return
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		_ = c.Error(errors.NewInternalServerError("无法读取下载压缩包，请稍后重试"))
		return
	}
	filename := sanitizeDownloadFileName(batch.DisplayName)
	if !strings.HasSuffix(strings.ToLower(filename), ".zip") {
		filename += ".zip"
	}
	if err := filetransport.Serve(c.Writer, c.Request, archive, filetransport.Options{
		Filename: filename, Download: true, ContentType: "application/zip", CacheControl: "private, no-store",
	}); err != nil {
		logger.Errorf(ctx, "Failed to send universal doc archive: %v", err)
	}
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
