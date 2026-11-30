package jobs

import (
	"qlikrasen/internal/bg/worker"

	"github.com/i-christian/pgqueue"
)

func registerAssignmentJobs(client *pgqueue.Client) error {
	_, err := client.ScheduleCron(
		"0 3 * * *",
		"assignment-reminders",
		worker.TaskAssignmentReminder, worker.AssignmentReminderPayload{
			Description: "Daily assignment due date reminders",
		},
	)
	if err != nil {
		return err
	}

	_, err = client.ScheduleCron(
		"*/10 * * * *", // Every 10 minutes
		"auto-expire-assignments",
		worker.TaskExpireAssignments,
		worker.ExpireAssignmentsPayload{
			Description: "checks for open assignments past their due date and marks them as expired",
		},
	)
	return err
}
