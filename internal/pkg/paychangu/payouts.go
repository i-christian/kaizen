package paychangu

import (
	"context"
	"fmt"
	"net/http"
)

func (p *PayChangu) InitiateMobileMoneyPayout(ctx context.Context, req MobileMoneyPayoutRequest) (*MobileMoneyPayoutResponse, error) {
	var res MobileMoneyPayoutResponse
	err := p.do(ctx, http.MethodPost, "/mobile-money/payouts/initialize", req, &res)
	return &res, err
}

func (p *PayChangu) InitiateBankPayout(ctx context.Context, req BankPayoutRequest) (*BankPayoutResponse, error) {
	if req.PayoutMethod == "" {
		req.PayoutMethod = "bank_transfer"
	}
	var res BankPayoutResponse
	err := p.do(ctx, http.MethodPost, "/direct-charge/payouts/initialize", req, &res)
	return &res, err
}

func (p *PayChangu) GetMobileMoneyPayoutDetails(ctx context.Context, chargeID string) (*MobileMoneyPayoutDetailsResponse, error) {
	var res MobileMoneyPayoutDetailsResponse
	path := fmt.Sprintf("/mobile-money/payments/%sdetails", chargeID)
	err := p.do(ctx, http.MethodGet, path, nil, &res)
	return &res, err
}

func (p *PayChangu) GetBankPayoutDetails(ctx context.Context, chargeID string) (*BankPayoutDetailsResponse, error) {
	var res BankPayoutDetailsResponse
	path := fmt.Sprintf("/direct-charge/payouts/%s/details", chargeID)
	err := p.do(ctx, http.MethodGet, path, nil, &res)
	return &res, err
}
