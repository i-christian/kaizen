package jobs

import (
	"context"
	"database/sql"
	"fmt"

	"qlikrasen/internal/bg/worker"

	"github.com/i-christian/pgqueue"
)

// CleanUpCounts holds DB cleanup results - matches system.cleanup_counts type
type CleanUpCounts struct {
	ActionTokensDeleted  int32
	NotificationsDeleted int32
	AuditLogsDeleted     int32
	PaymentTracksDeleted int32
	FilesPurged          int32
	EscrowHoldsDeleted   int32
	RoomsDeleted         int32
	TicketsDeleted       int32
	MessagesPurged       int32
}

// registerCleanupJob schedules the system cleanup cron.
func registerCleanupJob(client *pgqueue.Client) error {
	// Daily at 02:00AM
	_, err := client.ScheduleCron(
		"0 2 * * *",
		"daily-system-cleanup",
		worker.TaskDailyMaintenance,
		worker.DailyMaintencePayload{
			Description: "Daily system maintenance: purging expired tokens and old logs",
		},
	)

	return err
}

// CleanUpExpired matches the rewritten system.run_all_cleanups()
func CleanUpExpired(ctx context.Context, conn *sql.DB) (CleanUpCounts, error) {
	var counts CleanUpCounts

	query := `SELECT 
            action_tokens_deleted, 
            notifications_deleted, 
            audit_logs_deleted, 
            payment_tracks_deleted,
            files_purged,
            escrow_holds_deleted,
            rooms_deleted,
            tickets_deleted,
            messages_purged
        FROM bg_jobs.run_all_cleanups()`

	row := conn.QueryRowContext(ctx, query)
	if err := row.Scan(
		&counts.ActionTokensDeleted,
		&counts.NotificationsDeleted,
		&counts.AuditLogsDeleted,
		&counts.PaymentTracksDeleted,
		&counts.FilesPurged,
		&counts.EscrowHoldsDeleted,
		&counts.RoomsDeleted,
		&counts.TicketsDeleted,
		&counts.MessagesPurged,
	); err != nil {
		return CleanUpCounts{}, fmt.Errorf("cleanup failed: %w", err)
	}

	return counts, nil
}
