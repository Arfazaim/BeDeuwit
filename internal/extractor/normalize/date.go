package normalize

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	errInvalidDate = errors.New("unrecognized receipt date")

	wibZone  = time.FixedZone("WIB", 7*3600)
	witaZone = time.FixedZone("WITA", 8*3600)
	witZone  = time.FixedZone("WIT", 9*3600)

	indonesianMonths = map[string]time.Month{
		"jan": time.January, "januari": time.January, "january": time.January,
		"feb": time.February, "februari": time.February, "pebruari": time.February, "february": time.February,
		"mar": time.March, "maret": time.March, "march": time.March,
		"apr": time.April, "april": time.April,
		"mei": time.May, "may": time.May,
		"jun": time.June, "juni": time.June, "june": time.June,
		"jul": time.July, "juli": time.July, "july": time.July,
		"agu": time.August, "agt": time.August, "agustus": time.August, "aug": time.August, "august": time.August,
		"sep": time.September, "sept": time.September, "september": time.September,
		"okt": time.October, "oktober": time.October, "oct": time.October, "october": time.October,
		"nov": time.November, "nop": time.November, "november": time.November, "nopember": time.November,
		"des": time.December, "desember": time.December, "dec": time.December, "december": time.December,
	}

	// Matches "04 Okt 2026 14:32:10 WIB", "4 Agustus 2026, 09.15 WITA", "04 Okt 2026"
	textMonthDateRe = regexp.MustCompile(`(?i)\b(\d{1,2})\s+([a-zA-Z]{3,9})\s+(\d{4})(?:[\s,•|-]+(\d{1,2})[:.](\d{2})(?:[:.](\d{2}))?)?(?:\s*(WITA|WIB|WIT|UTC))?\b`)

	// Matches "2026-10-04 14:32:10 WIB" or "2026/10/04"
	isoDateRe = regexp.MustCompile(`(?i)\b(\d{4})[-/](\d{2})[-/](\d{2})(?:[T\s,]+(\d{1,2})[:.](\d{2})(?:[:.](\d{2}))?)?(?:\s*(WITA|WIB|WIT|UTC|Z))?\b`)

	// Matches Indonesian DD/MM/YYYY or DD-MM-YYYY (with optional 2-digit year DD/MM/YY when unambiguous)
	dmyNumericRe = regexp.MustCompile(`(?i)\b(\d{1,2})[/-](\d{1,2})[/-](\d{4})(?:[\s,]+(\d{1,2})[:.](\d{2})(?:[:.](\d{2}))?)?(?:\s*(WITA|WIB|WIT|UTC))?\b`)
)

// ParseIndonesianDate parses a single Indonesian or ISO date/time string into UTC,
// defaulting to Asia/Jakarta (WIB, UTC+7) when no timezone is specified per AGENTS.md §9.4.
func ParseIndonesianDate(raw string) (time.Time, error) {
	if t, _, ok := ExtractOccurredAt(raw); ok {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%w: %q", errInvalidDate, raw)
}

// ExtractOccurredAt searches OCR text for an Indonesian/ISO date+time and resolves it to UTC.
func ExtractOccurredAt(text string) (time.Time, float64, bool) {
	if m := textMonthDateRe.FindStringSubmatch(text); m != nil {
		month, ok := indonesianMonths[strings.ToLower(m[2])]
		if ok {
			day, _ := strconv.Atoi(m[1])
			year, _ := strconv.Atoi(m[3])
			hour, min, sec, hasTime := parseOptionalHMS(m[4], m[5], m[6])
			loc := resolveZone(m[7])
			if ts, valid := buildValidTime(year, month, day, hour, min, sec, loc); valid {
				conf := 0.85
				if hasTime {
					conf = 0.95
				}
				return ts.UTC(), conf, true
			}
		}
	}

	if m := isoDateRe.FindStringSubmatch(text); m != nil {
		year, _ := strconv.Atoi(m[1])
		monthInt, _ := strconv.Atoi(m[2])
		day, _ := strconv.Atoi(m[3])
		hour, min, sec, hasTime := parseOptionalHMS(m[4], m[5], m[6])
		loc := resolveZone(m[7])
		if ts, valid := buildValidTime(year, time.Month(monthInt), day, hour, min, sec, loc); valid {
			conf := 0.85
			if hasTime {
				conf = 0.95
			}
			return ts.UTC(), conf, true
		}
	}

	if m := dmyNumericRe.FindStringSubmatch(text); m != nil {
		day, _ := strconv.Atoi(m[1])
		monthInt, _ := strconv.Atoi(m[2])
		year, _ := strconv.Atoi(m[3])
		hour, min, sec, hasTime := parseOptionalHMS(m[4], m[5], m[6])
		loc := resolveZone(m[7])
		if ts, valid := buildValidTime(year, time.Month(monthInt), day, hour, min, sec, loc); valid {
			conf := 0.80
			if hasTime {
				conf = 0.90
			}
			return ts.UTC(), conf, true
		}
	}

	return time.Time{}, 0, false
}

func parseOptionalHMS(hStr, mStr, sStr string) (h, m, s int, hasTime bool) {
	if hStr == "" || mStr == "" {
		return 0, 0, 0, false
	}
	h, _ = strconv.Atoi(hStr)
	m, _ = strconv.Atoi(mStr)
	if sStr != "" {
		s, _ = strconv.Atoi(sStr)
	}
	return h, m, s, true
}

func resolveZone(tz string) *time.Location {
	switch strings.ToUpper(strings.TrimSpace(tz)) {
	case "WITA":
		return witaZone
	case "WIT":
		return witZone
	case "UTC", "Z":
		return time.UTC
	default:
		return wibZone
	}
}

func buildValidTime(year int, month time.Month, day, hour, min, sec int, loc *time.Location) (time.Time, bool) {
	if year < 2000 || year > 2100 || month < 1 || month > 12 || day < 1 || day > 31 ||
		hour < 0 || hour > 23 || min < 0 || min > 59 || sec < 0 || sec > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, month, day, hour, min, sec, 0, loc)
	if t.Year() != year || t.Month() != month || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}
