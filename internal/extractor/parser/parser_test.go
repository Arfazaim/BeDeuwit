package parser_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/extractor/parser"
)

type goldenExpected struct {
	Provider      string `json:"provider"`
	Amount        string `json:"amount"`
	OccurredAtUTC string `json:"occurred_at_utc"`
	Merchant      string `json:"merchant"`
}

func TestProviderParsers_GoldenFixtures(t *testing.T) {
	t.Parallel()

	fixturesRoot := filepath.Join("..", "..", "..", "test", "testdata", "receipts")
	var txtFiles []string

	err := filepath.WalkDir(fixturesRoot, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".txt") {
			txtFiles = append(txtFiles, path)
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, txtFiles, "expected synthetic golden receipt fixtures")

	reg := parser.NewRegistry()

	for _, txtPath := range txtFiles {
		t.Run(txtPath, func(t *testing.T) {
			t.Parallel()

			rawBytes, err := os.ReadFile(txtPath)
			require.NoError(t, err)

			jsonPath := strings.TrimSuffix(txtPath, ".txt") + ".json"
			expBytes, err := os.ReadFile(jsonPath)
			require.NoError(t, err)

			var want goldenExpected
			require.NoError(t, json.Unmarshal(expBytes, &want))

			draft, _ := reg.Parse(string(rawBytes))

			require.Equal(t, want.Provider, draft.Provider)
			require.Equal(t, want.Amount, draft.Amount.Value.StringFixed(2))
			require.Equal(t, want.Merchant, draft.Merchant.Value)

			wantTime, err := time.Parse(time.RFC3339, want.OccurredAtUTC)
			require.NoError(t, err)
			require.True(t, draft.OccurredAt.Value.Equal(wantTime),
				"got occurred_at %s, want %s", draft.OccurredAt.Value, wantTime)
		})
	}
}
