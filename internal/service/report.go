package service

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/apperror"
	"github.com/ilota/beduwit-api/internal/entity"
)

// defaultReportZone matches Asia/Jakarta (WIB, UTC+7; no DST) without requiring container tzdata.
var defaultReportZone = time.FixedZone("WIB", 7*3600)

// ReportRepository defines read-only aggregation queries consumed by ReportService.
type ReportRepository interface {
	GetPeriodTotals(ctx context.Context, userID uuid.UUID, filter entity.ReportFilter) (entity.ReportPeriodTotals, error)
	GetByCategory(ctx context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.CategorySummary, error)
	GetByAccount(ctx context.Context, userID uuid.UUID, filter entity.ReportFilter) ([]entity.AccountSummary, error)
}

// ReportService computes period, category, and account financial summaries.
type ReportService struct {
	reports ReportRepository
	clock   Clock
}

// NewReportService constructs a ReportService.
func NewReportService(reports ReportRepository, clock Clock) *ReportService {
	return &ReportService{
		reports: reports,
		clock:   clock,
	}
}

// ReportSummaryInput carries query parameters for GET /api/v1/reports/summary.
type ReportSummaryInput struct {
	From     *time.Time
	To       *time.Time
	Currency string
}

// GetSummary returns aggregated income, expense, net cashflow, and category/account breakdowns.
// When both From and To are omitted, the period defaults to the current calendar month in Asia/Jakarta (WIB).
func (s *ReportService) GetSummary(ctx context.Context, userID uuid.UUID, in ReportSummaryInput) (entity.ReportSummary, error) {
	if userID == uuid.Nil {
		return entity.ReportSummary{}, apperror.Unauthenticated("Authentication required")
	}

	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = entity.DefaultCurrency
	}

	var issues []apperror.FieldIssue
	if !isValidCurrencyCode(currency) {
		issues = append(issues, apperror.FieldIssue{Field: "currency", Issue: "must be a 3-letter uppercase ISO currency code"})
	}

	from := cloneUTC(in.From)
	to := cloneUTC(in.To)
	if from == nil && to == nil {
		from, to = currentWIBMonthBounds(s.clock.Now())
	} else if from != nil && to != nil && from.After(*to) {
		issues = append(issues, apperror.FieldIssue{Field: "from", Issue: "must not be after to"})
	}

	if len(issues) > 0 {
		return entity.ReportSummary{}, apperror.Validation("Invalid report parameters", issues...)
	}

	filter := entity.ReportFilter{
		Currency: currency,
		From:     from,
		To:       to,
	}

	totals, err := s.reports.GetPeriodTotals(ctx, userID, filter)
	if err != nil {
		return entity.ReportSummary{}, apperror.Internal(err)
	}
	byCategory, err := s.reports.GetByCategory(ctx, userID, filter)
	if err != nil {
		return entity.ReportSummary{}, apperror.Internal(err)
	}
	byAccount, err := s.reports.GetByAccount(ctx, userID, filter)
	if err != nil {
		return entity.ReportSummary{}, apperror.Internal(err)
	}

	return entity.ReportSummary{
		Period:           entity.ReportPeriod{From: from, To: to},
		Currency:         currency,
		TotalIncome:      totals.TotalIncome,
		TotalExpense:     totals.TotalExpense,
		Net:              totals.TotalIncome.Sub(totals.TotalExpense),
		TransactionCount: totals.TransactionCount,
		ByCategory:       byCategory,
		ByAccount:        byAccount,
	}, nil
}

func currentWIBMonthBounds(now time.Time) (from, to *time.Time) {
	nowWIB := now.In(defaultReportZone)
	start := time.Date(nowWIB.Year(), nowWIB.Month(), 1, 0, 0, 0, 0, defaultReportZone).UTC()
	end := time.Date(nowWIB.Year(), nowWIB.Month()+1, 1, 0, 0, 0, 0, defaultReportZone).Add(-time.Microsecond).UTC()
	return &start, &end
}

func cloneUTC(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	utc := t.UTC()
	return &utc
}
