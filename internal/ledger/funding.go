package ledger

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// channelWindow is how far apart the same bank's SMS and app notification of
// one payment can arrive: BoG's push sometimes comes an hour or more after
// the SMS, far outside mergeWindow.
const channelWindow = 2 * time.Hour

// otherChannel is the same bank's other capture channel (SMS ↔ app push).
func otherChannel(bit int) int {
	switch bit {
	case store.SourceBOGSMS:
		return store.SourceBOGPush
	case store.SourceBOGPush:
		return store.SourceBOGSMS
	case store.SourceTBCSMS:
		return store.SourceTBCPush
	case store.SourceTBCPush:
		return store.SourceTBCSMS
	}
	return 0
}

// findOtherChannel finds the same payment seen only by the bank's other
// channel: same account, amount and currency within channelWindow.
func findOtherChannel(ctx context.Context, q store.Querier, accID int64, ev *parse.Event, bit int) (int64, error) {
	other := otherChannel(bit)
	if other == 0 || ev.Amount == 0 {
		return 0, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM transactions
		WHERE account_id = ? AND amount_minor = ? AND currency = ? AND sources = ?
		  AND occurred_at >= ? AND occurred_at <= ? AND status IN ('pending', 'confirmed')
		ORDER BY ABS(julianday(occurred_at) - julianday(?)) LIMIT 1`,
		accID, ev.Amount, firstNonEmpty(ev.Currency, "GEL"), other,
		store.FormatTime(ev.At.Add(-channelWindow)), store.FormatTime(ev.At.Add(channelWindow)),
		store.FormatTime(ev.At)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// gelSibling is the GEL row of the same bank account as accID (a
// multi-currency account has one row per currency), or 0.
func gelSibling(ctx context.Context, q store.Querier, accID int64) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT a2.id FROM accounts a
		JOIN accounts a2 ON a2.bank = a.bank AND a2.iban_masked = a.iban_masked AND a2.currency = 'GEL'
		WHERE a.id = ? AND a.currency != 'GEL' AND a.bank != 'CASH' AND a.iban_masked != ''`, accID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// currencySibling is the row of the same bank account as accID in currency
// ccy (accID itself when that is its currency), or 0.
func currencySibling(ctx context.Context, q store.Querier, accID int64, ccy string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT a2.id FROM accounts a
		JOIN accounts a2 ON a2.bank = a.bank AND a2.iban_masked = a.iban_masked AND a2.currency = ?
		WHERE a.id = ? AND a.bank != 'CASH' AND (a.iban_masked != '' OR a2.id = a.id)`, ccy, accID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// fundingAccount is the account a card payment is really charged to. A
// payment in USD goes to the USD sub-account only while that holds enough:
// otherwise the bank converts it from the GEL account, and booking it on the
// sub-account would drive that negative while GEL never drops.
func fundingAccount(ctx context.Context, q store.Querier, accID int64, ev *parse.Event) (int64, error) {
	if ev.Amount >= 0 || ev.Declined {
		return accID, nil
	}
	gel, err := gelSibling(ctx, q, accID)
	if err != nil || gel == 0 {
		return accID, err
	}
	b, err := networth.Load(ctx, q)
	if err != nil {
		return 0, err
	}
	if bal, ok := b.Balance(accID); ok && bal+ev.Amount >= 0 {
		return accID, nil
	}
	return gel, nil
}

// RepairForeignCaptures fixes captures booked before fundingAccount and
// channelWindow existed: the same payment from SMS and push an hour apart
// becomes one, and card payments that drove a currency sub-account below
// zero move to the GEL account that paid them.
func RepairForeignCaptures(ctx context.Context, db *store.DB) (merged, moved int, err error) {
	err = db.InTx(ctx, func(tx *sql.Tx) error {
		// 1. One payment, two channels.
		rows, err := tx.QueryContext(ctx, `SELECT a.id, b.id, b.sources FROM transactions a
			JOIN transactions b ON b.account_id = a.account_id AND b.amount_minor = a.amount_minor
			  AND b.currency = a.currency AND b.id != a.id
			  AND b.occurred_at >= a.occurred_at AND julianday(b.occurred_at) - julianday(a.occurred_at) <= ?
			WHERE a.status = 'pending' AND b.status = 'pending' AND a.amount_minor != 0
			  AND ((a.sources = ? AND b.sources = ?) OR (a.sources = ? AND b.sources = ?)
			    OR (a.sources = ? AND b.sources = ?) OR (a.sources = ? AND b.sources = ?))
			  AND b.transfer_pair_id IS NULL
			  AND NOT EXISTS (SELECT 1 FROM splits s WHERE s.transaction_id = b.id)
			  AND NOT EXISTS (SELECT 1 FROM transaction_tags g WHERE g.transaction_id = b.id)
			  AND NOT EXISTS (SELECT 1 FROM shares h WHERE h.transaction_id = b.id OR h.repaid_by = b.id)
			ORDER BY a.occurred_at, b.occurred_at`, channelWindow.Hours()/24,
			store.SourceBOGSMS, store.SourceBOGPush, store.SourceBOGPush, store.SourceBOGSMS,
			store.SourceTBCSMS, store.SourceTBCPush, store.SourceTBCPush, store.SourceTBCSMS)
		if err != nil {
			return err
		}
		type pair struct {
			keep, drop int64
			bits       int
		}
		var pairs []pair
		used := map[int64]bool{}
		for rows.Next() {
			var p pair
			if err := rows.Scan(&p.keep, &p.drop, &p.bits); err != nil {
				rows.Close()
				return err
			}
			if used[p.keep] || used[p.drop] {
				continue
			}
			used[p.keep], used[p.drop] = true, true
			pairs = append(pairs, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, p := range pairs {
			if _, err := tx.ExecContext(ctx, `UPDATE transactions SET sources = sources | ?,
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, p.bits, p.keep); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE raw_events SET transaction_id = ? WHERE transaction_id = ?`, p.keep, p.drop); err != nil {
				return err
			}
			if err := deleteTx(ctx, tx, p.drop); err != nil {
				return err
			}
			merged++
		}

		// 2. Sub-accounts below zero: the latest capture-only payments move
		// to GEL until the sub-account isn't negative.
		accs, err := store.Accounts(ctx, tx)
		if err != nil {
			return err
		}
		for _, a := range accs {
			gel, err := gelSibling(ctx, tx, a.ID)
			if err != nil {
				return err
			}
			if gel == 0 {
				continue
			}
			for {
				b, err := networth.Load(ctx, tx)
				if err != nil {
					return err
				}
				bal, ok := b.Balance(a.ID)
				if !ok || bal >= 0 {
					break
				}
				var id int64
				err = tx.QueryRowContext(ctx, `SELECT id FROM transactions
					WHERE account_id = ? AND status IN ('pending', 'missing') AND amount_minor < 0
					  AND (sources & ?) = 0 AND (sources & ?) != 0 AND type = ? AND transfer_pair_id IS NULL
					ORDER BY occurred_at DESC, id DESC LIMIT 1`,
					a.ID, store.SourceStatement|store.SourceManual|store.SourceCash,
					store.SourceTBCSMS|store.SourceBOGSMS|store.SourceBOGPush|store.SourceTBCPush|store.SourceGWallet,
					store.TypePurchase).Scan(&id)
				if errors.Is(err, sql.ErrNoRows) {
					break
				}
				if err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE transactions SET account_id = ?,
					updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, gel, id); err != nil {
					return err
				}
				moved++
			}
		}
		return nil
	})
	return merged, moved, err
}
