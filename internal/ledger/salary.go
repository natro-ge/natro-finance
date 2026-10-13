package ledger

import (
	"context"
	"database/sql"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// ApplySalaryAccounts re-labels money arriving from the owner's salary
// accounts (untracked accounts in their name where the employer pays, e.g. at
// Liberty Bank) as salary instead of an own transfer, and reverts rows whose
// account was removed from the setting. It returns how many rows changed.
func ApplySalaryAccounts(ctx context.Context, db *store.DB) (int, error) {
	var n int
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		n, err = applySalaryAccounts(ctx, tx, eng)
		return err
	})
	return n, err
}

func applySalaryAccounts(ctx context.Context, q store.Querier, eng *categorize.Engine) (int, error) {
	salary, err := store.SalaryAccounts(ctx, q)
	if err != nil {
		return 0, err
	}
	owners, err := store.OwnerNames(ctx, q)
	if err != nil {
		return 0, err
	}
	isOwner := func(name string) bool {
		name = textutil.Fold(name)
		for _, o := range owners {
			if name != "" && (name == o || categorize.ContainsWord(name, o)) {
				return true
			}
		}
		return false
	}

	txs, err := store.QueryTransactions(ctx, q, `amount_minor > 0 AND counterparty_account != ''
		AND internal_origin = 'auto' AND type IN ('transfer_in', 'salary')`)
	if err != nil {
		return 0, err
	}
	changed := 0
	for i := range txs {
		t := &txs[i]
		switch {
		case salary[t.CounterpartyAccount] && (t.Type != store.TypeSalary || t.IsInternalTransfer):
			if t.TransferPairID.Valid { // the other side (if that account was ever imported) is no longer a pair
				if _, err := q.ExecContext(ctx, `UPDATE transactions SET transfer_pair_id = NULL WHERE id = ?`, t.TransferPairID.Int64); err != nil {
					return changed, err
				}
			}
			t.Type, t.IsInternalTransfer, t.TransferPairID = store.TypeSalary, false, sql.NullInt64{}
		case !salary[t.CounterpartyAccount] && t.Type == store.TypeSalary && isOwner(t.Counterparty):
			// Was a salary account, isn't any more: back to an own transfer.
			t.Type = store.TypeTransferIn
			t.IsInternalTransfer = true
		default:
			continue
		}
		if t.CategoryOrigin == "transfer" || t.CategoryOrigin == "type" {
			t.CategoryOrigin = "none"
		}
		if err := applyCategory(ctx, q, eng, t); err != nil {
			return changed, err
		}
		if _, err := q.ExecContext(ctx, `UPDATE transactions SET type = ?, is_internal_transfer = ?, transfer_pair_id = ?,
			category_id = ?, category_origin = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
			t.Type, t.IsInternalTransfer, t.TransferPairID, t.CategoryID, t.CategoryOrigin, t.ID); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}
