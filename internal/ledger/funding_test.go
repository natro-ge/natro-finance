package ledger

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"tuxa.ge/finance/internal/categorize"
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

// A USD card payment stays on the USD sub-account even when that goes
// below zero: BoG shows it there until it settles.
func TestForeignPaymentOnSubAccount(t *testing.T) {
	ctx := context.Background()
	db, _, usd := bogUSD(t)
	at := time.Date(2026, 12, 3, 18, 0, 0, 0, store.Tbilisi)
	// 0.15 fits in the 9.00 the USD row holds.
	small, err := AddRealtime(ctx, db, usdPayment("bog_sms", at, -15))
	if err != nil {
		t.Fatal(err)
	}
	// 23.60 doesn't fit; BoG still holds it on USD.
	big, err := AddRealtime(ctx, db, usdPayment("bog_sms", at.Add(time.Hour), -2360))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := store.GetTransaction(ctx, db, small.TxID)
	b, _ := store.GetTransaction(ctx, db, big.TxID)
	if s.AccountID != usd || b.AccountID != usd {
		t.Fatalf("small on %d, big on %d (want USD %d)", s.AccountID, b.AccountID, usd)
	}
	// The push of the big one, 6 minutes later, joins it.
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
	// Booked the old way: SMS and push as two rows, and big ones on GEL.
	ins := func(at time.Time, amount int64, bits int) int64 {
		acc := usd
		if amount < -1000 {
			acc = gel
		}
		tx := store.Transaction{AccountID: acc, OccurredAt: store.FormatTime(at), AmountMinor: amount, Currency: "USD",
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
	if n != 3 || s.AccountID != usd || s.Sources != store.SourceBOGSMS|store.SourceBOGPush || b.AccountID != usd {
		t.Errorf("after repair: %d on USD, small %+v, big on %d", n, s, b.AccountID)
	}
	// Running it again changes nothing.
	if merged, moved, err := RepairForeignCaptures(ctx, db); err != nil || merged+moved != 0 {
		t.Errorf("second run: %d %d %v", merged, moved, err)
	}
}

// A statement row books a USD payment on the USD sub-account and a bus fare
// under its Georgian name; the captures of them (the USD one on the GEL
// account that funded it, the fare under BoG's Latin SMS name) are those
// rows, not more spending.
func TestStatementRowsAbsorbCaptures(t *testing.T) {
	ctx := context.Background()
	db, gel, usd := bogUSD(t)
	shopping, _ := store.CategoryIDByName(ctx, db, "Shopping")
	ins := func(tr store.Transaction) int64 {
		if err := store.InsertTransaction(ctx, db, &tr); err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	capUSD := ins(store.Transaction{AccountID: gel, OccurredAt: "2026-12-03T17:49:25", AmountMinor: -5399, Currency: "USD",
		Type: store.TypePurchase, MerchantRaw: "SHOP", Status: store.StatusPending, Sources: store.SourceBOGSMS | store.SourceBOGPush,
		CategoryID: sql.NullInt64{Int64: shopping, Valid: true}, CategoryOrigin: "user"})
	capBus := ins(store.Transaction{AccountID: gel, OccurredAt: "2026-12-03T08:23:52", AmountMinor: -50, Currency: "GEL",
		Type: store.TypePurchase, MerchantRaw: "Rustavi, BUS: N1", Status: store.StatusPending, Sources: store.SourceBOGSMS})
	rowUSD := ins(store.Transaction{AccountID: usd, OccurredAt: "2026-12-03T21:49:00", AmountMinor: -5399, Currency: "USD",
		Type: store.TypePurchase, MerchantRaw: "მაღაზია", Status: store.StatusConfirmed, Sources: store.SourceStatement})
	rowBus := ins(store.Transaction{AccountID: gel, OccurredAt: "2026-12-03T08:22:57", AmountMinor: -50, Currency: "GEL",
		Type: store.TypePurchase, MerchantRaw: "რუსთავის ავტობუსი", Status: store.StatusConfirmed, Sources: store.SourceStatement})

	// The fare is the GEL statement's last row, a minute before its capture:
	// the statement's closing balance says it reaches past it.
	if _, err := db.ExecContext(ctx, `INSERT INTO balance_snapshots (account_id, at, balance_minor, source)
		VALUES (?, '2026-12-03T23:59:59', 0, 'statement')`, gel); err != nil {
		t.Fatal(err)
	}
	n, err := RepairLateCaptures(ctx, db)
	if err != nil || n != 2 {
		t.Fatalf("repair = %d, %v", n, err)
	}
	for _, id := range []int64{capUSD, capBus} {
		if _, err := store.GetTransaction(ctx, db, id); err == nil {
			t.Errorf("capture %d still there", id)
		}
	}
	u, _ := store.GetTransaction(ctx, db, rowUSD)
	if u.Sources&store.SourceBOGSMS == 0 || u.CategoryID.Int64 != shopping || u.CategoryOrigin != "user" {
		t.Errorf("USD row = %+v", u)
	}
	if b, _ := store.GetTransaction(ctx, db, rowBus); b.Sources&store.SourceBOGSMS == 0 {
		t.Errorf("bus row = %+v", b)
	}

	// Statement first, the other way round: the row confirms the capture on
	// GEL and moves it to the USD sub-account.
	capLater := ins(store.Transaction{AccountID: gel, OccurredAt: "2026-12-05T10:00:00", AmountMinor: -1180, Currency: "USD",
		Type: store.TypePurchase, MerchantRaw: "SHOP", Status: store.StatusPending, Sources: store.SourceBOGSMS})
	row := store.Transaction{AccountID: usd, OccurredAt: "2026-12-05T00:16:00", AmountMinor: -1180, Currency: "USD",
		Type: store.TypePurchase, MerchantRaw: "SHOP", Status: store.StatusConfirmed, Sources: store.SourceStatement}
	id, err := findPendingMatch(ctx, db, &row, nil)
	if err != nil || id != capLater {
		t.Fatalf("match = %d, %v; want %d", id, err, capLater)
	}
	if err := confirmPending(ctx, db, id, &row); err != nil {
		t.Fatal(err)
	}
	if c, _ := store.GetTransaction(ctx, db, id); c.AccountID != usd || c.Status != store.StatusConfirmed {
		t.Errorf("confirmed capture = %+v", c)
	}
}

func TestMerchantsCompatibleAcrossSpellings(t *testing.T) {
	for _, c := range [][2]string{
		{"McDonald's #99500074", "Mcdonalds.ge"},
		{"Rustavi, BUS: N1", "რუსთავის ავტობუსი"},
		{"NIKORA 123", "NIKORA TBILISI"},
	} {
		if !merchantsCompatible(categorize.Normalize(c[0]), categorize.Normalize(c[1])) {
			t.Errorf("%q and %q should be compatible (%q, %q)", c[0], c[1], categorize.Normalize(c[0]), categorize.Normalize(c[1]))
		}
	}
	if merchantsCompatible(categorize.Normalize("NIKORA"), categorize.Normalize("SPAR")) {
		t.Error("NIKORA and SPAR are different shops")
	}
}
