package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Queries behind the charts' own date ranges and the merchant pages.

// DailySpending is net spending per day ("2026-10-14") over [from, to)
// within a scope.
func DailySpending(ctx context.Context, q Querier, from, to time.Time, sc Scope) (map[string]int64, error) {
	where, args := sc.sql()
	rows, err := q.QueryContext(ctx, `SELECT substr(t.occurred_at, 1, 10), -SUM(COALESCE(`+partSQL+`, 0))`+partsFrom+`
		WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where+`
		GROUP BY 1`, append([]any{FormatTime(from), FormatTime(to)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var day string
		var v int64
		if err := rows.Scan(&day, &v); err != nil {
			return nil, err
		}
		out[day] = v
	}
	return out, rows.Err()
}

// MerchantRow is one merchant in the merchant list.
type MerchantRow struct {
	MerchantTotal
	Last         string // newest payment
	CategoryName string // the merchant's category, else its newest payment's
	CategoryIcon string
}

// MerchantList ranks merchants by spending over [from, to) within a scope,
// optionally matching a name.
func MerchantList(ctx context.Context, q Querier, from, to time.Time, sc Scope, name string, limit int) ([]MerchantRow, error) {
	where, args := sc.sql()
	args = append([]any{FormatTime(from), FormatTime(to)}, args...)
	if name != "" {
		where, args = where+` AND m.normalized_name LIKE ?`, append(args, "%"+name+"%")
	}
	args = append(args, limit)
	// With a single max() aggregate SQLite takes the bare columns (c.*) from
	// the row holding the max: the newest payment.
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.normalized_name, -SUM(COALESCE(`+partSQL+`, 0)), COUNT(DISTINCT t.id),
			MAX(t.occurred_at), COALESCE(mc.name, c.name, ''), COALESCE(mc.icon, c.icon, '')`+partsFrom+`
			JOIN merchants m ON m.id = t.merchant_id LEFT JOIN categories mc ON mc.id = m.category_id
		WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where+`
		GROUP BY m.id ORDER BY 3 DESC, 4 DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MerchantRow
	for rows.Next() {
		var m MerchantRow
		if err := rows.Scan(&m.MerchantID, &m.Name, &m.Amount, &m.Count, &m.Last, &m.CategoryName, &m.CategoryIcon); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// MerchantInfo is a merchant with its category: its own, else the one its
// newest categorized payment got (from a rule, say).
type MerchantInfo struct {
	ID           int64
	Name         string
	CategoryID   int64
	CategoryName string
	CategoryIcon string
}

// ErrNoMerchant is returned for an unknown merchant id.
var ErrNoMerchant = errors.New("no such merchant")

func GetMerchant(ctx context.Context, q Querier, id int64) (MerchantInfo, error) {
	m := MerchantInfo{ID: id}
	err := q.QueryRowContext(ctx, `SELECT m.normalized_name, COALESCE(c.id, 0), COALESCE(c.name, ''), COALESCE(c.icon, '')
		FROM merchants m LEFT JOIN categories c ON c.id = COALESCE(m.category_id,
			(SELECT category_id FROM transactions WHERE merchant_id = m.id AND category_id IS NOT NULL
			 ORDER BY occurred_at DESC LIMIT 1))
		WHERE m.id = ?`, id).
		Scan(&m.Name, &m.CategoryID, &m.CategoryName, &m.CategoryIcon)
	if errors.Is(err, sql.ErrNoRows) {
		return m, ErrNoMerchant
	}
	return m, err
}

// MerchantStats sums a merchant's counted transactions over [from, to).
type MerchantStats struct {
	Spent    int64 // net spending
	Payments int
	Refunds  int64 // money that came back from it
	Largest  int64 // the biggest single payment
	First    string
	Last     string
	Months   int // calendar months with a payment
}

// Average is the mean payment.
func (s MerchantStats) Average() int64 {
	if s.Payments == 0 {
		return 0
	}
	return s.Spent / int64(s.Payments)
}

// PerMonth is spending per month that had a payment.
func (s MerchantStats) PerMonth() int64 {
	if s.Months == 0 {
		return 0
	}
	return s.Spent / int64(s.Months)
}

func GetMerchantStats(ctx context.Context, q Querier, id int64, from, to time.Time) (MerchantStats, error) {
	var s MerchantStats
	// Per payment first: a split one counts once, with its spending parts.
	err := q.QueryRowContext(ctx, `SELECT
			COALESCE(-SUM(spent), 0), COUNT(spent), COALESCE(SUM(back), 0), COALESCE(-MIN(spent), 0),
			COALESCE(MIN(occurred_at), ''), COALESCE(MAX(occurred_at), ''),
			COUNT(DISTINCT CASE WHEN spent IS NOT NULL THEN substr(occurred_at, 1, 7) END)
		FROM (SELECT t.occurred_at,
				SUM(CASE WHEN `+expenseSQL+` THEN `+partSQL+` END) AS spent,
				SUM(CASE WHEN `+incomeSQL+` THEN `+partSQL+` END) AS back`+partsFrom+`
			WHERE `+countedSQL+` AND t.merchant_id = ? AND t.occurred_at >= ? AND t.occurred_at < ?
			GROUP BY t.id)`,
		id, FormatTime(from), FormatTime(to)).
		Scan(&s.Spent, &s.Payments, &s.Refunds, &s.Largest, &s.First, &s.Last, &s.Months)
	return s, err
}

// SetAccountColor colours the card of an account number: every currency
// account sharing its bank and number.
func SetAccountColor(ctx context.Context, q Querier, accountID int64, color string) error {
	res, err := q.ExecContext(ctx, `UPDATE accounts SET color = ?
		WHERE (bank, iban_masked) = (SELECT bank, iban_masked FROM accounts WHERE id = ?)`, color, accountID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// LargestPayments are the biggest single payments over [from, to), by what
// they count as for you.
func LargestPayments(ctx context.Context, q Querier, from, to time.Time, limit int) ([]TxView, error) {
	rows, err := q.QueryContext(ctx, txViewSelect+txViewFrom+` WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?
		ORDER BY `+amountSQL+` ASC LIMIT ?`, FormatTime(from), FormatTime(to), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TxView
	for rows.Next() {
		v, err := scanTxView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
