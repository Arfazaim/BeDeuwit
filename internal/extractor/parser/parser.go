// Package parser classifies Indonesian transfer/retail receipts and extracts structured fields deterministically.
package parser

import (
	"regexp"
	"strings"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/extractor/normalize"
)

// ProviderParser extracts a ReceiptDraft from OCR text of a specific provider.
type ProviderParser interface {
	Provider() string
	Parse(rawText string) entity.ReceiptDraft
}

// Registry dispatches OCR text through the classifier to the matching provider parser.
type Registry struct {
	byProvider map[string]ProviderParser
	generic    ProviderParser
}

// NewRegistry creates a Registry populated with BCA, Mandiri, BRI, GoPay, OVO, and generic parsers.
func NewRegistry() *Registry {
	// TODO(fixture): expand recipient/amount regexes only as additional anonymized real OCR fixtures
	// for newer mobile banking / QRIS layouts are added under test/testdata/receipts/<provider>/.
	providers := []ProviderParser{
		labeledTransferParser{
			provider:        entity.ProviderBCA,
			recipientLabels: []string{"ke rekening", "nama penerima", "penerima", "ke"},
			amountLabels:    []string{"total bayar", "nominal transfer", "nominal", "jumlah"},
		},
		labeledTransferParser{
			provider:        entity.ProviderMandiri,
			recipientLabels: []string{"penerima", "tujuan transfer", "kepada", "merchant"},
			amountLabels:    []string{"total transaksi", "nominal transfer", "total bayar", "nominal"},
		},
		labeledTransferParser{
			provider:        entity.ProviderBRI,
			recipientLabels: []string{"tujuan", "penerima", "nama penerima", "merchant"},
			amountLabels:    []string{"total pembayaran", "nominal", "jumlah transfer", "total"},
		},
		labeledTransferParser{
			provider:        entity.ProviderGoPay,
			recipientLabels: []string{"bayar ke", "penerima", "kepada", "merchant", "tujuan"},
			amountLabels:    []string{"total pembayaran", "total bayar", "nominal", "total"},
		},
		labeledTransferParser{
			provider:        entity.ProviderOVO,
			recipientLabels: []string{"merchant", "penerima", "kepada", "bayar ke", "tujuan"},
			amountLabels:    []string{"total bayar", "total pembayaran", "nominal", "total"},
		},
	}

	m := make(map[string]ProviderParser, len(providers))
	for _, p := range providers {
		m[p.Provider()] = p
	}
	return &Registry{
		byProvider: m,
		generic:    genericReceiptParser{},
	}
}

// Parse classifies rawText and delegates extraction to the matching provider or generic parser.
func (r *Registry) Parse(rawText string) (draft entity.ReceiptDraft, extractorName string) {
	provider := Classify(rawText)
	if p, ok := r.byProvider[provider]; ok {
		d := p.Parse(rawText)
		return d, "parser:" + provider
	}
	d := r.generic.Parse(rawText)
	d.Provider = provider
	return d, "parser:generic"
}

// Classify detects the receipt provider or document category from OCR keywords.
func Classify(rawText string) string {
	lower := strings.ToLower(rawText)
	switch {
	case strings.Contains(lower, "m-transfer") || strings.Contains(lower, "bca mobile") || strings.Contains(lower, "mybca"):
		return entity.ProviderBCA
	case strings.Contains(lower, "livin") || strings.Contains(lower, "bank mandiri"):
		return entity.ProviderMandiri
	case strings.Contains(lower, "brimo") || strings.Contains(lower, "bank bri"):
		return entity.ProviderBRI
	case strings.Contains(lower, "gopay") || strings.Contains(lower, "saldo gopay"):
		return entity.ProviderGoPay
	case strings.Contains(lower, "ovo"):
		return entity.ProviderOVO
	case strings.Contains(lower, "kasir") || strings.Contains(lower, "subtotal") ||
		strings.Contains(lower, "grand total") || strings.Contains(lower, "kembalian") || strings.Contains(lower, "ppn"):
		return entity.ProviderMerchant
	default:
		return entity.ProviderUnknown
	}
}

type labeledTransferParser struct {
	provider        string
	recipientLabels []string
	amountLabels    []string
}

func (p labeledTransferParser) Provider() string { return p.provider }

