package jobs

import (
	"qlikrasen/internal/bg/worker"

	"github.com/i-christian/pgqueue"
)

func registerFinancialJobs(client *pgqueue.Client) error {
	_, err := client.ScheduleCron(
		"*/10 * * * *", // Every 10 minutes
		"verify-stale-payments",
		worker.TaskVerifyPayments,
		worker.VerifyPaymentPayload{
			Description: "hourly cron job to verify stale payments",
		},
	)
	if err != nil {
		return err
	}

	_, err = client.ScheduleCron(
		"*/30 * * * *", // Every 30 minutes
		"verify-stale-payouts",
		worker.TaskVerifyPayouts,
		worker.VerifyPayoutPayload{Description: "half-hourly cron to verify pending payouts"},
	)
	if err != nil {
		return err
	}

	_, err = client.ScheduleCron(
		"*/15 * * * *", // Every 15 Minutes
		"release-due-escrows",
		worker.TaskReleaseEscrow,
		worker.ReleaseEscrowPayload{Description: "Checks and releases matured escrow funds to available balances"},
	)
	return err
}
