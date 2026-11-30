package monitor

import (
	"context"
	"errors"
	"testing"

	"qlikrasen/internal/pkg/assert"
)

func TestCheckReadiness_Scenarios(t *testing.T) {
	am := New("TestApp", "1.0.0", nil, AlertConfig{})

	dbCheck := &mockChecker{err: nil}
	queueCheck := &mockChecker{err: nil}

	am.RegisterCheck("postgres", dbCheck)
	am.RegisterCheck("pgqueue", queueCheck)

	statusOk := am.CheckReadiness(context.Background())
	assert.Equal(t, StatusOK, statusOk.Status)
	assert.Equal(t, string(StatusUp), statusOk.Services["postgres"])
	assert.Equal(t, string(StatusUp), statusOk.Services["pgqueue"])

	queueCheck.err = errors.New("broker unavailable")
	statusDegraded := am.CheckReadiness(context.Background())
	assert.Equal(t, StatusDegraded, statusDegraded.Status)
	assert.Equal(t, string(StatusUp), statusDegraded.Services["postgres"])
	assert.Contains(t, statusDegraded.Services["pgqueue"], "DOWN: broker unavailable")
}
