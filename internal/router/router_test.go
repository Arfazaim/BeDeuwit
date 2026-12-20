package router_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/handler"
	"github.com/ilota/beduwit-api/internal/middleware"
	"github.com/ilota/beduwit-api/internal/platform/logger"
	"github.com/ilota/beduwit-api/internal/router"
)

type fakePinger struct {
	err error
}

func (f fakePinger) Ping(_ context.Context) error {
	return f.err
}

func TestHealthAndReadinessEndpoints(t *testing.T) {
	t.Parallel()

	t.Run("GET /healthz returns 200 ok with X-Request-ID and structured log", func(t *testing.T) {
		t.Parallel()

		var logBuf bytes.Buffer
		r := router.New(router.Deps{
			Logger:             logger.New(&logBuf, slog.LevelInfo),
			CORSAllowedOrigins: []string{"http://localhost:3000"},
			HealthHandler:      handler.NewHealthHandler(fakePinger{}),
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, `{"data":{"status":"ok"}}`, rec.Body.String())
		reqID := rec.Header().Get(middleware.HeaderRequestID)
		require.NotEmpty(t, reqID)
		require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
		require.Contains(t, logBuf.String(), reqID)
		require.Contains(t, logBuf.String(), `"path":"/healthz"`)
	})

	t.Run("GET /healthz preserves valid client X-Request-ID and rejects unsafe values", func(t *testing.T) {
		t.Parallel()

		r := router.New(router.Deps{
			CORSAllowedOrigins: []string{"http://localhost:3000"},
			HealthHandler:      handler.NewHealthHandler(fakePinger{}),
		})

		validReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
		validReq.Header.Set(middleware.HeaderRequestID, "req-client-123")
		validRec := httptest.NewRecorder()
		r.ServeHTTP(validRec, validReq)
		require.Equal(t, "req-client-123", validRec.Header().Get(middleware.HeaderRequestID))

		unsafeReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/healthz", nil)
		unsafeReq.Header.Set(middleware.HeaderRequestID, "bad id with spaces")
		unsafeRec := httptest.NewRecorder()
		r.ServeHTTP(unsafeRec, unsafeReq)
		require.NotEqual(t, "bad id with spaces", unsafeRec.Header().Get(middleware.HeaderRequestID))
		require.NotEmpty(t, unsafeRec.Header().Get(middleware.HeaderRequestID))
	})

	t.Run("GET /readyz returns 200 when DB ping succeeds", func(t *testing.T) {
		t.Parallel()

		r := router.New(router.Deps{
			CORSAllowedOrigins: []string{"http://localhost:3000"},
			HealthHandler:      handler.NewHealthHandler(fakePinger{err: nil}),
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, `{"data":{"status":"ready"}}`, rec.Body.String())
	})

	t.Run("GET /readyz returns 503 without leaking DB error when ping fails", func(t *testing.T) {
		t.Parallel()

		r := router.New(router.Deps{
			CORSAllowedOrigins: []string{"http://localhost:3000"},
			HealthHandler:      handler.NewHealthHandler(fakePinger{err: errors.New("dial tcp 10.0.0.12:5432: connection refused")}),
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.NotContains(t, rec.Body.String(), "10.0.0.12")
		require.JSONEq(t, `{"error":{"code":"INTERNAL","message":"Service not ready"}}`, rec.Body.String())
	})

	t.Run("GET /readyz returns 503 when storage ping fails even if DB is healthy", func(t *testing.T) {
		t.Parallel()

		r := router.New(router.Deps{
			CORSAllowedOrigins: []string{"http://localhost:3000"},
			HealthHandler: handler.NewHealthHandler(
				fakePinger{},
				fakePinger{err: errors.New("s3 bucket unreachable")},
			),
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
		require.NotContains(t, rec.Body.String(), "s3 bucket unreachable")
		require.JSONEq(t, `{"error":{"code":"INTERNAL","message":"Service not ready"}}`, rec.Body.String())
	})

	t.Run("GET /readyz returns 503 when storage pinger is nil", func(t *testing.T) {
		t.Parallel()

		r := router.New(router.Deps{
			CORSAllowedOrigins: []string{"http://localhost:3000"},
			HealthHandler:      handler.NewHealthHandler(fakePinger{}, nil),
		})

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/readyz", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	})
}

func TestMiddleware_CORSBodyLimitRecoverAndNotFound(t *testing.T) {
	t.Parallel()

	var logBuf bytes.Buffer
	r := router.New(router.Deps{
		Logger:             logger.New(&logBuf, slog.LevelInfo),
		CORSAllowedOrigins: []string{"http://localhost:3000"},
		MaxBodyBytes:       16,
		HealthHandler:      handler.NewHealthHandler(fakePinger{}),
	})

	r.POST("/echo", func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			handler.RespondError(c, err)
			return
		}
		handler.OK(c, string(body))
	})

	r.GET("/boom", func(_ *gin.Context) {
		panic("secret internal panic detail")
	})

	t.Run("CORS allows configured origin preflight and blocks unknown origin", func(t *testing.T) {
		okReq := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/healthz", nil)
		okReq.Header.Set("Origin", "http://localhost:3000")
		okRec := httptest.NewRecorder()
		r.ServeHTTP(okRec, okReq)

		require.Equal(t, http.StatusNoContent, okRec.Code)
		require.Equal(t, "http://localhost:3000", okRec.Header().Get("Access-Control-Allow-Origin"))
		require.Equal(t, "true", okRec.Header().Get("Access-Control-Allow-Credentials"))

		badReq := httptest.NewRequestWithContext(t.Context(), http.MethodOptions, "/healthz", nil)
		badReq.Header.Set("Origin", "https://attacker.example")
		badRec := httptest.NewRecorder()
		r.ServeHTTP(badRec, badReq)

		require.Equal(t, http.StatusForbidden, badRec.Code)
		require.Empty(t, badRec.Header().Get("Access-Control-Allow-Origin"))
	})

	t.Run("BodyLimit rejects oversized payload via Content-Length and streaming body", func(t *testing.T) {
		large := strings.Repeat("x", 64)

		reqKnown := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/echo", strings.NewReader(large))
		recKnown := httptest.NewRecorder()
		r.ServeHTTP(recKnown, reqKnown)
		require.Equal(t, http.StatusRequestEntityTooLarge, recKnown.Code)
		require.Contains(t, recKnown.Body.String(), "PAYLOAD_TOO_LARGE")

		reqStream := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/echo", io.NopCloser(strings.NewReader(large)))
		reqStream.ContentLength = -1
		recStream := httptest.NewRecorder()
		r.ServeHTTP(recStream, reqStream)
		require.Equal(t, http.StatusRequestEntityTooLarge, recStream.Code)
		require.Contains(t, recStream.Body.String(), "PAYLOAD_TOO_LARGE")
	})

	t.Run("Recover catches panic and returns generic 500 envelope", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/boom", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusInternalServerError, rec.Code)
		require.NotContains(t, rec.Body.String(), "secret internal panic detail")
		require.JSONEq(t, `{"error":{"code":"INTERNAL","message":"Internal server error"}}`, rec.Body.String())
	})

	t.Run("Unknown route returns 404 NOT_FOUND envelope", func(t *testing.T) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/does-not-exist", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusNotFound, rec.Code)
		require.JSONEq(t, `{"error":{"code":"NOT_FOUND","message":"Route not found"}}`, rec.Body.String())
	})
}
