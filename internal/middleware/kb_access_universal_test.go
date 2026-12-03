package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubUniversalKnowledgeLookup struct {
	knowledge *types.Knowledge
}

func (s *stubUniversalKnowledgeLookup) GetKnowledgeByIDOnly(
	_ context.Context, _ string,
) (*types.Knowledge, error) {
	return s.knowledge, nil
}

type stubUniversalAccess struct {
	tenantID   uint64
	permission types.OrgMemberRole
	err        error
	called     bool
}

func (s *stubUniversalAccess) ResolveKnowledgeAccess(
	_ context.Context, _ types.Caller, _ *types.Knowledge, _ *types.KnowledgeBase, _ types.OrgMemberRole,
) (uint64, types.OrgMemberRole, error) {
	s.called = true
	if s.err != nil {
		return 0, "", s.err
	}
	return s.tenantID, s.permission, nil
}

func newUniversalGuardTestRouter(
	kg *stubUniversalKnowledgeLookup,
	kbSvc *stubKBLookup,
	universal *stubUniversalAccess,
) (*gin.Engine, *uint64) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(ErrorHandler())
	r.Use(func(c *gin.Context) {
		ctx := types.WithCaller(c.Request.Context(), types.Caller{
			TenantID: 1, UserID: "u1", Role: types.TenantRoleViewer,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	seenTenant := new(uint64)
	r.GET("/knowledge/:id", RequireKBAccessFromKnowledgeID(
		"id", types.OrgRoleViewer, kg, kbSvc, &stubKBShareForGuard{}, nil,
		universal, &config.Config{},
	), func(c *gin.Context) {
		*seenTenant, _ = types.TenantIDFromContext(c.Request.Context())
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	return r, seenTenant
}

func TestRequireKBAccessFromKnowledgeID_OwnKBSkipsUniversal(t *testing.T) {
	universal := &stubUniversalAccess{}
	r, _ := newUniversalGuardTestRouter(
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "k1", KnowledgeBaseID: "kb-1", TenantID: 1,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{
			"kb-1": {ID: "kb-1", TenantID: 1},
		}},
		universal,
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/k1", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.False(t, universal.called)
}

func TestRequireKBAccessFromKnowledgeID_UniversalFallbackGrants(t *testing.T) {
	hidden := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	universal := &stubUniversalAccess{tenantID: 2, permission: types.OrgRoleViewer}
	r, seenTenant := newUniversalGuardTestRouter(
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "ud1", KnowledgeBaseID: "ukb", TenantID: 2,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{"ukb": hidden}},
		universal,
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/ud1", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.True(t, universal.called)
	assert.Equal(t, uint64(2), *seenTenant)
}

func TestRequireKBAccessFromKnowledgeID_UniversalDeniedIs403(t *testing.T) {
	hidden := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	r, _ := newUniversalGuardTestRouter(
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "ud1", KnowledgeBaseID: "ukb", TenantID: 2,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{"ukb": hidden}},
		&stubUniversalAccess{err: access.ErrForbidden},
	)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/ud1", nil))

	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
}

// TestGuardUniversalFallback_RejectsAPIKeyDeniedHiddenKB pins that an API-key
// KB-scope denial can never be converted into a universal-doc fallback grant.
// The caller is a tenant API key restricted to "kb-allowed"; the requested
// document lives in the hidden universal-docs KB, which the key's allow-list
// excludes. The guard checks the API-key scope before resolving ordinary or
// universal access, so this must 403 with the scope error, never consult the
// universal resolver, and never reach the handler.
func TestGuardUniversalFallback_RejectsAPIKeyDeniedHiddenKB(t *testing.T) {
	hidden := &types.KnowledgeBase{
		ID: "ukb", TenantID: 2, Name: types.UniversalDocsKBName, IsTemporary: true,
	}
	// A resolver that WOULD grant if reached, so a leak is unambiguous.
	universal := &stubUniversalAccess{tenantID: 2, permission: types.OrgRoleViewer}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(ErrorHandler())
	handlerReached := false
	r.Use(func(c *gin.Context) {
		// API-key principal restricted to a KB allow-list that excludes "ukb".
		ctx := types.WithTenantAPIKeyScope(c.Request.Context(), types.TenantAPIKeyScope{
			KeyID:            42,
			Name:             "restricted",
			KnowledgeBaseIDs: types.StringArray{"kb-allowed"},
		})
		ctx = types.WithCaller(ctx, types.Caller{
			TenantID: 2, UserID: "system-2", Role: types.TenantRoleViewer,
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	})
	r.GET("/knowledge/:id", RequireKBAccessFromKnowledgeID(
		"id", types.OrgRoleViewer,
		&stubUniversalKnowledgeLookup{knowledge: &types.Knowledge{
			ID: "ud1", KnowledgeBaseID: "ukb", TenantID: 2,
		}},
		&stubKBLookup{kbs: map[string]*types.KnowledgeBase{"ukb": hidden}},
		&stubKBShareForGuard{}, nil, universal, &config.Config{},
	), func(c *gin.Context) {
		handlerReached = true
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/knowledge/ud1", nil))

	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.False(t, handlerReached, "handler must not run when the API-key scope denies the hidden KB")
	assert.False(t, universal.called, "API-key denial must not consult the universal fallback")
	assert.NotContains(t, w.Body.String(), `"ok"`, "no success body may be produced")
}
