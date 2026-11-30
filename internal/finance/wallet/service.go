// Package wallet provides functionality for managing user account balances,
// tracking financial history through an immutable ledger, and safely processing
// outbound funds via external payout providers.
package wallet

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"qlikrasen/frontend/pages/walletview"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/audit"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/finutils"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/paychangu"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/Rhymond/go-money"
	"github.com/alexedwards/scs/v2"
	"github.com/google/uuid"
)

const ledgerPerPage = 10

type WalletService struct {
	conn           *sql.DB
	queries        *database.Queries
	logger         *slog.Logger
	sessionManager *scs.SessionManager
	paychangu      *paychangu.PayChangu
	distributor    worker.Distributor
}

func NewWalletService(conn *sql.DB, q *database.Queries, l *slog.Logger, sm *scs.SessionManager, pc *paychangu.PayChangu, dis worker.Distributor) *WalletService {
	return &WalletService{
		conn:           conn,
		queries:        q,
		logger:         l,
		sessionManager: sm,
		paychangu:      pc,
		distributor:    dis,
	}
}

type WithdrawalParams struct {
	UserID          uuid.UUID
	Amount          string
	Provider        string
	Destination     string
	BankUUID        string
	BankAccountName string
	OperatorRefID   string
}

func (s *WalletService) GetWalletAccount(ctx context.Context, userID uuid.UUID) (database.GetWalletBalanceRow, error) {
	account, err := s.queries.GetWalletBalance(ctx, userID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			_, createErr := s.queries.EnsureWalletExists(ctx, database.EnsureWalletExistsParams{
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
			}

			errutil.LogInfo(s.logger, errutil.LogDetails{
				Message: "successfully created user new wallet account",
				Details: map[string]string{
					"user_id": userID.String(),
				},
			})

			newAccount, fetchErr := s.queries.GetWalletBalance(ctx, userID)
			if fetchErr != nil {
				errutil.LogError(s.logger, errutil.LogDetails{
					Message: "failed to retrieve newly created wallet balance",
					Details: map[string]string{
						"error":   fetchErr.Error(),
						"user_id": userID.String(),
					},
				})
				return database.GetWalletBalanceRow{}, errutil.ErrGenericError
			}

			return newAccount, nil
		}

		errutil.LogError(s.logger, errutil.LogDetails{
			Message: "database error retrieving wallet balance",
			Details: map[string]string{"error": err.Error(), "user_id": userID.String()},
		})

		return database.GetWalletBalanceRow{}, errutil.ErrGenericError
	}

	return account, nil
}

