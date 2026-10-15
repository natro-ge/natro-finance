package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Queries behind the charts' own date ranges and the merchant pages.

// DailySpending is net spending per day ("2026-10-14") over [from, to), in
// one category (categoryID > 0) and/or at one merchant (merchantID > 0).
func DailySpending(ctx context.Context, q Querier, from, to time.Time, categoryID, merchantID int64) (map[string]int64, error) {
	where, args := ``, []any{FormatTime(from), FormatTime(to)}
	if categoryID > 0 {
		where, args = where+` AND t.category_id = ?`, append(args, categoryID)
	}
	if merchantID > 0 {
		where, args = where+` AND t.merchant_id = ?`, append(args, merchantID)
	}
	rows, err := q.QueryContext(ctx, `SELECT substr(t.occurred_at, 1, 10), -SUM(COALESCE(`+amountSQL+`, 0))
		FROM transactions t LEFT JOIN categories c ON c.id = t.category_id
		WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where+`
		GROUP BY 1`, args...)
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

// MerchantList ranks merchants by spending over [from, to), optionally in
// one category and matching a name.
func MerchantList(ctx context.Context, q Querier, from, to time.Time, categoryID int64, name string, limit int) ([]MerchantRow, error) {
	where, args := ``, []any{FormatTime(from), FormatTime(to)}
	if categoryID > 0 {
		where, args = where+` AND t.category_id = ?`, append(args, categoryID)
	}
	if name != "" {
		where, args = where+` AND m.normalized_name LIKE ?`, append(args, "%"+name+"%")
	}
	args = append(args, limit)
	// With a single max() aggregate SQLite takes the bare columns (c.*) from
	// the row holding the max: the newest payment.
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.normalized_name, -SUM(COALESCE(`+amountSQL+`, 0)), COUNT(*),
			MAX(t.occurred_at), COALESCE(mc.name, c.name, ''), COALESCE(mc.icon, c.icon, '')
		FROM transactions t JOIN merchants m ON m.id = t.merchant_id
			LEFT JOIN categories c ON c.id = t.category_id LEFT JOIN categories mc ON mc.id = m.category_id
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
	err := q.QueryRowContext(ctx, `SELECT
			COALESCE(-SUM(CASE WHEN `+expenseSQL+` THEN `+amountSQL+` END), 0),
			COUNT(*) FILTER (WHERE `+expenseSQL+`),
			COALESCE(SUM(CASE WHEN `+incomeSQL+` THEN `+amountSQL+` END), 0),
			COALESCE(-MIN(CASE WHEN `+expenseSQL+` THEN `+amountSQL+` END), 0),
			COALESCE(MIN(t.occurred_at), ''), COALESCE(MAX(t.occurred_at), ''),
			COUNT(DISTINCT CASE WHEN `+expenseSQL+` THEN substr(t.occurred_at, 1, 7) END)
		FROM transactions t LEFT JOIN categories c ON c.id = t.category_id
		WHERE `+countedSQL+` AND t.merchant_id = ? AND t.occurred_at >= ? AND t.occurred_at < ?`,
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
	rows, err := q.QueryContext(ctx, `SELECT `+prefixed("t.", txColumns)+`, a.bank, a.name, a.iban_masked, a.currency,
			COALESCE(c.name, ''), COALESCE(c.icon, ''), COALESCE(c.kind, ''), COALESCE(m.normalized_name, '')`+
		txViewFrom+` WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?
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
