// Package ledger turns parsed rows into transactions: statement import,
// reconciliation with real-time captures, own-transfer detection and
// (re)categorization.
package ledger

import (
	"context"
	"database/sql"
	"fmt"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
)

// applyCategory normalizes the merchant, links it, and picks a category for t
// (unless the user or transfer detection already decided).
func applyCategory(ctx context.Context, q store.Querier, eng *categorize.Engine, t *store.Transaction) error {
	var merchantCat, aiCat int64
	normalized := ""
	if t.MerchantRaw != "" {
		normalized = categorize.Normalize(t.MerchantRaw)
		m, err := store.EnsureMerchant(ctx, q, normalized)
		if err != nil {
			return err
		}
		t.MerchantID = sql.NullInt64{Int64: m.ID, Valid: true}
		if m.CategoryID.Valid {
			merchantCat = m.CategoryID.Int64
		}
		if m.AICategoryID.Valid {
			aiCat = m.AICategoryID.Int64
		}
	}
	if t.CategoryOrigin == "user" {
		return nil
	}
	if t.IsInternalTransfer {
		if id := eng.CategoryID(store.CatInternal); id != 0 {
			t.CategoryID = sql.NullInt64{Int64: id, Valid: true}
			t.CategoryOrigin = "transfer"
		}
		return nil
	}
	charge, ccy := store.ChargeOf(*t)
	res := eng.Categorize(categorize.Input{
		MerchantID:         t.MerchantID.Int64,
		ChargeAmount:       charge,
		ChargeCurrency:     ccy,
		Merchant:           normalized,
		Description:        t.Description,
		Counterparty:       t.Counterparty,
		Type:               t.Type,
		Amount:             t.AmountMinor,
		MerchantCategoryID: merchantCat,
		MCC:                t.MCC,
		AICategoryID:       aiCat,
	})
	t.CategoryID = sql.NullInt64{Int64: res.CategoryID, Valid: res.CategoryID != 0}
	t.CategoryOrigin = res.Origin
	return nil
}

// Recategorize re-runs categorization on every transaction whose category was
// chosen automatically. It returns how many changed.
func Recategorize(ctx context.Context, db *store.DB) (int, error) {
	changed := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		txs, err := store.QueryTransactions(ctx, tx, `category_origin NOT IN ('user')`)
		if err != nil {
			return err
		}
		for i := range txs {
			t := &txs[i]
			before, beforeOrigin, beforeMerchant := t.CategoryID, t.CategoryOrigin, t.MerchantID
			if err := applyCategory(ctx, tx, eng, t); err != nil {
				return err
			}
			if before == t.CategoryID && beforeOrigin == t.CategoryOrigin && beforeMerchant == t.MerchantID {
				continue
			}
			if _, err := tx.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = ?, merchant_id = ?,
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
				t.CategoryID, t.CategoryOrigin, t.MerchantID, t.ID); err != nil {
				return fmt.Errorf("update %d: %w", t.ID, err)
			}
			if before != t.CategoryID {
				changed++
			}
		}
		return nil
	})
	return changed, err
}
