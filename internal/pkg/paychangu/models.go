// Package paychangu handles paychangu requests for mobile and banks direct charge initilisation
package paychangu

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	defaultBaseURL = "https://api.paychangu.com"
	cacheTTL       = 24 * time.Hour
)

// FlexibleAmount handles JSON numbers (int/float64), numeric strings, and null.
type FlexibleAmount int

func (a *FlexibleAmount) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*a = 0
		return nil
	}

	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return fmt.Errorf("invalid amount string: %w", err)
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*a = 0
			return nil
		}

		if iv, err := strconv.Atoi(s); err == nil {
			*a = FlexibleAmount(iv)
			return nil
		}

		fv, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return fmt.Errorf("cannot parse amount %q as number: %w", s, err)
		}
		*a = FlexibleAmount(math.Round(fv))
		return nil
	}

	var fv float64
	if err := json.Unmarshal(trimmed, &fv); err != nil {
		return fmt.Errorf("invalid amount number: %w", err)
	}
	if math.IsNaN(fv) || math.IsInf(fv, 0) {
		return fmt.Errorf("non-finite amount value")
	}

	*a = FlexibleAmount(math.Round(fv))
	return nil
}

func (a FlexibleAmount) Int() int {
	return int(a)
}

func (a FlexibleAmount) String() string {
	return strconv.Itoa(int(a))
}

type PayChangu struct {
	secretkey string
	baseURL   string
	client    *http.Client

	mu              sync.RWMutex
	operatorsCache  []MobileMoneyOperator
	operatorsExpiry time.Time
	banksCache      map[string][]Bank
	banksExpiry     map[string]time.Time
	requestGroup    singleflight.Group
}

func NewPayChangu(secretKey string) *PayChangu {
	return &PayChangu{
		secretkey: secretKey,
		baseURL:   defaultBaseURL,
		client:    &http.Client{Timeout: 1 * time.Minute},
	}
}

func (p *PayChangu) String() string {
	return fmt.Sprintf("PayChangu(baseURL=%s, key=REDACTED)", p.baseURL)
}

// The Error struct is used to capture errors
// returned by the PayChangu API.
type Error struct {
	Status  string          `json:"status"`
	Message json.RawMessage `json:"message"` // Can be a string OR an object
}

// GetErrorMessage attempts to extract a string from the message field
func (e *Error) GetErrorMessage() string {
	var str string
	if err := json.Unmarshal(e.Message, &str); err == nil {
		return str
	}

	return "validation_error: " + string(e.Message)
}

type BaseResponse[T any] struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

type TransactionCharges struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

// MobileMoneyOperator represents a supported operator from the API
type MobileMoneyOperator struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	RefID     string `json:"ref_id"`
	ShortCode string `json:"short_code"`
}

// Bank represents supported bank operators
type Bank struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

// MobileMoneyChargeRequest is the payload for incoming payments
type MobileMoneyChargeRequest struct {
	Mobile        string `json:"mobile"`
	OperatorRefID string `json:"mobile_money_operator_ref_id"`
	Amount        string `json:"amount"`
	ChargeID      string `json:"charge_id"`
}

type (
	MobileMoneyChargeResponse = BaseResponse[MobileMoneyChargeData]
	MobileMoneyChargeData     struct {
		Amount   FlexibleAmount `json:"amount"`
		ChargeID string         `json:"charge_id"`
		RefID    string         `json:"ref_id"`
		Status   string         `json:"status"`
	}
)

type BankChargeRequest struct {
	Amount        string `json:"amount"`
	ChargeID      string `json:"charge_id"`
	PaymentMethod string `json:"payment_method"` // defaults to mobile_bank_transfer
	Currency      string `json:"currency"`       // defaults to MWK
}

type (
	BankChargeResponse = BaseResponse[BankChargeData]

	BankChargeData struct {
		PaymentAccountDetails PaymentAccountDetails `json:"payment_account_details"`
		Transaction           Transaction           `json:"transaction"`
	}

	PaymentAccountDetails struct {
		BankName                   string `json:"bank_name"`
		AccountNumber              string `json:"account_number"`
		AccountName                string `json:"account_name"`
		AccountExpirationTimestamp int64  `json:"account_expiration_timestamp"`
	}

	Transaction struct {
		Amount             FlexibleAmount     `json:"amount"`
		ChargeID           string             `json:"charge_id"`
		RefID              string             `json:"ref_id"`
		Status             string             `json:"status"`
		TraceID            string             `json:"trace_id"`
		TransactionCharges TransactionCharges `json:"transaction_charges"`
	}
)

type (
	ChargeVerificationPayload = BaseResponse[ChargeVerificationData]
	ChargeVerificationData    struct {
		Amount             FlexibleAmount     `json:"amount"`
		Status             string             `json:"status"`
		RefID              string             `json:"ref_id"`
		Attempts           int                `json:"attempts"`
		Currency           string             `json:"currency"`
		EventType          string             `json:"event_type"`
		Mode               string             `json:"mode"`
		TransID            string             `json:"trans_id"`
		TransactionCharges TransactionCharges `json:"transaction_charges"`
	}
)

