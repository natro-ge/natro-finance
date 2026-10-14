package store

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// BudgetLine is an expense category with its monthly budget (if any) and
// spending: this month, last month and the average of recent full months.
type BudgetLine struct {
	CategoryID int64
	Name       string
	Icon       string
	Limit      int64 // GEL minor; 0 = no budget
	AlertAt    []int // percentages, ascending
	Spent      int64 // this month so far
	LastMonth  int64
	Average    int64 // average over up to 3 full months before this one
}

// Percent is how much of the budget is used (0 without one).
func (b BudgetLine) Percent() int64 {
	if b.Limit <= 0 {
		return 0
	}
	return b.Spent * 100 / b.Limit
}

// Left is what remains of the budget (negative when over).
func (b BudgetLine) Left() int64 { return b.Limit - b.Spent }

// Suggest is a budget proposal: the average rounded up to 10 ₾.
func (b BudgetLine) Suggest() int64 {
	if b.Average <= 0 {
		return 0
	}
	const step = 1000
	return (b.Average + step - 1) / step * step
}

// BudgetMonth is the budget picture for the month containing now.
type BudgetMonth struct {
	Start    time.Time
	DaysLeft int // including today
	Lines    []BudgetLine
	Months   int // full months the average is over
}

// Budgeted returns the lines that have a budget, fullest first.
func (m BudgetMonth) Budgeted() []BudgetLine {
	var out []BudgetLine
	for _, l := range m.Lines {
		if l.Limit > 0 {
			out = append(out, l)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Percent() > out[j-1].Percent(); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Totals sums the budgeted lines: limits and what's spent in them.
func (m BudgetMonth) Totals() (limit, spent int64) {
	for _, l := range m.Lines {
		if l.Limit > 0 {
			limit += l.Limit
			spent += l.Spent
		}
	}
	return limit, spent
}

// Budgets returns every expense category with its budget and spending.
func Budgets(ctx context.Context, q Querier, now time.Time) (BudgetMonth, error) {
	now = now.In(Tbilisi)
	start := MonthStart(now)
	next := start.AddDate(0, 1, 0)
	m := BudgetMonth{Start: start, DaysLeft: int(next.Sub(time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, Tbilisi)).Hours()/24 + 0.5)}

	cats, err := Categories(ctx, q)
	if err != nil {
		return m, err
	}
	limits := map[int64]BudgetLine{}
	rows, err := q.QueryContext(ctx, `SELECT category_id, monthly_limit_gel_minor, alert_at FROM budgets`)
	if err != nil {
		return m, err
	}
	for rows.Next() {
		var l BudgetLine
		var alertAt string
		if err := rows.Scan(&l.CategoryID, &l.Limit, &alertAt); err != nil {
			rows.Close()
			return m, err
		}
		l.AlertAt = parsePercents(alertAt)
		limits[l.CategoryID] = l
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return m, err
	}

	spent, err := categorySpend(ctx, q, start, next)
	if err != nil {
		return m, err
	}
	last, err := categorySpend(ctx, q, start.AddDate(0, -1, 0), start)
	if err != nil {
		return m, err
	}
	// Average over up to three full months, but not months before the first
	// transaction (a new ledger would understate it).
	var first string
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MIN(occurred_at), '') FROM transactions`).Scan(&first); err != nil {
		return m, err
	}
	avgFrom := start.AddDate(0, -3, 0)
	if f, err := ParseTime(first); err == nil && MonthStart(f).After(avgFrom) {
		avgFrom = MonthStart(f)
	}
	for d := avgFrom; d.Before(start); d = d.AddDate(0, 1, 0) {
		m.Months++
	}
	var avg map[int64]int64
	if m.Months > 0 {
		if avg, err = categorySpend(ctx, q, avgFrom, start); err != nil {
			return m, err
		}
	}
	for _, c := range cats {
		if c.Kind != "expense" {
			continue
		}
		l := limits[c.ID]
		l.CategoryID, l.Name, l.Icon = c.ID, c.Name, c.Icon
		if l.AlertAt == nil {
			l.AlertAt = []int{80, 100}
		}
		l.Spent, l.LastMonth = spent[c.ID], last[c.ID]
		if m.Months > 0 {
			l.Average = avg[c.ID] / int64(m.Months)
		}
		m.Lines = append(m.Lines, l)
	}
	return m, nil
}

func categorySpend(ctx context.Context, q Querier, from, to time.Time) (map[int64]int64, error) {
	totals, err := CategoryTotals(ctx, q, from, to, "expense")
	if err != nil {
		return nil, err
	}
	out := map[int64]int64{}
	for _, t := range totals {
		out[t.CategoryID] = t.Amount
	}
	return out, nil
}

func parsePercents(s string) []int {
	var out []int
	for _, p := range strings.Split(s, ",") {
		if v, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && v > 0 {
			out = append(out, v)
		}
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// SetBudget sets a category's monthly limit; 0 removes the budget.
func SetBudget(ctx context.Context, q Querier, categoryID, limit int64) error {
	if limit <= 0 {
		_, err := q.ExecContext(ctx, `DELETE FROM budgets WHERE category_id = ?`, categoryID)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO budgets (category_id, monthly_limit_gel_minor) VALUES (?, ?)
		ON CONFLICT (category_id) DO UPDATE SET monthly_limit_gel_minor = excluded.monthly_limit_gel_minor`, categoryID, limit)
	return err
}
