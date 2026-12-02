package router

import (
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/gin-gonic/gin"
)

// RegisterProjectRoutes wires project CRUD. JWT-only feature: it is not
// exposed to API keys (no apiKeyRoute policy declared), so the api-key
// authorizer leaves these routes untouched.
func RegisterProjectRoutes(r *gin.RouterGroup, h *handler.ProjectHandler, g *rbacGuards) {
	projects := r.Group("/projects")
	{
		projects.POST("", g.Contributor(), h.CreateProject)
		projects.GET("", g.Viewer(), h.ListProjects)
		projects.GET("/:id", g.Viewer(), h.GetProject)
		projects.PUT("/:id", g.Contributor(), h.UpdateProject)
		projects.DELETE("/:id", g.Contributor(), h.DeleteProject)
	}
}
