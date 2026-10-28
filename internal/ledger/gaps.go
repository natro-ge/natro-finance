package ledger

import (
	"context"
	"time"

	"tuxa.ge/finance/internal/store"
)

// Balance gaps (PLAN.md 7.4): until Oct 2026 a TBC SMS whose balance didn't
// add up with the previous one booked a placeholder for the money missing in
// between. That check is off (TBC is rarely used now); the placeholders
// already booked stay until a statement replaces or retires them.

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
