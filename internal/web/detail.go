package web

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/store"
)

// barChart is a single-series bar chart whose bars open the detail panel.
type barChart struct {
	Labels []string    `json:"labels"`
	Titles []string    `json:"titles"` // tooltip heading per bar
	Values []float64   `json:"values"`
	Ranges [][2]string `json:"ranges"` // first and last day behind each bar
	Query  string      `json:"query"`  // detail filters shared by every bar
	Avg    float64     `json:"avg"`    // per bar; drawn as a line when > 0
	Unit   string      `json:"unit"`   // "day", "week", "month"
}

// bucket is one bar: [From, To).
type bucket struct {
	From, To time.Time
}

// dayOrWeek picks daily bars, or weekly ones past about a year.
func dayOrWeek(days int) string {
	if days > 370 {
		return "week"
	}
	return "day"
}

// buckets splits [from, to) into days, weeks (from Monday) or calendar
// months; the first and last are clipped to the range.
func buckets(from, to time.Time, unit string) []bucket {
	var out []bucket
	start := from
	switch unit {
	case "week":
		start = from.AddDate(0, 0, -((int(from.Weekday()) + 6) % 7))
	case "month":
		start = store.MonthStart(from)
	}
	for b := start; b.Before(to); {
		var next time.Time
		switch unit {
		case "week":
			next = b.AddDate(0, 0, 7)
		case "month":
			next = b.AddDate(0, 1, 0)
		default:
			next = b.AddDate(0, 0, 1)
		}
		out = append(out, bucket{maxTime(b, from), minTime(next, to)})
		b = next
	}
	return out
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// spendChart sums daily spending into bars of unit over [from, to).
func spendChart(daily map[string]int64, from, to time.Time, unit, query string) (barChart, int64) {
	c := barChart{Unit: unit, Query: query}
	var total int64
	for _, b := range buckets(from, to, unit) {
		var v int64
		for d := b.From; d.Before(b.To); d = d.AddDate(0, 0, 1) {
			v += daily[d.Format(store.DateLayout)]
		}
		total += v
		last := b.To.AddDate(0, 0, -1)
		switch unit {
		case "month":
			c.Labels = append(c.Labels, b.From.Format("Jan ’06"))
			c.Titles = append(c.Titles, spanLabel(b.From, b.To))
		case "week":
			c.Labels = append(c.Labels, b.From.Format("2 Jan"))
			c.Titles = append(c.Titles, spanLabel(b.From, b.To))
		default:
			c.Labels = append(c.Labels, b.From.Format("2 Jan"))
			c.Titles = append(c.Titles, b.From.Format("Monday, 2 January 2006"))
		}
		c.Values = append(c.Values, float64(v)/100)
		c.Ranges = append(c.Ranges, [2]string{b.From.Format(store.DateLayout), last.Format(store.DateLayout)})
	}
	if n := len(c.Values); n > 0 {
		c.Avg = float64(total) / 100 / float64(n)
	}
	return c, total
}

// ---------- Detail panel ----------

type detailData struct {
	Title  string
	Kind   string
	Rows   []store.TxView
	Count  int
	Sum    int64 // signed GEL
	TxLink template.URL
}

// More is how many matching transactions the panel leaves out.
func (d detailData) More() int { return d.Count - len(d.Rows) }

const detailRows = 60

// detail renders the panel a chart click opens: the transactions behind a
// bar, slice or day.
func (s *Server) detail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	f := parseFilter(q)
	f.Limit = detailRows
	rows, total, err := store.ListTransactions(ctx, s.DB, f)
	if err != nil {
		s.fail(w, err)
		return
	}
	_, sum, err := store.TxSum(ctx, s.DB, f)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := detailData{Title: s.detailTitle(ctx, f), Kind: f.Kind, Rows: rows, Count: total, Sum: sum}
	link := url.Values{}
	for _, k := range []string{"from", "to", "category", "cats", "tag", "merchant", "kind", "account", "card", "internal"} {
		if v := q.Get(k); v != "" {
			link.Set(k, v)
		}
	}
	d.TxLink = template.URL("/transactions?" + link.Encode())
	s.renderPartial(w, "detail", d)
}

// detailTitle names what a detail panel shows: "Groceries · September 2026".
func (s *Server) detailTitle(ctx context.Context, f store.TxFilter) string {
	var parts []string
	switch {
	case f.MerchantID > 0:
		if m, err := store.GetMerchant(ctx, s.DB, f.MerchantID); err == nil {
			parts = append(parts, m.Name)
		}
	case f.CategoryID < 0:
		parts = append(parts, "Uncategorized")
	case f.CategoryID > 0:
		var name string
		if s.DB.QueryRowContext(ctx, `SELECT name FROM categories WHERE id = ?`, f.CategoryID).Scan(&name) == nil {
			parts = append(parts, name)
		}
	case len(f.CategoryIDs) > 0:
		parts = append(parts, "Other categories")
	}
	if f.TagID > 0 {
		if t, err := store.GetTag(ctx, s.DB, f.TagID); err == nil {
			parts = append(parts, t.Name)
		}
	}
	if len(parts) == 0 {
		switch f.Kind {
		case "spending":
			parts = append(parts, "Spending")
		case "income":
			parts = append(parts, "Income")
		default:
			parts = append(parts, "Transactions")
		}
	}
	from, err1 := time.ParseInLocation(store.DateLayout, f.From, store.Tbilisi)
	to, err2 := time.ParseInLocation(store.DateLayout, f.To, store.Tbilisi)
	switch {
	case err1 == nil && err2 == nil && from.Equal(to):
		parts = append(parts, from.Format("Monday, 2 January 2006"))
	case err1 == nil && err2 == nil:
		parts = append(parts, spanLabel(from, to.AddDate(0, 0, 1)))
	case err1 == nil:
		parts = append(parts, "since "+from.Format("2 Jan 2006"))
	}
	return strings.Join(parts, " · ")
}

// parseIDs reads "1,2,3".
func parseIDs(s string) []int64 {
	var out []int64
	for _, p := range strings.Split(s, ",") {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

// joinIDs writes "1,2,3".
func joinIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return strings.Join(parts, ",")
}
