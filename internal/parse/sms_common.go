package parse

import (
	"regexp"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// Helpers shared by the TBC and BoG SMS parsers.

var (
	// A card reference: "(***0847)", "(*0847)", "(*'0847')", "****2567", "***2567-დან".
	cardRefRe = regexp.MustCompile(`\*{1,4}\s?'?(\d{4})\b'?`)
	// "12.50 GEL", "GEL 12.50", "12.50 ლარი", "5.00 აშშ დოლარი".
	// No \b after the Georgian words: Go's \b only knows ASCII letters.
	// Currency and number on the same line only ("GEL\n27.06.2024" is not an amount).
	smsAmountRe = regexp.MustCompile(`(?i)(?:\b(GEL|USD|EUR|GBP)[ \t]?(` + amountPat + `|\d+)\b|(` + amountPat + `|\d+)[ \t]?(GEL|USD|EUR|GBP|ლარი|აშშ დოლარი|დოლარი|ევრო|ფუნტი სტერლინგი|ფუნტი))`)
	smsDateRe   = regexp.MustCompile(`\b(\d{1,2})[./](\d{1,2})[./](\d{2}|\d{4})\b`)
	smsTimeRe   = regexp.MustCompile(`\b(\d{1,2}):(\d{2})(?::(\d{2}))?\b`)
	smsLabelRe  = regexp.MustCompile(`^([^:]{1,40}):\s*(.*)$`)
)

var currencyWords = map[string]string{
	"GEL": "GEL", "USD": "USD", "EUR": "EUR", "GBP": "GBP",
	"ლარი": "GEL", "აშშ დოლარი": "USD", "დოლარი": "USD", "ევრო": "EUR", "ფუნტი სტერლინგი": "GBP", "ფუნტი": "GBP",
}

// smsAmount finds the first amount with its currency in s.
func smsAmount(s string) (int64, string, bool) {
	m := smsAmountRe.FindStringSubmatch(s)
	if m == nil {
		return 0, "", false
	}
	num, ccy := m[2], m[1]
	if num == "" {
		num, ccy = m[3], m[4]
	}
	v, err := money.Parse(num)
	if err != nil {
		return 0, "", false
	}
	c := currencyWords[ccy]
	if c == "" {
		c = currencyWords[strings.ToUpper(ccy)]
	}
	return v, c, true
}

// smsLines splits a message into trimmed, non-empty lines.
func smsLines(body string) []string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// smsWhen reads the date (and time, if any) printed in the message. Without
// a time, it uses the time the phone received the message on that day.
func smsWhen(body string, received time.Time) time.Time {
	d := smsDateRe.FindStringSubmatch(body)
	if d == nil {
		return received
	}
	day, month, year := atoi(d[1]), atoi(d[2]), atoi(d[3])
	if year < 100 {
		year += 2000
	}
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return received
	}
	rest := body[strings.Index(body, d[0])+len(d[0]):]
	if t := smsTimeRe.FindStringSubmatch(rest); t != nil {
		return time.Date(year, time.Month(month), day, atoi(t[1]), atoi(t[2]), atoi(t[3]), 0, store.Tbilisi)
	}
	r := received.In(store.Tbilisi)
	if r.Year() == year && int(r.Month()) == month && r.Day() == day {
		return r
	}
	return time.Date(year, time.Month(month), day, 12, 0, 0, 0, store.Tbilisi)
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

// isMetaLine reports lines that are never the merchant: amounts, cards,
// dates, balances and loyalty points.
func isMetaLine(l string) bool {
	if smsDateRe.MatchString(l) && len([]rune(l)) <= 22 {
		return true
	}
	if cardRefRe.MatchString(l) && len([]rune(strings.Trim(cardRefRe.ReplaceAllString(l, ""), " ()-:'"))) <= 22 &&
		!strings.Contains(l, ">") {
		return true
	}
	if smsAmountRe.MatchString(l) && smsAmountRe.ReplaceAllString(l, "") == "" {
		return true
	}
	f := textutil.Fold(l)
	for _, w := range []string{"ნაშთი", "PLUS", "ერთგულ", "დაგიბრუნდა", "დაგერიცხება", "BALANCE", "AVAILABLE", "ხელმისაწვდომი"} {
		if strings.Contains(f, w) {
			return true
		}
	}
	return false
}

// merchantFromLine trims "MERCHANT > City CC" (also written "MERCHANT>City CC")
// to the merchant.
func merchantFromLine(l string) string {
	if i := strings.LastIndex(l, ">"); i > 0 {
		l = l[:i]
	}
	return textutil.CollapseSpaces(strings.Trim(l, " ,;:"))
}

// smsBalance reads "ნაშთი: 123.45 GEL" / "Balance: GEL 12.00" / "ხელმისაწვდომია: 1.23 ლარი".
func smsBalance(lines []string) (*int64, string) {
	for _, l := range lines {
		f := textutil.Fold(l)
		if strings.Contains(f, "ნაშთი") || strings.Contains(f, "BALANCE") || strings.Contains(f, "ხელმისაწვდომია") ||
			strings.Contains(f, "AVAILABLE") {
			if strings.Contains(f, "სესხის") { // a loan balance, not the account's
				continue
			}
			if v, ccy, ok := smsAmount(l); ok {
				return &v, ccy
			}
		}
	}
	return nil, ""
}
