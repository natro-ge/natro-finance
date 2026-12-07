package ledger

import (
	"context"
	"testing"
	"time"

	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// bogUSD sets up BoG with GEL and USD rows of one account, the USD row
// holding 9.00 as of 1 Dec, and returns the two account ids.
func bogUSD(t *testing.T) (*store.DB, int64, int64) {
	t.Helper()
	ctx := context.Background()
	db := openDB(t)
	if _, err := Import(ctx, db, mustParse(t, parse.FixtureBOG())); err != nil {
		t.Fatal(err)
	}
	var gel int64
	var iban string
	if err := db.QueryRowContext(ctx, `SELECT id, iban_masked FROM accounts WHERE bank = 'BOG' AND currency = 'GEL'`).Scan(&gel, &iban); err != nil {
		t.Fatal(err)
	}
	var usd int64
	if err := db.QueryRowContext(ctx, `SELECT id FROM accounts WHERE bank = 'BOG' AND currency = 'USD'`).Scan(&usd); err != nil {
		res, err := db.ExecContext(ctx, `INSERT INTO accounts (bank, iban_masked, currency, name) VALUES ('BOG', ?, 'USD', 'BoG USD')`, iban)
		if err != nil {
			t.Fatal(err)
		}
		usd, _ = res.LastInsertId()
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO balance_snapshots (account_id, at, balance_minor, source) VALUES (?, '2026-12-01T13:20:05', 900, 'manual')`, usd); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{gel, usd} {
		if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO cards (account_id, last4) VALUES (?, '2567')`, id); err != nil {
			t.Fatal(err)
		}
	}
	return db, gel, usd
}

func usdPayment(src string, at time.Time, amount int64) *parse.Event {
	return &parse.Event{Source: src, At: at, Amount: amount, Currency: "USD", Type: store.TypePurchase, Merchant: "SHOP", CardLast4: "2567"}
}

func TestForeignPaymentFundedFromGEL(t *testing.T) {
	ctx := context.Background()
	db, gel, usd := bogUSD(t)
	at := time.Date(2026, 12, 3, 18, 0, 0, 0, store.Tbilisi)
	// 0.15 fits in the 9.00 the USD row holds.
	small, err := AddRealtime(ctx, db, usdPayment("bog_sms", at, -15))
	if err != nil {
		t.Fatal(err)
	}
	// 23.60 doesn't: the bank paid it from GEL.
	big, err := AddRealtime(ctx, db, usdPayment("bog_sms", at.Add(time.Hour), -2360))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := store.GetTransaction(ctx, db, small.TxID)
	b, _ := store.GetTransaction(ctx, db, big.TxID)
	if s.AccountID != usd || b.AccountID != gel {
		t.Fatalf("small on %d (want USD %d), big on %d (want GEL %d)", s.AccountID, usd, b.AccountID, gel)
	}
	// The push of the big one, 6 minutes later, joins it on GEL.
	push, err := AddRealtime(ctx, db, usdPayment("bog_push", at.Add(time.Hour+6*time.Minute), -2360))
	if err != nil || push.Created || push.TxID != big.TxID {
		t.Fatalf("push 6 min later = %+v, %v", push, err)
	}
	// The push of the small one, 89 minutes late, joins it on USD.
	push, err = AddRealtime(ctx, db, usdPayment("bog_push", at.Add(89*time.Minute), -15))
	if err != nil || push.Created || push.TxID != small.TxID {
		t.Fatalf("push 89 min later = %+v, %v", push, err)
	}
}

func TestRepairForeignCaptures(t *testing.T) {
	ctx := context.Background()
	db, gel, usd := bogUSD(t)
	at := time.Date(2026, 12, 3, 18, 0, 0, 0, store.Tbilisi)
	// Booked the old way: all on USD, SMS and push as two rows.
	ins := func(at time.Time, amount int64, bits int) int64 {
		tx := store.Transaction{AccountID: usd, OccurredAt: store.FormatTime(at), AmountMinor: amount, Currency: "USD",
			Type: store.TypePurchase, Status: store.StatusPending, Sources: bits}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
		return tx.ID
	}
	smallSMS := ins(at, -15, store.SourceBOGSMS)
	ins(at.Add(89*time.Minute), -15, store.SourceBOGPush)
	bigSMS := ins(at.Add(3*time.Hour), -18877, store.SourceBOGSMS|store.SourceBOGPush)
	ins(at.Add(4*time.Hour), -2360, store.SourceBOGSMS)
	ins(at.Add(4*time.Hour+6*time.Minute), -2360, store.SourceBOGPush)

	merged, moved, err := RepairForeignCaptures(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if merged != 2 || moved != 2 {
		t.Fatalf("merged %d moved %d, want 2 and 2", merged, moved)
	}
	var n int
	db.QueryRowContext(ctx, `SELECT COUNT(*) FROM transactions WHERE account_id = ? AND status = 'pending'`, usd).Scan(&n)
	s, _ := store.GetTransaction(ctx, db, smallSMS)
	b, _ := store.GetTransaction(ctx, db, bigSMS)
	if n != 1 || s.AccountID != usd || s.Sources != store.SourceBOGSMS|store.SourceBOGPush || b.AccountID != gel {
		t.Errorf("after repair: %d on USD, small %+v, big on %d", n, s, b.AccountID)
	}
	// Running it again changes nothing.
	if merged, moved, err := RepairForeignCaptures(ctx, db); err != nil || merged+moved != 0 {
		t.Errorf("second run: %d %d %v", merged, moved, err)
	}
}
