package monitor

import (
	"context"
	"time"
)

// RunHealthSweep performs a holistic check of the system and triggers alerts if necessary.
func (am *AppMonitor) RunHealthSweep(ctx context.Context) error {
	if am.alerter == nil {
		return nil
	}

	health := am.CheckReadiness(ctx)
	snapshot := am.Snapshot()

	am.mu.Lock()
	defer am.mu.Unlock()

	if health.Status == StatusDown || health.Status == StatusDegraded {
		if !am.systemCurrentlyDown {
			am.systemCurrentlyDown = true
			_ = am.alerter.NotifySupport(ctx, "CRITICAL: System Down/Degraded", "email_system_down.tmpl", map[string]any{
				"Services": health.Services,
				"Time":     health.Timestamp.Format(time.RFC1123Z),
			})
		}
	} else {
		if am.systemCurrentlyDown {
			am.systemCurrentlyDown = false
			_ = am.alerter.NotifySupport(ctx, "RESOLVED: System Recovered", "email_system_recovered.tmpl", map[string]any{
				"Time": time.Now().Format(time.RFC1123Z),
			})
		}
	}

	if snapshot.TotalRequests > 100 && snapshot.ErrorRate >= am.alertCfg.ErrorRateTrigger {
		if time.Since(am.lastSuspiciousAlert) > am.alertCfg.Cooldown {
			am.lastSuspiciousAlert = time.Now()
			_ = am.alerter.NotifySupport(ctx, "WARNING: Suspicious Activity Detected", "email_suspicious_activity.tmpl", map[string]any{
				"TotalRequests": snapshot.TotalRequests,
				"ErrorRate":     snapshot.ErrorRate,
				"ActiveReqs":    snapshot.ActiveRequests,
			})
		}
	}

	return nil
}
