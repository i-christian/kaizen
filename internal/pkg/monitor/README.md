# App Monitor

A lightweight, decoupled Golang application monitoring and alerting package.

It handles state tracking, thread-safe metrics gathering via `expvar`, dependency readiness checks (pinging DBs, Caches), and stateful alerting (preventing alert fatigue and inbox flooding).

## Installation

```bash
go get github.com/i-christian/monitor

```

## Setup & Integration

This package is designed to be completely agnostic of your queuing or emailing systems. To use it, you must implement the `Alerter` interface and provide your own email templates.

### 1. Implement the `Alerter` Interface

Create a struct in your host application that satisfies the `monitor.Alerter` interface. This allows the monitor to send alerts through your existing background worker or mailer.

```go
package alerting

import (
    "context"
    "github.com/i-christian/monitor"
)

type MyAlerter struct {
    // Inject your application's email or queue client here
    EmailClient *MyEmailClient 
}

func (a *MyAlerter) NotifySupport(ctx context.Context, subject, templateFile string, data map[string]any) error {
    // Route the data to your email system
    return a.EmailClient.Send("support@myapp.com", templateFile, subject, data)
}

```

### 2. Configure Email Templates

The package requests three specific templates when triggering alerts. You must ensure you have created these in your application's mailer:

1. `system_down.tmpl`: Sent when a registered health check fails. Provides `Services` (map) and `Time`.
2. `system_recovered.tmpl`: Sent when the system recovers from a failure. Provides `Time`.
3. `suspicious_activity.tmpl`: Sent when error rates breach the threshold. Provides `TotalRequests`, `ActiveReqs`, and `ErrorRate`.

#### Examples of Monitoring Email Templates

**Template: `system_down.tmpl**`

```html
{{define "subject"}}CRITICAL: {{.AppName}} System Down/Degraded{{end}}

{{define "plainBody"}}
URGENT: System Status Alert

The health monitor has detected a failure at {{.Time}}.

Failing Services:
{{range $service, $status := .Services}}
- {{$service}}: {{$status}}
{{end}}

Please check the server logs immediately.
{{end}}

{{define "htmlBody"}}
<!doctype html>
<html>
<head><meta name="viewport" content="width=device-width" /><meta http-equiv="Content-Type" content="text/html; charset=UTF-8" /></head>
<body style="background-color: #f6f9fc; font-family: sans-serif; font-size: 14px; margin: 0; padding: 0;">
    <div style="max-width: 580px; margin: 0 auto; padding: 20px;">
        <table role="presentation" style="background: #ffffff; border-radius: 8px; width: 100%; border-top: 4px solid #ef4444;">
            <tr>
                <td style="padding: 20px;">
                    <h2 style="color: #ef4444; margin-top: 0;">CRITICAL: System Degraded</h2>
                    <p>The health monitor detected a failure at <strong>{{.Time}}</strong>.</p>
                    <h3 style="margin-top: 20px;">Service Status:</h3>
                    <ul>
                        {{range $service, $status := .Services}}
                            <li><strong>{{$service}}</strong>: {{$status}}</li>
                        {{end}}
                    </ul>
                    <p style="margin-top: 20px; font-weight: bold;">Action Required: Please check the infrastructure and logs immediately.</p>
                </td>
            </tr>
        </table>
    </div>
</body>
</html>
{{end}}

```

**Template: `system_recovered.tmpl**`

```html
{{define "subject"}}RESOLVED: {{.AppName}} System Recovered{{end}}

{{define "plainBody"}}
Good news. The system health monitor confirms that services have recovered as of {{.Time}}.
{{end}}

{{define "htmlBody"}}
<!doctype html>
<html>
<head><meta name="viewport" content="width=device-width" /><meta http-equiv="Content-Type" content="text/html; charset=UTF-8" /></head>
<body style="background-color: #f6f9fc; font-family: sans-serif; font-size: 14px; margin: 0; padding: 0;">
    <div style="max-width: 580px; margin: 0 auto; padding: 20px;">
        <table role="presentation" style="background: #ffffff; border-radius: 8px; width: 100%; border-top: 4px solid #10b981;">
            <tr>
                <td style="padding: 20px;">
                    <h2 style="color: #10b981; margin-top: 0;">RESOLVED: System Recovered</h2>
                    <p>The system health monitor confirms that all registered services are back online and healthy as of <strong>{{.Time}}</strong>.</p>
                </td>
            </tr>
        </table>
    </div>
</body>
</html>
{{end}}

```

