// Package domain holds the business entities, value objects and errors of the
// CryptoCard platform. It depends on no other internal package — transport,
// persistence and provider integrations all point inwards at this package,
// never the other way round.
package domain

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrorCode is a stable, machine-readable identifier for a failure. Clients
// switch on this value; the human-readable message may be reworded freely, the
// code may not.
type ErrorCode string

const (
	// Generic
	CodeInternal        ErrorCode = "internal_error"
	CodeValidation      ErrorCode = "validation_failed"
	CodeNotFound        ErrorCode = "not_found"
	CodeConflict        ErrorCode = "conflict"
	CodeRateLimited     ErrorCode = "rate_limited"
	CodeUnavailable     ErrorCode = "service_unavailable"
	CodeMalformedJSON   ErrorCode = "malformed_json"
	CodePayloadTooLarge ErrorCode = "payload_too_large"

	// Authentication and authorisation
	CodeUnauthorized       ErrorCode = "unauthorized"
	CodeForbidden          ErrorCode = "forbidden"
	CodeInvalidCredentials ErrorCode = "invalid_credentials"
	CodeTokenExpired       ErrorCode = "token_expired"
	CodeTokenInvalid       ErrorCode = "token_invalid"
	CodeTokenReused        ErrorCode = "token_reused"
	CodeAccountLocked      ErrorCode = "account_locked"
	CodeAccountSuspended   ErrorCode = "account_suspended"
	CodeEmailTaken         ErrorCode = "email_already_registered"
	CodeEmailNotVerified   ErrorCode = "email_not_verified"

	// Money
	CodeInsufficientFunds   ErrorCode = "insufficient_funds"
	CodeWalletNotFound      ErrorCode = "wallet_not_found"
	CodeAssetNotSupported   ErrorCode = "asset_not_supported"
	CodeNetworkNotSupported ErrorCode = "network_not_supported"
	CodeAmountTooSmall      ErrorCode = "amount_below_minimum"
	CodeAmountTooLarge      ErrorCode = "amount_above_maximum"
	CodeLedgerImbalance     ErrorCode = "ledger_imbalance"

	// Quotes and routing
	CodeQuoteExpired  ErrorCode = "quote_expired"
	CodeQuoteConsumed ErrorCode = "quote_already_used"
	CodeNoRouteFound  ErrorCode = "no_payment_route"
	CodeRateStale     ErrorCode = "exchange_rate_stale"

	// Cards
	CodeCardNotFound      ErrorCode = "card_not_found"
	CodeCardFrozen        ErrorCode = "card_frozen"
	CodeCardTerminated    ErrorCode = "card_terminated"
	CodeCardLimitExceeded ErrorCode = "card_limit_exceeded"
	CodeCardLimitReached  ErrorCode = "card_count_limit_reached"
	CodeKYCRequired       ErrorCode = "kyc_required"

	// Deposits
	CodeDepositDuplicate ErrorCode = "deposit_already_recorded"

	// Idempotency
	CodeIdempotencyConflict   ErrorCode = "idempotency_key_reused"
	CodeIdempotencyInProgress ErrorCode = "idempotent_request_in_progress"
)

// HTTPStatus maps an ErrorCode onto the response status the transport layer
// should use. Keeping the mapping here means a handler never has to decide.
func (c ErrorCode) HTTPStatus() int {
	switch c {
	case CodeValidation, CodeMalformedJSON, CodeAmountTooSmall, CodeAmountTooLarge,
		CodeAssetNotSupported, CodeNetworkNotSupported:
		return http.StatusBadRequest

	case CodeUnauthorized, CodeInvalidCredentials, CodeTokenExpired,
		CodeTokenInvalid, CodeTokenReused:
		return http.StatusUnauthorized

	case CodeForbidden, CodeAccountSuspended, CodeEmailNotVerified, CodeKYCRequired,
		CodeCardFrozen, CodeCardTerminated:
		return http.StatusForbidden

	case CodeNotFound, CodeWalletNotFound, CodeCardNotFound:
		return http.StatusNotFound

	case CodeConflict, CodeEmailTaken, CodeQuoteConsumed, CodeDepositDuplicate,
		CodeIdempotencyConflict, CodeIdempotencyInProgress, CodeCardLimitReached:
		return http.StatusConflict

	case CodeQuoteExpired, CodeRateStale:
		return http.StatusGone

	case CodeInsufficientFunds, CodeCardLimitExceeded, CodeNoRouteFound,
		CodeAccountLocked, CodeLedgerImbalance:
		return http.StatusUnprocessableEntity

	case CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge

	case CodeRateLimited:
		return http.StatusTooManyRequests

	case CodeUnavailable:
		return http.StatusServiceUnavailable

	default:
		return http.StatusInternalServerError
	}
}

