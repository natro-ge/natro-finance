package ledger

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode"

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
	// A card payment in USD the statement books on the USD sub-account may
	// have been captured on the GEL account that funded it (fundingAccount).
	gel, err := gelSibling(ctx, q, t.AccountID)
	if err != nil {
		return 0, err
	}
	// Real-time captures, and balance-check placeholders for payments no
	// message mentioned.
	cands, err := store.QueryTransactions(ctx, q, `(account_id = ? OR (account_id = ? AND currency = ?))
		AND occurred_at >= ? AND occurred_at < ?
		AND (status = 'pending' OR (status = 'missing' AND amount_minor != 0 AND (sources & ?) != 0))
		ORDER BY occurred_at`, t.AccountID, gel, t.Currency, from, to, store.SourceGap)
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

// findStatementRow is findPendingMatch the other way round, for a capture
// that arrives after the statement covering it was imported (the phone was
// offline, or the message waited on the server): the statement row it
// describes, by the same rule, if no capture of its kind (seen) has claimed
// that row yet. Only accounts whose statement already reaches the capture's
// time are searched, so a capture is never folded into an earlier, similar
// payment.
func findStatementRow(ctx context.Context, q store.Querier, t *store.Transaction, seen int, claimed map[int64]bool) (int64, error) {
	if t.AmountMinor == 0 {
		return 0, nil
	}
	at, err := store.ParseTime(t.OccurredAt)
	if err != nil {
		return 0, err
	}
	// A USD payment captured on the GEL account that funded it is booked by
	// the statement on the USD sub-account.
	accID := t.AccountID
	if sib, err := currencySibling(ctx, q, accID, t.Currency); err != nil {
		return 0, err
	} else if sib != 0 {
		accID = sib
	}
	// Covered: a statement row or the statement's closing balance is later.
	var covered bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM transactions WHERE account_id = ?
		AND (sources & ?) != 0 AND COALESCE(posted_at, occurred_at) >= ?)
		OR EXISTS (SELECT 1 FROM balance_snapshots WHERE account_id = ? AND source = 'statement' AND at >= ?)`,
		accID, store.SourceStatement, t.OccurredAt, accID, t.OccurredAt).Scan(&covered); err != nil || !covered {
		return 0, err
	}
	cands, err := store.QueryTransactions(ctx, q, `account_id = ? AND occurred_at >= ? AND occurred_at < ?
		AND status = 'confirmed' AND (sources & ?) != 0 AND (sources & ?) = 0
		ORDER BY occurred_at`, accID, store.FormatTime(at.AddDate(0, 0, -matchDays)),
		store.FormatTime(at.AddDate(0, 0, matchDays+1)), store.SourceStatement, seen)
	if err != nil {
		return 0, err
	}
	capMerchant := categorize.Normalize(t.MerchantRaw)
	var best int64
	bestGap := time.Duration(1<<63 - 1)
	for _, c := range cands {
		if claimed[c.ID] || !amountsMatch(*t, c) || !merchantsCompatible(capMerchant, categorize.Normalize(c.MerchantRaw)) {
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

// statementPast says whether the account's imported statements run more
// than staleAfterDays past at: a capture from then that no statement row
// matched is a reversed hold (flagStalePending's rule).
func statementPast(ctx context.Context, q store.Querier, accID int64, at time.Time) (bool, error) {
	var past bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM balance_snapshots
		WHERE account_id = ? AND source = 'statement' AND at >= ?)`,
		accID, store.FormatTime(at.AddDate(0, 0, staleAfterDays))).Scan(&past)
	return past, err
}

