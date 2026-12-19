package handler

import (
	"context"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/dto"
	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/service"
)

// ReportUseCase defines summary report operations consumed by ReportHandler.
type ReportUseCase interface {
	GetSummary(ctx context.Context, userID uuid.UUID, in service.ReportSummaryInput) (entity.ReportSummary, error)
}

// ReportHandler handles /api/v1/reports endpoints.
type ReportHandler struct {
	reports ReportUseCase
}

// NewReportHandler constructs a ReportHandler.
func NewReportHandler(reports ReportUseCase) *ReportHandler {
	return &ReportHandler{reports: reports}
}

// Summary handles GET /api/v1/reports/summary.
func (h *ReportHandler) Summary(c *gin.Context) {
	userID, ok := AuthenticatedUserID(c)
	if !ok {
		RespondError(c, apperror.Unauthenticated("Authentication required"))
		return
	}

	var (
		in     service.ReportSummaryInput
		issues []apperror.FieldIssue
	)

	if rawFrom := strings.TrimSpace(c.Query("from")); rawFrom != "" {
		ts, err := time.Parse(time.RFC3339, rawFrom)
		if err != nil {
			issues = append(issues, apperror.FieldIssue{Field: "from", Issue: "must be a valid RFC 3339 timestamp"})
		} else {
			utc := ts.UTC()
			in.From = &utc
		}
	}

	if rawTo := strings.TrimSpace(c.Query("to")); rawTo != "" {
		ts, err := time.Parse(time.RFC3339, rawTo)
		if err != nil {
			issues = append(issues, apperror.FieldIssue{Field: "to", Issue: "must be a valid RFC 3339 timestamp"})
		} else {
			utc := ts.UTC()
			in.To = &utc
		}
	}

	in.Currency = c.Query("currency")

	if len(issues) > 0 {
		RespondError(c, apperror.Validation("Invalid query parameters", issues...))
		return
	}

	summary, err := h.reports.GetSummary(c.Request.Context(), userID, in)
	if err != nil {
		RespondError(c, err)
		return
	}

	OK(c, dto.NewReportSummaryResponse(summary))
}
