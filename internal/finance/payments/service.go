// Package payments handles the lifecycle of customer-facing bills (invoices),
// transaction records, external payment processing, and webhook event verifications.
package payments

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/finutils"
	"qlikrasen/internal/pkg/paychangu"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/sysconfig"

	"github.com/Rhymond/go-money"
	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
	"github.com/sqlc-dev/pqtype"
)

type PaymentService struct {
	conn           *sql.DB
	queries        *database.Queries
	sysConfig      *sysconfig.Cache
	logger         *slog.Logger
	sessionManager *scs.SessionManager
	paychangu      *paychangu.PayChangu
	distributor    worker.Distributor
}

func NewPaymentService(conn *sql.DB, q *database.Queries, l *slog.Logger, sm *scs.SessionManager, sysConfig *sysconfig.Cache, pc *paychangu.PayChangu, dis worker.Distributor) *PaymentService {
	return &PaymentService{
		conn:           conn,
		queries:        q,
		logger:         l,
		sessionManager: sm,
		paychangu:      pc,
		sysConfig:      sysConfig,
		distributor:    dis,
	}
}

type PayChanguWebhook struct {
	EventType string `json:"event_type"`
	Currency  string `json:"currency"`
	Status    string `json:"status"`
	Type      string `json:"type"`
	ChargeID  string `json:"charge_id"`
	Reference string `json:"reference"`
}

// InitiateMobileCharge performs a direct USSD push request and logs the attempt
func (s *PaymentService) InitiateMobileCharge(r *http.Request, amount, phone, opRefID string, invoiceID uuid.UUID, invoiceCreatedAt time.Time) (refID, chargeID string, err error) {
	randomText, _ := securityutils.GenerateStringAndHash()
	chargeID = "CR-" + strings.ToUpper(randomText[:8])

	payload := paychangu.MobileMoneyChargeRequest{
		Mobile:        phone,
		Amount:        amount,
		OperatorRefID: opRefID,
		ChargeID:      chargeID,
	}

	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	resp, err := s.paychangu.InitiateDirectMobileCharge(pCtx, payload)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to initialise direct mobile charge",
			Details: map[string]string{"error": err.Error()},
		})
		return "", "", errutil.ErrGenericError
	}

	if err := s.recordPendingTransaction(chargeID, invoiceID, invoiceCreatedAt, database.PaymentsPaymentProviderMobileMoney); err != nil {
		return "", "", err
	}

	audit.LogAction(
		s.distributor,
		database.MessagingAuditActionTypePaymentSubmitted,
		uuid.NullUUID{UUID: invoiceID, Valid: true},
		map[string]string{"method": "mobile_money", "charge_id": chargeID, "amount": amount},
		r, s.logger,
	)

	return resp.Data.RefID, resp.Data.ChargeID, nil
}

// InitiateBankCharge requests a virtual bank account and logs the attempt
func (s *PaymentService) InitiateBankCharge(r *http.Request, amount, currency string, invoiceID uuid.UUID, invoiceCreatedAt time.Time) (*paychangu.BankChargeResponse, error) {
	randomText, _ := securityutils.GenerateStringAndHash()
	chargeID := "CR-" + strings.ToUpper(randomText[:8])

	payload := paychangu.BankChargeRequest{
		Amount:        amount,
		ChargeID:      chargeID,
		PaymentMethod: "mobile_bank_transfer",
		Currency:      currency,
	}

	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	resp, err := s.paychangu.InitiateBankCharge(pCtx, payload)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to initialise bank charge",
			Details: map[string]string{"error": err.Error()},
		})
		return nil, errutil.ErrGenericError
	}

	if err := s.recordPendingTransaction(chargeID, invoiceID, invoiceCreatedAt, database.PaymentsPaymentProviderBankTransfer); err != nil {
		return nil, err
	}

	audit.LogAction(
		s.distributor,
		database.MessagingAuditActionTypePaymentSubmitted,
		uuid.NullUUID{UUID: invoiceID, Valid: true},
		map[string]string{"method": "bank_transfer", "charge_id": chargeID, "amount": amount},
		r, s.logger,
	)

	return resp, nil
}

func (s *PaymentService) recordPendingTransaction(chargeID string, invoiceID uuid.UUID, invoiceCreatedAt time.Time, paymentProvider database.PaymentsPaymentProvider) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, err := s.queries.RecordExternalPaymentCharge(ctx, database.RecordExternalPaymentChargeParams{
		ChargeID: chargeID,
		PaymentProvider: database.NullPaymentsPaymentProvider{
			PaymentsPaymentProvider: paymentProvider,
			Valid:                   true,
		},
		InvoiceID:        invoiceID,
		InvoiceCreatedAt: invoiceCreatedAt,
	})
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "failed to record external transaction",
			Details: map[string]string{"error": err.Error()},
		})
		return errutil.ErrGenericError
	}
	return nil
}

