package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/handler"
)

// SecureHeaders attaches baseline security response headers.
func SecureHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	}
}

// BodyLimit caps incoming request bodies at maxBytes using http.MaxBytesReader
// and immediately rejects requests advertising a larger Content-Length with 413 PAYLOAD_TOO_LARGE.
// Routes in skipPaths enforce their own custom upload limit (for example /api/v1/receipts/scan).
func BodyLimit(maxBytes int64, skipPaths ...string) gin.HandlerFunc {
	skip := make(map[string]struct{}, len(skipPaths))
	for _, p := range skipPaths {
		skip[p] = struct{}{}
	}

	return func(c *gin.Context) {
		if _, bypassed := skip[c.FullPath()]; !bypassed && maxBytes > 0 {
			if c.Request.ContentLength > maxBytes {
				handler.RespondError(c, apperror.PayloadTooLarge("Request payload exceeds maximum allowed size"))
				return
			}
			if c.Request.Body != nil {
				c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
			}
		}
		c.Next()
	}
}
