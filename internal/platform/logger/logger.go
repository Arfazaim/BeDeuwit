// Package logger provides a structured JSON slog logger with automatic redaction of sensitive keys.
package logger

import (
	"io"
	"log/slog"
	"strings"
)

const redactedValue = "[REDACTED]"

var sensitiveKeys = map[string]struct{}{
	"password":          {},
	"password_hash":     {},
	"token":             {},
	"access_token":      {},
	"refresh_token":     {},
	"secret":            {},
	"jwt_access_secret": {},
	"api_key":           {},
	"llm_api_key":       {},
	"s3_secret_key":     {},
	"authorization":     {},
	"cookie":            {},
	"set-cookie":        {},
	"raw_text":          {},
	"database_url":      {},
}

// New creates a structured JSON logger writing to w at the specified minimum level.
func New(w io.Writer, level slog.Level) *slog.Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redactAttr,
	})
	return slog.New(handler)
}

func redactAttr(_ []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindGroup {
		attrs := a.Value.Group()
		redacted := make([]slog.Attr, len(attrs))
		for i, ga := range attrs {
			redacted[i] = redactAttr(nil, ga)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(redacted...)}
	}

	if _, ok := sensitiveKeys[strings.ToLower(a.Key)]; ok {
		return slog.String(a.Key, redactedValue)
	}
	return a
}
