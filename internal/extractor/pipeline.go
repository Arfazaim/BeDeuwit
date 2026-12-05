// Package extractor composes OCR, deterministic provider parsers, and optional LLM fallback.
package extractor

import (
	"context"

	"github.com/ilota/beduwit-api/internal/entity"
	"github.com/ilota/beduwit-api/internal/extractor/llm"
	"github.com/ilota/beduwit-api/internal/extractor/ocr"
	"github.com/ilota/beduwit-api/internal/extractor/parser"
)

const llmFallbackConfidenceThreshold = 0.70

// Pipeline implements service.ReceiptExtractor by chaining OCR, deterministic parsers, and optional LLM fallback.
type Pipeline struct {
	ocrEngine ocr.Engine
	parsers   *parser.Registry
	llm       *llm.FallbackExtractor
}

// NewPipeline constructs a receipt extraction Pipeline.
func NewPipeline(ocrEngine ocr.Engine, parsers *parser.Registry, llmFallback *llm.FallbackExtractor) *Pipeline {
	if parsers == nil {
		parsers = parser.NewRegistry()
	}
	return &Pipeline{
		ocrEngine: ocrEngine,
		parsers:   parsers,
		llm:       llmFallback,
	}
}

// Extract runs OCR followed by provider parsing and optional LLM fallback.
// LLM failures degrade gracefully to the partial deterministic draft with a warning per AGENTS.md §9.5.
func (p *Pipeline) Extract(ctx context.Context, imageBytes []byte, clientOCRText string) (entity.ReceiptDraft, string, error) {
	rawText, _, err := p.ocrEngine.Recognize(ctx, imageBytes, clientOCRText)
	if err != nil {
		return entity.ReceiptDraft{}, "", err
	}

	draft, strategy := p.parsers.Parse(rawText)

	needsFallback := draft.Provider == entity.ProviderUnknown ||
		draft.Amount.Confidence < llmFallbackConfidenceThreshold ||
		draft.Merchant.Confidence < llmFallbackConfidenceThreshold

	if needsFallback && p.llm != nil {
		llmDraft, llmErr := p.llm.Extract(ctx, rawText)
		if llmErr != nil {
			draft.Warnings = append(draft.Warnings, "AI fallback unavailable; please verify extracted fields")
			return draft, strategy, nil
		}
		merged := mergeDrafts(draft, llmDraft)
		return merged, "llm", nil
	}

	return draft, strategy, nil
}

func mergeDrafts(base, fallback entity.ReceiptDraft) entity.ReceiptDraft {
	out := base
	if out.Provider == entity.ProviderUnknown && fallback.Provider != "" {
		out.Provider = fallback.Provider
	}
	if fallback.Amount.Confidence > out.Amount.Confidence && fallback.Amount.Value.IsPositive() {
		out.Amount = fallback.Amount
	}
	if fallback.OccurredAt.Confidence > out.OccurredAt.Confidence && !fallback.OccurredAt.Value.IsZero() {
		out.OccurredAt = fallback.OccurredAt
	}
	if fallback.Merchant.Confidence > out.Merchant.Confidence && fallback.Merchant.Value != "" {
		out.Merchant = fallback.Merchant
	}
	return out
}
