package service

import (
	"errors"
	"strings"

	"github.com/shopspring/decimal"
)

const moneyScale = 2

// maxMoneyExclusive represents 10^16, the upper bound of NUMERIC(18,2).
var maxMoneyExclusive = decimal.New(1, 16)

// parseMoney validates a canonical decimal money string (never float/scientific notation) within NUMERIC(18,2).
func parseMoney(raw string, allowZero bool) (decimal.Decimal, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return decimal.Zero, "is required"
	}
	if strings.ContainsAny(trimmed, "eE+,_ ") {
		return decimal.Zero, "must be a plain decimal string (for example \"150000.00\")"
	}

	val, err := decimal.NewFromString(trimmed)
	if err != nil {
		return decimal.Zero, "must be a valid decimal string"
	}
	if val.Exponent() < -moneyScale {
		return decimal.Zero, "must have at most 2 decimal places"
	}
	if allowZero {
		if val.IsNegative() {
			return decimal.Zero, "must be greater than or equal to 0"
		}
	} else if !val.IsPositive() {
		return decimal.Zero, "must be greater than 0"
	}
	if val.GreaterThanOrEqual(maxMoneyExclusive) {
		return decimal.Zero, "exceeds maximum supported amount"
	}

	return val.Round(moneyScale), ""
}

func mapRepoErr(err error, notFoundMsg, conflictMsg string) error {
	if errors.Is(err, entityErrNotFound()) {
		return notFoundErr(notFoundMsg)
	}
	if errors.Is(err, entityErrConflict()) {
		return conflictErr(conflictMsg)
	}
	return internalErr(err)
}
