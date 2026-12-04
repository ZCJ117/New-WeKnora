package handler

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseCommaSeparatedQualityStatuses(t *testing.T) {
	assert.Nil(t, parseCommaSeparatedQualityStatuses(""))
	got := parseCommaSeparatedQualityStatuses("fail, warn, bogus")
	assert.Equal(t, []string{"fail", "warn"}, got)
}