**Template: `suspicious_activity.tmpl**`

```html
{{define "subject"}}WARNING: {{.AppName}} Suspicious Activity / High Error Rate{{end}}

{{define "plainBody"}}
WARNING: High Error Rate Detected

Total Requests: {{.TotalRequests}}
Active Requests: {{.ActiveReqs}}
Current Error Rate: {{printf "%.2f" .ErrorRate}}%

This alert is currently subject to a cooldown period and will not trigger again immediately.
{{end}}

{{define "htmlBody"}}
<!doctype html>
<html>
<head><meta name="viewport" content="width=device-width" /><meta http-equiv="Content-Type" content="text/html; charset=UTF-8" /></head>
<body style="background-color: #f6f9fc; font-family: sans-serif; font-size: 14px; margin: 0; padding: 0;">
    <div style="max-width: 580px; margin: 0 auto; padding: 20px;">
        <table role="presentation" style="background: #ffffff; border-radius: 8px; width: 100%; border-top: 4px solid #f59e0b;">
            <tr>
                <td style="padding: 20px;">
                    <h2 style="color: #f59e0b; margin-top: 0;">WARNING: High Error Rate</h2>
                    <p>The application is experiencing a higher than normal error rate, indicating potential suspicious activity or application bugs.</p>
                    <table style="width: 100%; margin-top: 15px; border-collapse: collapse;">
                        <tr><td style="padding: 5px 0;"><strong>Total Requests:</strong></td><td>{{.TotalRequests}}</td></tr>
                        <tr><td style="padding: 5px 0;"><strong>Active Requests:</strong></td><td>{{.ActiveReqs}}</td></tr>
                        <tr><td style="padding: 5px 0;"><strong>Error Rate:</strong></td><td style="color: #ef4444; font-weight: bold;">{{printf "%.2f" .ErrorRate}}%</td></tr>
                    </table>
                    <p style="margin-top: 20px; font-size: 12px; color: #666;">Note: Alert cooldown is active to prevent inbox flooding.</p>
                </td>
            </tr>
        </table>
    </div>
</body>
</html>
{{end}}

```

---

### 3. Initialize and Register Checks

In your `main.go` or application setup phase, initialize the monitor and register the services you want to track (e.g., PostgreSQL, Redis).

```go
// 1. Setup config
alertCfg := monitor.AlertConfig{
    SupportEmail:     "support@myapp.com",
    ErrorRateTrigger: 5.0,              // Trigger alert if 5% of requests fail
    Cooldown:         30 * time.Minute, // Prevent spamming for 30 minutes
}

// 2. Instantiate 
alerter := &alerting.MyAlerter{EmailClient: myClient}
appMonitor := monitor.New("MyApp", "1.0.0", alerter, alertCfg)

// 3. Register Health Checks (Any struct implementing Ping(ctx context.Context) error)
appMonitor.RegisterCheck("postgres", dbPool)
appMonitor.RegisterCheck("redis", redisClient)

// 4. Start the daily counter reset
go appMonitor.StartDailyReset(context.Background())

```

### 4. Register the HTTP Middleware

To track incoming requests, active connections, latency, and error rates, you must attach the monitor's middleware to your HTTP router. This data is essential for triggering the `suspicious_activity` alert.

```go
// Example using chi, gorilla/mux, or the standard library router
r := chi.NewRouter()

// Add the middleware early in your stack so it captures full processing time
r.Use(appMonitor.Middleware)

// ... register your application routes

```

### 5. Schedule the Health Sweep

The monitor does not use internal timers to evaluate alerts to avoid hidden background routines. Instead, trigger `RunHealthSweep(ctx)` periodically using your application's cron or background job system.

```go
// Example using a cron scheduler (e.g., every 5 minutes)
cron.Schedule("*/5 * * * *", func() {
    if err := appMonitor.RunHealthSweep(context.Background()); err != nil {
        log.Printf("Health sweep failed: %v", err)
    }
})

```
