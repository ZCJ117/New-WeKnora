package handler

import (
	"net/http"
	"strconv"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

// GetKnowledgeQuality returns the current quality report for one document.
func (h *KnowledgeHandler) GetKnowledgeQuality(c *gin.Context) {
	if h.qualityService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("quality service unavailable"))
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	report, err := h.qualityService.GetKnowledgeQuality(ctx, id)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"knowledge_id": id})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": report})
}

// RecheckKnowledgeQuality enqueues a fresh evaluation for one document.
func (h *KnowledgeHandler) RecheckKnowledgeQuality(c *gin.Context) {
	if h.qualityService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("quality service unavailable"))
		return
	}
	ctx := c.Request.Context()
	id := c.Param("id")
	if err := h.qualityService.RecheckKnowledgeQuality(ctx, id); err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"knowledge_id": id})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetKnowledgeBaseQualityOverview returns the KB governance summary.
func (h *KnowledgeHandler) GetKnowledgeBaseQualityOverview(c *gin.Context) {
	if h.qualityService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("quality service unavailable"))
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	overview, err := h.qualityService.GetKnowledgeBaseQualityOverview(ctx, kbID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": overview})
}

// ListKnowledgeQualityReports lists per-document reports for a KB.
func (h *KnowledgeHandler) ListKnowledgeQualityReports(c *gin.Context) {
	if h.qualityService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("quality service unavailable"))
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	filter := types.QualityReportFilter{
		Status: parseCommaSeparatedQualityStatuses(c.Query("status")),
	}
	if offset, err := strconv.Atoi(c.Query("offset")); err == nil {
		filter.Offset = offset
	}
	if limit, err := strconv.Atoi(c.Query("limit")); err == nil {
		filter.Limit = limit
	}
	reports, err := h.qualityService.ListQualityReports(ctx, kbID, filter)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": reports})
}

// RecheckKnowledgeBaseQuality enqueues batch evaluation for a KB.
func (h *KnowledgeHandler) RecheckKnowledgeBaseQuality(c *gin.Context) {
	if h.qualityService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("quality service unavailable"))
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	var body struct {
		KnowledgeIDs []string `json:"knowledge_ids"`
	}
	_ = c.ShouldBindJSON(&body) // empty body = whole KB
	n, err := h.qualityService.RecheckKnowledgeBaseQuality(ctx, kbID, body.KnowledgeIDs)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{"kb_id": kbID})
		_ = c.Error(apperrors.NewInternalServerError(err.Error()))
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"enqueued": n}})
}
