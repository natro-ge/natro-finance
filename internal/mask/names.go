package mask

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"tuxa.ge/finance/internal/textutil"
)

// companyMarkers mean a counterparty is a business, whose name is kept.
var companyMarkers = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:LTD|LLC|JSC|INC|PLC|GMBH|CORP|BANK|SHPS|შპს|სს|ბანკი|სამინისტრო|სააგენტო|MINISTRY|AGENCY|TREASURY|ხაზინა|UNIVERSITY|უნივერსიტეტი)(?:[^\p{L}]|$)|შ\.პ\.ს|ს\.ს\.|\.COM\b`)

// Names replaces people's names with stable pseudonyms (PERSON-1, PERSON-2, …)
// and the owner's own names with ME, so samples keep their structure (the
// same person is the same pseudonym everywhere) without identifying anyone.
type Names struct {
	pseudo map[string]string // upper-cased name -> pseudonym
	next   int
	re     *regexp.Regexp // all known names, longest first
	dirty  bool

	Replaced int // occurrences replaced so far
}

func NewNames() *Names { return &Names{pseudo: map[string]string{}} }

// AddOwner registers one of the owner's names (replaced by "ME").
func (n *Names) AddOwner(name string) { n.add(name, "ME") }

// AddPerson registers a person's name and returns its pseudonym.
func (n *Names) AddPerson(name string) string {
	k := key(name)
	if k == "" {
		return name
	}
	if p, ok := n.pseudo[k]; ok {
		return p
	}
	n.next++
	p := fmt.Sprintf("PERSON-%d", n.next)
	n.add(name, p)
	return p
}

func (n *Names) add(name, pseudo string) {
	k := key(name)
	if len([]rune(k)) < 3 {
		return
	}
	n.pseudo[k] = pseudo
	// "GIORGI BERIDZE" also appears as "BERIDZE GIORGI" on some statements.
	if parts := strings.Fields(k); len(parts) == 2 {
		rev := parts[1] + " " + parts[0]
		if _, ok := n.pseudo[rev]; !ok {
			n.pseudo[rev] = pseudo
		}
	}
	n.dirty = true
}

// IsCompany reports whether a counterparty looks like a business.
func IsCompany(name string) bool { return companyMarkers.MatchString(name) }

// Counterparty masks a counterparty cell: businesses stay, people become pseudonyms.
func (n *Names) Counterparty(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || IsCompany(name) {
		return name
	}
	if !hasLetters(name) {
		return name
	}
	n.Replaced++
	return n.AddPerson(name)
}

// Replace substitutes every registered name inside free text.
func (n *Names) Replace(s string) string {
	if len(n.pseudo) == 0 {
		return s
	}
	if n.dirty {
		keys := make([]string, 0, len(n.pseudo))
		for k := range n.pseudo {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
		parts := make([]string, len(keys))
		for i, k := range keys {
			// Allow any whitespace between name parts.
			parts[i] = strings.ReplaceAll(regexp.QuoteMeta(k), " ", `\s+`)
		}
		// Go's \b only knows ASCII letters, so spell out boundaries for Georgian.
		n.re = regexp.MustCompile(`(?i)(^|[^\p{L}\p{N}])(` + strings.Join(parts, "|") + `)([^\p{L}\p{N}]|$)`)
		n.dirty = false
	}
	var b strings.Builder
	last := 0
	for _, m := range n.re.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:m[4]])
		b.WriteString(n.pseudo[key(s[m[4]:m[5]])])
		n.Replaced++
		last = m[5]
	}
	b.WriteString(s[last:])
	return b.String()
}

// personLabelRe finds people named inside description text, e.g. BoG's
// "ჩარიცხვა - …; გადმომრიცხავი: <name>; ანგარიში: …".
var personLabelRe = regexp.MustCompile(`(?i)(?:გადმომრიცხავი|გამგზავნი|მიმღები|ბენეფიციარი|გადამხდელი|მომგზავნი|ვისგან|ვის|ანგარიშის მფლობელი|sender|receiver|recipient|beneficiary|payer|remitter|account holder|from)(?:'s)?(?: name)?\s*[:\-]\s*([^;|\n,]+)`)

// BoG SMS: "<surname> <name> გირიცხავს თანხას" ("… is sending you money").
var sendingYouRe = regexp.MustCompile(`(\p{L}+\s+\p{L}+)\s+გირიცხავს`)

// soleTraderRe finds individual entrepreneurs, whose business name is a
// person's name: "p/e ana beridze", "ი/მ ნინო ბერიძე".
var soleTraderRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(?:p/e|i/e|ი/მ|ი\.მ\.?)\s+(\p{L}+(?:[ \-]\p{L}+)?)`)

// LearnLabelled registers every person named after a sender/recipient label
// in s, and sole traders trading under their own name.
func (n *Names) LearnLabelled(s string) {
	for _, m := range personLabelRe.FindAllStringSubmatch(s, -1) {
		if v := strings.TrimSpace(m[1]); v != "" && !IsCompany(v) && hasLetters(v) {
			n.AddPerson(v)
		}
	}
	for _, m := range sendingYouRe.FindAllStringSubmatch(s, -1) {
		n.AddPerson(strings.TrimSpace(m[1]))
	}
	for _, m := range soleTraderRe.FindAllStringSubmatch(s, -1) {
		if v := strings.TrimSpace(m[1]); len([]rune(v)) >= 3 {
			n.AddPerson(v)
		}
	}
}

// Leaks reports whether s still contains any registered real name (a check
// on already-masked output).
func (n *Names) Leaks(s string) bool {
	if len(n.pseudo) == 0 {
		return false
	}
	before := n.Replaced
	out := n.Replace(s)
	n.Replaced = before
	return out != s
}

// HasRawIBAN reports whether s contains an unmasked Georgian IBAN.
func HasRawIBAN(s string) bool { return ibanRe.MatchString(s) }

func key(name string) string { return textutil.Fold(strings.Join(strings.Fields(name), " ")) }

func hasLetters(s string) bool {
	for _, r := range s {
		if r > 127 || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') {
			return true
		}
	}
	return false
}
