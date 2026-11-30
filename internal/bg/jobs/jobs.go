// Package jobs registers application cron jobs
package jobs

import (
	"fmt"

	"github.com/i-christian/pgqueue"
)

// RegisterAll registers all cron jobs.
func RegisterAll(client *pgqueue.Client) error {
	var err error

	if err = registerMonitorJobs(client); err != nil {
		return fmt.Errorf("monitor jobs: %w", err)
	}

	if err = registerCleanupJob(client); err != nil {
		return fmt.Errorf("cleanup job: %w", err)
	}

	if err = registerFinancialJobs(client); err != nil {
		return fmt.Errorf("finance jobs: %w", err)
	}

	if err = registerBookingReminders(client); err != nil {
		return fmt.Errorf("booking reminder job: %w", err)
	}

	if err = registerAssignmentJobs(client); err != nil {
		return fmt.Errorf("assignment jobs: %w", err)
	}

	if err = registerTutoringJobs(client); err != nil {
		return fmt.Errorf("class tutoring jobs: %w", err)
	}

	return nil
}
