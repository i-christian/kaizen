package paychangu

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qlikrasen/internal/database"
)

func TestFlexibleAmount_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		jsonVal string
		want    int
		wantErr bool
	}{
		{
			name:    "int value",
			jsonVal: `1500`,
			want:    1500,
		},
		{
			name:    "zero int",
			jsonVal: `0`,
			want:    0,
		},
		{
			name:    "float64 whole number",
			jsonVal: `1500.0`,
			want:    1500,
		},
		{
			name:    "float64 decimal rounds to nearest int",
			jsonVal: `1500.6`,
			want:    1501,
		},
		{
			name:    "numeric string",
			jsonVal: `"2500"`,
			want:    2500,
		},
		{
			name:    "numeric string with whitespace",
			jsonVal: `"  3200  "`,
			want:    3200,
		},
		{
			name:    "decimal string",
			jsonVal: `"4500.00"`,
			want:    4500,
		},
		{
			name:    "empty string",
			jsonVal: `""`,
			want:    0,
		},
		{
			name:    "null value",
			jsonVal: `null`,
			want:    0,
		},
		{
			name:    "invalid non-numeric string",
			jsonVal: `"not-a-number"`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got FlexibleAmount
			err := json.Unmarshal([]byte(tc.jsonVal), &got)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.jsonVal)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.jsonVal, err)
			}
			if got.Int() != tc.want {
				t.Fatalf("got amount %d, want %d", got.Int(), tc.want)
			}
		})
	}
}

func TestVerifyTransactionOnGateway_AmountTypes(t *testing.T) {
	tests := []struct {
		name          string
		paymentMethod database.PaymentsPaymentProvider
		expectedPath  string
		responseJSON  string
		wantStatus    bool
		wantAmount    int
		wantCurrency  string
		wantErr       bool
	}{
		{
			name:          "mobile money with string amount",
			paymentMethod: database.PaymentsPaymentProviderMobileMoney,
			expectedPath:  "/mobile-money/payments/chg_123/verify",
			responseJSON: `{
				"status": "success",
				"message": "ok",
				"data": {
					"amount": "5000",
					"status": "success",
					"currency": "MWK"
				}
			}`,
			wantStatus:   true,
			wantAmount:   5000,
			wantCurrency: "MWK",
		},
		{
			name:          "mobile money with int amount",
			paymentMethod: database.PaymentsPaymentProviderMobileMoney,
			expectedPath:  "/mobile-money/payments/chg_124/verify",
			responseJSON: `{
				"status": "success",
				"message": "ok",
				"data": {
					"amount": 7500,
					"status": "successful",
					"currency": "MWK"
				}
			}`,
			wantStatus:   true,
			wantAmount:   7500,
			wantCurrency: "MWK",
		},
		{
			name:          "mobile money with float64 amount",
			paymentMethod: database.PaymentsPaymentProviderMobileMoney,
			expectedPath:  "/mobile-money/payments/chg_125/verify",
			responseJSON: `{
				"status": "success",
				"message": "ok",
				"data": {
					"amount": 9200.0,
					"status": "success",
					"currency": "MWK"
				}
			}`,
			wantStatus:   true,
			wantAmount:   9200,
			wantCurrency: "MWK",
		},
		{
			name:          "bank transfer with string amount",
			paymentMethod: database.PaymentsPaymentProviderBankTransfer,
			expectedPath:  "/direct-charge/transactions/chg_200/details",
			responseJSON: `{
				"status": "success",
				"message": "ok",
				"data": {
					"transaction": {
						"amount": "15000",
						"status": "success",
						"currency": "MWK"
					}
				}
			}`,
			wantStatus:   true,
			wantAmount:   15000,
			wantCurrency: "MWK",
		},
		{
			name:          "default endpoint with mixed float string amount",
			paymentMethod: database.PaymentsPaymentProvider("other"),
			expectedPath:  "/verify-payment/chg_300",
			responseJSON: `{
				"status": "success",
				"message": "ok",
				"data": {
					"amount": "2500.0",
					"status": "pending",
					"currency": "MWK"
				}
			}`,
			wantStatus:   false,
			wantAmount:   2500,
			wantCurrency: "MWK",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.expectedPath {
					t.Errorf("got path %s, want %s", r.URL.Path, tc.expectedPath)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.responseJSON))
			}))
			defer srv.Close()

			chargeID := strings.TrimPrefix(tc.expectedPath, "/mobile-money/payments/")
			chargeID = strings.TrimSuffix(chargeID, "/verify")
			if idx := strings.LastIndex(tc.expectedPath, "/"); idx != -1 {
				parts := strings.SplitSeq(strings.Trim(tc.expectedPath, "/"), "/")
				for p := range parts {
					if strings.HasPrefix(p, "chg_") {
						chargeID = p
						break
					}
				}
			}

			client := NewPayChangu("test_secret_key")
			client.baseURL = srv.URL
			client.client = srv.Client()

			gotStatus, gotAmount, gotCurrency, err := client.VerifyTransactionOnGateway(
				context.Background(),
				chargeID,
				tc.paymentMethod,
			)

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotStatus != tc.wantStatus {
				t.Errorf("got status %v, want %v", gotStatus, tc.wantStatus)
			}
			if gotAmount != tc.wantAmount {
				t.Errorf("got amount %d, want %d", gotAmount, tc.wantAmount)
			}
			if gotCurrency != tc.wantCurrency {
				t.Errorf("got currency %q, want %q", gotCurrency, tc.wantCurrency)
			}
		})
	}
}
