package web

import (
	"fmt"
	"html/template"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// bankCard is one account number with its currency accounts, drawn as a
// card in a colour the owner picks.
type bankCard struct {
	ID       int64 // its first account: the colour form and the element id
	Bank     string
	Name     string // given in Settings, if any
	Number   string // "7720"
	Color    string
	Style    template.CSS
	Lines    []cardLine
	GEL      int64
	Multi    bool // more than GEL: show the total in GEL
	Swatches []swatch
	Back     string // the page to return to after a colour change
	Detailed bool   // the Net worth page also says where each balance came from
}

type cardLine struct {
	AccountID int64
	Currency  string
	Known     bool
	Balance   int64
	GEL       int64
	HasRate   bool
	AnchorAt  string
	Source    string
	After     int
}

type swatch struct {
	Hex, Name string
	Style     template.CSS
	On        bool
}

// cardColors are the preset card colours: flat, no gradients.
var cardColors = []struct{ Hex, Name string }{
	{"#f26722", "Orange"}, {"#0086c9", "Sky"}, {"#0a84ff", "Blue"}, {"#5e5ce6", "Indigo"}, {"#bf5af2", "Purple"},
	{"#ff375f", "Pink"}, {"#ff453a", "Red"}, {"#30d158", "Green"}, {"#00a99d", "Teal"}, {"#c9a227", "Gold"},
	{"#8e8e93", "Silver"}, {"#3a3a3c", "Graphite"}, {"#f2f2f7", "White"}, {"#1c1c1e", "Black"},
}

var bankNames = map[string]string{"TBC": "TBC Bank", "BOG": "Bank of Georgia", "CASH": "Cash"}

// bankColor is a bank's card colour until the owner picks one.
func bankColor(bank string) string {
	switch bank {
	case "TBC":
		return "#0086c9"
	case "BOG":
		return "#f26722"
	}
	return "#3a3a3c"
}

// bankCards groups the summary's accounts by bank and account number.
// detailed also lists currencies without a known balance.
func bankCards(s networth.Summary, back string, detailed bool) []bankCard {
	var cards []*bankCard
	byKey := map[string]*bankCard{}
	card := func(a store.Account) *bankCard {
		key := a.Bank + "|" + a.IBANMasked
		c := byKey[key]
		if c == nil {
			name := bankNames[a.Bank]
			if name == "" {
				name = a.Bank
			}
			c = &bankCard{ID: a.ID, Bank: name, Number: a.Number(), Color: bankColor(a.Bank), Back: back, Detailed: detailed}
			byKey[key] = c
			cards = append(cards, c)
		}
		if a.Color != "" {
			c.Color = a.Color
		}
		if c.Name == "" {
			c.Name = a.Name
		}
		return c
	}
	for _, ab := range s.Accounts {
		c := card(ab.Account)
		c.Lines = append(c.Lines, cardLine{AccountID: ab.ID, Currency: ab.Currency, Known: true, Balance: ab.Balance, GEL: ab.GEL, HasRate: ab.HasRate,
			AnchorAt: ab.AnchorAt, Source: ab.SourceLabel(), After: ab.After})
		c.GEL += ab.GEL
	}
	if detailed {
		for _, a := range s.Unknown {
			c := card(a)
			c.Lines = append(c.Lines, cardLine{AccountID: a.ID, Currency: a.Currency})
		}
	}
	out := make([]bankCard, 0, len(cards))
	for _, c := range cards {
		// GEL first, then the others as they came (by currency code). Empty
		// currencies are left off, unless the whole card is empty: then it
		// keeps its first line.
		lines := make([]cardLine, 0, len(c.Lines))
		for _, gel := range []bool{true, false} {
			for _, l := range c.Lines {
				if (l.Currency == "GEL") == gel && !(l.Known && l.Balance == 0) {
					lines = append(lines, l)
					c.Multi = c.Multi || (!gel && l.Known)
				}
			}
		}
		if len(lines) == 0 && len(c.Lines) > 0 {
			lines = append(lines, c.Lines[0])
			for _, l := range c.Lines {
				if l.Currency == "GEL" {
					lines[0] = l
				}
			}
		}
		c.Lines = lines
		c.Style = template.CSS(fmt.Sprintf("--bc:%s;--bc-ink:%s", c.Color, inkFor(c.Color)))
		for _, sw := range cardColors {
			c.Swatches = append(c.Swatches, swatch{Hex: sw.Hex, Name: sw.Name, On: strings.EqualFold(sw.Hex, c.Color),
				Style: template.CSS("--sw:" + sw.Hex)})
		}
		out = append(out, *c)
	}
	return out
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// inkFor is the text colour for a card colour: black on light ones.
func inkFor(hex string) string {
	if !hexColor.MatchString(hex) {
		return "#fff"
	}
	var lum float64
	for i, w := range []float64{0.2126, 0.7152, 0.0722} {
		v, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			c /= 12.92
		} else {
			c = math.Pow((c+0.055)/1.055, 2.4)
		}
		lum += w * c
	}
	if lum > 0.4 {
		return "#000"
	}
	return "#fff"
}

// accountColor saves a card colour for every account with the same number.
func (s *Server) accountColor(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	color := r.FormValue("color")
	switch {
	case color == "default":
		color = ""
	case color == "" || color == "custom":
		color = r.FormValue("custom")
		fallthrough
	default:
		if !hexColor.MatchString(color) {
			http.Error(w, "not a colour", http.StatusBadRequest)
			return
		}
		color = strings.ToLower(color)
	}
	if err := store.SetAccountColor(r.Context(), s.DB, id, color); err != nil {
		s.fail(w, err)
		return
	}
	back := r.FormValue("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
