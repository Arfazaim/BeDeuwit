package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/ilota/beduwit-api/internal/apperror"
)

const readinessPingTimeout = 2 * time.Second

// ReadinessPinger verifies connectivity to backing infrastructure.
type ReadinessPinger interface {
	Ping(ctx context.Context) error
}

// HealthHandler serves liveness and readiness probe endpoints.
type HealthHandler struct {
	pingers []ReadinessPinger
}

// NewHealthHandler constructs a HealthHandler using pinger for readiness checks.
// Additional pingers (for example object storage) are checked as well; nil entries are treated as not ready.
func NewHealthHandler(pinger ReadinessPinger, extra ...ReadinessPinger) *HealthHandler {
	pingers := make([]ReadinessPinger, 0, 1+len(extra))
	pingers = append(pingers, pinger)
	pingers = append(pingers, extra...)
	return &HealthHandler{pingers: pingers}
}

type statusPayload struct {
	Status string `json:"status"`
}

// Healthz handles GET /healthz liveness checks.
func (h *HealthHandler) Healthz(c *gin.Context) {
	OK(c, statusPayload{Status: "ok"})
}

// Readyz handles GET /readyz readiness checks by pinging the database.
func (h *HealthHandler) Readyz(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), readinessPingTimeout)
	defer cancel()

	for _, pinger := range h.pingers {
		if pinger == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, ErrorEnvelope{
				Error: ErrorBody{
					Code:    apperror.CodeInternal,
					Message: "Service not ready",
				},
			})
			return
		}
		if err := pinger.Ping(ctx); err != nil {
			_ = c.Error(err)
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, ErrorEnvelope{
				Error: ErrorBody{
					Code:    apperror.CodeInternal,
					Message: "Service not ready",
				},
			})
			return
		}
	}

	OK(c, statusPayload{Status: "ready"})
}