func (s *WalletService) GetWalletDashboardData(ctx context.Context, userID uuid.UUID, cursorStr, filterType, activeTab string) (walletview.WalletDataResult, error) {
	account, err := s.GetWalletAccount(ctx, userID)
	if err != nil {
		return walletview.WalletDataResult{}, err
	}

	trendData, err := s.queries.GetWalletEarningTrend(ctx, userID)
	trendStr := ""
	if err == nil {
		currTotal, _ := stringutil.ConvertStringToFloat(trendData.CurrentTotal)
		prevTotal, _ := stringutil.ConvertStringToFloat(trendData.PreviousTotal)

		if currTotal > 0 || prevTotal > 0 {
			sign := ""
			if trendData.PercentageChange > 0 {
				sign = "+"
			}
			trendStr = fmt.Sprintf("%s%.1f%%", sign, trendData.PercentageChange)
		}
	}

	result := walletview.WalletDataResult{
		Account:        account,
		Trend:          trendStr,
		EscrowHoldDays: int(account.EscrowDays),
		ActiveTab:      activeTab,
	}

	limit := ledgerPerPage

	var cursorTime sql.NullTime
	var cursorID uuid.NullUUID

	if cTime, cID, ok := htmlutil.DecodeCursor(cursorStr); ok {
		cursorTime = sql.NullTime{Time: cTime, Valid: true}
		cursorID.Scan(cID)
	}

	switch activeTab {
	case "ledger":
		filterTypeDB := database.PaymentsTransactionType(filterType)
		result.FilterType = filterTypeDB

		ledger, err := s.queries.ListLedgerEntries(ctx, database.ListLedgerEntriesParams{
			AccountID:       userID,
			Type:            database.NullPaymentsTransactionType{PaymentsTransactionType: filterTypeDB, Valid: filterType != ""},
			CursorCreatedAt: cursorTime,
			CursorID:        cursorID,
			LimitParam:      int32(limit),
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return walletview.WalletDataResult{}, err
		}

		var nextCursor string
		if len(ledger) == int(limit) {
			last := ledger[len(ledger)-1]
			nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.EntryID.String())
		}

		result.Ledger = ledger
		result.LedgerNextCursor = nextCursor

	case "invoices":
		invoices, err := s.queries.ListUserInvoices(ctx, database.ListUserInvoicesParams{
			UserID:          userID,
			CursorCreatedAt: cursorTime,
			CursorID:        cursorID,
			LimitParam:      int32(limit),
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return walletview.WalletDataResult{}, err
		}

		var nextCursor string
		if len(invoices) == int(limit) {
			last := invoices[len(invoices)-1]
			nextCursor = htmlutil.EncodeCursor(last.CreatedAt, last.InvoiceID.String())
		}

		result.Invoices = invoices
		result.InvoiceNextCursor = nextCursor
	}

	return result, nil
}

func (s *WalletService) RequestPayout(r *http.Request, params WithdrawalParams) error {
	ctx := r.Context()
	randomText, _ := securityutils.GenerateStringAndHash()
	chargeID := "DE-" + strings.ToUpper(randomText[:8])
	maskedDest := securityutils.MaskAccount(params.Destination)

	encryptedDest, err := securityutils.EncryptSymmetric(params.Destination)
	if err != nil {
		errutil.LogError(s.logger, errutil.LogDetails{Message: "failed to encrypt destination", Details: map[string]string{"error": err.Error(), "user_id": params.UserID.String()}})
		return errutil.ErrUnexpectedError
	}

	dbProvider := database.WalletPayoutProviderBankTransfer
	if params.Provider == "mobile" {
		dbProvider = database.WalletPayoutProviderMobileMoney
	}

	_, err = s.queries.CreateWithdrawalRequest(ctx, database.CreateWithdrawalRequestParams{
		UserID:              params.UserID,
		Amount:              params.Amount,
		DestinationAccount:  encryptedDest,
		MaskedDestination:   maskedDest,
		DestinationProvider: dbProvider,
		ProviderRef:         sql.NullString{String: chargeID, Valid: true},
	})
	if err != nil {
		return fmt.Errorf("insufficient balance or account frozen")
	}

	var apiErr error
	var payoutStatus string
	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if params.Provider == "mobile" {
		var resp *paychangu.MobileMoneyPayoutResponse
		resp, apiErr = s.paychangu.InitiateMobileMoneyPayout(pCtx, paychangu.MobileMoneyPayoutRequest{
			Mobile:        params.Destination,
			Amount:        params.Amount,
			ChargeID:      chargeID,
			OperatorRefID: params.OperatorRefID,
		})
		if apiErr == nil && resp != nil {
			payoutStatus = resp.Data.Transaction.Status
		}
	} else {
		var resp *paychangu.BankPayoutResponse
		resp, apiErr = s.paychangu.InitiateBankPayout(pCtx, paychangu.BankPayoutRequest{
			Amount:            params.Amount,
			ChargeID:          chargeID,
			BankAccountNumber: params.Destination,
			BankUUID:          params.BankUUID,
			BankAccountName:   params.BankAccountName,
		})
		if apiErr == nil && resp != nil {
			payoutStatus = resp.Data.Transaction.Status
		}
	}

	lowerStatus := strings.ToLower(payoutStatus)
	if apiErr != nil || lowerStatus == "failed" || lowerStatus == "declined" || lowerStatus == "" {
		reason := "payout_rejected"
		if apiErr != nil {
			reason = apiErr.Error()
		} else if lowerStatus == "" {
			reason = "gateway_returned_empty_status"
		}

		if refundErr := finutils.RefundFailedWithdrawal(ctx, s.conn, s.queries, params.UserID, chargeID, params.Amount, reason); refundErr != nil {
			errutil.LogError(s.logger, errutil.LogDetails{
				Message: "failed to refund withdrawal",
				Details: map[string]string{
					"error":     refundErr.Error(),
					"user_id":   params.UserID.String(),
					"charge_id": chargeID,
				},
			})
		}

		audit.LogAction(
			s.distributor,
			database.MessagingAuditActionTypePayoutRefunded,
			uuid.NullUUID{UUID: params.UserID, Valid: true},
			map[string]string{"charge_id": chargeID, "reason": "gateway_failure", "error": reason},
			r, s.logger,
		)

		return errutil.ErrGenericError
	}

	if strings.Contains(lowerStatus, "success") {
		withD, err := s.queries.UpdateWithdrawalStatus(ctx, database.UpdateWithdrawalStatusParams{
			ProviderRef: sql.NullString{String: chargeID, Valid: true},
			Status:      database.WalletWithdrawalStatusCompleted,
		})
		if err != nil {
			errutil.LogError(s.logger, errutil.LogDetails{
				Message: "failed to mark transaction as successful",
				Details: map[string]string{
					"error":  err.Error(),
					"status": withD.ProviderRef.String,
				},
			})
		} else {
			finutils.SendPayoutSuccessNotification(s.distributor, params.UserID, params.Amount, chargeID, s.logger)
		}

		audit.LogAction(
			s.distributor,
			database.MessagingAuditActionTypePayoutSubmitted,
			uuid.NullUUID{UUID: params.UserID, Valid: true},
			map[string]string{"type": "withdrawal", "provider": params.Provider, "charge_id": chargeID, "amount": params.Amount},
			r, s.logger,
		)
	}

	return nil
}
