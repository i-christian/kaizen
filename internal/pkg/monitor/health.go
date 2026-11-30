package monitor

import (
	"context"
	"fmt"
	"time"
)

type status string

const (
	StatusOK       status = "OK"
	StatusDown     status = "DOWN"
	StatusDegraded status = "DEGRADED"
	StatusUp       status = "UP"
)

// HealthChecker is an interface that any application dependency can implement.
type HealthChecker interface {
	Ping(ctx context.Context) error
}

// RegisterCheck allows you to add dependencies to the monitor.
func (am *AppMonitor) RegisterCheck(name string, checker HealthChecker) {
	am.mu.Lock()
	defer am.mu.Unlock()
	am.checks[name] = checker
}

// ReadinessStatus represents the current health of the system.
type ReadinessStatus struct {
	Status    status            `json:"status"`
	Version   string            `json:"version"`
	Timestamp time.Time         `json:"timestamp"`
	Services  map[string]string `json:"services"`
}

// CheckReadiness loops through all registered dependencies to see if the app is ready.
func (am *AppMonitor) CheckReadiness(ctx context.Context) ReadinessStatus {
	am.mu.RLock()
	defer am.mu.RUnlock()

	status := ReadinessStatus{
		Status:    StatusOK,
		Version:   am.version,
		Timestamp: time.Now(),
		Services:  make(map[string]string),
	}

	for name, checker := range am.checks {
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := checker.Ping(checkCtx)
		cancel()

		if err != nil {
			status.Services[name] = fmt.Sprintf("%s: %s", string(StatusDown), err.Error())
			status.Status = StatusDegraded
		} else {
			status.Services[name] = string(StatusUp)
		}
	}

	return status
}
