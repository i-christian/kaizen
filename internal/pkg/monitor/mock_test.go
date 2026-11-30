package monitor

import (
	"context"
	"sync"
)

// mockAlerter records support notification dispatches thread-safely.
type mockAlerter struct {
	mu           sync.Mutex
	NotifyCount  int
	LastSubject  string
	LastTemplate string
}

func (m *mockAlerter) NotifySupport(ctx context.Context, subject, template string, data map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.NotifyCount++
	m.LastSubject = subject
	m.LastTemplate = template
	return nil
}

// mockChecker simulates an external service health check.
type mockChecker struct {
	err error
}

func (m *mockChecker) Ping(ctx context.Context) error {
	return m.err
}
