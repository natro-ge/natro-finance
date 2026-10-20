package web

import (
	"net/http"
	"time"

	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// ---------- Monthly report: a page to read or print (save as PDF) ----------

type reportCat struct {
	store.CategoryTotal
	Prev    int64
	HasPrev bool
	Share   int64 // percent of the month's spending
}

type reportDay struct {
	Day     int
	Amount  int64
	Weekend bool
	From    string // YYYY-MM-DD, for the transactions link
}

type reportData struct {
	Month      time.Time
	Key        string // "2026-09"
	Prev, Next string // neighbouring months with a report ("" none)
	Generated  time.Time
	Partial    bool // the month isn't over yet

	Tot, PrevTot store.Totals
	PrevLabel    string
	YearAgo      int64
	HasYearAgo   bool
	Avg          int64
	AvgMonths    int
	Saved        int64
	SavedPct     int64
	HasIncome    bool

	Cats      []reportCat
	Income    []store.CategoryTotal
	Merchants []store.MerchantTotal
	Largest   []store.TxView
	Days      []reportDay
	MaxDay    int64

	Budgets     []store.BudgetLine
	BudgetsKept int
	Subs        []store.Recurring
	SubsMonthly int64

	HasNW          bool
	NWStart, NWEnd int64
	Goals          []networth.GoalProgress
	Owed           []store.PersonOwed
	OwedTotal      int64
}

func (s *Server) reportsIndex(w http.ResponseWriter, r *http.Request) {
	prev := store.MonthStart(s.Now()).AddDate(0, -1, 0)
	http.Redirect(w, r, "/reports/"+prev.Format("2006-01"), http.StatusSeeOther)
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	month, err := time.ParseInLocation("2006-01", r.PathValue("month"), store.Tbilisi)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	now := s.Now().In(store.Tbilisi)
	start := store.MonthStart(month)
	end := start.AddDate(0, 1, 0)
	if start.After(now) {
		http.NotFound(w, r)
		return
	}
	first, err := store.FirstTransaction(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := reportData{Month: start, Key: start.Format("2006-01"), Generated: now, Partial: end.After(now)}
	if !first.IsZero() && first.Before(start) {
		d.Prev = start.AddDate(0, -1, 0).Format("2006-01")
	}
	if !end.After(now) {
		d.Next = end.Format("2006-01")
	}

	prevStart := start.AddDate(0, -1, 0)
	if d.Tot, err = store.PeriodTotals(ctx, s.DB, start, end); err != nil {
		s.fail(w, err)
		return
	}
	if d.PrevTot, err = store.PeriodTotals(ctx, s.DB, prevStart, start); err != nil {
		s.fail(w, err)
		return
	}
	d.PrevLabel = prevStart.Format("January")
	d.Saved = d.Tot.Income - d.Tot.Spending
	d.HasIncome = d.Tot.Income > 0
	if d.HasIncome {
		d.SavedPct = d.Saved * 100 / d.Tot.Income
	}
	if yearAgo := start.AddDate(-1, 0, 0); !first.IsZero() && !yearAgo.Before(first) {
		if d.YearAgo, err = store.Spending(ctx, s.DB, yearAgo, yearAgo.AddDate(0, 1, 0), store.Scope{}); err != nil {
			s.fail(w, err)
			return
		}
		d.HasYearAgo = true
	}
	var sum int64
	for i := 1; i <= 3; i++ {
		ms := start.AddDate(0, -i, 0)
		t, err := store.PeriodTotals(ctx, s.DB, ms, ms.AddDate(0, 1, 0))
		if err != nil {
			s.fail(w, err)
			return
		}
		if t.Count > 0 {
			sum += t.Spending
			d.AvgMonths++
		}
	}
	if d.AvgMonths > 0 {
		d.Avg = sum / int64(d.AvgMonths)
	}

	cats, err := store.CategoryTotals(ctx, s.DB, start, end, "expense")
	if err != nil {
		s.fail(w, err)
		return
	}
	prevCats, err := store.CategoryTotals(ctx, s.DB, prevStart, start, "expense")
	if err != nil {
		s.fail(w, err)
		return
	}
	before := map[int64]int64{}
	for _, c := range prevCats {
		before[c.CategoryID] = c.Amount
	}
	for _, c := range cats {
		if c.Amount <= 0 {
			continue
		}
		rc := reportCat{CategoryTotal: c}
		rc.Prev, rc.HasPrev = before[c.CategoryID]
		if d.Tot.Spending > 0 {
			rc.Share = c.Amount * 100 / d.Tot.Spending
		}
		d.Cats = append(d.Cats, rc)
	}
	if d.Income, err = store.CategoryTotals(ctx, s.DB, start, end, "income"); err != nil {
		s.fail(w, err)
		return
	}
	if d.Merchants, err = store.TopMerchants(ctx, s.DB, start, end, store.Scope{}, 10); err != nil {
		s.fail(w, err)
		return
	}
	if d.Largest, err = store.LargestPayments(ctx, s.DB, start, end, 5); err != nil {
		s.fail(w, err)
		return
	}
	daily, err := store.DailySpending(ctx, s.DB, start, end, store.Scope{})
	if err != nil {
		s.fail(w, err)
		return
	}
	for day := start; day.Before(end); day = day.AddDate(0, 0, 1) {
		key := day.Format(store.DateLayout)
		rd := reportDay{Day: day.Day(), Amount: max(daily[key], 0), From: key,
			Weekend: day.Weekday() == time.Saturday || day.Weekday() == time.Sunday}
		d.MaxDay = max(d.MaxDay, rd.Amount)
		d.Days = append(d.Days, rd)
	}

	bm, err := store.Budgets(ctx, s.DB, end.Add(-time.Second))
	if err != nil {
		s.fail(w, err)
		return
	}
	d.Budgets = bm.Budgeted()
	for _, l := range d.Budgets {
		if l.Left() >= 0 {
			d.BudgetsKept++
		}
	}
	if d.Subs, err = store.RecurringList(ctx, s.DB, store.RecurringConfirmed); err != nil {
		s.fail(w, err)
		return
	}
	for _, sub := range d.Subs {
		d.SubsMonthly += sub.MonthlyGEL()
	}

	book, err := networth.Load(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	if book.Now(now).HasData() {
		d.HasNW = true
		d.NWStart = book.TotalAt(start.AddDate(0, 0, -1).Format(store.DateLayout))
		last := end.AddDate(0, 0, -1)
		if last.After(now) {
			last = now
		}
		d.NWEnd = book.TotalAt(last.Format(store.DateLayout))
	}
	goals, err := store.Goals(ctx, s.DB, false)
	if err != nil {
		s.fail(w, err)
		return
	}
	at := end.Add(-time.Second)
	if at.After(now) {
		at = now
	}
	for _, g := range goals {
		d.Goals = append(d.Goals, book.Goal(g, at))
	}
	if d.Owed, d.OwedTotal, err = store.Owed(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "report", page{Title: start.Format("January 2006") + " report", Active: "reports", D: d})
}
