package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func TestRawTemplatesHideNames(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "f.db")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	acc, _, _ := store.EnsureAccount(ctx, db, "BOG", "GE00BG0000000000000001", "GEL")
	tx := store.Transaction{AccountID: acc, OccurredAt: "2026-10-01T10:00:00", AmountMinor: 4000, Currency: "GEL",
		Type: store.TypeTransferIn, Counterparty: "NINO FRIEND", Status: store.StatusConfirmed,
		AmountGELMinor: sql.NullInt64{Int64: 4000, Valid: true}}
	store.InsertTransaction(ctx, db, &tx)
	store.EnsureMerchant(ctx, db, "CAFE LITERA")
	for i, body := range []string{"Payment 12.50 GEL\nCAFE LITERA", "Payment 3.00 GEL\nCAFE LITERA", "Transfer from NINO FRIEND\n40.00 GEL"} {
		for j := 0; j < 3; j++ {
			if _, err := db.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, sender_or_package, body)
				VALUES (?, '2026-10-14T10:00:00', 'bog_push', 'ge.bog.mobilebank', ?)`, string(rune('a'+i))+string(rune('a'+j)), body); err != nil {
				t.Fatal(err)
			}
		}
	}
	db.Close()

	out, err := rawTemplates(path, "bog_push,gwallet", 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"NINO", "FRIEND", "LITERA", "12.50"} {
		if strings.Contains(out, leak) {
			t.Errorf("output shows %q:\n%s", leak, out)
		}
	}
	for _, want := range []string{"bog_push from ge.bog.mobilebank", "Payment ‹amt› GEL ⏎ ▢", "Transfer from ▢"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}
