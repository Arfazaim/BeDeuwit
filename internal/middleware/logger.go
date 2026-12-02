package middleware

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Logger emits structured JSON request logs using log after downstream handlers finish.
func Logger(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		method := c.Request.Method

		c.Next()

		status := c.Writer.Status()
		latencyMs := time.Since(start).Milliseconds()
		ctx := c.Request.Context()

		attrs := make([]slog.Attr, 0, 7)
		attrs = append(attrs,
			slog.String("request_id", RequestIDFromContext(ctx)),
			slog.String("method", method),
			slog.String("path", path),
			slog.Int("status", status),
			slog.Int64("latency_ms", latencyMs),
		)

		if userID := UserIDFromContext(ctx); userID != "" {
			attrs = append(attrs, slog.String("user_id", userID))
		}

		level := slog.LevelInfo
		if status >= http.StatusInternalServerError {
			level = slog.LevelError
			if lastErr := c.Errors.Last(); lastErr != nil {
				attrs = append(attrs, slog.String("error", lastErr.Err.Error()))
			}
		} else if status >= http.StatusBadRequest {
			level = slog.LevelWarn
		}

		log.LogAttrs(ctx, level, "http_request", attrs...)
	}
}
