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
	Low, High    int64  // lowest and highest price charged (0 = not known yet)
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

// PlanTolerance is how far a charge may be from a plan's price and still be
// that plan (recurring detection uses the same margin).
const PlanTolerance = 0.10

// Covers reports whether a charge (positive, in its own currency: for a
// foreign card payment, the foreign amount) is this plan's rather than
// something else bought from the same merchant.
func (r Recurring) Covers(amount int64, currency string) bool {
	if currency != r.Currency {
		return false
	}
	if r.AmountVaries {
		return true // a bill: the payee and the rhythm identify it, not the amount
	}
	if amount < 0 {
		amount = -amount
	}
	low, high := r.Low, r.High
	if low <= 0 || high <= 0 {
		low, high = r.Amount, r.Amount
	}
	return float64(amount) >= float64(low)*(1-PlanTolerance) && float64(amount) <= float64(high)*(1+PlanTolerance)
}

// ChargeOf is a transaction's amount and currency as a plan prices it.
func ChargeOf(t Transaction) (int64, string) {
	if t.OriginalCurrency.Valid && t.OriginalCurrency.String != "" && t.OriginalAmountMinor.Valid {
		return t.OriginalAmountMinor.Int64, t.OriginalCurrency.String
	}
	return t.AmountMinor, t.Currency
}

// ConfirmedPlans returns the confirmed subscriptions and bills by merchant.
func ConfirmedPlans(ctx context.Context, q Querier) (map[int64][]Recurring, error) {
	list, err := RecurringList(ctx, q, RecurringConfirmed)
	if err != nil {
		return nil, err
	}
	out := map[int64][]Recurring{}
	for _, r := range list {
		if r.MerchantID.Valid {
			out[r.MerchantID.Int64] = append(out[r.MerchantID.Int64], r)
		}
	}
	return out, nil
}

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
	r.next_expected, r.status, r.amount_varies, r.amount_low, r.amount_high`

func scanRecurring(s interface{ Scan(...any) error }) (Recurring, error) {
	var r Recurring
	err := s.Scan(&r.ID, &r.MatchKey, &r.Name, &r.MerchantID, &r.CategoryID, &r.CategoryName, &r.CategoryIcon,
		&r.Amount, &r.Currency, &r.AmountGEL, &r.Period, &r.Charges, &r.FirstSeen, &r.LastSeen, &r.NextExpected, &r.Status, &r.AmountVaries,
		&r.Low, &r.High)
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
