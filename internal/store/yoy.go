package store

import (
	"context"
	"sort"
	"time"
)

// Spending is net spending in GEL over [from, to), in one category when
// categoryID > 0.
func Spending(ctx context.Context, q Querier, from, to time.Time, categoryID int64) (int64, error) {
	where, args := ``, []any{FormatTime(from), FormatTime(to)}
	if categoryID > 0 {
		where, args = ` AND t.category_id = ?`, append(args, categoryID)
	}
	var v int64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(-SUM(t.amount_gel_minor), 0)
		FROM transactions t LEFT JOIN categories c ON c.id = t.category_id
		WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where, args...).Scan(&v)
	return v, err
}

// FirstTransaction is the start of the ledger's first day (zero time if it's
// empty): a month starting on or after it is fully covered.
func FirstTransaction(ctx context.Context, q Querier) (time.Time, error) {
	var s string
	if err := q.QueryRowContext(ctx, `SELECT COALESCE(MIN(occurred_at), '') FROM transactions`).Scan(&s); err != nil || s == "" {
		return time.Time{}, err
	}
	t, err := ParseTime(s)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, Tbilisi), nil
}

// YoYMonth is one month's spending next to the same month a year earlier.
type YoYMonth struct {
	Month   time.Time // first day of this year's month
	This    int64
	Last    int64
	HasLast bool // the ledger covers all of last year's month
	ToDate  bool // the current month: both sides cut at the same day
}

// Change is this year minus last year.
func (m YoYMonth) Change() int64 { return m.This - m.Last }

// YoYItem compares one category (or merchant) over two periods.
type YoYItem struct {
	ID         int64 // category or merchant id; 0 = uncategorized
	Name, Icon string
	This, Last int64
}

// Change is this period minus the one a year before.
func (i YoYItem) Change() int64 { return i.This - i.Last }

// YoY is the year-over-year picture for the 12 months up to now.
type YoY struct {
	Months []YoYMonth
	// Like-for-like totals over the months where last year is covered.
	This, Last int64
	Compared   int // how many months that is
	// The latest 12 months (or as many as last year covers) against the
	// same span a year earlier, by category, or by merchant inside one.
	From, PrevFrom, PrevTo time.Time
	Items                  []YoYItem
}

// Biggest is the category or merchant that changed most, leaving out
// "uncategorized" (which mostly says how much is still to categorize).
func (y YoY) Biggest() *YoYItem {
	for i := range y.Items {
		if y.Items[i].ID != 0 {
			return &y.Items[i]
		}
	}
	return nil
}

// YearOverYear compares the 12 months up to now (the current one to date)
// with the same months a year earlier, overall or in one category.
func YearOverYear(ctx context.Context, q Querier, now time.Time, categoryID int64) (YoY, error) {
	now = now.In(Tbilisi)
	var y YoY
	first, err := FirstTransaction(ctx, q)
	if err != nil || first.IsZero() {
		return y, err
	}
	current := MonthStart(now)
	elapsed := now.Sub(current)
	for i := 11; i >= 0; i-- {
		m := YoYMonth{Month: current.AddDate(0, -i, 0)}
		end := m.Month.AddDate(0, 1, 0)
		ly := m.Month.AddDate(-1, 0, 0)
		lyEnd := ly.AddDate(0, 1, 0)
		if i == 0 {
			m.ToDate, end, lyEnd = true, now, ly.Add(elapsed)
		}
		if m.This, err = Spending(ctx, q, m.Month, end, categoryID); err != nil {
			return y, err
		}
		if m.HasLast = !ly.Before(first); m.HasLast {
			if m.Last, err = Spending(ctx, q, ly, lyEnd, categoryID); err != nil {
				return y, err
			}
			y.This += m.This
			y.Last += m.Last
			y.Compared++
		}
		y.Months = append(y.Months, m)
	}

	// Rolling comparison, shortened to what last year covers.
	y.From = current.AddDate(0, -11, 0)
	y.PrevFrom = y.From.AddDate(-1, 0, 0)
	if y.PrevFrom.Before(first) {
		y.PrevFrom = MonthStart(first).AddDate(0, 1, 0)
		y.From = y.PrevFrom.AddDate(1, 0, 0)
	}
	y.PrevTo = now.AddDate(-1, 0, 0)
	if !y.From.Before(now) {
		return y, nil // less than a year of data
	}
	byID := map[int64]*YoYItem{}
	var order []int64
	add := func(id int64, name, icon string, amount int64, this bool) {
		it := byID[id]
		if it == nil {
			it = &YoYItem{ID: id, Name: name, Icon: icon}
			byID[id] = it
			order = append(order, id)
		}
		if this {
			it.This += amount
		} else {
			it.Last += amount
		}
	}
	for _, p := range []struct {
		from, to time.Time
		this     bool
	}{{y.From, now, true}, {y.PrevFrom, y.PrevTo, false}} {
		if categoryID > 0 {
			ms, err := TopMerchants(ctx, q, p.from, p.to, categoryID, 1000)
			if err != nil {
				return y, err
			}
			for _, m := range ms {
				add(m.MerchantID, m.Name, "", m.Amount, p.this)
			}
			continue
		}
		cs, err := CategoryTotals(ctx, q, p.from, p.to, "expense")
		if err != nil {
			return y, err
		}
		for _, c := range cs {
			add(c.CategoryID, c.Name, c.Icon, c.Amount, p.this)
		}
	}
	for _, id := range order {
		y.Items = append(y.Items, *byID[id])
	}
	// Biggest movers first.
	sort.SliceStable(y.Items, func(i, j int) bool { return abs64(y.Items[i].Change()) > abs64(y.Items[j].Change()) })
	return y, nil
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
