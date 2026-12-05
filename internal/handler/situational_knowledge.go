package handler

import (
	"net/http"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/gin-gonic/gin"
)

// situationalAnswerJSONMaxBytes caps the answer request body. The service
// rejects answers over SKSMaxAnswerLength runes (≤16 KiB UTF-8); the envelope
// adds a little, so 64 KiB comfortably admits any legal answer while refusing
// oversized payloads before they are buffered.
const situationalAnswerJSONMaxBytes = 64 << 10

func (h *KnowledgeHandler) sksUnavailable(c *gin.Context) bool {
	if h.situationalService == nil {
		_ = c.Error(apperrors.NewServiceUnavailableError("situational service unavailable"))
		return true
	}
	return false
}

// StartSituationalSession opens a session and returns the first question.
func (h *KnowledgeHandler) StartSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	kid := c.Param("knowledge_id")
	dto, err := h.situationalService.Start(ctx, kbID, kid)
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"kb_id": kbID, "knowledge_id": kid})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dto})
}

// AnswerSituationalQuestion records an answer and returns the next turn.
func (h *KnowledgeHandler) AnswerSituationalQuestion(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	kbID := c.Param("id")
	kid := c.Param("knowledge_id")
	sid := c.Param("session_id")
	limitJSONBody(c, situationalAnswerJSONMaxBytes)
	var body struct {
		Answer string `json:"answer"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		_ = c.Error(apperrors.NewValidationError("请求体无效"))
		return
	}
	dto, err := h.situationalService.Answer(ctx, kbID, kid, sid, body.Answer)
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"session_id": sid})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dto})
}

// FinalizeSituationalSession generates the knowledge entry.
func (h *KnowledgeHandler) FinalizeSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	res, err := h.situationalService.Finalize(ctx, c.Param("id"), c.Param("knowledge_id"), c.Param("session_id"))
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"session_id": c.Param("session_id")})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": res})
}

// CancelSituationalSession aborts a session without generating.
func (h *KnowledgeHandler) CancelSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	if err := h.situationalService.Cancel(ctx, c.Param("id"), c.Param("knowledge_id"), c.Param("session_id")); err != nil {
		h.sksError(c, err, map[string]interface{}{"session_id": c.Param("session_id")})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// GetSituationalSession returns a session (restore).
func (h *KnowledgeHandler) GetSituationalSession(c *gin.Context) {
	if h.sksUnavailable(c) {
		return
	}
	ctx := c.Request.Context()
	dto, err := h.situationalService.Get(ctx, c.Param("id"), c.Param("knowledge_id"), c.Query("session_id"))
	if err != nil {
		h.sksError(c, err, map[string]interface{}{"knowledge_id": c.Param("knowledge_id")})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": dto})
}

func (h *KnowledgeHandler) sksError(c *gin.Context, err error, fields map[string]interface{}) {
	logger.ErrorWithFields(c.Request.Context(), err, fields)
	if appErr, ok := apperrors.IsAppError(err); ok {
		_ = c.Error(appErr)
		return
	}
	_ = c.Error(apperrors.NewInternalServerError(err.Error()))
}
