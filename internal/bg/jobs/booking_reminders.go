package jobs

import (
	"qlikrasen/internal/bg/worker"

	"github.com/i-christian/pgqueue"
)

func registerBookingReminders(client *pgqueue.Client) error {
	// Runs at 03:00 every day
	_, err := client.ScheduleCron(
		"0 3 * * *",
		"booking-reminders",
		worker.TaskBookingReminder, worker.BookingReminderPayload{
			Description: "Daily booking notification reminders",
		})
	if err != nil {
		return err
	}

	// Run every 60 minutes
	_, err = client.ScheduleCron(
		"0 * * * *", "sweep-missed-bookings",
		worker.TaskCancelMissedBookings,
		worker.CancelMissedBookingsPayload{
			Description: "Auto-cancels past-due pending bookings and refunds student locked balances",
		},
	)
	if err != nil {
		return err
	}

	return err
}
