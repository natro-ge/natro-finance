// Package mask removes account identifiers from text before it is stored:
// card numbers, IBANs, Georgian personal ID numbers, phone numbers and emails.
package mask

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// Georgian IBAN: GE + 2 check digits + 2-letter bank code + 16 digits.
	// Also matches IBANs that a bank already partially masked (e.g. GE12TB****1234).
	// Banks often glue the currency on: GE29TB7894545082100008GEL.
	ibanRe       = regexp.MustCompile(`(?i)\bGE\d{2}([A-Z]{2})[0-9*xX•]{8,16}(\d{4})([A-Z]{3})?\b`)
	maskedIBANRe = regexp.MustCompile(`(?i)^GE[0-9*•]{2}([A-Z]{2})[0-9*xX•]{4,16}(\d{4})(?:[A-Z]{3})?$`)
	// Foreign IBANs (generic).
	foreignIBANRe = regexp.MustCompile(`\b([A-Z]{2})\d{2}[A-Z0-9]{10,26}(\d{4})\b`)
	// Card numbers: 13–19 digits with optional separators, possibly partially masked.
	cardRe = regexp.MustCompile(`\b\d{4}[ -]?[0-9*xX•]{2,4}[ -]?[0-9*xX•]{2,6}[ -]?[0-9*xX•]{0,4}[ -]?(\d{4})\b`)
	// Already-masked card fragments like "****1234" or "XXXX1234" are left as is.
	personalIDRe = regexp.MustCompile(`\b\d{11}\b`)
	phoneRe      = regexp.MustCompile(`(?:\+995[ -]?|\b995[ -]?|\b)5\d{2}[ -]?\d{2}[ -]?\d{2}[ -]?\d{2}\b`)
	emailRe      = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

// IBAN masks a Georgian IBAN to "GE••TB••••••••1234" style: bank code and last
// four digits are kept so accounts stay distinguishable.
func IBAN(s string) string {
	s = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	if m := ibanRe.FindStringSubmatch(s); m != nil {
		return "GE••" + m[1] + "••••" + m[2]
	}
	if m := maskedIBANRe.FindStringSubmatch(s); m != nil { // already masked: normalize
		return "GE••" + m[1] + "••••" + m[2]
	}
	if m := foreignIBANRe.FindStringSubmatch(s); m != nil {
		return m[1] + "••••" + m[2]
	}
	return s
}

// Text masks every identifier found in free text.
func Text(s string) string {
	s = ibanRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := ibanRe.FindStringSubmatch(m)
		out := IBAN(m)
		if sub[3] != "" {
			out += " " + strings.ToUpper(sub[3])
		}
		return out
	})
	s = foreignIBANRe.ReplaceAllStringFunc(s, IBAN)
	s = cardRe.ReplaceAllStringFunc(s, func(m string) string {
		digits := onlyDigits(m)
		if len(digits) < 4 {
			return m
		}
		return "••••" + digits[len(digits)-4:]
	})
	s = personalIDRe.ReplaceAllString(s, "•••••••••••")
	s = phoneRe.ReplaceAllString(s, "5•• •• •• ••")
	s = emailRe.ReplaceAllString(s, "•••@•••")
	return s
}

// Cell masks one spreadsheet cell. Plain numbers (amounts, Excel date serials
// like 46266.604166666664) are left alone, except integers shaped like a
// personal ID (11 digits) or a card number (13–19 digits).
func Cell(v string) string {
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		digits := onlyDigits(v)
		if digits == v && (len(v) == 11 || (len(v) >= 13 && len(v) <= 19)) {
			return strings.Repeat("•", len(v)-4) + v[len(v)-4:]
		}
		return v
	}
	return Text(v)
}

// CardLast4 extracts the last four digits of the first card number in s ("" if none).
func CardLast4(s string) string {
	if m := cardRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	if m := maskedCardRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

var maskedCardRe = regexp.MustCompile(`(?:[*xX•]{2,}|\.\.\.?)\s?(\d{4})\b`)

func onlyDigits(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