func (s *PaymentService) VerifyAndRecord(ctx context.Context, chargeID string, userID uuid.UUID) (bool, error) {
	exists, _ := s.queries.CheckPaymentExists(ctx, database.CheckPaymentExistsParams{
		CreatedBefore: int32(90),
		ProviderRef:   sql.NullString{String: chargeID, Valid: true},
	})
	if exists {
		return true, nil
	}

	track, err := s.queries.GetPaymentChargeTracking(ctx, chargeID)
	if err != nil {
		return false, err
	}

	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	isValid, amount, currency, err := s.paychangu.VerifyTransactionOnGateway(pCtx, track.ChargeID, track.PaymentProvider.PaymentsPaymentProvider)
	if err != nil || !isValid {
		return false, err
	}

	inv, err := finutils.RecordOnlinePayment(
		s.conn,
		s.queries,
		amount,
		stringutil.NormaliseCurrency(currency),
		track.InvoiceID,
		track.InvoiceCreatedAt,
		track.ChargeID,
		track.PaymentProvider.PaymentsPaymentProvider,
		s.sysConfig,
		s.logger,
	)
	if err != nil {
		return false, err
	}

	if inv.Status == database.PaymentsInvoiceStatusPaid {
		if err := finutils.FinalizeFulfillment(ctx, s.queries, inv); err != nil {
			errutil.LogError(s.logger, errutil.LogDetails{
				Message: "Payment succeeded but fulfillment failed",
				Details: map[string]string{"invoice_id": inv.InvoiceID.String(), "error": err.Error()},
			})
		}
	}

	finutils.SendSuccessNotification(s.distributor, s.queries, inv.UserID, int64(amount), inv.Status, chargeID, s.logger)

	_ = s.queries.SoftDeletePaymentChargeTracking(ctx, database.SoftDeletePaymentChargeTrackingParams{
		ChargeID:  chargeID,
		ExpiresAt: sql.NullTime{Time: time.Now(), Valid: true},
	})

	return true, nil
}

func (s *PaymentService) GetInvoiceDetails(ctx context.Context, invID uuid.UUID, createdAt time.Time) (database.GetInvoiceDetailsRow, error) {
	return s.queries.GetInvoiceDetails(ctx, database.GetInvoiceDetailsParams{
		InvoiceID: invID,
		CreatedAt: createdAt,
	})
}

func (s *PaymentService) GetWalletAccount(ctx context.Context, userID uuid.UUID) (database.GetWalletBalanceRow, error) {
	account, err := s.queries.GetWalletBalance(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			newAccount, createErr := s.queries.EnsureWalletExists(ctx, database.EnsureWalletExistsParams{
				UserID:   userID,
				Currency: money.MWK,
			})
			if createErr != nil {
				errutil.LogError(s.logger, errutil.LogDetails{
					Message: "failed to create new user wallet account",
					Details: map[string]string{
						"error": createErr.Error(),
					},
				})

				return database.GetWalletBalanceRow{}, createErr
			} else {
				errutil.LogInfo(
					s.logger,
					errutil.LogDetails{
						Message: "successfully created user new wallet account",
						Details: map[string]string{
							"user_id": userID.String(),
						},
					},
				)
			}

			return database.GetWalletBalanceRow{
				UserID:           newAccount.UserID,
				AvailableBalance: newAccount.AvailableBalance,
				PendingBalance:   newAccount.PendingBalance,
				LockedBalance:    newAccount.LockedBalance,
				IsFrozen:         newAccount.IsFrozen,
				EscrowDays:       int32(account.EscrowDays),
			}, nil
		}

		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "database error retrieving wallet balance",
			Details: map[string]string{"error": err.Error(), "user_id": userID.String()},
		})

		return database.GetWalletBalanceRow{}, errutil.ErrGenericError
	}

	return account, nil
}

