// Package textutil has small string helpers that are aware of Georgian script.
package textutil

import (
	"strings"
	"unicode"
)

// Upper upper-cases Latin/Cyrillic text but leaves Georgian Mkhedruli letters
// alone. Go's strings.ToUpper maps them to Mtavruli (Unicode 11), which banks
// never use and which would make "ნიკორა" and "ᲜᲘᲙᲝᲠᲐ" different keys.
func Upper(s string) string {
	return strings.Map(func(r rune) rune {
		if isGeorgian(r) {
			return r
		}
		return unicode.ToUpper(r)
	}, s)
}

// Fold maps Mtavruli capitals back to Mkhedruli and upper-cases everything
// else, so text typed either way compares equal.
func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0x1C90 && r <= 0x1CBF { // Mtavruli -> Mkhedruli
			return r - 0x1C90 + 0x10D0
		}
		if isGeorgian(r) {
			return r
		}
		return unicode.ToUpper(r)
	}, s)
}

func isGeorgian(r rune) bool {
	return (r >= 0x10A0 && r <= 0x10FF) || (r >= 0x2D00 && r <= 0x2D2F)
}

// CollapseSpaces trims s and replaces runs of whitespace with one space.
func CollapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
