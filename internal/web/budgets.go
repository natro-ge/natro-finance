package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

type budgetsData struct {
	M            store.BudgetMonth
	Month        string
	Limit, Spent int64
	Pace         int64    // what an even spread of the budgets would have spent by today
	HistMonths   []string // "2026-05"
	History      []budgetHistory
}

type budgetHistory struct {
	store.BudgetLine
	Values []int64 // spent per month, oldest first
}

const budgetHistoryMonths = 6

func (s *Server) budgets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now().In(store.Tbilisi)
	m, err := store.Budgets(ctx, s.DB, now)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := budgetsData{M: m, Month: m.Start.Format("January")}
	d.Limit, d.Spent = m.Totals()
	days := m.Start.AddDate(0, 1, -1).Day()
	d.Pace = d.Limit * int64(days-m.DaysLeft+1) / int64(days)
	if budgeted := m.Budgeted(); len(budgeted) > 0 {
		series, err := store.Monthly(ctx, s.DB, now, budgetHistoryMonths, store.Scope{})
		if err != nil {
			s.fail(w, err)
			return
		}
		d.HistMonths = series.Months
		byCat := map[int64][]int64{}
		for _, sr := range series.Series {
			byCat[sr.CategoryID] = sr.Values
		}
		for _, l := range budgeted {
			vals := byCat[l.CategoryID]
			if vals == nil {
				vals = make([]int64, len(series.Months))
			}
			d.History = append(d.History, budgetHistory{l, vals})
		}
	}
	s.render(w, r, "budgets", page{Title: "Budgets", Active: "budgets", D: d})
}

// budgetsSave stores every "limit_<category id>" field; an empty one removes
// that budget.
func (s *Server) budgetsSave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	set := 0
	for key, vals := range r.PostForm {
		idText, ok := strings.CutPrefix(key, "limit_")
		if !ok || len(vals) == 0 {
			continue
		}
		id, err := strconv.ParseInt(idText, 10, 64)
		if err != nil {
			continue
		}
		var limit int64
		if v := strings.TrimSpace(vals[0]); v != "" {
			if limit, err = money.Parse(v); err != nil || limit < 0 {
				redirectFlash(w, r, "/budgets", fmt.Sprintf("%q isn't an amount.", v))
				return
			}
		}
		if err := store.SetBudget(ctx, s.DB, id, limit); err != nil {
			s.fail(w, err)
			return
		}
		if limit > 0 {
			set++
		}
	}
	redirectFlash(w, r, "/budgets", fmt.Sprintf("Saved: %d categories have a budget.", set))
}
