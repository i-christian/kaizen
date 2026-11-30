package monitor

import (
	"context"
	"expvar"
	"runtime"
	"strconv"
	"sync"
	"time"
)

// Alerter is an interface implemented by the host application to dispatch notifications.
type Alerter interface {
	NotifySupport(ctx context.Context, subject, template string, data map[string]any) error
}

type AlertConfig struct {
	SupportEmail     string
	ErrorRateTrigger float64       // e.g., 5.0 for 5%
	Cooldown         time.Duration // Time to wait before sending another alert of the same type
}

// Metrics holds the thread-safe counters and gauges.
type Metrics struct {
	TotalRequests  *expvar.Int
	TotalErrors    *expvar.Int
	TotalResponses *expvar.Int
	ActiveRequests *expvar.Int
	ProcessingTime *expvar.Int
	StatusMap      *expvar.Map
}

// AppMonitor is the core struct you will instantiate in your applications.
type AppMonitor struct {
	appName string
	version string
	metrics *Metrics
	mu      sync.RWMutex
	checks  map[string]HealthChecker

	alerter             Alerter
	alertCfg            AlertConfig
	systemCurrentlyDown bool
	lastSuspiciousAlert time.Time
}

// Package-level mutex to guard the global expvar map during initialization in parallel tests.
var expvarMu sync.Mutex

// safeInt retrieves an existing expvar.Int pointer or initializes it if missing.
func safeInt(name string) *expvar.Int {
	expvarMu.Lock()
	defer expvarMu.Unlock()
	if v := expvar.Get(name); v != nil {
		return v.(*expvar.Int)
	}
	return expvar.NewInt(name)
}

// safeMap retrieves an existing expvar.Map pointer or initializes it if missing.
func safeMap(name string) *expvar.Map {
	expvarMu.Lock()
	defer expvarMu.Unlock()
	if v := expvar.Get(name); v != nil {
		return v.(*expvar.Map)
	}
	return expvar.NewMap(name)
}

// New creates a new reusable application monitor.
func New(appName, version string, alerter Alerter, cfg AlertConfig) *AppMonitor {
	m := &Metrics{
		TotalRequests:  safeInt("total_requests"),
		TotalErrors:    safeInt("total_errors"),
		TotalResponses: safeInt("total_responses"),
		ActiveRequests: safeInt("active_requests"),
		ProcessingTime: safeInt("processing_time_us"),
		StatusMap:      safeMap("responses_by_status"),
	}

	expvarMu.Lock()
	if expvar.Get("goroutines") == nil {
		expvar.Publish("goroutines", expvar.Func(func() any {
			return runtime.NumGoroutine()
		}))
	}
	expvarMu.Unlock()

	return &AppMonitor{
		appName:             appName,
		version:             version,
		metrics:             m,
		checks:              make(map[string]HealthChecker),
		alerter:             alerter,
		alertCfg:            cfg,
		systemCurrentlyDown: false,
	}
}

// StartDailyReset runs in the background and resets counters at midnight.
func (am *AppMonitor) StartDailyReset(ctx context.Context) {
	for {
		now := time.Now()
		nextMidnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
		durationUntilMidnight := time.Until(nextMidnight)

		select {
		case <-time.After(durationUntilMidnight):
			am.metrics.TotalRequests.Set(0)
			am.metrics.TotalErrors.Set(0)
			am.metrics.TotalResponses.Set(0)
			am.metrics.ProcessingTime.Set(0)
			am.metrics.StatusMap.Init()
		case <-ctx.Done():
			return
		}
	}
}

// MonitorSnapshot holds a clean representation of the live metrics.
type MonitorSnapshot struct {
	TotalRequests  int64
	TotalErrors    int64
	ActiveRequests int64
	ErrorRate      float64
	AvgLatencyMs   float64
}

// Snapshot parses the expvar data into a struct for the UI and Sweeper.
func (am *AppMonitor) Snapshot() MonitorSnapshot {
	reqs, _ := strconv.ParseInt(am.metrics.TotalRequests.String(), 10, 64)
	errs, _ := strconv.ParseInt(am.metrics.TotalErrors.String(), 10, 64)
	active, _ := strconv.ParseInt(am.metrics.ActiveRequests.String(), 10, 64)
	procTimeUs, _ := strconv.ParseInt(am.metrics.ProcessingTime.String(), 10, 64)

	var errRate, avgLatencyMs float64
	if reqs > 0 {
		errRate = (float64(errs) / float64(reqs)) * 100
		avgLatencyMs = float64(procTimeUs) / float64(reqs) / 1000.0
	}

	return MonitorSnapshot{
		TotalRequests:  reqs,
		TotalErrors:    errs,
		ActiveRequests: active,
		ErrorRate:      errRate,
		AvgLatencyMs:   avgLatencyMs,
	}
}