func (p labeledTransferParser) Parse(rawText string) entity.ReceiptDraft {
	draft := entity.ReceiptDraft{
		Provider: p.provider,
		RawText:  rawText,
	}

	if merchant, ok := extractLabeledRecipient(rawText, p.recipientLabels); ok {
		draft.Merchant = entity.Field[string]{Value: merchant, Confidence: 0.92}
	} else {
		draft.Warnings = append(draft.Warnings, "Could not confidently identify recipient/merchant name")
	}

	if amt, ok := extractLabeledAmount(rawText, p.amountLabels); ok {
		draft.Amount = entity.Field[decimalValue]{Value: amt, Confidence: 0.95}
	} else if amt, conf, warns, ok := normalize.ExtractGrandTotal(rawText); ok {
		draft.Amount = entity.Field[decimalValue]{Value: amt, Confidence: conf}
		draft.Warnings = append(draft.Warnings, warns...)
	} else {
		draft.Warnings = append(draft.Warnings, "Could not detect transaction amount")
	}

	if ts, conf, ok := normalize.ExtractOccurredAt(rawText); ok {
		draft.OccurredAt = entity.Field[timeValue]{Value: ts, Confidence: conf}
	} else {
		draft.Warnings = append(draft.Warnings, "Could not detect transaction date; please enter manually")
	}

	return draft
}

type genericReceiptParser struct{}

func (genericReceiptParser) Provider() string { return entity.ProviderMerchant }

func (genericReceiptParser) Parse(rawText string) entity.ReceiptDraft {
	draft := entity.ReceiptDraft{
		Provider: entity.ProviderMerchant,
		RawText:  rawText,
	}

	if merch, conf, ok := extractRetailHeaderMerchant(rawText); ok {
		draft.Merchant = entity.Field[string]{Value: merch, Confidence: conf}
	} else {
		draft.Warnings = append(draft.Warnings, "Merchant name could not be determined with high confidence")
	}

	if amt, conf, warns, ok := normalize.ExtractGrandTotal(rawText); ok {
		draft.Amount = entity.Field[decimalValue]{Value: amt, Confidence: conf}
		draft.Warnings = append(draft.Warnings, warns...)
	} else {
		draft.Warnings = append(draft.Warnings, "Could not detect grand total amount")
	}

	if ts, conf, ok := normalize.ExtractOccurredAt(rawText); ok {
		draft.OccurredAt = entity.Field[timeValue]{Value: ts, Confidence: conf}
	} else {
		draft.Warnings = append(draft.Warnings, "Could not detect receipt date")
	}

	return draft
}

type (
	decimalValue = githubDecimal
	timeValue    = stdTime
)

var senderPrefixes = []string{
	"dari",
	"pengirim",
	"sumber dana",
	"rekening sumber",
}

func extractLabeledRecipient(text string, labels []string) (string, bool) {
	lines := strings.Split(text, "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if hasLabelPrefix(lower, senderPrefixes) {
			continue
		}

		for _, lbl := range labels {
			if val, matched := cutAfterLabel(line, lower, lbl); matched {
				if val == "" && i+1 < len(lines) {
					val = lines[i+1]
				}
				cleaned := normalize.CleanMerchant(val)
				if cleaned != "" {
					return cleaned, true
				}
			}
		}
	}
	return "", false
}

var inlineCurrencyRe = regexp.MustCompile(`(?i)(?:rp\.?|idr)?\s*([0-9][0-9.,]*)`)

func extractLabeledAmount(text string, labels []string) (decimalValue, bool) {
	lines := strings.Split(text, "\n")
	for _, lbl := range labels {
		for i, rawLine := range lines {
			line := strings.TrimSpace(rawLine)
			lower := strings.ToLower(line)
			if val, matched := cutAfterLabel(line, lower, lbl); matched {
				if val == "" && i+1 < len(lines) {
					val = lines[i+1]
				}
				if m := inlineCurrencyRe.FindStringSubmatch(val); m != nil {
					if amt, err := normalize.ParseAmount(m[1]); err == nil {
						return amt, true
					}
				}
			}
		}
	}
	return decimalValue{}, false
}

func cutAfterLabel(line, lowerLine, label string) (string, bool) {
	if !strings.HasPrefix(lowerLine, label) {
		return "", false
	}
	rest := line[len(label):]
	if rest == "" {
		return "", true
	}
	trimmed := strings.TrimLeft(rest, " \t")
	if strings.HasPrefix(trimmed, ":") || strings.HasPrefix(trimmed, "-") {
		return strings.TrimSpace(trimmed[1:]), true
	}
	return "", false
}

func hasLabelPrefix(lowerLine string, prefixes []string) bool {
	for _, p := range prefixes {
		if _, ok := cutAfterLabel(lowerLine, lowerLine, p); ok {
			return true
		}
	}
	return false
}

var addressNoiseKeywords = []string{"jl.", "jalan ", "npwp", "kasir", "telp", "struk", "tanggal"}

func extractRetailHeaderMerchant(text string) (string, float64, bool) {
	for _, rawLine := range strings.Split(text, "\n") {
		cleaned := normalize.CleanMerchant(rawLine)
		if len([]rune(cleaned)) < 3 {
			continue
		}
		lower := strings.ToLower(cleaned)
		skip := false
		for _, kw := range addressNoiseKeywords {
			if strings.Contains(lower, kw) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		if _, _, isDate := normalize.ExtractOccurredAt(cleaned); isDate {
			continue
		}
		return cleaned, 0.75, true
	}
	return "", 0, false
}