// MobileMoneyPayoutRequest represents the payload for sending money to mobile money
type MobileMoneyPayoutRequest struct {
	Mobile        string `json:"mobile"`
	OperatorRefID string `json:"mobile_money_operator_ref_id"`
	Amount        string `json:"amount"`
	ChargeID      string `json:"charge_id"`
	// Optional fields
	Email             string `json:"email,omitempty"`
	FirstName         string `json:"first_name,omitempty"`
	LastName          string `json:"last_name,omitempty"`
	TransactionStatus string `json:"transaction_status,omitempty"`
}

// MobileMoneyPayoutResponse represents the API response for a mobile money payout
type (
	MobileMoneyPayoutResponse = BaseResponse[MobileMoneyPayoutData]
	MobileMoneyPayoutData     struct {
		Transaction struct {
			Amount   FlexibleAmount `json:"amount"`
			ChargeID string         `json:"charge_id"`
			RefID    string         `json:"ref_id"`
			Status   string         `json:"status"`
			Mobile   string         `json:"mobile"`
			Currency string         `json:"currency"`
		} `json:"transaction"`
	}
)

// BankPayoutRequest represents the payload for sending money to a bank account
type BankPayoutRequest struct {
	PayoutMethod      string `json:"payout_method"` // Defaults to "bank_transfer"
	BankUUID          string `json:"bank_uuid"`
	Amount            string `json:"amount"`
	ChargeID          string `json:"charge_id"`
	BankAccountName   string `json:"bank_account_name"`
	BankAccountNumber string `json:"bank_account_number"`
	// Optional fields
	Email     string `json:"email,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
}

// BankPayoutResponse represents the API response for a bank payout
type (
	BankPayoutResponse = BaseResponse[BankPayoutData]
	BankPayoutData     struct {
		Transaction struct {
			ChargeID string `json:"charge_id"`
			RefID    string `json:"ref_id"`
			Status   string `json:"status"`
			Currency string `json:"currency"`
			Amount   string `json:"amount"`
		} `json:"transaction"`
	}
)

// MobileMoneyPayoutDetailsResponse for GET /mobile-money/payments/{chargeId}details
type (
	MobileMoneyPayoutDetailsResponse = BaseResponse[MobileMoneyPayoutDetailsData]
	MobileMoneyPayoutDetailsData     struct {
		Amount      FlexibleAmount `json:"amount"`
		ChargeID    string         `json:"charge_id"`
		RefID       string         `json:"ref_id"`
		TransID     string         `json:"trans_id"`
		Status      string         `json:"status"`
		Mobile      string         `json:"mobile"`
		Currency    string         `json:"currency"`
		CreatedAt   string         `json:"created_at"`
		CompletedAt string         `json:"completed_at"`
		MobileMoney struct {
			Name    string `json:"name"`
			Country string `json:"country"`
		} `json:"mobile_money"`
		TransactionCharges TransactionCharges `json:"transaction_charges"`
	}
)

// BankPayoutDetailsResponse for GET /direct-charge/payouts/{charge_id}/details
type (
	BankPayoutDetailsResponse = BaseResponse[BankPayoutDetailsData]
	BankPayoutDetailsData     struct {
		ChargeID                string         `json:"charge_id"`
		RefID                   string         `json:"ref_id"`
		Currency                string         `json:"currency"`
		Amount                  FlexibleAmount `json:"amount"`
		Status                  string         `json:"status"`
		CreatedAt               string         `json:"created_at"`
		CompletedAt             string         `json:"completed_at"`
		RecipientAccountDetails struct {
			BankName      string `json:"bank_name"`
			AccountName   string `json:"account_name"`
			AccountNumber string `json:"account_number"`
		} `json:"recipient_account_details"`
	}
)

type (
	BankChargeVerificationPayload = BaseResponse[BankChargeVerificationData]
	BankChargeVerificationData    struct {
		Transaction BankChargeVerificationTransaction `json:"transaction"`
	}
)

type BankChargeVerificationTransaction struct {
	ChargeID           string             `json:"charge_id"`
	RefID              string             `json:"ref_id"`
	TransID            *string            `json:"trans_id"`
	Currency           string             `json:"currency"`
	Amount             FlexibleAmount     `json:"amount"`
	FirstName          *string            `json:"first_name"`
	LastName           *string            `json:"last_name"`
	Email              *string            `json:"email"`
	Type               string             `json:"type"`
	TraceID            string             `json:"trace_id"`
	Status             string             `json:"status"`
	Mobile             string             `json:"mobile"`
	Attempts           int                `json:"attempts"`
	Mode               string             `json:"mode"`
	CreatedAt          string             `json:"created_at"`
	CompletedAt        string             `json:"completed_at"`
	EventType          string             `json:"event_type"`
	TransactionCharges TransactionCharges `json:"transaction_charges"`
	Authorization      BankAuthorization  `json:"authorization"`
	Logs               []TransactionLog   `json:"logs"`
}

type BankAuthorization struct {
	Channel            string  `json:"channel"`
	CardNumber         *string `json:"card_number"`
	Expiry             *string `json:"expiry"`
	Brand              *string `json:"brand"`
	Provider           *string `json:"provider"`
	MobileNumber       *string `json:"mobile_number"`
	PayerBankUUID      string  `json:"payer_bank_uuid"`
	PayerBank          string  `json:"payer_bank"`
	PayerAccountNumber string  `json:"payer_account_number"`
	PayerAccountName   string  `json:"payer_account_name"`
	CompletedAt        string  `json:"completed_at"`
}

type TransactionLog struct {
	Type      string `json:"type"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at"`
}
