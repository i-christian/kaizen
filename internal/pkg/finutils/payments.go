package finutils

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/messaging/notifications"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"

	"github.com/google/uuid"
	"github.com/sqlc-dev/pqtype"
)

// InvoiceMeta is a helper struct to parse JSON stored in postgres
type InvoiceMeta struct {
	BeneficiaryID string `json:"beneficiary_id,omitempty"`
}

func SafelyCreateInvoice(ctx context.Context, db *sql.DB, queries *database.Queries, params database.CreateNewInvoiceParams) (invoice database.PaymentsInvoice, isNew bool, err error) {
	invID, invTime, err := stringutil.NewUUIDv7()
	if err != nil {
		return database.PaymentsInvoice{}, false, err
	}

	tx, err := db.Begin()
	if err != nil {
		return database.PaymentsInvoice{}, false, err
	}
	defer tx.Rollback()
	qtx := queries.WithTx(tx)

	locked, err := qtx.AcquireInvoiceLock(ctx, database.AcquireInvoiceLockParams{
		UserID:     sql.NullString{String: params.UserID.String(), Valid: true},
		SourceType: sql.NullString{String: string(params.SourceType), Valid: true},
		SourceID:   sql.NullString{String: params.SourceID.String(), Valid: true},
	})
	if err != nil || !locked {
		return database.PaymentsInvoice{}, false, fmt.Errorf("could not acquire lock or concurrent attempt")
	}

	existing, err := qtx.GetInvoiceByUserAndSource(ctx, database.GetInvoiceByUserAndSourceParams{
		UserID:     params.UserID,
		SourceType: params.SourceType,
		SourceID:   params.SourceID,
	})
	if err == nil {
		return database.PaymentsInvoice{
			InvoiceID:     existing.InvoiceID,
			UserID:        existing.UserID,
			InvoiceNumber: existing.InvoiceNumber,
			CreatedAt:     existing.CreatedAt,
			Description:   existing.Description,
			TotalAmount:   existing.TotalAmount,
			Metadata:      existing.Metadata,
			DueDate:       existing.DueDate,
			Currency:      existing.Currency,
			SourceType:    existing.SourceType,
			SourceID:      existing.SourceID,
			PaidAt:        existing.PaidAt,
			PaidAmount:    existing.PaidAmount,
			Status:        existing.Status,
		}, false, nil
	}

	newInvoice, err := qtx.CreateNewInvoice(ctx, database.CreateNewInvoiceParams{
		InvoiceID:     invID,
		UserID:        params.UserID,
		SourceType:    params.SourceType,
		SourceID:      params.SourceID,
		InvoiceNumber: params.InvoiceNumber,
		Description:   params.Description,
		TotalAmount:   params.TotalAmount,
		Currency:      params.Currency,
		DueDate:       params.DueDate,
		Metadata:      params.Metadata,
		CreatedAt:     invTime,
	})
	if err != nil {
		return database.PaymentsInvoice{}, false, err
	}

	if err := tx.Commit(); err != nil {
		return database.PaymentsInvoice{}, false, err
	}

	return newInvoice, true, nil
}

