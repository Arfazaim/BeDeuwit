package dto

import (
	"time"

	"github.com/google/uuid"

	"github.com/ilota/beduwit-api/internal/entity"
)

// ReportPeriodResponse carries the inclusive UTC time bounds of a summary report.
type ReportPeriodResponse struct {
	From *time.Time `json:"from"`
	To   *time.Time `json:"to"`
}

// CategorySummaryResponse holds aggregated totals for one category (or uncategorized group).
type CategorySummaryResponse struct {
	CategoryID       *uuid.UUID `json:"category_id"`
	CategoryName     *string    `json:"category_name"`
	Icon             *string    `json:"icon"`
	Color            *string    `json:"color"`
	Type             string     `json:"type"`
	Total            string     `json:"total"`
	TransactionCount int64      `json:"transaction_count"`
}

// AccountSummaryResponse holds current balance and period totals for one account.
type AccountSummaryResponse struct {
	AccountID        uuid.UUID `json:"account_id"`
	AccountName      string    `json:"account_name"`
	AccountType      string    `json:"account_type"`
	Currency         string    `json:"currency"`
	Balance          string    `json:"balance"`
	IsArchived       bool      `json:"is_archived"`
	TotalIncome      string    `json:"total_income"`
	TotalExpense     string    `json:"total_expense"`
	Net              string    `json:"net"`
	TransactionCount int64     `json:"transaction_count"`
}

// ReportSummaryResponse is the payload for GET /api/v1/reports/summary.
// All monetary fields are fixed 2-decimal strings per AGENTS.md §5.
type ReportSummaryResponse struct {
	Period           ReportPeriodResponse      `json:"period"`
	Currency         string                    `json:"currency"`
	TotalIncome      string                    `json:"total_income"`
	TotalExpense     string                    `json:"total_expense"`
	Net              string                    `json:"net"`
	TransactionCount int64                     `json:"transaction_count"`
	ByCategory       []CategorySummaryResponse `json:"by_category"`
	ByAccount        []AccountSummaryResponse  `json:"by_account"`
}

// NewReportSummaryResponse maps an entity.ReportSummary to ReportSummaryResponse.
func NewReportSummaryResponse(s entity.ReportSummary) ReportSummaryResponse {
	byCat := make([]CategorySummaryResponse, len(s.ByCategory))
	for i, c := range s.ByCategory {
		byCat[i] = CategorySummaryResponse{
			CategoryID:       c.CategoryID,
			CategoryName:     c.CategoryName,
			Icon:             c.Icon,
			Color:            c.Color,
			Type:             c.Type,
			Total:            c.Total.StringFixed(2),
			TransactionCount: c.TransactionCount,
		}
	}

	byAcc := make([]AccountSummaryResponse, len(s.ByAccount))
	for i, a := range s.ByAccount {
		byAcc[i] = AccountSummaryResponse{
			AccountID:        a.AccountID,
			AccountName:      a.AccountName,
			AccountType:      a.AccountType,
			Currency:         a.Currency,
			Balance:          a.Balance.StringFixed(2),
			IsArchived:       a.IsArchived,
			TotalIncome:      a.TotalIncome.StringFixed(2),
			TotalExpense:     a.TotalExpense.StringFixed(2),
			Net:              a.Net.StringFixed(2),
			TransactionCount: a.TransactionCount,
		}
	}

	var fromUTC, toUTC *time.Time
	if s.Period.From != nil {
		u := s.Period.From.UTC()
		fromUTC = &u
	}
	if s.Period.To != nil {
		u := s.Period.To.UTC()
		toUTC = &u
	}

	return ReportSummaryResponse{
		Period:           ReportPeriodResponse{From: fromUTC, To: toUTC},
		Currency:         s.Currency,
		TotalIncome:      s.TotalIncome.StringFixed(2),
		TotalExpense:     s.TotalExpense.StringFixed(2),
		Net:              s.Net.StringFixed(2),
		TransactionCount: s.TransactionCount,
		ByCategory:       byCat,
		ByAccount:        byAcc,
	}
}
