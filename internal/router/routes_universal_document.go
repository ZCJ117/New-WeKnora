package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterUniversalDocRoutes wires universal-document batch endpoints.
// JWT-only feature: no api-key policy, so the api-key authorizer leaves these
// routes untouched (mirrors RegisterProjectRoutes).
func RegisterUniversalDocRoutes(r *gin.RouterGroup, h *handler.UniversalDocHandler, g *rbacGuards) {
	ud := r.Group("/universal-docs")
	{
		ud.GET("", g.Viewer(), h.ListBatches)
		ud.GET("/:batchId/documents", g.Viewer(), h.ListBatchDocuments)
		// Folder download exposes original source files, so it shares the
		// single-file download boundary (Contributor+), not the list's Viewer+.
		ud.GET("/:batchId/download", g.Contributor(), h.DownloadBatch)
		ud.POST("/file", g.Contributor(), h.UploadFile)
		ud.POST("/folder", g.Contributor(), h.UploadFolder)
		ud.PUT("/:batchId/bindings", g.Contributor(), h.SetBindings)
		ud.DELETE("/:batchId", g.Contributor(), h.DeleteBatch)
	}
}
