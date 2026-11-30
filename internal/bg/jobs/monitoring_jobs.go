package jobs

import (
	"qlikrasen/internal/bg/worker"

	"github.com/i-christian/pgqueue"
)

// registerMonitorJobs schedules the system health sweep cron.
func registerMonitorJobs(client *pgqueue.Client) error {
	// Every 5 minutes
	_, err := client.ScheduleCron(
		"*/5 * * * *",
		"system-health-sweep",
		worker.TaskSystemHealthCheck,
		worker.MonitoringPayload{
			Description: "system health sweep",
		},
	)

	return err
}
