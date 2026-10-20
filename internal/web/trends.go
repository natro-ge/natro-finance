package web

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/store"
)

// ---------- Trends ----------

type trendsData struct {
	View       string // "" (spending), "merchants", "yoy"
	CategoryID int64
	Category   string
	Categories []store.Category
	TagID      int64
	Tag        string
	Tags       []store.Tag
	Keep       []keyVal     // the address without the category and tag, for their pickers
	Filter     template.URL // "category=…&tag=…" for links to the other views, or ""
	Scope      store.Scope

	// Spending over the summary's own range.
	SumCtl    rangeCtl
	Sum       store.Totals
	PerDay    int64
	Spent     breakdown             // by category, when no category is picked
	PrevLabel string                // what the categories compare with
	InCat     []store.MerchantTotal // by merchant, within the picked category
	CatQuery  template.URL          // "&category=…&tag=…" for detail links, or ""

	// Spending day by day (week by week past a year).
	DailyCtl   rangeCtl
	Daily      barChart
	DailyTotal int64
	Peak       peak
	QuietDays  int

	// Spending by category, month by month.
	MonthlyCtl rangeCtl
	Series     store.MonthlySeries
	Chart      chartData
	MonthTotal []int64

	// Top merchants.
	TopCtl    rangeCtl
	Merchants []store.MerchantTotal
	TopMax    int64

	// View "yoy": this year against last year.
	YoY      store.YoY
	YoYChart yoyChart

	// View "merchants": every merchant, searchable.
	ListCtl  rangeCtl
	List     []store.MerchantRow
	ListMax  int64
	ListFull bool
	Search   string
	ListKeep []keyVal
}

// peak is the biggest bar of the daily chart.
type peak struct {
	Label  string
	Amount int64
}

type yoyChart struct {
	Labels []string    `json:"labels"`
	This   []float64   `json:"this"`
	Last   []*float64  `json:"last"` // null where last year isn't covered
	Names  [2]string   `json:"names"`
	RThis  [][2]string `json:"rangesThis"`
	RLast  [][2]string `json:"rangesLast"`
	Query  string      `json:"query"`
}

type chartData struct {
	Labels []string      `json:"labels"`
	Sets   []chartSeries `json:"series"`
	Ranges [][2]string   `json:"ranges"`
	Query  string        `json:"query"`
}

type chartSeries struct {
	Label  string    `json:"label"`
	Color  string    `json:"color"` // the category's colour; "" = neutral ("Other", uncategorized)
	Values []float64 `json:"values"`
	Query  string    `json:"query"`
}

const (
	maxSeries     = 7 // the rest fold into "Other"
	topMerchants  = 15
	merchantLimit = 300
)

