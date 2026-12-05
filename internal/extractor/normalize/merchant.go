package normalize

import (
	"regexp"
	"strings"
)

var multiSpaceRe = regexp.MustCompile(`\s+`)

// CleanMerchant trims label prefixes, punctuation, and redundant spaces from an extracted merchant or recipient name.
func CleanMerchant(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, ":-•| \t")
	s = strings.TrimRight(s, ":-•|., \t")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	if len([]rune(s)) > 200 {
		runes := []rune(s)
		s = string(runes[:200])
	}
	return strings.TrimSpace(s)
}

// MerchantPattern produces the canonical lowercased, trimmed lookup key stored in merchant_rules.merchant_pattern.
func MerchantPattern(raw string) string {
	cleaned := CleanMerchant(raw)
	return strings.ToLower(cleaned)
}
