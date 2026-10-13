package main

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The default inspect view describes the *shape* of the data instead of
// printing rows: per column, its distinct values (when few) and, for
// description text, the recurring patterns with free-text values hidden.
// That is what's needed to write a parser, and it keeps transfer purposes
// and other personal text out of the output.

// safeLabelWords mark description labels whose values are bank data (amount,
// merchant, MCC, date…), not something a person typed.
var safeLabelWords = []string{
	"ობიექტი", "merchant", "mcc", "თანხა", "amount", "თარიღი", "date", "ბარათ", "card", "ვალუტა", "currency",
	"კურსი", "rate", "ბანკი", "bank", "ანგარიში", "account", "კონვერტაცია", "conversion", "საკომისიო", "fee",
	"ოპერაცი", "operation", "ტიპი", "type",
}

func isSafeLabel(label string) bool {
	l := strings.ToLower(label)
	for _, w := range safeLabelWords {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

var (
	prefixRe  = regexp.MustCompile(`^\s*([^-:;]{1,40}?)\s+-\s+`)
	mccInText = regexp.MustCompile(`(?i)\bMCC\s*:?\s*\d{4}`)
)

type pattern struct {
	count   int
	example string
}

// describe turns one description into a pattern key and a redacted example.
func describe(s string, repeated map[string]int) (string, string) {
	s = strings.TrimSpace(s)
	prefix, rest := "", s
	if m := prefixRe.FindStringSubmatchIndex(s); m != nil {
		prefix, rest = s[m[2]:m[3]], s[m[1]:]
	}
	card := mccInText.MatchString(s) || strings.EqualFold(prefix, "POS")

	var keyParts, exParts []string
	for _, seg := range strings.Split(rest, ";") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		label, val, hasColon := strings.Cut(seg, ":")
		switch {
		case hasColon && isSafeLabel(label):
			keyParts = append(keyParts, strings.TrimSpace(label)+":")
			exParts = append(exParts, strings.TrimSpace(label)+": "+strings.TrimSpace(val))
		case hasColon:
			keyParts = append(keyParts, strings.TrimSpace(label)+":")
			exParts = append(exParts, strings.TrimSpace(label)+": ‹hidden›")
		case card:
			// Card payment text without labels (TBC: "MERCHANT, 12.00 GEL, date, …"): bank data.
			keyParts = append(keyParts, "‹card text, "+strconv.Itoa(strings.Count(seg, ",")+1)+" parts›")
			exParts = append(exParts, seg)
		case repeated[seg] >= 3:
			// The same short phrase on many rows is bank boilerplate, not personal text.
			keyParts = append(keyParts, seg)
			exParts = append(exParts, seg)
		case isSafeLabel(firstWord(seg)):
			keyParts = append(keyParts, firstWord(seg)+" …")
			exParts = append(exParts, seg)
		default:
			keyParts = append(keyParts, "‹text›")
			exParts = append(exParts, fmt.Sprintf("‹free text, %d chars›", len([]rune(seg))))
		}
	}
	key := prefix + " - " + strings.Join(keyParts, "; ")
	ex := strings.Join(exParts, "; ")
	if prefix != "" {
		ex = prefix + " - " + ex
	}
	return key, ex
}

func firstWord(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

func printPatterns(w io.Writer, header []string, rows [][]string, fields map[int]string) {
	width := len(header)
	for _, r := range rows {
		width = max(width, len(r))
	}
	cell := func(r []string, c int) string {
		if c < len(r) {
			return strings.TrimSpace(r[c])
		}
		return ""
	}
	fmt.Fprintf(w, "\ncolumn contents (%d data rows):\n", len(rows))
	for c := 0; c < width; c++ {
		h := ""
		if c < len(header) {
			h = strings.TrimSpace(header[c])
		}
		counts := map[string]int{}
		var order []string
		total, longText := 0, 0
		for _, r := range rows {
			v := cell(r, c)
			if v == "" {
				continue
			}
			total++
			if len([]rune(v)) > 30 {
				longText++
			}
			if counts[v] == 0 {
				order = append(order, v)
			}
			counts[v]++
		}
		if total == 0 {
			fmt.Fprintf(w, "  %-3s %q: always empty\n", colName(c), h)
			continue
		}
		field := fields[c]
		switch {
		case field == "counterparty":
			fmt.Fprintf(w, "  %-3s %q: %d values (names, masked: e.g. %s)\n", colName(c), h, total, order[0])
		case field == "description" || field == "additional info" || longText*2 > total:
			fmt.Fprintf(w, "  %-3s %q: text, %d values. Patterns:\n", colName(c), h, total)
			printDescriptionPatterns(w, rows, c)
		case len(order) <= 25:
			var vals []string
			sort.SliceStable(order, func(i, j int) bool { return counts[order[i]] > counts[order[j]] })
			for _, v := range order {
				vals = append(vals, fmt.Sprintf("%q×%d", v, counts[v]))
			}
			fmt.Fprintf(w, "  %-3s %q: %s\n", colName(c), h, strings.Join(vals, ", "))
		default:
			var ex []string
			for _, v := range order[:min(3, len(order))] {
				if looksLikeData(v) {
					ex = append(ex, strconv.Quote(v))
				} else {
					ex = append(ex, "‹text›")
				}
			}
			fmt.Fprintf(w, "  %-3s %q: %d distinct values, e.g. %s\n", colName(c), h, len(order), strings.Join(ex, ", "))
		}
	}
}

var dataLike = regexp.MustCompile(`^[\d\s.,:/\-+•*()A-Z]{1,40}$`)

// looksLikeData: numbers, dates, codes and masked identifiers, not words.
func looksLikeData(v string) bool { return dataLike.MatchString(v) }

func printDescriptionPatterns(w io.Writer, rows [][]string, c int) {
	repeated := map[string]int{}
	for _, r := range rows {
		if c < len(r) {
			for _, seg := range strings.Split(r[c], ";") {
				if seg = strings.TrimSpace(seg); seg != "" && len([]rune(seg)) <= 40 {
					repeated[seg]++
				}
			}
			if p := prefixRe.FindStringSubmatchIndex(r[c]); p != nil {
				for _, seg := range strings.Split(r[c][p[1]:], ";") {
					if seg = strings.TrimSpace(seg); seg != "" && len([]rune(seg)) <= 40 {
						repeated[seg]++
					}
				}
			}
		}
	}
	pats := map[string]*pattern{}
	var keys []string
	for _, r := range rows {
		if c >= len(r) || strings.TrimSpace(r[c]) == "" {
			continue
		}
		k, ex := describe(r[c], repeated)
		if pats[k] == nil {
			pats[k] = &pattern{example: ex}
			keys = append(keys, k)
		}
		pats[k].count++
	}
	sort.SliceStable(keys, func(i, j int) bool { return pats[keys[i]].count > pats[keys[j]].count })
	for i, k := range keys {
		if i == 30 {
			fmt.Fprintf(w, "      … %d more patterns\n", len(keys)-30)
			break
		}
		fmt.Fprintf(w, "      %4d×  %s\n            e.g. %s\n", pats[k].count, k, pats[k].example)
	}
}
