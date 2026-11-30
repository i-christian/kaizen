package jobs

import (
	"qlikrasen/internal/bg/worker"

	"github.com/i-christian/pgqueue"
)

func registerTutoringJobs(client *pgqueue.Client) error {
	// Runs every night at 1:00 AM
	_, err := client.ScheduleCron(
		"0 1 * * *",
		"materialize-group-classes",
		worker.TaskMaterializeClasses,
		worker.MaterializeClassesPayload{Description: "Rolling 4-week session materialisation"},
	)
	if err != nil {
		return err
	}

	// Runs every night at 2:00 AM to automatically lock finished workshops
	_, err = client.ScheduleCron(
		"0 2 * * *",
		"workshop-auto-close",
		worker.TaskGroupClassAutoClose,
		worker.GroupClassAutoClosePayload{Description: "Auto-close completed workshops"},
	)
	if err != nil {
		return err
	}

	// Runs every night at 3:00 AM to clean up expired access
	_, err = client.ScheduleCron(
		"0 3 * * *",
		"enrollment-expiry-cleanup",
		worker.TaskEnrollmentCleanup,
		worker.EnrollmentCleanupPayload{Description: "Finalizing 'cancelling' enrollments to 'cancelled'"},
	)
	if err != nil {
		return err
	}

	// Runs every day at 4:00 AM to check for renewals
	_, err = client.ScheduleCron(
		"0 4 * * *",
		"monthly-class-billing",
		worker.TaskMonthlyClassBilling,
		worker.MonthlyClassBillingPayload{Description: "Daily sweep for monthly group class renewals and fund releases"},
	)

	return err
}
