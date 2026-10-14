package ledger

import (
	"context"
	"database/sql"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// RepairCardConversions re-reads statement rows that an older parser booked
// as currency exchanges between own accounts although they were card
// payments the bank converted (BoG notes the conversion rate in a payment's
// text) or the fee for that conversion. They were left out of spending.
// Rows the owner marked by hand are left alone; a pairing transfer detection
// made with another exchange leg is undone and that leg paired again.
// It returns how many rows changed; running it again changes nothing.
func RepairCardConversions(ctx context.Context, db *store.DB) (int, error) {
	n := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		ts, err := store.QueryTransactions(ctx, tx, `type = 'fx_exchange' AND (sources & ?) != 0
			AND internal_origin = 'auto' AND description LIKE '%MCC%'`, store.SourceStatement)
		if err != nil {
			return err
		}
		var unpaired []time.Time // partners freed to pair again
		for i := range ts {
			t := &ts[i]
			r := parse.Reread(t.Description, t.Currency, t.AmountMinor)
			if r.Type == store.TypeFX {
				continue
			}
			// Paired as one leg of an exchange: undo that if transfer detection
			// made the pair from another exchange leg.
			if t.TransferPairID.Valid {
				p, err := store.GetTransaction(ctx, tx, t.TransferPairID.Int64)
				if err != nil {
					return err
				}
				if p.Type != store.TypeFX || p.InternalOrigin != "auto" {
					continue
				}
				if _, err := tx.ExecContext(ctx, `UPDATE transactions SET transfer_pair_id = NULL WHERE id IN (?, ?)`, t.ID, p.ID); err != nil {
					return err
				}
				if at, err := store.ParseTime(p.OccurredAt); err == nil {
					unpaired = append(unpaired, at)
				}
			}
			t.Type, t.MerchantRaw, t.MerchantID = r.Type, r.Merchant, sql.NullInt64{}
			t.MCC, t.CardLast4 = firstNonEmpty(t.MCC, r.MCC), firstNonEmpty(t.CardLast4, r.CardLast4)
			t.IsInternalTransfer = false
			if t.CategoryOrigin != "user" {
				t.CategoryID, t.CategoryOrigin = sql.NullInt64{}, "none"
			}
			if err := applyCategory(ctx, tx, eng, t); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE transactions SET type = ?, merchant_raw = ?, merchant_id = ?, mcc = ?,
				card_last4 = ?, is_internal_transfer = 0, category_id = ?, category_origin = ?,
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
				t.Type, t.MerchantRaw, t.MerchantID, t.MCC, t.CardLast4, t.CategoryID, t.CategoryOrigin, t.ID); err != nil {
				return err
			}
			if err := learnCards(ctx, tx, t.AccountID, t.CardLast4); err != nil {
				return err
			}
			n++
		}
		for _, at := range unpaired {
			if _, err := detectTransfers(ctx, tx, eng, at, at); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}
