package service

import (
	"time"

	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// validateLifecycleUpdate checks lifecycle inputs and returns the normalized
// status (empty means "unchanged"). It enforces the status enum, the
// valid_from < valid_to ordering, and the note length budget.
func validateLifecycleUpdate(
	status string, validFrom, validTo *time.Time, note string,
) (string, error) {
	if status != "" && !types.IsValidLifecycleStatus(status) {
		return "", werrors.NewBadRequestError("invalid lifecycle_status: " + status)
	}
	if validFrom != nil && validTo != nil && !validFrom.Before(*validTo) {
		return "", werrors.NewBadRequestError("valid_from must be before valid_to")
	}
	if len([]rune(note)) > 500 {
		return "", werrors.NewBadRequestError("lifecycle_note exceeds 500 characters")
	}
	return status, nil
}
