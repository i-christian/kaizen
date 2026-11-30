package wallet

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"qlikrasen/frontend/pages/paymentsview"
	"qlikrasen/frontend/pages/walletview"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
)

type WalletHandler struct {
	service *WalletService
}

func NewWalletHandler(s *WalletService) *WalletHandler {
	return &WalletHandler{service: s}
}

// WalletDashboard loads the user's wallet overview and paginated ledger history.
func (h *WalletHandler) WalletDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, ok := securityutils.GetUserFromContext(ctx)
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	userTz := user.Timezone
	if userTz == "" {
		userTz = "Africa/Blantyre"
	}

	cursorStr := r.URL.Query().Get("cursor")
	filterType := r.URL.Query().Get("type")
	tab := r.URL.Query().Get("tab")

	if tab == "" {
		if user.Role == string(database.IdentityUserRoleStudent) {
			tab = "invoices"
		} else {
			tab = "ledger"
		}
	}

	data, err := h.service.GetWalletDashboardData(ctx, user.UserID, cursorStr, filterType, tab)
	if err != nil {
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to load wallet page",
			Details: map[string]string{
				"error":  err.Error(),
				"userID": user.UserID.String(),
			},
		})
	}

	isHxHistory := r.Header.Get("HX-History-Restore-Request") == "true"
	if r.Header.Get("HX-Request") == "true" && cursorStr != "" && !isHxHistory {
		switch tab {
		case "ledger":
			htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.LedgerRows(user.Role, userTz, data.Ledger, data.LedgerNextCursor, string(data.FilterType)))
			return
		case "invoices":
			htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.InvoiceRows(userTz, data.Invoices, data.InvoiceNextCursor))
			return
		}
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WalletPage(user.Role, userTz, data))
}

func (h *WalletHandler) LedgerDetail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, ok := securityutils.GetUserFromContext(ctx)
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	userTz := user.Timezone
	if userTz == "" {
		userTz = "Africa/Blantyre"
	}

	idStr := r.PathValue("id")
	entryID, err := uuid.Parse(idStr)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Wrong ledger selected", http.StatusBadRequest)
		return
	}

	createdAt, err := time.Parse(time.RFC3339Nano, r.PathValue("created_at"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Wrong ledger selected", http.StatusBadRequest)
		return
	}

	entry, err := h.service.queries.GetLedgerEntry(ctx, database.GetLedgerEntryParams{
		EntryID:   entryID,
		CreatedAt: createdAt,
	})
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "ledger not found", http.StatusNotFound)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get ledger",
			Details: map[string]string{
				"error":    err.Error(),
				"entry_id": entryID.String(),
			},
		})

		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.TransactionDetailDrawer(entry, userTz))
}

// ShowPayoutModal fetches available APIs (Operators/Banks) and renders the payout request interface.
func (h *WalletHandler) ShowPayoutModal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, ok := securityutils.GetUserFromContext(ctx)
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	balance, err := h.service.GetWalletAccount(ctx, user.UserID)
	if err != nil {
		errutil.BadServerErrResponse(w, "Unable to fetch available balance")
		return
	}

	isFrozen := h.checkWalletAccountStatus(w, r, balance.UserID, balance.IsFrozen)
	if isFrozen {
		return
	}

	val, _ := stringutil.ConvertStringToFloat(balance.AvailableBalance)
	if val <= 0 {
		refreshURL := r.Header.Get("HX-Current-URL")
		if refreshURL == "" {
			refreshURL = r.Referer()
		}

		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentStatusNotice(
				fmt.Sprintf(
					"Your available balance is %s. You need cleared funds in your wallet to request a withdrawal.", stringutil.FormatMoney(fmt.Sprint(val), balance.Currency),
				),
				refreshURL,
			),
		)
		return
	}

	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	operators, errOp := h.service.paychangu.GetMobileMoneyOperators(pCtx)
	banks, errBank := h.service.paychangu.GetSupportedBanks(pCtx, money.MWK)

	if errOp != nil || errBank != nil || len(operators) == 0 || len(banks) == 0 {
		refreshURL := r.Header.Get("HX-Current-URL")
		if refreshURL == "" {
			refreshURL = r.Referer()
		}

		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentStatusNotice(
				"Payment gateways are temporarily unavailable. Please try again later.",
				refreshURL,
			),
		)
		return
	}

	htmlutil.RenderComponent(
		w, r,
		h.service.sessionManager,
		walletview.PayoutModal(balance.AvailableBalance, balance.Currency, operators, banks),
	)
}

func (h *WalletHandler) checkWalletAccountStatus(w http.ResponseWriter, r *http.Request, accountNo uuid.UUID, frozen bool) bool {
	if accountNo != uuid.Nil && frozen {
		refreshURL := r.Header.Get("HX-Current-URL")
		if refreshURL == "" {
			refreshURL = r.Referer()
		}

		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentStatusNotice(
				"Your account has been frozen due to security policies. Withdrawals are temporarily disabled.",
				refreshURL,
			),
		)
		return frozen
	}

	return frozen
}

// ProcessWithdrawal handles the form submission from the Payout Modal.
func (h *WalletHandler) ProcessWithdrawal(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, ok := securityutils.GetUserFromContext(ctx)
	if !ok {
		errutil.UnauthorisedResponse(w)
		return
	}

	f, err := form.New(r)
	if err != nil {
		errutil.BadRequestResponse(w, "Invalid form data")
		return
	}

	amount := f.Get("amount")
	provider := f.Get("provider")
	destination := f.Get("destination")

	if amount == "" || destination == "" {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WithdrawalResult(false, "Amount and destination are required."))
		return
	}

	requestedAmount, _ := stringutil.ConvertStringToFloat(amount)

	balance, err := h.service.GetWalletAccount(r.Context(), user.UserID)
	if err != nil {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WithdrawalResult(false, errutil.ErrGenericError.Error()))
		return
	}

	isFrozen := h.checkWalletAccountStatus(w, r, balance.UserID, balance.IsFrozen)
	if isFrozen {
		return
	}

	available, _ := stringutil.ConvertStringToFloat(balance.AvailableBalance)

	if requestedAmount <= 0 {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WithdrawalResult(false, "Please enter a valid amount greater than zero."))
		return
	}

	if requestedAmount > available {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WithdrawalResult(false, "Insufficient funds."))
		return
	}

	params := WithdrawalParams{
		UserID:          user.UserID,
		Amount:          amount,
		Provider:        provider,
		Destination:     destination,
		BankUUID:        f.Get("bank_uuid"),
		BankAccountName: f.Get("bank_account_name"),
		OperatorRefID:   f.Get("operator_ref_id"),
	}

	err = h.service.RequestPayout(r, params)
	if err != nil {
		htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WithdrawalResult(false, "Withdrawal failed: "+err.Error()))
		return
	}

	htmlutil.RenderComponent(w, r, h.service.sessionManager, walletview.WithdrawalResult(true, "Withdrawal requested successfully! Funds are on the way."))
}
