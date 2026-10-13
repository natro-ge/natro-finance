// Package money converts between text amounts and integer minor units
// (tetri / cents). Amounts are never stored as floats.
package money

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Parse reads an amount such as "1,234.56", "1 234,56", "-34.5", "(12.00)"
// or a raw spreadsheet number like "34.499999999" and returns minor units.
func Parse(s string) (int64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "−", "-"))
	if s == "" {
		return 0, fmt.Errorf("empty amount")
	}
	// Raw spreadsheet numbers ("34.5", "1.2E-2") parse directly.
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(math.Round(f * 100)), nil
	}
	neg := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		neg = true
		s = s[1 : len(s)-1]
	}
	// Drop currency symbols/codes and spaces (incl. non-breaking ones).
	s = strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r == '.', r == ',', r == '-', r == '+':
			return r
		}
		return -1
	}, s)
	if strings.HasSuffix(s, "-") { // "34.50-"
		neg = !neg
		s = strings.TrimSuffix(s, "-")
	}

	lastDot := strings.LastIndex(s, ".")
	lastComma := strings.LastIndex(s, ",")
	switch {
	case lastDot >= 0 && lastComma >= 0:
		if lastComma > lastDot { // 1.234,56
			s = strings.ReplaceAll(s, ".", "")
			s = strings.Replace(s, ",", ".", 1)
		} else { // 1,234.56
			s = strings.ReplaceAll(s, ",", "")
		}
	case lastComma >= 0:
		// "12,50" is a decimal comma; "1,234" (exactly 3 digits after, one comma) is a thousands separator.
		if strings.Count(s, ",") == 1 && len(s)-lastComma-1 != 3 {
			s = strings.Replace(s, ",", ".", 1)
		} else {
			s = strings.ReplaceAll(s, ",", "")
		}
	}

	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	minor := int64(math.Round(f * 100))
	if neg {
		minor = -minor
	}
	return minor, nil
}

// Format renders minor units as "1,234.56" (always two decimals).
func Format(minor int64) string {
	sign := ""
	if minor < 0 {
		sign = "−" // U+2212 minus sign
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return fmt.Sprintf("%s%s.%02d", sign, b.String(), minor%100)
}

// FormatSigned is Format with an explicit "+" for positive amounts.
func FormatSigned(minor int64) string {
	if minor > 0 {
		return "+" + Format(minor)
	}
	return Format(minor)
}

// Symbol returns the display symbol for a currency code.
func Symbol(currency string) string {
	switch strings.ToUpper(currency) {
	case "GEL":
		return "₾"
	case "USD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	}
	return currency
}

// FormatCurrency renders e.g. "−34.50 ₾".
func FormatCurrency(minor int64, currency string) string {
	return Format(minor) + " " + Symbol(currency)
}

// Decimal renders minor units as a plain decimal string ("-34.50") for
// machine use (CSV, chart data).
func Decimal(minor int64) string {
	sign := ""
	if minor < 0 {
		sign = "-"
		minor = -minor
	}
	return fmt.Sprintf("%s%d.%02d", sign, minor/100, minor%100)
}