func RecordOnlinePayment(
	db *sql.DB,
	queries *database.Queries,
	verifiedAmount int,
	paymentCurrency string,
	invoiceID uuid.UUID,
	invoiceCreatedAt time.Time,
	chargeID string,
	paymentMethod database.PaymentsPaymentProvider,
	sysConfig *sysconfig.Cache,
	logger *slog.Logger,
) (invRow database.GetInvoiceStatusRow, err error) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tx, err := db.Begin()
	if err != nil {
		return database.GetInvoiceStatusRow{}, err
	}
	defer tx.Rollback()
	qtx := queries.WithTx(tx)

	lockAcquired, err := qtx.TryAcquirePaymentLock(ctx, chargeID)
	if err != nil {
		return database.GetInvoiceStatusRow{}, fmt.Errorf("failed to check payment lock: %w", err)
	}
	if !lockAcquired {
		errutil.LogInfo(logger, errutil.LogDetails{
			Message: "Payment processing locked by another thread, skipping",
			Details: map[string]string{"charge_id": chargeID},
		})
		return qtx.GetInvoiceStatus(ctx, database.GetInvoiceStatusParams{
			InvoiceID: invoiceID,
			CreatedAt: invoiceCreatedAt,
		})
	}

	exists, err := qtx.CheckPaymentExists(ctx, database.CheckPaymentExistsParams{
		CreatedBefore: int32(90),
		ProviderRef:   sql.NullString{String: chargeID, Valid: true},
	})
	if err != nil {
		return database.GetInvoiceStatusRow{}, err
	}
	if exists {
		errutil.LogInfo(logger, errutil.LogDetails{
			Message: "Payment already recorded (found during lock phase), skipping",
			Details: map[string]string{"charge_id": chargeID},
		})
		return qtx.GetInvoiceStatus(ctx, database.GetInvoiceStatusParams{
			InvoiceID: invoiceID,
			CreatedAt: invoiceCreatedAt,
		})

	}

	inv, err := qtx.GetInvoiceDetails(ctx, database.GetInvoiceDetailsParams{
		InvoiceID: invoiceID,
		CreatedAt: invoiceCreatedAt,
	})
	if err != nil {
		return database.GetInvoiceStatusRow{}, fmt.Errorf("invoice not found: %w", err)
	}

	amountToPay := stringutil.ToMoney(inv.TotalAmount, inv.Currency)
	balance, _ := amountToPay.Subtract(stringutil.ToMoney(inv.PaidAmount.String, inv.Currency))
	maxAllowedAmount := int(balance.AsMajorUnits())

	effectiveAmount := verifiedAmount
	if effectiveAmount > maxAllowedAmount {
		errutil.LogInfo(logger, errutil.LogDetails{
			Message: "Verified amount exceeds invoice balance, capping to balance",
			Details: map[string]string{
				"charge_id":       chargeID,
				"verified_amount": fmt.Sprintf("%d", verifiedAmount),
				"max_allowed":     fmt.Sprintf("%d", maxAllowedAmount),
			},
		})
		effectiveAmount = maxAllowedAmount
	}

	originalAmountStr := fmt.Sprintf("%d", verifiedAmount)
	originalCurrencyStr := paymentCurrency

	finalAmountStr, exchangeRateStr := stringutil.HandleExchangeRates(int64(effectiveAmount), paymentCurrency, sysConfig.Get().ExchangeRateUsdMwk)

	var meta InvoiceMeta
	err = json.Unmarshal(inv.Metadata, &meta)
	if err != nil {
		return database.GetInvoiceStatusRow{}, fmt.Errorf("metadata unmarshalling failed: %w", err)
	}

	var beneficiaryID uuid.NullUUID
	if meta.BeneficiaryID != "" {
		if bid, err := uuid.Parse(meta.BeneficiaryID); err == nil {
			beneficiaryID = uuid.NullUUID{UUID: bid, Valid: true}
		}
	}

	provMeta := map[string]string{"method": string(paymentMethod)}
	provMetaBytes, _ := json.Marshal(provMeta)

	txID, txTime, err := stringutil.NewUUIDv7()
	if err != nil {
		return database.GetInvoiceStatusRow{}, fmt.Errorf("failed to create transactionID and creation time: %w", err)
	}

	_, err = qtx.RecordPayment(ctx, database.RecordPaymentParams{
		TransactionID:    txID,
		CreatedAt:        txTime,
		InvoiceID:        invoiceID,
		PayerID:          inv.UserID,
		BeneficiaryID:    beneficiaryID,
		ProviderRef:      sql.NullString{String: chargeID, Valid: true},
		Amount:           finalAmountStr,
		OriginalAmount:   sql.NullString{String: originalAmountStr, Valid: true},
		OriginalCurrency: sql.NullString{String: originalCurrencyStr, Valid: true},
		ExchangeRate:     sql.NullString{String: exchangeRateStr, Valid: true},
		Provider:         paymentMethod,
		SourceType:       inv.SourceType,
		SourceID:         inv.SourceID,
		ProviderMetadata: pqtype.NullRawMessage{RawMessage: provMetaBytes, Valid: true},
	})
	if err != nil {
		if errutil.IsUniqueViolation(err) {
			errutil.LogInfo(logger, errutil.LogDetails{
				Message: "Payment already recorded, skipping duplicate insert",
				Details: map[string]string{
					"charge_id": chargeID,
				},
			})

			return qtx.GetInvoiceStatus(ctx, database.GetInvoiceStatusParams{
				InvoiceID: invoiceID,
				CreatedAt: invoiceCreatedAt,
			})
		}
		return database.GetInvoiceStatusRow{}, fmt.Errorf("failed to record payment: %w", err)
	}

	err = qtx.SoftDeletePaymentChargeTracking(ctx, database.SoftDeletePaymentChargeTrackingParams{
		ExpiresAt: sql.NullTime{Time: time.Now().Add(72 * time.Hour), Valid: true},
		ChargeID:  chargeID,
	})
	if err != nil {
		errutil.LogError(logger, errutil.LogDetails{
			Message: "failed to remove transaction tracking",
			Details: map[string]string{"error": err.Error()},
		})
	}

	updatedInv, err := qtx.GetInvoiceStatus(ctx, database.GetInvoiceStatusParams{
		InvoiceID: invoiceID,
		CreatedAt: invoiceCreatedAt,
	})
	if err != nil {
		return database.GetInvoiceStatusRow{}, err
	}

	if err := tx.Commit(); err != nil {
		return database.GetInvoiceStatusRow{}, err
	}

	return updatedInv, nil
}

