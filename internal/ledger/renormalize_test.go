package ledger

import (
	"context"
	"database/sql"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func TestRenormalizeMerchants(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	acc, _, _ := store.EnsureAccount(ctx, db, "TBC", "GE00TB••••0001", "USD")
	ent, _ := store.CategoryIDByName(ctx, db, "Entertainment")
	// What the old normalization stored: one merchant per invoice reference.
	var ids []int64
	for _, raw := range []string{"SPOTIFY P1A2B3C", "SPOTIFY P4D5E6F", "SPOTIFY AB"} {
		db.Exec(`INSERT INTO merchants (normalized_name) VALUES (?)`, raw)
		var mid int64
		db.QueryRow(`SELECT id FROM merchants WHERE normalized_name = ?`, raw).Scan(&mid)
		ids = append(ids, mid)
		tx := store.Transaction{AccountID: acc, OccurredAt: "2026-09-10T00:00:00", AmountMinor: -299, Currency: "USD",
			Type: store.TypePurchase, MerchantRaw: raw, MerchantID: sql.NullInt64{Int64: mid, Valid: true},
			Status: store.StatusConfirmed, Sources: store.SourceStatement}
		store.InsertTransaction(ctx, db, &tx)
	}
	store.SetMerchantCategory(ctx, db, ids[0], ent, true)
	store.UpsertRule(ctx, db, store.Rule{Field: "merchant", MatchType: "equals", Pattern: "SPOTIFY P1A2B3C", CategoryID: ent, Origin: "user"})
	db.Exec(`INSERT INTO recurring (match_key, name, merchant_id, typical_amount_minor, currency, period, first_seen, last_seen,
		next_expected, status) VALUES (?, 'SPOTIFY P1A2B3C', ?, 299, 'USD', 'monthly', '2026-08-10', '2026-09-10', '2026-10-10', 'confirmed')`,
		"m:"+store.Itoa(ids[0]), ids[0])

	n, err := RenormalizeMerchants(ctx, db)
	if err != nil || n != 3 {
		t.Fatalf("moved %d, %v", n, err)
	}
	var merchants, distinct int
	db.QueryRow(`SELECT COUNT(*) FROM merchants WHERE normalized_name LIKE 'SPOTIFY%'`).Scan(&merchants)
	db.QueryRow(`SELECT COUNT(DISTINCT merchant_id) FROM transactions`).Scan(&distinct)
	if merchants != 1 || distinct != 1 {
		t.Errorf("merchants %d, distinct links %d", merchants, distinct)
	}
	if got := categoryOf(t, db, `t.merchant_raw = 'SPOTIFY P4D5E6F'`); got != "Entertainment" {
		t.Errorf("category = %q", got)
	}
	var pattern, key string
	db.QueryRow(`SELECT pattern FROM rules WHERE origin = 'user'`).Scan(&pattern)
	db.QueryRow(`SELECT match_key FROM recurring`).Scan(&key)
	var spotify int64
	db.QueryRow(`SELECT id FROM merchants WHERE normalized_name = 'SPOTIFY'`).Scan(&spotify)
	if pattern != "SPOTIFY" || key != "m:"+store.Itoa(spotify) {
		t.Errorf("rule %q, recurring key %q", pattern, key)
	}
	if n, _ := RenormalizeMerchants(ctx, db); n != 0 {
		t.Errorf("second run moved %d", n)
	}
}
