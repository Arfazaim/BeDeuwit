// Package handler translates HTTP requests to service calls and formats standard API envelopes.
package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/apperror"
)

// Envelope wraps successful API responses per AGENTS.md §7.
type Envelope struct {
	Data any `json:"data"`
	Meta any `json:"meta,omitempty"`
}

// ErrorDetail describes a single field-level validation issue.
type ErrorDetail struct {
	Field string `json:"field"`
	Issue string `json:"issue"`
}

// ErrorBody represents the structured error object inside ErrorEnvelope.
type ErrorBody struct {
	Code    apperror.Code `json:"code"`
	Message string        `json:"message"`
	Details []ErrorDetail `json:"details,omitempty"`
}

// ErrorEnvelope wraps error API responses per AGENTS.md §7.
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// OK writes a 200 JSON success envelope without pagination metadata.
func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Envelope{Data: data})
}

// OKWithMeta writes a 200 JSON success envelope including metadata.
func OKWithMeta(c *gin.Context, data, meta any) {
	c.JSON(http.StatusOK, Envelope{Data: data, Meta: meta})
}

// Created writes a 201 JSON success envelope.
func Created(c *gin.Context, data any) {
	c.JSON(http.StatusCreated, Envelope{Data: data})
}

// StatusFromCode maps an apperror.Code to its HTTP status code per AGENTS.md §4.3.
func StatusFromCode(code apperror.Code) int {
	switch code {
	case apperror.CodeValidation:
		return http.StatusBadRequest
	case apperror.CodeUnauthenticated:
		return http.StatusUnauthorized
	case apperror.CodeForbidden:
		return http.StatusForbidden
	case apperror.CodeNotFound:
		return http.StatusNotFound
	case apperror.CodeConflict:
		return http.StatusConflict
	case apperror.CodePayloadTooLarge:
		return http.StatusRequestEntityTooLarge
	case apperror.CodeReceiptUnprocessable:
		return http.StatusUnprocessableEntity
	case apperror.CodeRateLimited:
		return http.StatusTooManyRequests
	case apperror.CodeInternal:
		return http.StatusInternalServerError
	default:
		return http.StatusInternalServerError
	}
}

// RespondError translates err into the canonical JSON error envelope and aborts further handlers.
// Internal and untyped errors never expose underlying details to the client.
func RespondError(c *gin.Context, err error) {
	if err == nil {
		return
	}

	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		err = apperror.PayloadTooLarge("Request payload exceeds maximum allowed size").WithCause(err)
	}

	var appErr *apperror.Error
	if !errors.As(err, &appErr) {
		_ = c.Error(err)
		c.AbortWithStatusJSON(http.StatusInternalServerError, ErrorEnvelope{
			Error: ErrorBody{
				Code:    apperror.CodeInternal,
				Message: apperror.GenericInternalMessage,
			},
		})
		return
	}

	status := StatusFromCode(appErr.Code)
	if appErr.Err != nil || status >= http.StatusInternalServerError {
		_ = c.Error(err)
	}

	if status == http.StatusInternalServerError {
		c.AbortWithStatusJSON(http.StatusInternalServerError, ErrorEnvelope{
			Error: ErrorBody{
				Code:    apperror.CodeInternal,
				Message: apperror.GenericInternalMessage,
			},
		})
		return
	}

	var details []ErrorDetail
	if len(appErr.Details) > 0 {
		details = make([]ErrorDetail, len(appErr.Details))
		for i, d := range appErr.Details {
			details[i] = ErrorDetail{
				Field: d.Field,
				Issue: d.Issue,
			}
		}
	}

	c.AbortWithStatusJSON(status, ErrorEnvelope{
		Error: ErrorBody{
			Code:    appErr.Code,
			Message: appErr.Message,
			Details: details,
		},
	})
}
