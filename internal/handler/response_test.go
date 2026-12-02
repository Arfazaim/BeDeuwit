package handler_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/handler"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func TestRespondError_StatusAndEnvelopeMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		err            error
		wantStatus     int
		wantCode       apperror.Code
		wantMessage    string
		wantDetailsLen int
		mustNotContain string
	}{
		{
			name: "validation error with field details",
			err: apperror.Validation("Invalid request payload",
				apperror.FieldIssue{Field: "amount", Issue: "must be greater than 0"},
			),
			wantStatus:     http.StatusBadRequest,
			wantCode:       apperror.CodeValidation,
			wantMessage:    "Invalid request payload",
			wantDetailsLen: 1,
		},
		{
			name:        "unauthenticated",
			err:         apperror.Unauthenticated("Invalid or expired token"),
			wantStatus:  http.StatusUnauthorized,
			wantCode:    apperror.CodeUnauthenticated,
			wantMessage: "Invalid or expired token",
		},
		{
			name:        "forbidden",
			err:         apperror.Forbidden("Insufficient permissions"),
			wantStatus:  http.StatusForbidden,
			wantCode:    apperror.CodeForbidden,
			wantMessage: "Insufficient permissions",
		},
		{
			name:        "not found",
			err:         apperror.NotFound("Account not found"),
			wantStatus:  http.StatusNotFound,
			wantCode:    apperror.CodeNotFound,
			wantMessage: "Account not found",
		},
		{
			name:        "conflict",
			err:         apperror.Conflict("Account name already exists"),
			wantStatus:  http.StatusConflict,
			wantCode:    apperror.CodeConflict,
			wantMessage: "Account name already exists",
		},
		{
			name:        "payload too large",
			err:         apperror.PayloadTooLarge("File exceeds 10 MB"),
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantCode:    apperror.CodePayloadTooLarge,
			wantMessage: "File exceeds 10 MB",
		},
		{
			name:        "http.MaxBytesError maps to 413 PAYLOAD_TOO_LARGE",
			err:         &http.MaxBytesError{Limit: 1024},
			wantStatus:  http.StatusRequestEntityTooLarge,
			wantCode:    apperror.CodePayloadTooLarge,
			wantMessage: "Request payload exceeds maximum allowed size",
		},
		{
			name:        "unprocessable receipt",
			err:         apperror.ReceiptUnprocessable("Could not detect total amount"),
			wantStatus:  http.StatusUnprocessableEntity,
			wantCode:    apperror.CodeReceiptUnprocessable,
			wantMessage: "Could not detect total amount",
		},
		{
			name:        "rate limited",
			err:         apperror.RateLimited("Too many requests"),
			wantStatus:  http.StatusTooManyRequests,
			wantCode:    apperror.CodeRateLimited,
			wantMessage: "Too many requests",
		},
		{
			name:           "typed internal error hides SQL cause",
			err:            apperror.Internal(errors.New("ERROR: relation \"users\" does not exist (SQLSTATE 42P01)")),
			wantStatus:     http.StatusInternalServerError,
			wantCode:       apperror.CodeInternal,
			wantMessage:    apperror.GenericInternalMessage,
			mustNotContain: "42P01",
		},
		{
			name:           "untyped error maps to 500 INTERNAL without leaking details",
			err:            errors.New("open /var/secrets/key.pem: permission denied"),
			wantStatus:     http.StatusInternalServerError,
			wantCode:       apperror.CodeInternal,
			wantMessage:    apperror.GenericInternalMessage,
			mustNotContain: "/var/secrets",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/test", nil)

			handler.RespondError(c, tc.err)

			require.Equal(t, tc.wantStatus, rec.Code)

			rawBody := rec.Body.String()
			if tc.mustNotContain != "" {
				require.False(t, strings.Contains(rawBody, tc.mustNotContain), "response leaked internal detail: %s", rawBody)
			}

			var env handler.ErrorEnvelope
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
			require.Equal(t, tc.wantCode, env.Error.Code)
			require.Equal(t, tc.wantMessage, env.Error.Message)
			require.Len(t, env.Error.Details, tc.wantDetailsLen)
		})
	}
}

func TestSuccessEnvelopes(t *testing.T) {
	t.Parallel()

	t.Run("OK omits meta when not provided", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)

		handler.OK(c, map[string]string{"status": "ok"})

		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, `{"data":{"status":"ok"}}`, rec.Body.String())
	})

	t.Run("OKWithMeta includes pagination meta", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)

		handler.OKWithMeta(c, []string{"a"}, map[string]string{"next_cursor": "cur_1"})

		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, `{"data":["a"],"meta":{"next_cursor":"cur_1"}}`, rec.Body.String())
	})

	t.Run("Created returns 201", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)

		handler.Created(c, map[string]string{"id": "123"})

		require.Equal(t, http.StatusCreated, rec.Code)
		require.JSONEq(t, `{"data":{"id":"123"}}`, rec.Body.String())
	})
}
