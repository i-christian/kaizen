package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"qlikrasen/frontend/pages/paymentsview"
	"qlikrasen/internal/bg/worker"
	"qlikrasen/internal/database"
	"qlikrasen/internal/pkg/envutil"
	"qlikrasen/internal/pkg/errutil"
	"qlikrasen/internal/pkg/form"
	"qlikrasen/internal/pkg/htmlutil"
	"qlikrasen/internal/pkg/securityutils"
	"qlikrasen/internal/pkg/stringutil"
	"qlikrasen/internal/pkg/timeutil"

	"github.com/Rhymond/go-money"
	"github.com/google/uuid"
)

type PaymentHandler struct {
	service *PaymentService
}

func NewPaymentHandler(s *PaymentService) *PaymentHandler {
	return &PaymentHandler{service: s}
}

// GetModal renders a payment modal
func (h *PaymentHandler) GetModal(w http.ResponseWriter, r *http.Request) {
	invID, err := uuid.Parse(r.PathValue("invoiceID"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid Invoice Selected", http.StatusBadRequest)
		return
	}

	invCreatedAt, err := time.Parse(time.RFC3339Nano, r.PathValue("created_at"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid Invoice selected", http.StatusBadRequest)
		return
	}

	inv, err := h.service.GetInvoiceDetails(r.Context(), invID, invCreatedAt)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Failed to load invoice details, please try again.", http.StatusInternalServerError)
		errutil.LogError(h.service.logger, errutil.LogDetails{
			Message: "failed to get invoice details for modal",
			Details: map[string]string{"error": err.Error(), "invoice_id": invID.String()},
		})
		return
	}

	refreshURL := r.Header.Get("HX-Current-URL")
	if refreshURL == "" {
		refreshURL = r.Referer()
	}

	if inv.Status == database.PaymentsInvoiceStatusPaid || inv.Status == database.PaymentsInvoiceStatusVoid {
		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentStatusNotice(
				fmt.Sprintf("This invoice is currently %s and cannot be modified.", inv.Status),
				refreshURL,
			),
		)
		return
	}

	amountToPay := stringutil.ToMoney(inv.TotalAmount, inv.Currency)
	balance, _ := amountToPay.Subtract(stringutil.ToMoney(inv.PaidAmount.String, inv.Currency))
	pCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	wallet, err := h.service.GetWalletAccount(r.Context(), inv.UserID)
	walletBalance := stringutil.ToMoney("0.00", inv.Currency)
	if err == nil {
		walletBalance = stringutil.ToMoney(wallet.AvailableBalance, inv.Currency)
	}
	canPayWithWallet := walletBalance.AsMajorUnits() >= balance.AsMajorUnits()

	operators, errOp := h.service.paychangu.GetMobileMoneyOperators(pCtx)
	if errOp != nil || len(operators) == 0 {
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
		paymentsview.PaymentModal(
			inv.InvoiceID.String(),
			inv.InvoiceNumber,
			stringutil.FromMoney(balance),
			inv.Currency,
			inv.CreatedAt,
			operators,
			stringutil.FromMoney(walletBalance),
			canPayWithWallet,
		),
	)
}

