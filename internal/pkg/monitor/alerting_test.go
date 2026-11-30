package monitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"qlikrasen/internal/pkg/assert"
)

func TestRunHealthSweep_DeadlockRegressionAndTransitions(t *testing.T) {
	alerter := &mockAlerter{}
	cfg := AlertConfig{
		SupportEmail:     "support@test.com",
		ErrorRateTrigger: 10.0,
		Cooldown:         1 * time.Hour,
	}

	am := New("TestApp", "1.0.0", alerter, cfg)
	failingCheck := &mockChecker{err: errors.New("connection timeout")}
	am.RegisterCheck("postgres", failingCheck)

	done := make(chan bool, 1)
	go func() {
		err := am.RunHealthSweep(context.Background())
		assert.NoError(t, err)
		done <- true
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Regression Failure: RunHealthSweep deadlocked or hung on evaluation")
	}

	assert.True(t, am.systemCurrentlyDown)
	assert.Equal(t, 1, alerter.NotifyCount)
	assert.Equal(t, "CRITICAL: System Down/Degraded", alerter.LastSubject)

	failingCheck.err = nil
	err := am.RunHealthSweep(context.Background())
	assert.NoError(t, err)

	assert.False(t, am.systemCurrentlyDown)
	assert.Equal(t, 2, alerter.NotifyCount)
	assert.Equal(t, "RESOLVED: System Recovered", alerter.LastSubject)
}

func TestRunHealthSweep_SuspiciousActivityCooldown(t *testing.T) {
	alerter := &mockAlerter{}
	cfg := AlertConfig{
		SupportEmail:     "support@test.com",
		ErrorRateTrigger: 5.0,
		Cooldown:         5 * time.Minute,
	}
	am := New("TestApp", "1.0.0", alerter, cfg)

	am.metrics.TotalRequests.Set(200)
	am.metrics.TotalErrors.Set(20)

	err := am.RunHealthSweep(context.Background())
	assert.NoError(t, err)
	assert.Equal(t, 1, alerter.NotifyCount)
	assert.Equal(t, "WARNING: Suspicious Activity Detected", alerter.LastSubject)

	err = am.RunHealthSweep(context.Background())
	assert.NoError(t, err)
	assert.Equal(t, 1, alerter.NotifyCount)
}
