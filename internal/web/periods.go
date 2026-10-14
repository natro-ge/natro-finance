package web

import (
	"context"
	"fmt"
	"html/template"
	"net/url"
	"sort"
	"time"

	"tuxa.ge/finance/internal/store"
)

// Each chart has its own date range, kept in the address under its own key:
// a preset ("3m"), a month ("2026-07"), or "custom" with <key>_from and
// <key>_to (inclusive days). Changing one reloads only that chart's card.

// period is a resolved range: [From, To) in whole Tbilisi days.
type period struct {
	Key      string
	Value    string
	From, To time.Time
	Label    string
}

func (p period) FromDay() string { return p.From.Format(store.DateLayout) }
func (p period) ToDay() string   { return p.To.AddDate(0, 0, -1).Format(store.DateLayout) }
func (p period) Custom() bool    { return p.Value == "custom" }
func (p period) Days() int       { return int(p.To.Sub(p.From).Hours()/24 + 0.5) }

// Query is the range as Transactions and detail-panel parameters.
func (p period) Query() template.URL { return template.URL("from=" + p.FromDay() + "&to=" + p.ToDay()) }

// As carries the range to another page that reads it under key.
func (p period) As(key string) template.URL {
	v := url.Values{key: {p.Value}}
	if p.Custom() {
		v.Set(key+"_from", p.FromDay())
		v.Set(key+"_to", p.ToDay())
	}
	return template.URL(v.Encode())
}

type preset struct{ Value, Label string }

var presets = []preset{
	{"7d", "Last 7 days"}, {"30d", "Last 30 days"}, {"this-month", "This month"}, {"last-month", "Last month"},
	{"3m", "Last 3 months"}, {"6m", "Last 6 months"}, {"12m", "Last 12 months"}, {"24m", "Last 24 months"},
	{"ytd", "This year"}, {"last-year", "Last year"}, {"all", "All time"},
}

// ranges resolves the periods of one request.
type ranges struct {
	q     url.Values
	path  string
	today time.Time // start of today
	first time.Time // start of the ledger's first day (today if empty)
}

func (s *Server) ranges(ctx context.Context, u *url.URL) (ranges, error) {
	now := s.Now().In(store.Tbilisi)
	rg := ranges{q: u.Query(), path: u.Path, today: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)}
	first, err := store.FirstTransaction(ctx, s.DB)
	if err != nil {
		return rg, err
	}
	rg.first = first
	if first.IsZero() || first.After(rg.today) {
		rg.first = rg.today
	}
	return rg, nil
}

// get reads the period under key, falling back to def. Monthly charts take
// "Last N months" as N calendar months including this one; other charts
// count back N months from today.
func (rg ranges) get(key, def string, monthly bool) period {
	if p, ok := rg.resolve(key, rg.q.Get(key), monthly); ok {
		return p
	}
	p, _ := rg.resolve(key, def, monthly)
	return p
}

func (rg ranges) resolve(key, v string, monthly bool) (period, bool) {
	today, end := rg.today, rg.today.AddDate(0, 0, 1)
	month := store.MonthStart(today)
	p := period{Key: key, Value: v, To: end}
	months := func(n int) time.Time {
		if monthly {
			return month.AddDate(0, -(n - 1), 0)
		}
		return today.AddDate(0, -n, 1)
	}
	switch v {
	case "7d":
		p.From = today.AddDate(0, 0, -6)
	case "30d":
		p.From = today.AddDate(0, 0, -29)
	case "this-month":
		p.From = month
	case "last-month":
		p.From, p.To = month.AddDate(0, -1, 0), month
	case "3m":
		p.From = months(3)
	case "6m":
		p.From = months(6)
	case "12m":
		p.From = months(12)
	case "24m":
		p.From = months(24)
	case "ytd":
		p.From = time.Date(today.Year(), 1, 1, 0, 0, 0, 0, store.Tbilisi)
	case "last-year":
		p.From = time.Date(today.Year()-1, 1, 1, 0, 0, 0, 0, store.Tbilisi)
		p.To = p.From.AddDate(1, 0, 0)
	case "all":
		p.From = rg.first
		if monthly {
			p.From = store.MonthStart(rg.first)
		}
	case "custom":
		from, err1 := time.ParseInLocation(store.DateLayout, rg.q.Get(key+"_from"), store.Tbilisi)
		to, err2 := time.ParseInLocation(store.DateLayout, rg.q.Get(key+"_to"), store.Tbilisi)
		if err1 != nil && err2 != nil {
			return p, false
		}
		if err1 != nil {
			from = rg.first
		}
		if err2 != nil {
			to = today
		}
		if to.Before(from) {
			from, to = to, from
		}
		p.From, p.To = from, to.AddDate(0, 0, 1)
		p.Label = spanLabel(p.From, p.To)
		return p, true
	default:
		m, err := time.ParseInLocation("2006-01", v, store.Tbilisi)
		if err != nil || len(v) != 7 {
			return p, false
		}
		p.From, p.To, p.Label = m, m.AddDate(0, 1, 0), m.Format("January 2006")
		return p, true
	}
	for _, pr := range presets {
		if pr.Value == v {
			p.Label = pr.Label
		}
	}
	return p, true
}

