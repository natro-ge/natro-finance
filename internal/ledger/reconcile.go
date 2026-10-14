package ledger

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
)

// Reconciliation windows (PLAN.md section 7.3).
const (
	matchDays      = 3
	gelTolerance   = 0.03
	staleAfterDays = 10
)

// findPendingMatch looks for a real-time (pending) transaction that this
// statement row confirms: same account, same amount (or same original-currency
// amount, or GEL within ±3%), within ±3 days, and a compatible merchant.
func findPendingMatch(ctx context.Context, q store.Querier, t *store.Transaction, claimed map[int64]bool) (int64, error) {
	at, err := store.ParseTime(t.OccurredAt)
	if err != nil {
		return 0, err
	}
	from := store.FormatTime(at.AddDate(0, 0, -matchDays))
	to := store.FormatTime(at.AddDate(0, 0, matchDays+1))
	// Real-time captures, and balance-check placeholders for payments no
	// message mentioned.
	cands, err := store.QueryTransactions(ctx, q, `account_id = ? AND occurred_at >= ? AND occurred_at < ?
		AND (status = 'pending' OR (status = 'missing' AND amount_minor != 0 AND (sources & ?) != 0))
		ORDER BY occurred_at`, t.AccountID, from, to, store.SourceGap)
	if err != nil {
		return 0, err
	}
	rowMerchant := categorize.Normalize(t.MerchantRaw)
	var best int64
	bestGap := time.Duration(1<<63 - 1)
	for _, c := range cands {
		if claimed[c.ID] || !amountsMatch(c, *t) || !merchantsCompatible(categorize.Normalize(c.MerchantRaw), rowMerchant) {
			continue
		}
		ct, err := store.ParseTime(c.OccurredAt)
		if err != nil {
			continue
		}
		gap := ct.Sub(at)
		if gap < 0 {
			gap = -gap
		}
		if gap < bestGap {
			best, bestGap = c.ID, gap
		}
	}
	return best, nil
}

func amountsMatch(pending, row store.Transaction) bool {
	if (pending.AmountMinor < 0) != (row.AmountMinor < 0) {
		return false
	}
	if pending.Currency == row.Currency && pending.AmountMinor == row.AmountMinor {
		return true
	}
	// Foreign purchase: the SMS shows the original amount, the statement the converted one.
	if row.OriginalCurrency.Valid && pending.Currency == row.OriginalCurrency.String &&
		abs(pending.AmountMinor) == row.OriginalAmountMinor.Int64 {
		return true
	}
	if pending.OriginalCurrency.Valid && row.OriginalCurrency.Valid &&
		pending.OriginalCurrency.String == row.OriginalCurrency.String &&
		pending.OriginalAmountMinor.Int64 == row.OriginalAmountMinor.Int64 {
		return true
	}
	// Held amount vs final amount in the same currency: within ±3%.
	if pending.Currency == row.Currency && row.Currency == "GEL" {
		diff := float64(abs(pending.AmountMinor - row.AmountMinor))
		return diff <= gelTolerance*float64(abs(row.AmountMinor))
	}
	return false
}

// merchantsCompatible is lenient: unknown on either side is fine, otherwise
// one normalized name must contain the other's first word.
func merchantsCompatible(a, b string) bool {
	if a == "" || b == "" || a == b {
		return true
	}
	fa, fb := strings.Fields(a)[0], strings.Fields(b)[0]
	return categorize.ContainsWord(b, fa) || categorize.ContainsWord(a, fb)
}

// confirmPending upgrades a pending transaction with the statement's final data.
func confirmPending(ctx context.Context, q store.Querier, id int64, row *store.Transaction) error {
	_, err := q.ExecContext(ctx, `UPDATE transactions SET
			status = 'confirmed',
			amount_minor = ?, currency = ?,
			amount_gel_minor = CASE WHEN ? = 'GEL' THEN ? ELSE NULL END,
			fx_rate = CASE WHEN ? = 'GEL' THEN 1 ELSE NULL END,
			original_amount_minor = COALESCE(?, original_amount_minor),
			original_currency = COALESCE(?, original_currency),
			posted_at = ?,
			occurred_at = CASE WHEN (sources & ?) != 0 THEN ? ELSE occurred_at END,
			description = CASE WHEN description = '' OR (sources & ?) != 0 THEN ? ELSE description END,
			type = CASE WHEN (sources & ?) != 0 THEN ? ELSE type END,
			merchant_raw = CASE WHEN merchant_raw = '' THEN ? ELSE merchant_raw END,
			counterparty = CASE WHEN counterparty = '' THEN ? ELSE counterparty END,
			counterparty_account = CASE WHEN counterparty_account = '' THEN ? ELSE counterparty_account END,
			statement_ref = ?, import_key = ?,
			balance_after_minor = COALESCE(?, balance_after_minor),
			mcc = CASE WHEN mcc = '' THEN ? ELSE mcc END,
			sources = (sources & ~?) | ?,
			updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')
		WHERE id = ?`,
		row.AmountMinor, row.Currency, row.Currency, row.AmountMinor, row.Currency,
		row.OriginalAmountMinor, row.OriginalCurrency,
		sql.NullString{String: postedOrOccurred(row), Valid: true},
		store.SourceGap, row.OccurredAt, store.SourceGap, row.Description, store.SourceGap, row.Type, row.MerchantRaw, row.Counterparty, row.CounterpartyAccount,
		row.StatementRef, row.ImportKey, row.BalanceAfterMinor, row.MCC, store.SourceGap, store.SourceStatement, id)
	return err
}

// categorizeConfirmed picks a category for a confirmed capture that had none
// (a balance-check placeholder now knows its merchant).
func categorizeConfirmed(ctx context.Context, q store.Querier, eng *categorize.Engine, id int64) error {
	t, err := store.GetTransaction(ctx, q, id)
	if err != nil || t.CategoryID.Valid || t.CategoryOrigin == "user" {
		return err
	}
	if err := applyCategory(ctx, q, eng, &t); err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = ?, merchant_id = ? WHERE id = ?`,
		t.CategoryID, t.CategoryOrigin, t.MerchantID, id)
	return err
}

func postedOrOccurred(t *store.Transaction) string {
	if t.PostedAt.Valid {
		return t.PostedAt.String
	}
	return t.OccurredAt
}

// flagStalePending marks pending transactions that a statement covering their
// date should have contained (> 10 days before its end) as not_in_statement —
// usually a reversed card hold.
func flagStalePending(ctx context.Context, q store.Querier, accountID int64, from, to time.Time) (int, error) {
	if from.IsZero() {
		return 0, nil
	}
	cutoff := to.AddDate(0, 0, -staleAfterDays)
	if !cutoff.After(from) {
		return 0, nil
	}
	res, err := q.ExecContext(ctx, `UPDATE transactions SET status = 'not_in_statement',
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')
		WHERE account_id = ? AND status = 'pending' AND occurred_at >= ? AND occurred_at < ?`,
		accountID, store.FormatTime(from), store.FormatTime(cutoff))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
