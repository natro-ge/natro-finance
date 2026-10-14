package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Recurring is a detected subscription or bill (PLAN.md 7.7).
type Recurring struct {
	ID           int64
	MatchKey     string // "m:<merchant id>" or "c:<counterparty>"
	Name         string
	MerchantID   sql.NullInt64
	CategoryID   sql.NullInt64
	CategoryName string
	CategoryIcon string
	Amount       int64 // typical charge, positive, in Currency
	Currency     string
	AmountGEL    int64  // typical charge in GEL
	AmountVaries bool   // a bill whose amount changes; Amount is the typical month
	Period       string // weekly, monthly, quarterly, yearly
	Charges      int
	FirstSeen    string // YYYY-MM-DD
	LastSeen     string
	NextExpected string
	Status       string // candidate, confirmed, dismissed
}

// Recurring statuses.
const (
	RecurringCandidate = "candidate"
	RecurringConfirmed = "confirmed"
	RecurringDismissed = "dismissed"
)

// MonthlyGEL is the charge spread over a month (a yearly one counts 1/12).
func (r Recurring) MonthlyGEL() int64 {
	switch r.Period {
	case "weekly":
		return r.AmountGEL * 52 / 12
	case "quarterly":
		return r.AmountGEL / 3
	case "yearly":
		return r.AmountGEL / 12
	}
	return r.AmountGEL
}

// DaysUntil is how many days from now's date the next charge is due
// (negative when it's late).
func (r Recurring) DaysUntil(now time.Time) int {
	next, err := time.ParseInLocation(DateLayout, r.NextExpected, Tbilisi)
	if err != nil {
		return 0
	}
	now = now.In(Tbilisi)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, Tbilisi)
	return int(next.Sub(today).Hours() / 24)
}

const recurringColumns = `r.id, r.match_key, r.name, r.merchant_id, r.category_id, COALESCE(c.name, ''), COALESCE(c.icon, ''),
	r.typical_amount_minor, r.currency, r.typical_gel_minor, r.period, r.charges, r.first_seen, r.last_seen,
	r.next_expected, r.status, r.amount_varies`

func scanRecurring(s interface{ Scan(...any) error }) (Recurring, error) {
	var r Recurring
	err := s.Scan(&r.ID, &r.MatchKey, &r.Name, &r.MerchantID, &r.CategoryID, &r.CategoryName, &r.CategoryIcon,
		&r.Amount, &r.Currency, &r.AmountGEL, &r.Period, &r.Charges, &r.FirstSeen, &r.LastSeen, &r.NextExpected, &r.Status, &r.AmountVaries)
	return r, err
}

// RecurringList returns recurring charges with the given status ("" = all),
// soonest first.
func RecurringList(ctx context.Context, q Querier, status string) ([]Recurring, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+recurringColumns+` FROM recurring r
		LEFT JOIN categories c ON c.id = r.category_id
		WHERE ? = '' OR r.status = ? ORDER BY r.next_expected, r.name`, status, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Recurring
	for rows.Next() {
		r, err := scanRecurring(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func GetRecurring(ctx context.Context, q Querier, id int64) (Recurring, error) {
	return scanRecurring(q.QueryRowContext(ctx, `SELECT `+recurringColumns+` FROM recurring r
		LEFT JOIN categories c ON c.id = r.category_id WHERE r.id = ?`, id))
}

// SetRecurringStatus confirms, dismisses or restores (to candidate) a recurring charge.
func SetRecurringStatus(ctx context.Context, q Querier, id int64, status string) error {
	switch status {
	case RecurringCandidate, RecurringConfirmed, RecurringDismissed:
	default:
		return fmt.Errorf("bad status %q", status)
	}
	res, err := q.ExecContext(ctx, `UPDATE recurring SET status = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, status, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}
