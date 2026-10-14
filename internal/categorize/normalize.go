// Package categorize turns raw merchant text into a normalized merchant name
// and picks a category for each transaction (PLAN.md section 7.6).
package categorize

import (
	"strings"
	"unicode"

	"tuxa.ge/finance/internal/textutil"
)

// Characters that separate words in card-terminal merchant strings.
var separators = strings.NewReplacer(
	"*", " ", ",", " ", "/", " ", "\\", " ", "\"", " ", "(", " ", ")", " ", "#", " ",
	"_", " ", "|", " ", ":", " ", ";", " ", "«", " ", "»", " ", "„", " ", "“", " ", "”", " ",
)

var legalForms = setOf(
	"LTD", "LLC", "JSC", "INC", "PLC", "GMBH", "CORP", "SHPS", "SPS", "SS",
	"შპს", "შ.პ.ს", "სს", "ს.ს", "ი.მ", "იმ", "ი/მ", "I/E",
)

// Company suffixes from abroad, dropped after the first word only ("SPOTIFY
// AB", "SOME SHOP SA").
var foreignForms = setOf("AB", "AG", "BV", "NV", "OY", "OYJ", "SA", "SAS", "SRL", "SPA", "SARL", "LIMITED",
	"PTE", "PTY", "KFT", "OOO", "SRO", "APS", "ASA", "SE")

// NormalizeVersion changes whenever Normalize does, so stored merchants are
// re-linked (ledger.RenormalizeMerchants).
const NormalizeVersion = 2

// Trailing tokens that are locations, not part of the merchant name.
var locations = setOf(
	// Countries
	"GE", "GEO", "GEORGIA", "US", "USA", "GB", "GBR", "UK", "IE", "IRL", "NL", "NLD", "LU", "LUX", "DE", "DEU",
	"FR", "FRA", "TR", "TUR", "AM", "ARM", "AZ", "AZE", "UA", "UKR", "CY", "CYP", "EE", "EST", "LT", "LTU",
	"LV", "LVA", "SE", "SWE", "CH", "CHE", "IT", "ITA", "ES", "ESP", "PL", "POL", "CZ", "CZE", "AT", "AUT",
	"BE", "BEL", "DK", "DNK", "FI", "FIN", "NO", "NOR", "HU", "HUN", "RO", "ROU", "BG", "BGR", "GR", "GRC",
	"AE", "ARE", "UAE", "CA", "CAN", "AU", "AUS", "SG", "SGP", "HK", "HKG", "CN", "CHN", "JP", "JPN", "IL", "ISR",
	"საქართველო",
	// Georgian cities
	"TBILISI", "TBILISSI", "TIFLIS", "BATUMI", "KUTAISI", "RUSTAVI", "ZUGDIDI", "GORI", "TELAVI", "POTI",
	"MTSKHETA", "BORJOMI", "KOBULETI", "SIGHNAGHI", "GUDAURI", "BAKURIANI", "ZESTAFONI", "SAMTREDIA",
	"KHASHURI", "AKHALTSIKHE", "OZURGETI", "MARNEULI", "KASPI", "SENAKI", "KVARELI", "MESTIA",
	"თბილისი", "ბათუმი", "ქუთაისი", "რუსთავი", "ზუგდიდი", "გორი", "თელავი", "ფოთი", "მცხეთა",
	// Frequent foreign billing cities
	"LONDON", "DUBLIN", "AMSTERDAM", "LUXEMBOURG", "BERLIN", "PARIS", "ISTANBUL", "YEREVAN", "BAKU", "KYIV",
	"TALLINN", "VILNIUS", "RIGA", "STOCKHOLM", "PRAGUE", "WARSAW", "VIENNA", "MADRID", "BARCELONA", "ROME",
	"MILAN", "ZURICH", "GENEVA", "DUBAI", "SINGAPORE", "LIMASSOL", "NICOSIA",
	"CA", "NY", "WA", // US state suffixes in "SAN FRANCISCO CA"
	"SAN FRANCISCO", "MOUNTAIN VIEW", "CUPERTINO", "SEATTLE", "NEW YORK", "LOS GATOS",
)

// Normalize reduces raw merchant text to a stable key, e.g.
// "NIKORA 123 TBILISI GE" -> "NIKORA" and "შპს ნიკორა" -> "ნიკორა".
func Normalize(raw string) string {
	s := textutil.Fold(raw)
	s = separators.Replace(s)

	var tokens []string
	for _, tok := range strings.Fields(s) {
		tok = strings.Trim(tok, ".-+'`")
		if legalForms[tok] {
			continue
		}
		// Terminal IDs and store numbers: drop pure numbers, trim digits off the edges.
		tok = strings.TrimFunc(tok, unicode.IsDigit)
		tok = strings.Trim(tok, ".-+")
		if !hasLetter(tok) {
			continue
		}
		// After the name: invoice references with digits inside
		// ("SPOTIFY P3968D44E", a new one each month) and foreign company forms.
		if len(tokens) > 0 && (strings.ContainsFunc(tok, unicode.IsDigit) || foreignForms[tok]) {
			continue
		}
		if len([]rune(tok)) == 1 && tok != "&" {
			continue
		}
		tokens = append(tokens, tok)
	}
	if len(tokens) == 0 {
		return textutil.CollapseSpaces(textutil.Fold(raw))
	}

	// Strip trailing locations (two-word ones first), keeping at least one token.
	for len(tokens) > 1 {
		n := len(tokens)
		if n > 2 && locations[tokens[n-2]+" "+tokens[n-1]] {
			tokens = tokens[:n-2]
			continue
		}
		if locations[tokens[n-1]] {
			tokens = tokens[:n-1]
			continue
		}
		break
	}
	return strings.Join(tokens, " ")
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}
