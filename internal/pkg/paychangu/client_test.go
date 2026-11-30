package paychangu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"qlikrasen/internal/pkg/assert"
)

func TestInitiateDirectMobileCharge_SuccessAndHeaders(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer sec_test_123", r.Header.Get("Authorization"))
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		assert.Equal(t, "POST", r.Method)

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{
			"status": "success",
			"message": "Charge initialized",
			"data": {"amount": 5000, "charge_id": "CH_XYZ", "ref_id": "REF_123", "status": "pending"}
		}`))
	}))
	defer server.Close()

	p := NewPayChangu("sec_test_123")
	p.baseURL = server.URL

	reqPayload := MobileMoneyChargeRequest{
		Mobile:        "265888123456",
		OperatorRefID: "airtel_id",
		Amount:        "5000",
		ChargeID:      "CH_XYZ",
	}

	res, err := p.InitiateDirectMobileCharge(context.Background(), reqPayload)
	assert.NoError(t, err)
	assert.Equal(t, "success", res.Status)
	assert.Equal(t, "CH_XYZ", res.Data.ChargeID)
	assert.Equal(t, FlexibleAmount(5000), res.Data.Amount)
}

func TestDo_NonRetryableClientFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"status":"error","message":"Invalid Phone Number"}`))
	}))
	defer server.Close()

	p := NewPayChangu("sec_test")
	p.baseURL = server.URL

	var res MobileMoneyChargeResponse
	err := p.do(context.Background(), http.MethodPost, "/test-path", nil, &res)

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "API Error (400): Invalid Phone Number")
}