// ProcessPayment handles the form submission inside the modal
func (h *PaymentHandler) ProcessPayment(w http.ResponseWriter, r *http.Request) {
	f, err := form.New(r)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid input data", http.StatusBadRequest)
		return
	}

	invID, err := uuid.Parse(r.PathValue("invoiceID"))
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid invoice selection", http.StatusBadRequest)
		return
	}

	invoiceCreatedAtStr := f.Get("invoice_created_at")
	invoiceCreatedAt, err := time.Parse(time.RFC3339Nano, invoiceCreatedAtStr)
	if err != nil {
		htmlutil.RenderHTMXError(w, r, "Invalid Invoice selected", http.StatusBadRequest)
		return
	}

	paymentMethod := f.Get("payment_method")
	inputAmount := f.Get("amount")

	amount, _ := stringutil.ConvertStringToFloat(inputAmount)
	amountStr := stringutil.ConvertIntToString(int(amount))

	if amount == 0 {
		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentErrorState("Please enter a valid amount"),
		)
		return
	}

	inv, err := h.service.GetInvoiceDetails(r.Context(), invID, invoiceCreatedAt)
	if err != nil {
		errutil.BadRequestResponse(w, "Invoice not found")
		return
	}
	if inv.Status == database.PaymentsInvoiceStatusPaid {
		htmlutil.RenderComponent(w, r, h.service.sessionManager,
			paymentsview.PaymentErrorState("This invoice has already been paid."))
		return
	}

	if inv.Status == database.PaymentsInvoiceStatusVoid {
		htmlutil.RenderComponent(w, r, h.service.sessionManager,
			paymentsview.PaymentErrorState("This invoice has been voided and cannot be paid."))
		return
	}

	amountToPay := stringutil.ToMoney(inv.TotalAmount, inv.Currency)
	balance, _ := amountToPay.Subtract(stringutil.ToMoney(inv.PaidAmount.String, inv.Currency))

	if amount > balance.AsMajorUnits() {
		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentErrorState("Amount cannot be greater than balance"),
		)
		return
	}

	if inv.SourceType == database.PaymentsSourceTypeMarketItem && amount != balance.AsMajorUnits() {
		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentErrorState("Marketplace purchases must be paid in full."),
		)
		return
	}

	switch paymentMethod {
	case "wallet":
		refID, err := h.service.ProcessWalletPayment(r.Context(), inv, amountStr, r)
		if err != nil {
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "wallet payment failed",
				Details: map[string]string{"error": err.Error(), "invoice": invID.String()},
			})

			htmlutil.RenderComponent(w, r, h.service.sessionManager, paymentsview.PaymentErrorState("Failed to initiate mobile payment. Service might be down."))
			return
		}

		htmlutil.RenderComponent(w, r, h.service.sessionManager, paymentsview.PaymentSuccessState(refID))
		return

	case "mobile":
		phone := f.Get("phone")
		opRefID := f.Get("operator_ref_id")

		refID, chargeID, err := h.service.InitiateMobileCharge(r, amountStr, phone, opRefID, inv.InvoiceID, invoiceCreatedAt)
		if err != nil {
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "mobile payment initiation failed",
				Details: map[string]string{"error": err.Error()},
			})
			htmlutil.RenderComponent(w, r, h.service.sessionManager, paymentsview.PaymentErrorState("Failed to initiate mobile payment. Service might be down."))
			return
		}

		htmlutil.RenderComponent(w, r, h.service.sessionManager, paymentsview.PaymentProcessingState(refID, chargeID))
		return
	case "bank":
		resp, err := h.service.InitiateBankCharge(r, amountStr, money.MWK, invID, invoiceCreatedAt)
		if err != nil {
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "bank payment initiation failed",
				Details: map[string]string{"error": err.Error()},
			})
			htmlutil.RenderComponent(w, r, h.service.sessionManager, paymentsview.PaymentErrorState("Failed to generate bank details. Please try again later."))
			return
		}

		timestamp := int64(resp.Data.PaymentAccountDetails.AccountExpirationTimestamp)
		expiryTime := timeutil.AppTimeZone(time.Unix(timestamp, 0))
		amountToPay := stringutil.ToMoney(stringutil.ConvertIntToString(resp.Data.Transaction.Amount.Int()), inv.Currency)

		htmlutil.RenderComponent(
			w, r, h.service.sessionManager,
			paymentsview.PaymentBankDetailsState(
				amountToPay.Display(),
				resp.Data.PaymentAccountDetails.BankName,
				resp.Data.PaymentAccountDetails.AccountName,
				resp.Data.PaymentAccountDetails.AccountNumber,
				expiryTime.Format(time.RFC822),
				resp.Data.Transaction.ChargeID,
			),
		)

		return
	}

	errutil.BadRequestResponse(w, "Unsupported payment method")
}

func (h *PaymentHandler) CheckPaymentStatus(w http.ResponseWriter, r *http.Request) {
	user, ok := securityutils.GetUserFromContext(r.Context())
	if !ok {
		return
	}

	chargeID := r.PathValue("chargeID")

	success, err := h.service.VerifyAndRecord(r.Context(), chargeID, user.UserID)
	if err != nil {
		errutil.LogError(
			h.service.logger,
			errutil.LogDetails{
				Message: "failed to process payment",
				Details: map[string]string{
					"error":     err.Error(),
					"charge_id": chargeID,
				},
			},
		)
	}

	if success {
		h.service.sessionManager.Put(r.Context(), "flash", "Payment Confirmed!")
		h.service.sessionManager.Put(r.Context(), "flash_type", "success")

		w.Header().Set("HX-Refresh", "true")
		w.WriteHeader(http.StatusOK)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *PaymentHandler) HandlePaymentWebhook(w http.ResponseWriter, r *http.Request) {
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		errutil.BadRequestResponse(w, "Cannot read request body")
		return
	}
	r.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

	signature := r.Header.Get("Signature")
	webhookSecret := envutil.GetEnvOrFile("PAYCHANGU_WEBHOOK_SECRET")

	if !securityutils.IsValidSignature(bodyBytes, signature, webhookSecret) {
		ip, _ := securityutils.GetIPAddress(r)
		errutil.LogWarn(
			h.service.logger,
			errutil.LogDetails{
				Message: "invalid webhook signature received",
				Details: map[string]string{
					"ip": ip,
				},
			},
		)
		errutil.UnauthorisedResponse(w)
		return
	}

	var payload PayChanguWebhook
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		errutil.BadRequestResponse(w, errutil.ErrGenericError.Error())
		return
	}

	if payload.Status == "success" {
		charge, err := h.service.queries.GetPaymentChargeTracking(r.Context(), payload.ChargeID)
		if err != nil {
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "failed to get payment charge information",
				Details: map[string]string{"err": err.Error()},
			})
			errutil.BadServerErrResponse(w, errutil.ErrGenericError.Error())
			return
		}

		taskPayload := &worker.WebHookPaymentPayload{
			EventType:        payload.EventType,
			Status:           payload.Status,
			PaymentMethod:    charge.PaymentProvider.PaymentsPaymentProvider,
			ChargeID:         payload.ChargeID,
			InvoiceID:        charge.InvoiceID,
			Currency:         stringutil.NormaliseCurrency(payload.Currency),
			InvoiceCreatedAt: charge.InvoiceCreatedAt,
		}

		err = h.service.distributor.DistributeProcessPayment(r.Context(), taskPayload)
		if err != nil {
			errutil.LogError(h.service.logger, errutil.LogDetails{
				Message: "failed to enqueue payment task",
				Details: map[string]string{"err": err.Error()},
			})

			errutil.BadServerErrResponse(w, errutil.ErrGenericError.Error())
			return
		}
	}

	w.WriteHeader(http.StatusOK)
}
