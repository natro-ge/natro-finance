package ledger

import (
	"context"
	"database/sql"
	"testing"

	"tuxa.ge/finance/internal/store"
)

// A statement row that only got its merchant name from a capture: the
// category set on it is still learned, and reaches the next such payment.
func TestLearnOnCaptureNamedMerchant(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	acc, _, err := store.EnsureAccount(ctx, db, "BOG", "GE00BG••••0001", "GEL")
	if err != nil {
		t.Fatal(err)
	}
	// As addCaptureTo used to leave them: a name, no merchant.
	row := func(at string) int64 {
		tx := store.Transaction{AccountID: acc, OccurredAt: at, AmountMinor: -1250, Currency: "GEL",
			AmountGELMinor: sql.NullInt64{Int64: -1250, Valid: true}, Type: store.TypeOther, Description: "payment",
			Status: store.StatusConfirmed, Sources: store.SourceStatement}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE transactions SET merchant_raw = 'KIOSK 24' WHERE id = ?`, tx.ID); err != nil {
			t.Fatal(err)
		}
		return tx.ID
	}
	first := row("2026-11-02T10:00:00")
	gifts, _ := store.CategoryIDByName(ctx, db, "Gifts")
	if _, err := SetUserCategory(ctx, db, first, gifts, true); err != nil {
		t.Fatal(err)
	}
	var rules int
	db.QueryRow(`SELECT COUNT(*) FROM rules r JOIN merchants m ON m.normalized_name = r.pattern
		JOIN transactions t ON t.merchant_id = m.id WHERE r.origin = 'user' AND t.id = ?`, first).Scan(&rules)
	if rules != 1 {
		t.Fatalf("no rule learned (%d)", rules)
	}
	next := row("2026-11-20T10:00:00")
	if n, err := RepairUnlinkedMerchants(ctx, db); err != nil || n != 1 {
		t.Fatalf("repaired %d, %v", n, err)
	}
	if got := categoryOf(t, db, `t.id = ?`, next); got != "Gifts" {
		t.Errorf("next payment is %q", got)
	}
	if n, _ := RepairUnlinkedMerchants(ctx, db); n != 0 {
		t.Errorf("second run repaired %d", n)
	}
}