// FinalizeFulfillment unlocks the actual service or digital asset after a successful payment.
func FinalizeFulfillment(ctx context.Context, qtx *database.Queries, inv database.GetInvoiceStatusRow) error {
	if inv.InvoiceID == uuid.Nil || inv.UserID == uuid.Nil {
		return errors.New("cannot fulfill: invoice or user ID is missing")
	}

	switch inv.SourceType {
	case database.PaymentsSourceTypeBooking:
		err := qtx.ConfirmBooking(ctx, inv.SourceID)
		if err != nil {
			return fmt.Errorf("failed to confirm booking: %w", err)
		}

	case database.PaymentsSourceTypeMarketItem:
		err := qtx.RecordProductPurchase(ctx, database.RecordProductPurchaseParams{
			ProductID: inv.SourceID,
			BuyerID:   inv.UserID,
			Status:    database.MarketplacePaymentStatusPaid,
			Price:     inv.PaidAmount.String,
		})
		if err != nil {
			return fmt.Errorf("failed to record product purchase: %w", err)
		}

	case database.PaymentsSourceTypeAssignment:
		err := qtx.ConfirmAssignmentPayment(ctx, inv.SourceID)
		if err != nil {
			return fmt.Errorf("failed to confirm assignment: %w", err)
		}
	case database.PaymentsSourceTypeGroupClassEnrollment:
		err := qtx.ConfirmGroupClassEnrollment(ctx, inv.SourceID)
		if err != nil {
			return fmt.Errorf("failed to confirm group class monthly payment: %w", err)
		}

	}
	return nil
}

// SendSuccessNotification sends a receipt notification to the user.
func SendSuccessNotification(
	dist worker.Distributor,
	queries *database.Queries,
	userID uuid.UUID,
	amount int64,
	invStatus database.PaymentsInvoiceStatus,
	ref string,
	logger *slog.Logger,
) {
	var msg string
	projectName := stringutil.ProjectName()

	refText := ""
	if ref != "" {
		refText = fmt.Sprintf("\nReference: %s", ref)
	}

	switch invStatus {
	case database.PaymentsInvoiceStatusPaid:
		msg = fmt.Sprintf("Your payment of %d to %s was successful. Thank you!%s", amount, projectName, refText)

	case database.PaymentsInvoiceStatusPartial:
		msg = fmt.Sprintf("Your partial payment of %d to %s was successfully received. Please clear your remaining balance to complete this transaction.%s", amount, projectName, refText)

	default:
		msg = fmt.Sprintf("Your payment of %d to %s was received.%s", amount, projectName, refText)
	}

	notifications.Notify(dist, []uuid.UUID{userID}, database.MessagingNotificationTypePaymentReceived, msg, logger, "")
}

// CompleteBookingFinancials handles the DB transaction to mark a booking as complete
// and route the locked funds to the tutor's escrow.
func CompleteBookingFinancials(ctx context.Context, db *sql.DB, queries *database.Queries, bookingID uuid.UUID, logger *slog.Logger) (TutorID uuid.UUID, err error) {
	tx, err := db.Begin()
	if err != nil {
		return uuid.Nil, err
	}
	defer tx.Rollback()
	qtx := queries.WithTx(tx)

	booking, err := qtx.MarkBookingCompleted(ctx, bookingID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to mark booking completed: %w", err)
	}

	if err := qtx.ResolveBookingSuccess(ctx, bookingID); err != nil {
		return uuid.Nil, fmt.Errorf("failed to route funds to tutor: %w", err)
	}

	if booking.IsFreeTrial {
		err = qtx.IncrementTutorFreeTrialMinutes(ctx, database.IncrementTutorFreeTrialMinutesParams{
			TutorID:         booking.TutorID,
			DurationMinutes: booking.DurationMinutes,
		})
		if err != nil {
			errutil.LogError(logger, errutil.LogDetails{Message: "failed to increment trial minutes"})
		}
	}

	return booking.TutorID, tx.Commit()
}

// CancelAndRefundBooking handles the DB transaction to cancel a booking and
// refund the locked funds back to the student's available balance.
func CancelAndRefundBooking(ctx context.Context, db *sql.DB, queries *database.Queries, bookingID, studentID uuid.UUID, logger *slog.Logger) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	qtx := queries.WithTx(tx)

	_, err = qtx.CancelBooking(ctx, bookingID)
	if err != nil {
		return fmt.Errorf("failed to cancel booking: %w", err)
	}

	err = qtx.VoidInvoiceBySource(ctx, database.VoidInvoiceBySourceParams{
		SourceID:   bookingID,
		SourceType: database.PaymentsSourceTypeBooking,
	})
	if err != nil {
		errutil.LogWarn(logger, errutil.LogDetails{
			Message: "no unpaid invoice found to void during cancellation",
			Details: map[string]string{"booking_id": bookingID.String(), "error": err.Error()},
		})
	}

	if err := qtx.ResolveBookingCancellation(ctx, bookingID); err != nil {
		return fmt.Errorf("failed to refund student wallet: %w", err)
	}

	return tx.Commit()
}
