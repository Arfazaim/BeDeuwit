package normalize_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ilota/beduwit-api/internal/extractor/normalize"
)

func TestParseAmount_IndonesianAndInternationalFormats(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw  string
		want string
	}{
		{raw: "Rp 1.250.000", want: "1250000.00"},
		{raw: "Rp1.250.000,00", want: "1250000.00"},
		{raw: "Rp. 45.500,75", want: "45500.75"},
		{raw: "IDR 1,250,000.50", want: "1250000.50"},
		{raw: "IDR 50,000", want: "50000.00"},
		{raw: "25.000", want: "25000.00"},
		{raw: "150000,50", want: "150000.50"},
	}

	for _, tc := range tests {
		got, err := normalize.ParseAmount(tc.raw)
		require.NoError(t, err, "input=%q", tc.raw)
		require.Equal(t, tc.want, got.StringFixed(2), "input=%q", tc.raw)
	}

	for _, invalid := range []string{"", "Rp 0", "-1000", "abc", "12.3456"} {
		_, err := normalize.ParseAmount(invalid)
		require.Error(t, err, "expected error for %q", invalid)
	}
}

func TestExtractGrandTotal_PrefersGrandTotalOverSubtotalTaxAndChange(t *testing.T) {
	t.Parallel()

	receipt := `
WARUNG KOPI NUSANTARA
Subtotal       Rp 50.000
PPN 11%        Rp 5.500
Total Bayar    Rp 55.500
Tunai          Rp 100.000
Kembalian      Rp 44.500
`
	amt, conf, warnings, ok := normalize.ExtractGrandTotal(receipt)
	require.True(t, ok)
	require.Equal(t, "55500.00", amt.StringFixed(2))
	require.GreaterOrEqual(t, conf, 0.9)
	require.Empty(t, warnings)
}

func TestParseIndonesianDate_MonthsAndTimezones(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw     string
		wantUTC time.Time
	}{
		{
			raw:     "04 Okt 2026 14:30:00 WIB",
			wantUTC: time.Date(2026, 10, 4, 7, 30, 0, 0, time.UTC),
		},
		{
			raw:     "17 Agu 2026 09:15 WITA",
			wantUTC: time.Date(2026, 8, 17, 1, 15, 0, 0, time.UTC),
		},
		{
			raw:     "17 Agt 2026 09:15 WIT",
			wantUTC: time.Date(2026, 8, 17, 0, 15, 0, 0, time.UTC),
		},
		{
			raw:     "02 Mei 2026", // Defaults to WIB (UTC+7) -> 2026-05-01T17:00:00Z
			wantUTC: time.Date(2026, 5, 1, 17, 0, 0, 0, time.UTC),
		},
		{
			raw:     "25 Des 2026, 20.45 WIB",
			wantUTC: time.Date(2026, 12, 25, 13, 45, 0, 0, time.UTC),
		},
		{
			raw:     "04/10/2026 14:30",
			wantUTC: time.Date(2026, 10, 4, 7, 30, 0, 0, time.UTC),
		},
		{
			raw:     "2026-10-04 14:30:00 WIB",
			wantUTC: time.Date(2026, 10, 4, 7, 30, 0, 0, time.UTC),
		},
	}

	for _, tc := range tests {
		got, err := normalize.ParseIndonesianDate(tc.raw)
		require.NoError(t, err, "input=%q", tc.raw)
		require.True(t, got.Equal(tc.wantUTC), "input=%q got=%s want=%s", tc.raw, got, tc.wantUTC)
	}
}
