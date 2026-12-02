package handler

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseCommaSeparatedLifecycleStatuses(t *testing.T) {
	assert.Nil(t, parseCommaSeparatedLifecycleStatuses(""))
	assert.Equal(t,
		[]string{"active", "historical"},
		parseCommaSeparatedLifecycleStatuses("active,historical"))
	assert.Equal(t,
		[]string{"pending"},
		parseCommaSeparatedLifecycleStatuses(" pending , ,"))
	// Unknown / malformed values are dropped so the repository sees only valid
	// statuses (an all-invalid value yields an empty list == "no filter").
	assert.Empty(t, parseCommaSeparatedLifecycleStatuses("bogus,,"))
	assert.Equal(t,
		[]string{"expired"},
		parseCommaSeparatedLifecycleStatuses("bogus,expired"))
}
