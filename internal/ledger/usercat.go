package ledger

import (
	"context"
	"database/sql"

	"tuxa.ge/finance/internal/categorize"

	"tuxa.ge/finance/internal/store"
)

// SetUserCategory records the user's category for a transaction. With learn,
// it also creates a rule for the merchant (or, for transfers, the
// counterparty) and re-categorizes everything that rule covers, so the same
// fix is never needed twice (PLAN.md principle 4). It returns how many other
// transactions changed.
func SetUserCategory(ctx context.Context, db *store.DB, txID int64, categoryID int64, learn bool) (int, error) {
	t, err := store.GetTransaction(ctx, db, txID)
	if err != nil {
		return 0, err
	}
	// A merchant name a capture added without linking it: link it, so the
	// category can be learned for the merchant.
	if !t.MerchantID.Valid && t.MerchantRaw != "" {
		eng, err := categorize.Load(ctx, db)
		if err != nil {
			return 0, err
		}
		if err := linkMerchant(ctx, db, eng, txID); err != nil {
			return 0, err
		}
		if t, err = store.GetTransaction(ctx, db, txID); err != nil {
			return 0, err
		}
	}
	cat := sql.NullInt64{Int64: categoryID, Valid: categoryID > 0}
	if err := store.SetCategory(ctx, db, txID, cat, "user"); err != nil {
		return 0, err
	}
	if !learn || !cat.Valid {
		return 0, nil
	}
	var rule store.Rule
	switch {
	case t.MerchantID.Valid:
		var name string
		if err := db.QueryRowContext(ctx, `SELECT normalized_name FROM merchants WHERE id = ?`, t.MerchantID.Int64).Scan(&name); err != nil {
			return 0, err
		}
		rule = store.Rule{Field: "merchant", MatchType: "equals", Pattern: name, CategoryID: categoryID, Origin: "user"}
		if err := store.SetMerchantCategory(ctx, db, t.MerchantID.Int64, categoryID, true); err != nil {
			return 0, err
		}
	case t.Counterparty != "":
		rule = store.Rule{Field: "counterparty", MatchType: "equals", Pattern: t.Counterparty, CategoryID: categoryID, Origin: "user"}
	default:
		return 0, nil
	}
	if _, err := store.UpsertRule(ctx, db, rule); err != nil {
		return 0, err
	}
	return Recategorize(ctx, db)
}
