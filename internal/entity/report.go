package entity

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ReportPeriod represents the inclusive UTC time bounds evaluated by a report summary.
type ReportPeriod struct {
	From *time.Time
	To   *time.Time
}

// ReportFilter specifies user-scoped filters for summary aggregation queries.
type ReportFilter struct {
	Currency string
	From     *time.Time
	To       *time.Time
}

// ReportPeriodTotals holds aggregate income, expense, and transaction count for a period.
type ReportPeriodTotals struct {
	TotalIncome      decimal.Decimal
	TotalExpense     decimal.Decimal
	TransactionCount int64
}

// CategorySummary holds aggregated totals for a single category (or uncategorized group when CategoryID is nil).
type CategorySummary struct {
	CategoryID       *uuid.UUID
	CategoryName     *string
	Icon             *string
	Color            *string
	Type             string
	Total            decimal.Decimal
	TransactionCount int64
}

// AccountSummary holds an account's current balance and period income/expense totals.
type AccountSummary struct {
	AccountID        uuid.UUID
	AccountName      string
	AccountType      string
	Currency         string
	Balance          decimal.Decimal
	IsArchived       bool
	TotalIncome      decimal.Decimal
	TotalExpense     decimal.Decimal
	Net              decimal.Decimal
	TransactionCount int64
}

// ReportSummary aggregates totals per period, category, and account for a single currency.
// Transfers (transfer_in/transfer_out) are excluded from income and expense totals.
type ReportSummary struct {
	Period           ReportPeriod
	Currency         string
	TotalIncome      decimal.Decimal
	TotalExpense     decimal.Decimal
	Net              decimal.Decimal
	TransactionCount int64
	ByCategory       []CategorySummary
	ByAccount        []AccountSummary
}
