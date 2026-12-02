// Package apperror defines domain-level typed errors independent of HTTP or transport concerns.
package apperror

import "fmt"

// Code identifies the machine-readable error category exposed by the API contract.
type Code string

// Standard error codes matching AGENTS.md §4.3.
const (
	CodeValidation           Code = "VALIDATION_ERROR"
	CodeUnauthenticated      Code = "UNAUTHENTICATED"
	CodeForbidden            Code = "FORBIDDEN"
	CodeNotFound             Code = "NOT_FOUND"
	CodeConflict             Code = "CONFLICT"
	CodeReceiptUnprocessable Code = "RECEIPT_UNPROCESSABLE"
	CodePayloadTooLarge      Code = "PAYLOAD_TOO_LARGE"
	CodeRateLimited          Code = "RATE_LIMITED"
	CodeInternal             Code = "INTERNAL"
)

// GenericInternalMessage is the safe message returned for internal server errors.
const GenericInternalMessage = "Internal server error"

// FieldIssue describes a validation problem on a specific input field.
type FieldIssue struct {
	Field string
	Issue string
}

// Error represents an application error returned by services.
type Error struct {
	Code    Code
	Message string
	Details []FieldIssue
	Err     error
}

// Error implements the stdlib error interface.
func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap returns the underlying cause for errors.Is and errors.As.
func (e *Error) Unwrap() error {
	return e.Err
}

// WithCause attaches an underlying cause for server-side logging without exposing it to clients.
func (e *Error) WithCause(err error) *Error {
	clone := *e
	clone.Err = err
	return &clone
}

// Validation constructs a VALIDATION_ERROR (HTTP 400).
func Validation(message string, details ...FieldIssue) *Error {
	return &Error{Code: CodeValidation, Message: message, Details: details}
}

// Unauthenticated constructs an UNAUTHENTICATED error (HTTP 401).
func Unauthenticated(message string) *Error {
	return &Error{Code: CodeUnauthenticated, Message: message}
}

// Forbidden constructs a FORBIDDEN error (HTTP 403).
func Forbidden(message string) *Error {
	return &Error{Code: CodeForbidden, Message: message}
}

// NotFound constructs a NOT_FOUND error (HTTP 404).
func NotFound(message string) *Error {
	return &Error{Code: CodeNotFound, Message: message}
}

// Conflict constructs a CONFLICT error (HTTP 409).
func Conflict(message string) *Error {
	return &Error{Code: CodeConflict, Message: message}
}

// ReceiptUnprocessable constructs a RECEIPT_UNPROCESSABLE error (HTTP 422).
func ReceiptUnprocessable(message string) *Error {
	return &Error{Code: CodeReceiptUnprocessable, Message: message}
}

// PayloadTooLarge constructs a PAYLOAD_TOO_LARGE error (HTTP 413).
func PayloadTooLarge(message string) *Error {
	return &Error{Code: CodePayloadTooLarge, Message: message}
}

// RateLimited constructs a RATE_LIMITED error (HTTP 429).
func RateLimited(message string) *Error {
	return &Error{Code: CodeRateLimited, Message: message}
}

// Internal constructs an INTERNAL error (HTTP 500) with a safe client message.
func Internal(err error) *Error {
	return &Error{Code: CodeInternal, Message: GenericInternalMessage, Err: err}
}
