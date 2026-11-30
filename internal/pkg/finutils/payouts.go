package finutils

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/messaging/notifications"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
)

// RefundFailedWithdrawal handles the atomic rollback of a withdrawal request.
// It updates the withdrawal status, restores the user's balance, and creates a ledger entry.
func RefundFailedWithdrawal(
	ctx context.Context,
	db *sql.DB,
	queries *database.Queries,
	userID uuid.UUID,
	chargeID string,
	amount string,
	errorReason string,
) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := queries.WithTx(tx)

	_, err = qtx.UpdateWithdrawalStatus(ctx, database.UpdateWithdrawalStatusParams{
		ProviderRef:   sql.NullString{String: chargeID, Valid: true},
		Status:        database.WalletWithdrawalStatusFailed,
		FailureReason: sql.NullString{String: errorReason, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("failed to update withdrawal status: %w", err)
	}

	_, err = qtx.RefundWithdrawalBalance(ctx, database.RefundWithdrawalBalanceParams{
		UserID:           userID,
		AvailableBalance: amount,
	})
	if err != nil {
		return fmt.Errorf("failed to refund balance: %w", err)
	}

	_, err = qtx.CreateLedgerEntry(ctx, database.CreateLedgerEntryParams{
		AccountID:   userID,
		Description: "Refund: Failed payout " + chargeID,
		Type:        database.PaymentsTransactionTypeCredit,
		Amount:      amount,
	})
	if err != nil {
		return fmt.Errorf("failed to create ledger entry: %w", err)
	}

	return tx.Commit()
}

// SendPayoutSuccessNotification notifies the user that their money has been sent.
func SendPayoutSuccessNotification(dist worker.Distributor, userID uuid.UUID, amount string, ref string, logger *slog.Logger) {
	msg := fmt.Sprintf("Withdrawal Successful! %s %s has been sent to your account.\nRef: %s", money.MWK, amount, ref)
	notifications.Notify(
		dist,
		[]uuid.UUID{userID},
		database.MessagingNotificationTypePayoutSuccess,
		msg,
		logger,
		"/wallet",
	)
}

// SendPayoutFailureNotification notifies the user if the sweeper had to refund them.
func SendPayoutFailureNotification(dist worker.Distributor, userID uuid.UUID, amount, ref string, logger *slog.Logger) {
	msg := fmt.Sprintf("Withdrawal Failed: Your request for %s %s (%s) could not be processed. Funds have been returned to your wallet.", money.MWK, amount, ref)

	notifications.Notify(
		dist,
		[]uuid.UUID{userID},
		database.MessagingNotificationTypePayoutFailed,
		msg,
		logger,
		"/wallet",
	)
}