// spanLabel names [from, to): "3 Jul – 14 Oct 2026", "14 Oct 2026".
func spanLabel(from, to time.Time) string {
	last := to.AddDate(0, 0, -1)
	switch {
	case !last.After(from):
		return from.Format("2 Jan 2006")
	case from.Day() == 1 && to.Day() == 1 && to.Equal(from.AddDate(0, 1, 0)):
		return from.Format("January 2006")
	case from.Year() == last.Year():
		return from.Format("2 Jan") + " – " + last.Format("2 Jan 2006")
	}
	return from.Format("2 Jan 2006") + " – " + last.Format("2 Jan 2006")
}

// rangeCtl is what the "range" template draws: a period picker that reloads
// one element (Target) and keeps the rest of the address.
type rangeCtl struct {
	P       period
	Action  string
	Target  string
	Options []rangeOpt
	Keep    []keyVal
}

type rangeOpt struct {
	Value, Label       string
	Selected, Disabled bool
}

type keyVal struct{ K, V string }

// ctl builds the picker for p, swapping the element with id target.
func (rg ranges) ctl(p period, target string) rangeCtl {
	c := rangeCtl{P: p, Action: rg.path, Target: target, Keep: keep(rg.q, p.Key, p.Key+"_from", p.Key+"_to")}
	for _, pr := range presets {
		c.Options = append(c.Options, rangeOpt{Value: pr.Value, Label: pr.Label, Selected: pr.Value == p.Value})
	}
	c.Options = append(c.Options, rangeOpt{Value: "custom", Label: "Custom range…", Selected: p.Custom()},
		rangeOpt{Value: "", Label: "Months", Disabled: true})
	first := store.MonthStart(rg.first)
	for m, n := store.MonthStart(rg.today), 0; !m.Before(first) && n < 36; m, n = m.AddDate(0, -1, 0), n+1 {
		v := m.Format("2006-01")
		c.Options = append(c.Options, rangeOpt{Value: v, Label: m.Format("January 2006"), Selected: v == p.Value})
	}
	return c
}

// keep lists the address's parameters other than drop (and the one-off
// flash), for hidden inputs that carry them through a form.
func keep(q url.Values, drop ...string) []keyVal {
	skip := map[string]bool{"flash": true}
	for _, d := range drop {
		skip[d] = true
	}
	var out []keyVal
	for k, vs := range q {
		if skip[k] {
			continue
		}
		for _, v := range vs {
			if v != "" {
				out = append(out, keyVal{k, v})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].K < out[j].K })
	return out
}

// previous is the stretch of equal length just before p, and how to name it:
// whole months compare with as many months before, other ranges with as many
// days before.
func previous(p period) (from, to time.Time, label string) {
	if p.From.Day() == 1 {
		n := 0
		for m := p.From; m.Before(p.To); m = m.AddDate(0, 1, 0) {
			n++
		}
		label = "the month before"
		if n > 1 {
			label = fmt.Sprintf("the %d months before", n)
		}
		return p.From.AddDate(0, -n, 0), p.From, label
	}
	d := p.Days()
	return p.From.AddDate(0, 0, -d), p.From, fmt.Sprintf("the %d days before", d)
}
