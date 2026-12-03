package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// uploaderIDFromContext returns the authenticated user that should be recorded
// as a knowledge row's uploader. Sync / IM / MCP ingestion has no user context
// and legitimately returns "".
func uploaderIDFromContext(ctx context.Context) string {
	if userID, ok := types.UserIDFromContext(ctx); ok {
		return userID
	}
	return ""
}
