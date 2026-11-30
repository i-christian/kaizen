package paychangu

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"qlikrasen/internal/database"
)

func (p *PayChangu) GetMobileMoneyOperators(ctx context.Context) ([]MobileMoneyOperator, error) {
	p.mu.RLock()
	cached := p.operatorsCache
	isValid := time.Now().Before(p.operatorsExpiry)
	p.mu.RUnlock()

	if isValid && len(cached) > 0 {
		return cached, nil
	}

	val, err, _ := p.requestGroup.Do("operators", func() (any, error) {
		var res BaseResponse[[]MobileMoneyOperator]

		if err := p.do(ctx, http.MethodGet, "/mobile-money", nil, &res); err != nil {
			return nil, err
		}

		p.mu.Lock()
		p.operatorsCache = res.Data
		p.operatorsExpiry = time.Now().Add(cacheTTL)
		p.mu.Unlock()

		return res.Data, nil
	})

	if err != nil {
		if len(cached) > 0 {
			slog.Warn(
				"PayChangu API unreachable; serving stale operators",
				"error", err,
				"cache_age", time.Since(p.operatorsExpiry),
			)
			return cached, nil
		}
		return nil, err
	}

	return val.([]MobileMoneyOperator), nil
}

func (p *PayChangu) InitiateDirectMobileCharge(ctx context.Context, req MobileMoneyChargeRequest) (*MobileMoneyChargeResponse, error) {
	var res MobileMoneyChargeResponse
	err := p.do(ctx, http.MethodPost, "/mobile-money/payments/initialize", req, &res)
	return &res, err
}

func (p *PayChangu) GetSupportedBanks(ctx context.Context, currency string) ([]Bank, error) {
	p.mu.RLock()
	cached, exists := p.banksCache[currency]
	expiry, expExists := p.banksExpiry[currency]
	isValid := exists && expExists && time.Now().Before(expiry)
	p.mu.RUnlock()

	if isValid && len(cached) > 0 {
		return cached, nil
	}

	key := fmt.Sprintf("banks:%s", currency)
	val, err, shared := p.requestGroup.Do(key, func() (any, error) {
		var res BaseResponse[[]Bank]
		path := fmt.Sprintf("/direct-charge/payouts/supported-banks?currency=%s", currency)

		if err := p.do(ctx, http.MethodGet, path, nil, &res); err != nil {
			return nil, err
		}

		p.mu.Lock()
		if p.banksCache == nil {
			p.banksCache = make(map[string][]Bank)
		}
		if p.banksExpiry == nil {
			p.banksExpiry = make(map[string]time.Time)
		}
		p.banksCache[currency] = res.Data
		p.banksExpiry[currency] = time.Now().Add(cacheTTL)
		p.mu.Unlock()

		return res.Data, nil
	})

	if err != nil {
		if len(cached) > 0 {
			slog.Warn("PayChangu API failed; serving stale banks", "error", err, "shared", shared)
			return cached, nil
		}
		return nil, err
	}

	return val.([]Bank), nil
}

func (p *PayChangu) InitiateBankCharge(ctx context.Context, req BankChargeRequest) (*BankChargeResponse, error) {
	var res BankChargeResponse
	err := p.do(ctx, http.MethodPost, "/direct-charge/payments/initialize", req, &res)
	return &res, err
}

func (p *PayChangu) VerifyTransactionOnGateway(ctx context.Context, chargeID string, paymentMethod database.PaymentsPaymentProvider) (status bool, amount int, currency string, err error) {
	switch paymentMethod {
	case database.PaymentsPaymentProviderBankTransfer:
		path := fmt.Sprintf("/direct-charge/transactions/%s/details", chargeID)
		var res BankChargeVerificationPayload

		if err := p.do(ctx, http.MethodGet, path, nil, &res); err != nil {
			return false, 0, "", err
		}

		isSuccess := strings.Contains(strings.ToLower(res.Data.Transaction.Status), "success")
		return isSuccess, res.Data.Transaction.Amount.Int(), res.Data.Transaction.Currency, nil

	case database.PaymentsPaymentProviderMobileMoney:
		path := fmt.Sprintf("/mobile-money/payments/%s/verify", chargeID)
		var res ChargeVerificationPayload

		if err := p.do(ctx, http.MethodGet, path, nil, &res); err != nil {
			return false, 0, "", err
		}

		isSuccess := strings.Contains(strings.ToLower(res.Data.Status), "success")
		return isSuccess, res.Data.Amount.Int(), res.Data.Currency, nil

	default:
		path := fmt.Sprintf("/verify-payment/%s", chargeID)
		var res ChargeVerificationPayload

		if err := p.do(ctx, http.MethodGet, path, nil, &res); err != nil {
			return false, 0, "", err
		}

		isSuccess := strings.Contains(strings.ToLower(res.Data.Status), "success")
		return isSuccess, res.Data.Amount.Int(), res.Data.Currency, nil
	}
}
