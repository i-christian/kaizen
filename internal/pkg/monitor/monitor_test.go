package monitor

import (
	"testing"

	"qlikrasen/internal/pkg/assert"
)

func TestMonitorSnapshot_Math(t *testing.T) {
	am := New("TestApp", "1.0.0", nil, AlertConfig{})

	am.metrics.TotalRequests.Set(50)
	am.metrics.TotalErrors.Set(5)
	am.metrics.ActiveRequests.Set(2)
	am.metrics.ProcessingTime.Set(250000)

	snapshot := am.Snapshot()

	assert.Equal(t, int64(50), snapshot.TotalRequests)
	assert.Equal(t, int64(5), snapshot.TotalErrors)
	assert.Equal(t, int64(2), snapshot.ActiveRequests)
	assert.Equal(t, float64(10.0), snapshot.ErrorRate)
	assert.Equal(t, float64(5.0), snapshot.AvgLatencyMs)
}