func (s *Server) trends(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	catID, _ := strconv.ParseInt(q.Get("category"), 10, 64)
	tagID, _ := strconv.ParseInt(q.Get("tag"), 10, 64)
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	tags, err := store.TagNames(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := trendsData{View: q.Get("view"), Categories: cats, Tags: tags, Keep: keep(q, "category", "tag")}
	for _, c := range cats {
		if c.ID == catID {
			d.CategoryID, d.Category = c.ID, c.Name
		}
	}
	for _, t := range tags {
		if t.ID == tagID {
			d.TagID, d.Tag = t.ID, t.Name
		}
	}
	d.Scope = store.Scope{CategoryID: d.CategoryID, TagID: d.TagID}
	if f := scopeQuery(d.Scope); f != "" {
		d.Filter, d.CatQuery = template.URL(f), template.URL("&"+f)
	}
	rg, err := s.ranges(ctx, r.URL)
	if err != nil {
		s.fail(w, err)
		return
	}
	switch d.View {
	case "yoy":
		err = s.trendsYoY(ctx, &d)
	case "merchants":
		err = s.trendsMerchants(ctx, rg, &d)
	default:
		d.View = ""
		err = s.trendsSpending(ctx, rg, &d)
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "trends", page{Title: "Trends", Active: "trends", D: d})
}

// scopeQuery is a scope as Trends and detail-panel parameters:
// "category=3&tag=5".
func scopeQuery(sc store.Scope) string {
	var parts []string
	if sc.CategoryID > 0 {
		parts = append(parts, "category="+store.Itoa(sc.CategoryID))
	}
	if sc.TagID > 0 {
		parts = append(parts, "tag="+store.Itoa(sc.TagID))
	}
	return strings.Join(parts, "&")
}

// tagQuery is "&tag=5" for a scope with a tag, else "": detail filters per
// category keep it.
func tagQuery(sc store.Scope) string {
	if sc.TagID > 0 {
		return "&tag=" + store.Itoa(sc.TagID)
	}
	return ""
}

func (s *Server) trendsSpending(ctx context.Context, rg ranges, d *trendsData) error {
	sc := d.Scope
	var err error

	// Summary.
	sum := rg.get("period", "this-month", false)
	d.SumCtl = rg.ctl(sum, "t-sum")
	if d.Sum, err = store.PeriodTotalsIn(ctx, s.DB, sum.From, sum.To, sc); err != nil {
		return err
	}
	if days := sum.Days(); days > 0 {
		d.PerDay = d.Sum.Spending / int64(days)
	}
	if sc.CategoryID > 0 {
		if d.InCat, err = store.TopMerchants(ctx, s.DB, sum.From, sum.To, sc, 10); err != nil {
			return err
		}
	} else if d.Spent, d.PrevLabel, err = s.spendBreakdown(ctx, sum, sc); err != nil {
		return err
	}

	// Day by day.
	daily := rg.get("daily", "3m", false)
	d.DailyCtl = rg.ctl(daily, "t-daily")
	days, err := store.DailySpending(ctx, s.DB, daily.From, daily.To, sc)
	if err != nil {
		return err
	}
	unit := dayOrWeek(daily.Days())
	d.Daily, d.DailyTotal = spendChart(days, daily.From, daily.To, unit, "kind=spending"+string(d.CatQuery))
	for i, v := range d.Daily.Values {
		if amt := int64(v*100 + 0.5); amt > d.Peak.Amount {
			d.Peak = peak{d.Daily.Titles[i], amt}
		}
	}
	for day := daily.From; day.Before(daily.To); day = day.AddDate(0, 0, 1) {
		if days[day.Format(store.DateLayout)] <= 0 {
			d.QuietDays++
		}
	}

	// Month by month, by category. The old "months" parameter still works.
	mdef := "12m"
	if m := rg.q.Get("months"); m == "6" || m == "24" {
		mdef = m + "m"
	}
	monthly := rg.get("monthly", mdef, true)
	d.MonthlyCtl = rg.ctl(monthly, "t-monthly")
	if err := s.monthlyChart(ctx, monthly, d); err != nil {
		return err
	}

	// Top merchants.
	top := rg.get("top", "12m", false)
	d.TopCtl = rg.ctl(top, "t-top")
	if d.Merchants, err = store.TopMerchants(ctx, s.DB, top.From, top.To, sc, topMerchants); err != nil {
		return err
	}
	if len(d.Merchants) > 0 {
		d.TopMax = d.Merchants[0].Amount
	}
	return nil
}

// monthlyChart fills the stacked month-by-category chart for p.
func (s *Server) monthlyChart(ctx context.Context, p period, d *trendsData) error {
	ms, err := store.MonthlyRange(ctx, s.DB, p.From, p.To, d.Scope)
	if err != nil {
		return err
	}
	d.Series = ms
	d.Chart.Query = "kind=spending" + tagQuery(d.Scope)
	for _, m := range ms.Months {
		t, _ := time.ParseInLocation("2006-01", m, store.Tbilisi)
		d.Chart.Labels = append(d.Chart.Labels, t.Format("Jan ’06"))
		from, to := maxTime(t, p.From), minTime(t.AddDate(0, 1, 0), p.To)
		d.Chart.Ranges = append(d.Chart.Ranges, [2]string{from.Format(store.DateLayout), to.AddDate(0, 0, -1).Format(store.DateLayout)})
	}
	d.MonthTotal = make([]int64, len(ms.Months))
	var other []float64
	var otherIDs []int64
	var uncat *chartSeries
	shown := 0
	for _, sr := range ms.Series {
		for j, v := range sr.Values {
			d.MonthTotal[j] += v
		}
		vals := make([]float64, len(sr.Values))
		for j, v := range sr.Values {
			vals[j] = float64(v) / 100
		}
		if sr.CategoryID == 0 { // neutral, and kept out of the categorical slots
			uncat = &chartSeries{Label: sr.Name, Values: vals, Query: "category=none"}
			continue
		}
		if shown < maxSeries {
			shown++
			d.Chart.Sets = append(d.Chart.Sets, chartSeries{Label: sr.Name, Color: categoryColor(sr.Icon), Values: vals,
				Query: "category=" + store.Itoa(sr.CategoryID)})
			continue
		}
		if other == nil {
			other = make([]float64, len(vals))
		}
		for j := range vals {
			other[j] += vals[j]
		}
		otherIDs = append(otherIDs, sr.CategoryID)
	}
	if other != nil {
		d.Chart.Sets = append(d.Chart.Sets, chartSeries{Label: "Other", Values: other, Query: "cats=" + joinIDs(otherIDs)})
	}
	if uncat != nil {
		d.Chart.Sets = append(d.Chart.Sets, *uncat)
	}
	return nil
}

// trendsYoY is the Trends page's year-over-year view.
func (s *Server) trendsYoY(ctx context.Context, d *trendsData) error {
	now := s.Now().In(store.Tbilisi)
	var err error
	if d.YoY, err = store.YearOverYear(ctx, s.DB, now, d.Scope); err != nil {
		return err
	}
	c := &d.YoYChart
	c.Query = "kind=spending" + string(d.CatQuery)
	if len(d.YoY.Months) > 0 {
		first := d.YoY.Months[0].Month
		c.Names = [2]string{
			first.AddDate(-1, 0, 0).Format("Jan 2006") + " – " + now.AddDate(-1, 0, 0).Format("Jan 2006"),
			first.Format("Jan 2006") + " – " + now.Format("Jan 2006"),
		}
	}
	day := func(t time.Time) string { return t.Format(store.DateLayout) }
	for _, m := range d.YoY.Months {
		label := m.Month.Format("Jan")
		end := m.Month.AddDate(0, 1, -1)
		if m.ToDate {
			label += " (to date)"
			end = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
		}
		c.Labels = append(c.Labels, label)
		c.This = append(c.This, float64(m.This)/100)
		c.RThis = append(c.RThis, [2]string{day(m.Month), day(end)})
		c.RLast = append(c.RLast, [2]string{day(m.Month.AddDate(-1, 0, 0)), day(end.AddDate(-1, 0, 0))})
		if m.HasLast {
			v := float64(m.Last) / 100
			c.Last = append(c.Last, &v)
		} else {
			c.Last = append(c.Last, nil)
		}
	}
	return nil
}

// trendsMerchants lists every merchant with spending in the range.
func (s *Server) trendsMerchants(ctx context.Context, rg ranges, d *trendsData) error {
	p := rg.get("range", "all", false)
	d.ListCtl = rg.ctl(p, "m-list")
	d.Search = strings.TrimSpace(rg.q.Get("q"))
	d.ListKeep = keep(rg.q, "q")
	var err error
	if d.List, err = store.MerchantList(ctx, s.DB, p.From, p.To, d.Scope, d.Search, merchantLimit); err != nil {
		return err
	}
	d.ListFull = len(d.List) == merchantLimit
	if len(d.List) > 0 {
		d.ListMax = d.List[0].Amount
	}
	return nil
}

// ---------- Merchant page ----------

type merchantData struct {
	M      store.MerchantInfo
	P      period
	Ctl    rangeCtl
	Stats  store.MerchantStats
	Chart  barChart
	Rows   []txRowData
	Total  int
	TxLink template.URL
}

func (s *Server) merchantPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	m, err := store.GetMerchant(ctx, s.DB, id)
	if errors.Is(err, store.ErrNoMerchant) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	rg, err := s.ranges(ctx, r.URL)
	if err != nil {
		s.fail(w, err)
		return
	}
	p := rg.get("range", "all", true)
	d := merchantData{M: m, P: p, Ctl: rg.ctl(p, "merchant-body")}
	if d.Stats, err = store.GetMerchantStats(ctx, s.DB, id, p.From, p.To); err != nil {
		s.fail(w, err)
		return
	}
	days, err := store.DailySpending(ctx, s.DB, p.From, p.To, store.Scope{MerchantID: id})
	if err != nil {
		s.fail(w, err)
		return
	}
	unit := "month"
	if p.Days() <= 92 {
		unit = "day"
	}
	d.Chart, _ = spendChart(days, p.From, p.To, unit, "kind=spending&merchant="+store.Itoa(id))
	d.Chart.Avg = 0
	f := store.TxFilter{MerchantID: id, From: p.FromDay(), To: p.ToDay(), Limit: merchantLimit}
	rows, total, err := store.ListTransactions(ctx, s.DB, f)
	if err != nil {
		s.fail(w, err)
		return
	}
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, t := range rows {
		d.Rows = append(d.Rows, txRowData{T: t, Categories: cats})
	}
	d.Total = total
	d.TxLink = template.URL("/transactions?merchant=" + store.Itoa(id) + "&" + string(p.Query()))
	s.render(w, r, "merchant", page{Title: m.Name, Active: "trends", D: d})
}