// ProcessWalletPayment handles synchronous payment using the user's available wallet balance.
func (s *PaymentService) ProcessWalletPayment(ctx context.Context, inv database.GetInvoiceDetailsRow, amount string, r *http.Request) (string, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	qtx := s.queries.WithTx(tx)

	newBalance, err := qtx.DebitWalletAccount(ctx, database.DebitWalletAccountParams{
		UserID:           inv.UserID,
		AvailableBalance: amount,
	})
	if err != nil {
		if err == sql.ErrNoRows {
			return "", fmt.Errorf("insufficient wallet balance")
		}
		return "", err
	}

	randomText, _ := securityutils.GenerateStringAndHash()
	refID := "WAL-" + strings.ToUpper(randomText[:8])

	var meta finutils.InvoiceMeta
	err = json.Unmarshal(inv.Metadata, &meta)
	if err != nil {
		return "", fmt.Errorf("metadata unmarshalling failed: %w", err)
	}

	var beneficiaryID uuid.NullUUID
	if meta.BeneficiaryID != "" {
		if bid, err := uuid.Parse(meta.BeneficiaryID); err == nil {
			beneficiaryID = uuid.NullUUID{UUID: bid, Valid: true}
		}
	}

	provMeta := map[string]string{"method": string(database.PaymentsPaymentProviderWallet)}
	provMetaBytes, _ := json.Marshal(provMeta)

	txID, txTime, err := stringutil.NewUUIDv7()
	if err != nil {
		return "", fmt.Errorf("failed to generate transaction ID: %w", err)
	}

	originalAmountStr := amount
	originalCurrencyStr := inv.Currency
	amountVal, err := stringutil.ConvertStringToInt64(amount)
	if err != nil {
		return "", err
	}

	finalAmountStr, exchangeRateStr := stringutil.HandleExchangeRates(int64(amountVal), inv.Currency, s.sysConfig.Get().ExchangeRateUsdMwk)

	transaction, err := qtx.RecordPayment(ctx, database.RecordPaymentParams{
		TransactionID:    txID,
		CreatedAt:        txTime,
		InvoiceID:        inv.InvoiceID,
		PayerID:          inv.UserID,
		BeneficiaryID:    beneficiaryID,
		ProviderRef:      sql.NullString{String: refID, Valid: true},
		Amount:           finalAmountStr,
		OriginalAmount:   sql.NullString{String: originalAmountStr, Valid: true},
		OriginalCurrency: sql.NullString{String: originalCurrencyStr, Valid: true},
		ExchangeRate:     sql.NullString{String: exchangeRateStr, Valid: true},
		Provider:         database.PaymentsPaymentProviderWallet,
		SourceType:       inv.SourceType,
		SourceID:         inv.SourceID,
		ProviderMetadata: pqtype.NullRawMessage{RawMessage: provMetaBytes, Valid: true},
	})
	if err != nil {
		if strings.Contains(err.Error(), "unique_provider_ref") || strings.Contains(err.Error(), "23505") {
			errutil.LogInfo(s.logger, errutil.LogDetails{
				Message: "Payment already recorded, skipping duplicate insert",
				Details: map[string]string{
					"RefID": refID,
				},
			})

			return refID, nil
		}

		return "", err
	}

	err = qtx.InsertLedgerEntry(ctx, database.InsertLedgerEntryParams{
		AccountID:     inv.UserID,
		TransactionID: uuid.NullUUID{UUID: transaction.TransactionID, Valid: true},
		Description:   fmt.Sprintf("Payment for invoice #%s", inv.InvoiceNumber),
		Type:          database.PaymentsTransactionTypeDebit,
		Amount:        amount,
		BalanceAfter:  newBalance,
	})
	if err != nil {
		return "", err
	}

	updatedInv, err := qtx.GetInvoiceStatus(ctx, database.GetInvoiceStatusParams{
		InvoiceID: inv.InvoiceID,
		CreatedAt: inv.CreatedAt,
	})
	if err != nil {
		return "", err
	}

	if err := tx.Commit(); err != nil {
		return "", err
	}

	audit.LogAction(
		s.distributor,
		database.MessagingAuditActionTypePaymentSubmitted,
		uuid.NullUUID{UUID: inv.InvoiceID, Valid: true},
		map[string]string{"method": "wallet", "ref_id": refID, "payerID": inv.UserID.String()},
		r, s.logger,
	)

	if updatedInv.Status == database.PaymentsInvoiceStatusPaid {
		if err := finutils.FinalizeFulfillment(ctx, s.queries, updatedInv); err != nil {
			errutil.LogError(s.logger, errutil.LogDetails{
				Message: "Payment succeeded but fulfillment failed",
				Details: map[string]string{"invoice_id": inv.InvoiceID.String(), "error": err.Error()},
			})
		}
	}

	amountInt, _ := stringutil.ConvertStringToInt(amount)

	finutils.SendSuccessNotification(s.distributor, s.queries, inv.UserID, int64(amountInt), inv.Status, refID, s.logger)

	return refID, nil
}
