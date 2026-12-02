package logger_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/ilota/beduwit-api/internal/platform/logger"
)

func TestLogger_RedactsSensitiveFields(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	log := logger.New(&buf, slog.LevelInfo)

	log.Info("auth attempt",
		slog.String("email", "user@example.com"),
		slog.String("password", "hunter2"),
		slog.Group("headers",
			slog.String("Authorization", "Bearer eyJhbGciOi..."),
		),
		slog.String("raw_text", "BCA TRANSFER 1000000"),
	)

	out := buf.String()
	for _, forbidden := range []string{"hunter2", "eyJhbGciOi", "BCA TRANSFER"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("log output leaked sensitive value %q: %s", forbidden, out)
		}
	}
	if !strings.Contains(out, "user@example.com") {
		t.Errorf("expected non-sensitive field in log output: %s", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Errorf("expected [REDACTED] marker in log output: %s", out)
	}
}
