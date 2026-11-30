// Package errutil contains helper functions for handling errors
package errutil

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/lib/pq"
)

var (
	ErrUnexpectedError      = errors.New("a server error occured while processing the request. Our team has been notified")
	ErrGenericError         = errors.New("something went wrong. please try again later")
	ErrRecordExists         = errors.New("the record already exist in the database")
	ErrRecordNotFound       = errors.New("the record does not exist")
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrEditConflict         = errors.New("edit confict")
	ErrAuthRequired         = errors.New("authentication is required to access this resource")
	ErrDuplicateUpload      = errors.New("file already exists")
	ErrFilesNotFound        = errors.New("files do not exist")
	ErrInvalidFile          = errors.New("invalid file")
	ErrMissingFileField     = errors.New("missing file field in form data")
	ErrNotPermitted         = errors.New("you do not have the permission to access this resource")
	ErrUnverifiedAccount    = errors.New("your account must be activated to access this resource")
	ErrAccountBlocked       = errors.New("account blocked")
	ErrAcountDeleted        = errors.New("account deleted")
	ErrTooEarlyMeetTime     = errors.New("too early")
	ErrTooLateMeetTime      = errors.New("session_ended")
	ErrTutorNotPresent      = errors.New("tutor not present")
	ErrScheduleConflict     = errors.New("schedule conflict")
	ErrUnauthorizedClaim    = errors.New("unauthorized: you are not verified for this subject or the gig is no longer available")
	ErrPaymentRequired      = errors.New("payment required")
	ErrMaxActiveGigsReached = errors.New("maximum active gigs limit reached")
)

type LogDetails struct {
	Message string
	Details map[string]string
}

// writeError is a wrapper over http.Error
func writeError(w http.ResponseWriter, statusCode int, message string) {
	http.Error(w, message, statusCode)
}

// BadRequestResponse sends a bad request error to the client
func BadRequestResponse(w http.ResponseWriter, msg string) {
	writeError(w, http.StatusBadRequest, msg)
}

// BadServerErrResponse sends a bad request error to the client
func BadServerErrResponse(w http.ResponseWriter, msg string) {
	writeError(w, http.StatusInternalServerError, msg)
}

// UnauthorisedResponse is a helper to send unauthorised response to client
func UnauthorisedResponse(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, ErrNotPermitted.Error())
}

// InactivateAccountResponse is a helper to send an error response to client if they are using an unverified account to access a protected route.
func InactivateAccountResponse(w http.ResponseWriter) {
	msg := "your user account must be activated to access this resource"
	writeError(w, http.StatusForbidden, msg)
}

// NotPermittedResponse sends a 403 error if client has no permission to access a particular resource.
func NotPermittedResponse(w http.ResponseWriter, err error) {
	writeError(w, http.StatusForbidden, err.Error())
}

// NotFoundResponse send a 404 error to client if no record is found
func NotFoundResponse(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, ErrRecordNotFound.Error())
}

// FailedValidationResponse returns an error if request body is invalid
func FailedValidationResponse(w http.ResponseWriter, msg string) {
	writeError(w, http.StatusUnprocessableEntity, msg)
}

// RateLimitExcededResponse returns an error if too many requests are made from a single IP
func RateLimitExcededResponse(w http.ResponseWriter) {
	writeError(w, http.StatusTooManyRequests, "rate limit exceded")
}

func EditConflictResponse(w http.ResponseWriter) {
	message := "unable to update the record due to an edit conflict, please try again"
	writeError(w, http.StatusConflict, message)
}

// IsExclusionViolation checks if the given error is a PostgreSQL exclusion constraint violation (Code 23P01).
func IsExclusionViolation(err error) bool {
	if err == nil {
		return false
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return pqErr.Code == "23P01"
	}

	return false
}

// IsUniqueViolation checks if the given error is a PostgreSQL unique constraint violation (Code 23505).
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return pqErr.Code == "23505"
	}

	return false
}

func isPlpgException(pqErr *pq.Error) bool {
	return pqErr.Code == "P0001"
}

// IsPlpgExceptionError checks if error is a custom postgres exception
func IsPlpgExceptionError(err error) bool {
	if err == nil {
		return false
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return isPlpgException(pqErr)
	}

	return false
}

// IsGroupClassOrAvailabilityConflict validates trigger function errors and return its specific message
func IsGroupClassOrAvailabilityConflict(err error) (bool, string) {
	if err == nil {
		return false, ""
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return isPlpgException(pqErr), pqErr.Message
	}

	return false, ""
}

// IsCapacityViolation checks if the error is a custom Postgres exception for class capacity.
func IsCapacityViolation(err error) bool {
	if err == nil {
		return false
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return isPlpgException(pqErr) && pqErr.Message == "Class capacity has been reached."
	}

	return false
}

// IsNoInvoiceFound checks for our custom pgsql exception for process monthly payments
func IsNoInvoiceFound(err error) bool {
	if err == nil {
		return false
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		return isPlpgException(pqErr) && pqErr.Message == "NO_PAID_INVOICE_FOUND"
	}

	return false
}

// IsDisputeWindowExpired checks if the error is our custom PG exception for the dispute window.
func IsDisputeWindowExpired(err error) (bool, string) {
	if err == nil {
		return false, ""
	}

	if pqErr, ok := errors.AsType[*pq.Error](err); ok {
		if isPlpgException(pqErr) && strings.HasPrefix(pqErr.Message, "DISPUTE_WINDOW_EXPIRED:") {
			cleanMessage := strings.TrimSpace(strings.TrimPrefix(pqErr.Message, "DISPUTE_WINDOW_EXPIRED:"))
			return true, cleanMessage
		}
	}

	return false, ""
}

// WriteServerLog handles the logic of switching levels and grouping metadata
func WriteServerLog(logger *slog.Logger, level slog.Level, msg string, details map[string]string) {
	if logger == nil {
		logger = slog.Default()
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if len(details) == 0 {
		logger.Log(ctx, level, msg)
		return
	}

	attrs := make([]any, 0, len(details))
	for k, v := range details {
		attrs = append(attrs, slog.String(k, v))
	}

	logger.Log(ctx, level, msg, slog.Group("metadata", attrs...))
}

// LogError is a helper wrapper for error logging
func LogError(logger *slog.Logger, data LogDetails) {
	WriteServerLog(logger, slog.LevelError, data.Message, data.Details)
}

// LogWarn is a helper wrapper for warning logging
func LogWarn(logger *slog.Logger, data LogDetails) {
	WriteServerLog(logger, slog.LevelWarn, data.Message, data.Details)
}

// LogInfo is a helper wrapper for info logging
func LogInfo(logger *slog.Logger, data LogDetails) {
	WriteServerLog(logger, slog.LevelInfo, data.Message, data.Details)
}
