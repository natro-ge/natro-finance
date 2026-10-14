package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// Gap detection (PLAN.md 7.4): an SMS states the balance after a payment, so
// consecutive SMS of an account must add up. Measured on two years of real
// TBC SMS, about a quarter of consecutive pairs don't, mostly by small
// amounts or money coming in (transfers TBC doesn't text about). So only
// money going out, at least 1.00, becomes a placeholder the bot asks about;
// the statement import replaces it either way. BoG SMS state no balance.
const (
	gapMin       = 100                // minor units
	gapMaxWindow = 4 * 24 * time.Hour // older gaps are left to the statement
)

// gapLabel is how a balance-check placeholder describes itself.
func gapLabel(from, to time.Time) string {
	layout := "02 Jan 15:04"
	end := to.Format(layout)
	if from.YearDay() == to.YearDay() && from.Year() == to.Year() {
		end = to.Format("15:04")
	}
	return fmt.Sprintf("Balance check: not in any message between %s and %s", from.Format(layout), end)
}

// checkGap compares the balance an SMS states with the previous SMS balance
// of the same account plus everything captured in between, and the SMS's own
// transaction txID (wherever another source put its time). Money missing
// from the messages becomes a placeholder; its id is returned (0 if none).
func checkGap(ctx context.Context, q store.Querier, accID int64, ev *parse.Event, txID int64) (int64, error) {
	if ev.Balance == nil {
		return 0, nil
	}
	var prevAt string
	var prevBal int64
	err := q.QueryRowContext(ctx, `SELECT at, balance_minor FROM balance_snapshots
		WHERE account_id = ? AND source = ? AND at < ? ORDER BY at DESC LIMIT 1`,
		accID, ev.Source, store.FormatTime(ev.At)).Scan(&prevAt, &prevBal)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	prev, err := store.ParseTime(prevAt)
	if err != nil || ev.At.Sub(prev) > gapMaxWindow {
		return 0, err
	}
	var ccy string
	if err := q.QueryRowContext(ctx, `SELECT currency FROM accounts WHERE id = ?`, accID).Scan(&ccy); err != nil {
		return 0, err
	}
	// Everything captured in between, unless an amount there is unknown or
	// in another currency (a foreign payment converted at an unknown rate).
	var sum int64
	var unknown int
	err = q.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_minor), 0),
			COUNT(*) FILTER (WHERE currency != ? OR (status = 'missing' AND amount_minor = 0))
		FROM transactions
		WHERE account_id = ? AND status IN ('pending', 'confirmed', 'missing')
		  AND (id = ? OR (occurred_at > ? AND occurred_at <= ?))`,
		ccy, accID, txID, prevAt, store.FormatTime(ev.At)).Scan(&sum, &unknown)
	if err != nil || unknown > 0 {
		return 0, err
	}
	diff := *ev.Balance - (prevBal + sum)
	if diff > -gapMin {
		return 0, nil
	}
	t := store.Transaction{
		AccountID:   accID,
		OccurredAt:  store.FormatTime(ev.At.Add(-time.Second)), // before the payment whose SMS revealed it
		AmountMinor: diff,
		Currency:    ccy,
		Type:        store.TypeOther,
		Description: gapLabel(prev, ev.At),
		Status:      store.StatusMissing,
		Sources:     store.SourceGap,
	}
	if ccy == "GEL" {
		t.AmountGELMinor = sql.NullInt64{Int64: diff, Valid: true}
		t.FXRate = sql.NullFloat64{Float64: 1, Valid: true}
	}
	if err := store.InsertTransaction(ctx, q, &t); err != nil {
		return 0, err
	}
	return t.ID, nil
}

// fillGap completes a balance-check placeholder with the message that was
// missing (it arrived late): same account and amount, from within the gap.
func fillGap(ctx context.Context, q store.Querier, eng *categorize.Engine, accID int64, ev *parse.Event, bit int) (int64, error) {
	if ev.Amount >= 0 || ev.Declined {
		return 0, nil
	}
	ts, err := store.QueryTransactions(ctx, q, `account_id = ? AND status = 'missing' AND (sources & ?) != 0
		AND amount_minor = ? AND currency = ? AND occurred_at >= ? AND occurred_at <= ?
		ORDER BY occurred_at LIMIT 1`, accID, store.SourceGap, ev.Amount, firstNonEmpty(ev.Currency, "GEL"),
		store.FormatTime(ev.At.Add(-time.Second)), store.FormatTime(ev.At.Add(gapMaxWindow)))
	if err != nil || len(ts) == 0 {
		return 0, err
	}
	t := ts[0]
	t.OccurredAt = store.FormatTime(ev.At)
	t.Status = store.StatusPending
	t.Type = firstNonEmpty(ev.Type, store.TypePurchase)
	t.MerchantRaw, t.Counterparty, t.CardLast4, t.Description = ev.Merchant, ev.Counterparty, ev.CardLast4, ""
	t.Sources = t.Sources&^store.SourceGap | bit
	if err := applyCategory(ctx, q, eng, &t); err != nil {
		return 0, err
	}
	_, err = q.ExecContext(ctx, `UPDATE transactions SET occurred_at = ?, status = ?, type = ?, merchant_raw = ?,
		merchant_id = ?, counterparty = ?, card_last4 = ?, description = ?, sources = ?, category_id = ?, category_origin = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
		t.OccurredAt, t.Status, t.Type, t.MerchantRaw, t.MerchantID, t.Counterparty, t.CardLast4, t.Description,
		t.Sources, t.CategoryID, t.CategoryOrigin, t.ID)
	return t.ID, err
}

// dropCoveredGaps retires balance-check placeholders on days a statement
// covers in full that no statement row confirmed: the statement's own rows
// are the real payments.
func dropCoveredGaps(ctx context.Context, q store.Querier, accountID int64, from, to time.Time) (int, error) {
	if from.IsZero() || to.IsZero() {
		return 0, nil
	}
	lastDay := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, store.Tbilisi) // may be partial
	res, err := q.ExecContext(ctx, `UPDATE transactions SET status = 'not_in_statement',
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')
		WHERE account_id = ? AND status = 'missing' AND (sources & ?) != 0 AND occurred_at >= ? AND occurred_at < ?`,
		accountID, store.SourceGap, store.FormatTime(from), store.FormatTime(lastDay))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}
