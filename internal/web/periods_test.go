package web

import (
	"net/url"
	"testing"
	"time"

	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

func TestBankCardLines(t *testing.T) {
	acc := func(id int64, iban, ccy string, bal int64) networth.AccountBalance {
		return networth.AccountBalance{Account: store.Account{ID: id, Bank: "BOG", IBANMasked: iban, Currency: ccy}, Balance: bal, GEL: bal}
	}
	s := networth.Summary{Accounts: []networth.AccountBalance{
		acc(1, "GE••7720", "EUR", 0), acc(2, "GE••7720", "GBP", 7636), acc(3, "GE••7720", "GEL", 0), acc(4, "GE••7720", "USD", 0),
		acc(5, "GE••8888", "EUR", 0), acc(6, "GE••8888", "GEL", 0),
	}}
	cards := bankCards(s, "/", false)
	if len(cards) != 2 {
		t.Fatalf("%d cards", len(cards))
	}
	// Zero balances are left off; a non-GEL one left shows the GEL total.
	if l := cards[0].Lines; len(l) != 1 || l[0].Currency != "GBP" || !cards[0].Multi {
		t.Errorf("card 1 lines = %+v, multi %v", l, cards[0].Multi)
	}
	// An all-zero card keeps its GEL line.
	if l := cards[1].Lines; len(l) != 1 || l[0].Currency != "GEL" || cards[1].Multi {
		t.Errorf("card 2 lines = %+v, multi %v", l, cards[1].Multi)
	}
}

func day(s string) time.Time {
	t, err := time.ParseInLocation(store.DateLayout, s, store.Tbilisi)
	if err != nil {
		panic(err)
	}
	return t
}

func TestPeriods(t *testing.T) {
	q, _ := url.ParseQuery("a=3m&b=custom&b_from=2026-09-20&b_to=2026-08-05&c=2026-08&d=bogus&e=custom&e_to=2026-09-10")
	rg := ranges{q: q, path: "/trends", today: day("2026-09-29"), first: day("2025-11-17")}
	cases := []struct {
		key, def string
		monthly  bool
		from, to string // to is exclusive
		label    string
	}{
		{"a", "", true, "2026-07-01", "2026-09-30", "Last 3 months"},
		{"a", "", false, "2026-06-30", "2026-09-30", "Last 3 months"},
		{"b", "", false, "2026-08-05", "2026-09-21", "5 Aug – 20 Sep 2026"}, // swapped back into order
		{"c", "", false, "2026-08-01", "2026-09-01", "August 2026"},
		{"d", "this-month", false, "2026-09-01", "2026-09-30", "This month"},
		{"e", "", false, "2025-11-17", "2026-09-11", "17 Nov 2025 – 10 Sep 2026"}, // no start: the ledger's first day
		{"x", "all", true, "2025-11-01", "2026-09-30", "All time"},
		{"x", "last-year", false, "2025-01-01", "2026-01-01", "Last year"},
		{"x", "last-month", false, "2026-08-01", "2026-09-01", "Last month"},
	}
	for _, c := range cases {
		p := rg.get(c.key, c.def, c.monthly)
		if p.FromDay() != c.from || p.To.Format(store.DateLayout) != c.to || p.Label != c.label {
			t.Errorf("%s (monthly %v): %s – %s %q, want %s – %s %q", c.key, c.monthly, p.FromDay(), p.To.Format(store.DateLayout), p.Label, c.from, c.to, c.label)
		}
	}

	// The picker keeps the other parameters and offers the ledger's months.
	ctl := rg.ctl(rg.get("a", "", true), "t-x")
	for _, kv := range ctl.Keep {
		if kv.K == "a" {
			t.Errorf("picker keeps its own key")
		}
	}
	if last := ctl.Options[len(ctl.Options)-1]; last.Value != "2025-11" {
		t.Errorf("oldest month offered = %s", last.Value)
	}
	if p := rg.get("b", "", false); string(p.As("range")) != "range=custom&range_from=2026-08-05&range_to=2026-09-20" {
		t.Errorf("As = %s", p.As("range"))
	}
}

func TestPrevious(t *testing.T) {
	from, to, label := previous(period{From: day("2026-07-01"), To: day("2026-10-01")})
	if from != day("2026-04-01") || to != day("2026-07-01") || label != "the 3 months before" {
		t.Errorf("months: %v %v %q", from, to, label)
	}
	from, _, label = previous(period{From: day("2026-09-01"), To: day("2026-09-15")}) // this month so far
	if from != day("2026-08-01") || label != "the month before" {
		t.Errorf("month to date: %v %q", from, label)
	}
	from, to, label = previous(period{From: day("2026-09-10"), To: day("2026-09-20")})
	if from != day("2026-08-31") || to != day("2026-09-10") || label != "the 10 days before" {
		t.Errorf("days: %v %v %q", from, to, label)
	}
}

func TestBuckets(t *testing.T) {
	// Weeks start on Monday and are clipped to the range.
	bs := buckets(day("2026-09-02"), day("2026-09-20"), "week") // a Wednesday to a Sunday (exclusive)
	if len(bs) != 3 || bs[0].From != day("2026-09-02") || bs[0].To != day("2026-09-07") || bs[2].To != day("2026-09-20") {
		t.Fatalf("weeks = %v", bs)
	}
	daily := map[string]int64{"2026-09-03": 500, "2026-09-08": 250, "2026-09-19": 100}
	c, total := spendChart(daily, day("2026-09-02"), day("2026-09-20"), "week", "kind=spending")
	if total != 850 || len(c.Values) != 3 || c.Values[0] != 5 || c.Ranges[2] != [2]string{"2026-09-14", "2026-09-19"} {
		t.Errorf("chart = %+v, total %d", c, total)
	}
	if ms := buckets(day("2026-07-15"), day("2026-09-30"), "month"); len(ms) != 3 || ms[0].From != day("2026-07-15") {
		t.Errorf("months = %v", ms)
	}
}

func TestInk(t *testing.T) {
	for hex, want := range map[string]string{"#f2f2f7": "#000", "#1c1c1e": "#fff", "#0086c9": "#fff", "#30d158": "#000", "bad": "#fff"} {
		if got := inkFor(hex); got != want {
			t.Errorf("inkFor(%s) = %s", hex, got)
		}
	}
}
