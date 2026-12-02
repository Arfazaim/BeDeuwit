package middleware

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/handler"
)

// Recover intercepts panics, logs stack details server-side, and writes a safe 500 JSON envelope.
func Recover(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if err, ok := rec.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(rec)
			}

			ctx := c.Request.Context()
			log.ErrorContext(ctx, "panic recovered",
				slog.String("request_id", RequestIDFromContext(ctx)),
				slog.String("panic", fmt.Sprint(rec)),
				slog.String("stack", string(debug.Stack())),
			)

			c.AbortWithStatusJSON(http.StatusInternalServerError, handler.ErrorEnvelope{
				Error: handler.ErrorBody{
					Code:    apperror.CodeInternal,
					Message: apperror.GenericInternalMessage,
				},
			})
		}()

		c.Next()
	}
}