// addCaptureTo records on a statement row that a capture saw it too. A
// merchant name only the capture had is linked, and the row categorized
// again by it (unless the owner chose its category), so a category learned
// for that merchant reaches it.
func addCaptureTo(ctx context.Context, q store.Querier, eng *categorize.Engine, id int64, bits int, merchant, card string) error {
	if _, err := q.ExecContext(ctx, `UPDATE transactions SET sources = sources | ?,
		merchant_raw = CASE WHEN merchant_raw = '' THEN ? ELSE merchant_raw END,
		card_last4 = CASE WHEN card_last4 = '' THEN ? ELSE card_last4 END,
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, bits, merchant, card, id); err != nil {
		return err
	}
	return linkMerchant(ctx, q, eng, id)
}

// linkMerchant links a transaction that has a merchant name but no merchant
// and re-runs its categorization.
func linkMerchant(ctx context.Context, q store.Querier, eng *categorize.Engine, id int64) error {
	t, err := store.GetTransaction(ctx, q, id)
	if err != nil || t.MerchantID.Valid || t.MerchantRaw == "" {
		return err
	}
	if err := applyCategory(ctx, q, eng, &t); err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE transactions SET merchant_id = ?, category_id = ?, category_origin = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
		t.MerchantID, t.CategoryID, t.CategoryOrigin, t.ID)
	return err
}

// RepairUnlinkedMerchants links rows that got a merchant name from a capture
// without being linked to the merchant (before addCaptureTo did it), so their
// category can be learned for the merchant. It returns how many it linked.
func RepairUnlinkedMerchants(ctx context.Context, db *store.DB) (int, error) {
	n := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		rows, err := store.QueryTransactions(ctx, tx, `merchant_raw != '' AND merchant_id IS NULL`)
		if err != nil {
			return err
		}
		for _, t := range rows {
			if err := linkMerchant(ctx, tx, eng, t.ID); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// RepairLateCaptures folds captures that were booked as new pending
// transactions although their statement was already in (see
// findStatementRow) into the statement rows they duplicate, and marks those
// their statement is well past without having them as not in the
// statement. A category the owner gave the capture moves to the statement
// row; captures tagged, split or shared by hand are left alone. It returns
// how many it changed; running it again changes nothing.
func RepairLateCaptures(ctx context.Context, db *store.DB) (int, error) {
	n := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		n, err = foldLateCaptures(ctx, tx, eng)
		return err
	})
	return n, err
}

// foldLateCaptures is RepairLateCaptures inside a database transaction. An
// import runs it too, for captures its rows didn't confirm because a closer
// capture of the same payment (another channel) took the row.
func foldLateCaptures(ctx context.Context, tx *sql.Tx, eng *categorize.Engine) (int, error) {
	n := 0
	err := func() error {
		ts, err := store.QueryTransactions(ctx, tx, `status = 'pending' AND (sources & ?) = 0 AND amount_minor != 0
			AND id NOT IN (SELECT transaction_id FROM transaction_tags)
			AND id NOT IN (SELECT transaction_id FROM splits)
			AND id NOT IN (SELECT transaction_id FROM shares)
			ORDER BY occurred_at, id`, store.SourceStatement)
		if err != nil {
			return err
		}
		claimed := map[int64]bool{}
		var unpaired []time.Time
		for i := range ts {
			t := &ts[i]
			id, err := findStatementRow(ctx, tx, t, t.Sources, claimed)
			if err != nil {
				return err
			}
			if id == 0 {
				continue
			}
			claimed[id] = true
			if err := addCaptureTo(ctx, tx, eng, id, t.Sources, t.MerchantRaw, t.CardLast4); err != nil {
				return err
			}
			if t.CategoryOrigin == "user" {
				if _, err := tx.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = 'user'
					WHERE id = ? AND category_origin != 'user'`, t.CategoryID, id); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `UPDATE raw_events SET transaction_id = ? WHERE transaction_id = ?`, id, t.ID); err != nil {
				return err
			}
			if t.TransferPairID.Valid {
				if p, err := store.GetTransaction(ctx, tx, t.TransferPairID.Int64); err == nil {
					if at, err := store.ParseTime(p.OccurredAt); err == nil {
						unpaired = append(unpaired, at)
					}
				}
			}
			if err := deleteTx(ctx, tx, t.ID); err != nil {
				return err
			}
			n++
		}
		// The rest that their statement is already well past: reversed holds.
		for i := range ts {
			t := &ts[i]
			at, err := store.ParseTime(t.OccurredAt)
			if err != nil {
				continue
			}
			past, err := statementPast(ctx, tx, t.AccountID, at)
			if err != nil {
				return err
			}
			if !past {
				continue
			}
			r, err := tx.ExecContext(ctx, `UPDATE transactions SET status = 'not_in_statement',
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ? AND status = 'pending'`, t.ID)
			if err != nil {
				return err
			}
			if k, _ := r.RowsAffected(); k > 0 {
				n++
			}
		}
		if len(unpaired) == 0 {
			return nil
		}
		// What a removed capture was paired with may pair with something else now.
		from, to := unpaired[0], unpaired[0]
		for _, at := range unpaired {
			if at.Before(from) {
				from = at
			}
			if at.After(to) {
				to = at
			}
		}
		_, err = detectTransfers(ctx, tx, eng, from, to)
		return err
	}()
	return n, err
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

// merchantsCompatible is lenient: unknown on either side is fine, and so are
// names in different scripts (BoG's SMS says "Rustavi, BUS: N1", its
// statement "რუსთავის ავტობუსი"); otherwise one normalized name must contain
// the other's first word.
func merchantsCompatible(a, b string) bool {
	if a == "" || b == "" || a == b || isGeorgian(a) != isGeorgian(b) {
		return true
	}
	fa, fb := strings.Fields(a)[0], strings.Fields(b)[0]
	if categorize.ContainsWord(b, fa) || categorize.ContainsWord(a, fb) {
		return true
	}
	// Punctuation aside: "MCDONALD'S" and "MCDONALDS.GE".
	sa, sb := lettersOnly(fa), lettersOnly(fb)
	if len(sa) > len(sb) {
		sa, sb = sb, sa
	}
	return len(sa) >= 4 && strings.HasPrefix(sb, sa)
}

func lettersOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, s)
}

// confirmPending upgrades a pending transaction with the statement's final data.
func confirmPending(ctx context.Context, q store.Querier, id int64, row *store.Transaction) error {
	_, err := q.ExecContext(ctx, `UPDATE transactions SET
			status = 'confirmed', account_id = ?,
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
		row.AccountID, row.AmountMinor, row.Currency, row.Currency, row.AmountMinor, row.Currency,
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

// isGeorgian says whether s has any letter in Georgian script.
func isGeorgian(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Georgian, r) })
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
