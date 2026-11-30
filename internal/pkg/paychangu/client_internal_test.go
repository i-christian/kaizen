package paychangu

import (
	"net/http"
	"testing"
	"time"

	"qlikrasen/internal/pkg/assert"
)

func TestIsRetryable(t *testing.T) {
	assert.True(t, isRetryable(http.StatusTooManyRequests))
	assert.True(t, isRetryable(http.StatusInternalServerError))
	assert.True(t, isRetryable(http.StatusGatewayTimeout))

	assert.False(t, isRetryable(http.StatusOK))
	assert.False(t, isRetryable(http.StatusBadRequest))
	assert.False(t, isRetryable(http.StatusUnauthorized))
}

func TestCalculateBackoff_Bounds(t *testing.T) {
	p := NewPayChangu("test_secret")

	for range 50 {
		duration := p.calculateBackoff(1)
		assert.True(t, duration >= 1*time.Second)
		assert.True(t, duration < 3*time.Second)
	}
}
