// Package normalize parses and cleans Indonesian amounts, dates, and merchant names from OCR text.
package normalize

import (
	"errors"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

var (
	errInvalidAmount = errors.New("invalid money amount")
	maxReceiptAmount = decimal.New(1, 16)

	idThousandsOnlyRe = regexp.MustCompile(`^\d{1,3}(\.\d{3})+$`)
	usThousandsOnlyRe = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)
	currencyAmountRe  = regexp.MustCompile(`(?i)(?:rp\.?|idr)\s*([0-9][0-9.,]*)`)
	bareAmountRe      = regexp.MustCompile(`\b([0-9]{1,3}(?:[.,][0-9]{3})+(?:[.,][0-9]{1,2})?)\b`)

	totalLineKeywords = []string{
		"grand total",
		"total pembayaran",
		"total bayar",
		"total transaksi",
		"total tagihan",
		"nominal transfer",
		"jumlah transfer",
		"total transfer",
		"nominal",
		"jumlah",
		"total",
	}

	ignoredLineKeywords = []string{
		"kembalian",
		"kembali",
		"change",
		"tunai",
		"saldo akhir",
		"saldo awal",
		"biaya admin",
		"admin bank",
		"subtotal",
		"sub total",
		"ppn",
		"pajak",
		"tax",
		"diskon",
		"promo",
	}
)

// ParseAmount converts an Indonesian or international formatted amount string into a positive decimal.Decimal
// without ever converting through float32/float64.
func ParseAmount(raw string) (decimal.Decimal, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(strings.TrimPrefix(strings.ToUpper(s), "IDR"), "RP")
	s = strings.TrimLeft(s, ". \t\u00a0")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "\u00a0", "")
	if s == "" {
		return decimal.Zero, errInvalidAmount
	}

	hasDot := strings.Contains(s, ".")
	hasComma := strings.Contains(s, ",")

	switch {
	case hasDot && hasComma:
		lastDot := strings.LastIndex(s, ".")
		lastComma := strings.LastIndex(s, ",")
		if lastComma > lastDot {
			// Indonesian format: 1.250.000,50
			s = strings.ReplaceAll(s, ".", "")
			s = strings.ReplaceAll(s, ",", ".")
		} else {
			// International format: 1,250,000.50
			s = strings.ReplaceAll(s, ",", "")
		}

	case hasComma:
		if usThousandsOnlyRe.MatchString(s) {
			s = strings.ReplaceAll(s, ",", "")
		} else {
			parts := strings.Split(s, ",")
			if len(parts) == 2 && len(parts[1]) <= 2 {
				s = parts[0] + "." + parts[1]
			} else {
				return decimal.Zero, errInvalidAmount
			}
		}

	case hasDot:
		if idThousandsOnlyRe.MatchString(s) {
			s = strings.ReplaceAll(s, ".", "")
		} else {
			parts := strings.Split(s, ".")
			if len(parts) != 2 || len(parts[1]) > 2 {
				return decimal.Zero, errInvalidAmount
			}
		}
	}

	val, err := decimal.NewFromString(s)
	if err != nil || !val.IsPositive() || val.Exponent() < -2 || val.GreaterThanOrEqual(maxReceiptAmount) {
		return decimal.Zero, errInvalidAmount
	}

	return val.Round(2), nil
}

// ExtractGrandTotal selects the primary transaction total from multi-line OCR text,
// returning confidence and ambiguity warnings per AGENTS.md §9.4.
func ExtractGrandTotal(text string) (decimal.Decimal, float64, []string, bool) {
	lines := strings.Split(text, "\n")

	type candidate struct {
		amount   decimal.Decimal
		priority int // 2 = strong total keyword, 1 = generic currency line
	}

	var candidates []candidate

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if containsAny(lower, ignoredLineKeywords) && !strings.Contains(lower, "grand total") && !strings.Contains(lower, "total bayar") && !strings.Contains(lower, "total pembayaran") {
			continue
		}

		prio := 0
		for _, kw := range totalLineKeywords {
			if strings.Contains(lower, kw) {
				prio = 2
				break
			}
		}

		matches := currencyAmountRe.FindAllStringSubmatch(line, -1)
		if len(matches) > 0 {
			for _, m := range matches {
				if amt, err := ParseAmount(m[1]); err == nil {
					p := prio
					if p == 0 {
						p = 1
					}
					candidates = append(candidates, candidate{amount: amt, priority: p})
				}
			}
			continue
		}

		if prio == 2 {
			for _, m := range bareAmountRe.FindAllStringSubmatch(line, -1) {
				if amt, err := ParseAmount(m[1]); err == nil {
					candidates = append(candidates, candidate{amount: amt, priority: 2})
				}
			}
		}
	}

	if len(candidates) == 0 {
		return decimal.Zero, 0, nil, false
	}

	// Prefer explicit total-labeled candidates; if multiple distinct labeled totals exist, warn and pick the last/largest.
	var labeled []decimal.Decimal
	for _, c := range candidates {
		if c.priority == 2 {
			labeled = appendUniqueDecimal(labeled, c.amount)
		}
	}

	if len(labeled) == 1 {
		return labeled[0], 0.92, nil, true
	}
	if len(labeled) > 1 {
		best := labeled[len(labeled)-1]
		for _, v := range labeled {
			if v.GreaterThan(best) {
				best = v
			}
		}
		return best, 0.70, []string{"Multiple total amounts detected; selected highest total"}, true
	}

	var unlabeled []decimal.Decimal
	for _, c := range candidates {
		unlabeled = appendUniqueDecimal(unlabeled, c.amount)
	}
	if len(unlabeled) == 1 {
		return unlabeled[0], 0.78, nil, true
	}

	best := unlabeled[0]
	for _, v := range unlabeled[1:] {
		if v.GreaterThan(best) {
			best = v
		}
	}
	return best, 0.55, []string{"Ambiguous amounts detected without an explicit total label; please verify"}, true
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func appendUniqueDecimal(list []decimal.Decimal, val decimal.Decimal) []decimal.Decimal {
	for _, ex := range list {
		if ex.Equal(val) {
			return list
		}
	}
	return append(list, val)
}