// FieldViolation describes one failed validation rule, addressed to a specific
// request field so the iOS client can highlight the right input.
type FieldViolation struct {
	Field   string `json:"field"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// Error is the single error type crossing service boundaries.
//
// It carries a stable code, a message safe to show a user, optional per-field
// violations, and a wrapped cause that stays server-side. The cause is never
// serialised: internal detail (SQL text, provider payloads) must not leak into
// an API response.
type Error struct {
	Code       ErrorCode
	Message    string
	Violations []FieldViolation
	cause      error
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap exposes the wrapped cause to errors.Is and errors.As.
func (e *Error) Unwrap() error { return e.cause }

// Is lets errors.Is compare two domain errors by code, so callers can write
// errors.Is(err, domain.ErrInsufficientFunds) without matching the message.
func (e *Error) Is(target error) bool {
	var other *Error
	if !errors.As(target, &other) {
		return false
	}
	return e.Code == other.Code
}

// WithCause attaches a server-side cause without changing the client-facing
// code or message. It returns a copy, leaving the sentinel value untouched.
func (e *Error) WithCause(cause error) *Error {
	clone := *e
	clone.cause = cause
	return &clone
}

// WithMessage overrides the user-facing message, keeping the code.
func (e *Error) WithMessage(format string, args ...any) *Error {
	clone := *e
	clone.Message = fmt.Sprintf(format, args...)
	return &clone
}

// WithViolations attaches field-level validation detail.
func (e *Error) WithViolations(violations ...FieldViolation) *Error {
	clone := *e
	clone.Violations = violations
	return &clone
}

// NewError builds a domain error from a code and message.
func NewError(code ErrorCode, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// AsError extracts a *Error from an error chain. Anything unrecognised becomes
// a generic internal error, so a handler can always produce a safe response.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var domainErr *Error
	if errors.As(err, &domainErr) {
		return domainErr
	}
	return ErrInternal.WithCause(err)
}

// Sentinel errors. Compare with errors.Is; decorate with WithCause/WithMessage.
var (
	ErrInternal    = NewError(CodeInternal, "Something went wrong on our side. Please try again.")
	ErrValidation  = NewError(CodeValidation, "Some of the submitted values are invalid.")
	ErrNotFound    = NewError(CodeNotFound, "The requested resource does not exist.")
	ErrConflict    = NewError(CodeConflict, "The request conflicts with the current state.")
	ErrRateLimited = NewError(CodeRateLimited, "Too many requests. Please slow down.")
	ErrUnavailable = NewError(CodeUnavailable, "The service is temporarily unavailable.")

	ErrUnauthorized       = NewError(CodeUnauthorized, "Authentication is required.")
	ErrForbidden          = NewError(CodeForbidden, "You do not have access to this resource.")
	ErrInvalidCredentials = NewError(CodeInvalidCredentials, "Incorrect email or password.")
	ErrTokenExpired       = NewError(CodeTokenExpired, "Your session has expired. Please sign in again.")
	ErrTokenInvalid       = NewError(CodeTokenInvalid, "The provided token is not valid.")
	ErrTokenReused        = NewError(CodeTokenReused, "This session was ended for security reasons. Please sign in again.")
	ErrAccountLocked      = NewError(CodeAccountLocked, "Too many failed attempts. Try again later.")
	ErrAccountSuspended   = NewError(CodeAccountSuspended, "This account is suspended.")
	ErrEmailTaken         = NewError(CodeEmailTaken, "An account with this email already exists.")
	ErrEmailNotVerified   = NewError(CodeEmailNotVerified, "Please verify your email address first.")

	ErrInsufficientFunds   = NewError(CodeInsufficientFunds, "Your balance is not enough to cover this payment.")
	ErrWalletNotFound      = NewError(CodeWalletNotFound, "No wallet exists for this asset.")
	ErrAssetNotSupported   = NewError(CodeAssetNotSupported, "This asset is not supported.")
	ErrNetworkNotSupported = NewError(CodeNetworkNotSupported, "This network is not supported.")
	ErrAmountTooSmall      = NewError(CodeAmountTooSmall, "The amount is below the minimum.")
	ErrAmountTooLarge      = NewError(CodeAmountTooLarge, "The amount exceeds the maximum.")
	ErrLedgerImbalance     = NewError(CodeLedgerImbalance, "The transaction could not be balanced.")

	ErrQuoteExpired  = NewError(CodeQuoteExpired, "This price quote has expired. Please request a new one.")
	ErrQuoteConsumed = NewError(CodeQuoteConsumed, "This quote has already been used.")
	ErrNoRouteFound  = NewError(CodeNoRouteFound, "No wallet can fund this payment.")
	ErrRateStale     = NewError(CodeRateStale, "The exchange rate is out of date. Please try again.")

	ErrCardNotFound      = NewError(CodeCardNotFound, "Card not found.")
	ErrCardFrozen        = NewError(CodeCardFrozen, "This card is frozen.")
	ErrCardTerminated    = NewError(CodeCardTerminated, "This card has been closed.")
	ErrCardLimitExceeded = NewError(CodeCardLimitExceeded, "This payment exceeds your card limit.")
	ErrCardLimitReached  = NewError(CodeCardLimitReached, "You have reached the maximum number of cards.")
	ErrKYCRequired       = NewError(CodeKYCRequired, "Identity verification is required for this action.")

	ErrDepositDuplicate = NewError(CodeDepositDuplicate, "This deposit has already been recorded.")

	ErrIdempotencyConflict   = NewError(CodeIdempotencyConflict, "This idempotency key was already used with a different request body.")
	ErrIdempotencyInProgress = NewError(CodeIdempotencyInProgress, "An identical request is still being processed.")
)
