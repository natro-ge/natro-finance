package networth_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func setup(t *testing.T) *store.DB {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	st, err := parse.ParseSheets(parse.FixtureTBC(), "tbc.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Import(ctx, db, st); err != nil {
		t.Fatal(err)
	}
	return db
}

func load(t *testing.T, db *store.DB) *networth.Book {
	t.Helper()
	b, err := networth.Load(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBalanceFromStatement(t *testing.T) {
	db := setup(t)
	b := load(t, db)
	now := b.Now(time.Date(2026, 10, 1, 12, 0, 0, 0, store.Tbilisi))
	if len(now.Accounts) != 1 || now.Accounts[0].Balance != 360940 || now.Accounts[0].Source != "statement" {
		t.Fatalf("now = %+v", now.Accounts)
	}
	if now.Total != 360940 || now.Assets != 360940 || now.Debts != 0 {
		t.Errorf("totals = %+v", now)
	}
	// Earlier days are worked out backwards from the closing balance and
	// agree with the running balance the statement prints.
	for day, want := range map[string]int64{
		"2026-08-31": 100000, // the statement's starting balance
		"2026-09-05": 81140,
		"2026-09-29": 363440,
		"2026-09-30": 360940,
	} {
		if got := b.TotalAt(day); got != want {
			t.Errorf("TotalAt(%s) = %d, want %d", day, got, want)
		}
	}
	if s := b.Series(time.Date(2026, 1, 1, 0, 0, 0, 0, store.Tbilisi), time.Date(2026, 9, 30, 0, 0, 0, 0, store.Tbilisi)); len(s) == 0 || s[0].Date != b.First() {
		t.Errorf("series starts %v, want the first transaction %s", s[:1], b.First())
	}
}

func TestBalanceAfterStatement(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	bal := int64(359940)
	// An SMS states the available balance after a payment...
	if _, err := ledger.AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: time.Date(2026, 10, 2, 13, 0, 0, 0, store.Tbilisi),
		Amount: -1000, Currency: "GEL", Type: store.TypePurchase, Merchant: "SPAR", CardLast4: "1234", Balance: &bal, BalanceCcy: "GEL"}); err != nil {
		t.Fatal(err)
	}
	// ...and a later capture without a balance moves it on.
	if _, err := ledger.AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: time.Date(2026, 10, 3, 9, 0, 0, 0, store.Tbilisi),
		Amount: -500, Currency: "GEL", Type: store.TypePurchase, Merchant: "WOLT", CardLast4: "1234"}); err != nil {
		t.Fatal(err)
	}
	b := load(t, db)
	a := b.Now(time.Date(2026, 10, 3, 12, 0, 0, 0, store.Tbilisi)).Accounts[0]
	if a.Balance != 359440 || a.Source != "tbc_sms" || a.After != 1 {
		t.Fatalf("balance = %+v", a)
	}
	if got := b.TotalAt("2026-10-02"); got != 359940 {
		t.Errorf("end of 2 Oct = %d", got)
	}
}

// A capture in another currency than the account's moves the balance by its
// converted amount, not by its own number (4,337 HUF ≠ 4,337 GEL).
func TestForeignCaptureConverted(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	if _, err := db.Exec(`INSERT INTO fx_rates (date, currency, rate_to_gel) VALUES ('2026-10-02', 'HUF', 0.0075)`); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: time.Date(2026, 10, 2, 13, 0, 0, 0, store.Tbilisi),
		Amount: -433700, Currency: "HUF", Type: store.TypePurchase, Merchant: "SHOP", CardLast4: "1234"}); err != nil {
		t.Fatal(err)
	}
	var gel sql.NullInt64
	db.QueryRow(`SELECT amount_gel_minor FROM transactions WHERE currency = 'HUF'`).Scan(&gel)
	if gel.Int64 != -3253 {
		t.Errorf("GEL value at booking = %v", gel)
	}
	a := load(t, db).Now(time.Date(2026, 10, 3, 12, 0, 0, 0, store.Tbilisi)).Accounts[0]
	if a.Balance != 360940-3253 {
		t.Errorf("balance = %d, want %d", a.Balance, 360940-3253)
	}
}

func TestStatementAnchorIgnoresItsOwnRows(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	// A statement row booked on the closing day but stamped later than the
	// closing balance (a confirmed SMS keeps the SMS time) is already in it.
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	late := store.Transaction{AccountID: acc, OccurredAt: "2026-09-30T18:00:00", AmountMinor: -700, Currency: "GEL",
		Type: store.TypePurchase, Status: store.StatusConfirmed, Sources: store.SourceStatement | store.SourceTBCSMS,
		AmountGELMinor: sql.NullInt64{Int64: -700, Valid: true}}
	if err := store.InsertTransaction(ctx, db, &late); err != nil {
		t.Fatal(err)
	}
	pending := store.Transaction{AccountID: acc, OccurredAt: "2026-10-01T10:00:00", AmountMinor: -300, Currency: "GEL",
		Type: store.TypePurchase, Status: store.StatusPending, Sources: store.SourceTBCSMS}
	if err := store.InsertTransaction(ctx, db, &pending); err != nil {
		t.Fatal(err)
	}
	// A card hold from before the statement's end that it hasn't booked yet.
	hold := store.Transaction{AccountID: acc, OccurredAt: "2026-09-28T20:00:00", AmountMinor: -200, Currency: "GEL",
		Type: store.TypePurchase, Status: store.StatusPending, Sources: store.SourceTBCSMS}
	if err := store.InsertTransaction(ctx, db, &hold); err != nil {
		t.Fatal(err)
	}
	b := load(t, db)
	a := b.Now(time.Now()).Accounts[0]
	if a.Balance != 360940-300-200 || a.After != 2 {
		t.Errorf("balance = %d (%d after), want the closing balance less the unbooked captures", a.Balance, a.After)
	}
	// History follows the booked balance (with the 30 Sep row added above).
	if got := b.TotalAt("2026-09-29"); got != 363440+700 {
		t.Errorf("29 Sep = %d", got)
	}
}

func TestBookingOrder(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	// Paid on 29 Sep in the evening, booked on 30 Sep: the 29 Sep balance
	// the statement implies doesn't include it.
	late := store.Transaction{AccountID: acc, OccurredAt: "2026-09-29T21:00:00", PostedAt: sql.NullString{String: "2026-09-30T00:00:00", Valid: true},
		AmountMinor: -1000, Currency: "GEL", Type: store.TypePurchase, Status: store.StatusConfirmed, Sources: store.SourceStatement}
	if err := store.InsertTransaction(ctx, db, &late); err != nil {
		t.Fatal(err)
	}
	b := load(t, db)
	if got := b.TotalAt("2026-09-29"); got != 363440+1000 {
		t.Errorf("29 Sep = %d, want it before the booking", got)
	}
}

func TestManualItemsAndFX(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	if _, err := store.AddManualItem(ctx, db, "Car loan", "debt", "GEL", "2026-09-15", 50000); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddManualItem(ctx, db, "Savings elsewhere", "asset", "USD", "2026-09-01", 10000); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddManualItem(ctx, db, "", "asset", "GEL", "2026-09-01", 1); err == nil {
		t.Error("an item without a name was accepted")
	}
	db.Exec(`INSERT INTO fx_rates (date, currency, rate_to_gel) VALUES ('2026-09-01', 'USD', 2.7), ('2026-09-20', 'USD', 2.75)`)

	b := load(t, db)
	s := b.Now(time.Date(2026, 10, 1, 12, 0, 0, 0, store.Tbilisi))
	if len(s.Items) != 2 || s.Debts != 50000 || s.Total != 360940-50000+27500 || len(s.NoRate) != 0 {
		t.Fatalf("summary = %+v", s)
	}
	// Before the loan's first value it isn't counted; the dollar savings use
	// the rate of that day.
	if got, want := b.TotalAt("2026-09-05"), int64(81140+27000); got != want {
		t.Errorf("5 Sep = %d, want %d", got, want)
	}

	var id int64
	db.QueryRow(`SELECT id FROM manual_items WHERE kind = 'debt'`).Scan(&id)
	if err := store.SetManualValue(ctx, db, id, "2026-10-01", 40000); err != nil {
		t.Fatal(err)
	}
	if s := load(t, db).Now(time.Now()); s.Debts != 40000 {
		t.Errorf("debt after a new value = %d", s.Debts)
	}
	if err := store.DeleteManualItem(ctx, db, id); err != nil {
		t.Fatal(err)
	}
	if s := load(t, db).Now(time.Now()); s.Debts != 0 || len(s.Items) != 1 {
		t.Errorf("after delete: %+v", s)
	}
}

func TestBalanceInAnotherCurrency(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	bal := int64(350000)
	// A USD payment from the GEL card: the SMS balance is the GEL account's.
	if _, err := ledger.AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: time.Date(2026, 10, 2, 13, 0, 0, 0, store.Tbilisi),
		Amount: -999, Currency: "USD", Type: store.TypePurchase, Merchant: "STEAM", CardLast4: "1234", Balance: &bal, BalanceCcy: "GEL"}); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM balance_snapshots s JOIN accounts a ON a.id = s.account_id WHERE a.currency = 'GEL' AND s.source = 'tbc_sms'`).Scan(&n)
	if n != 1 {
		t.Errorf("GEL balance snapshots from SMS = %d", n)
	}
	// An SMS balance in a currency with no account is dropped.
	if _, err := ledger.AddRealtime(ctx, db, &parse.Event{Source: "tbc_sms", At: time.Date(2026, 10, 3, 13, 0, 0, 0, store.Tbilisi),
		Amount: -100, Currency: "GEL", Type: store.TypePurchase, Merchant: "SPAR", CardLast4: "1234", Balance: &bal, BalanceCcy: "EUR"}); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT COUNT(*) FROM balance_snapshots`).Scan(&n)
	if n != 2 {
		t.Errorf("snapshots = %d, want the statement's and one SMS", n)
	}
}

func TestBetweenStatementBalances(t *testing.T) {
	db := setup(t)
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	// A daily balance from inside the statement (5 Sep), as BoG prints them.
	db.Exec(`INSERT INTO balance_snapshots (account_id, at, balance_minor, source) VALUES (?, '2026-09-05T23:59:59', 81140, 'statement')`, acc)
	b := load(t, db)
	// The 200.00 transfer on 10 Sep comes after the 5 Sep balance.
	if got := b.TotalAt("2026-09-10"); got != 61140 {
		t.Errorf("10 Sep = %d, want 611.40", got)
	}
	if got := b.TotalAt("2026-09-30"); got != 360940 {
		t.Errorf("30 Sep = %d", got)
	}
}

// A balance correction you made before a statement's closing balance is in
// that balance: it isn't added again like a card hold the bank hasn't booked.
func TestCorrectionBeforeStatementNotCountedTwice(t *testing.T) {
	ctx := context.Background()
	db := setup(t)
	var accID int64
	db.QueryRow(`SELECT id FROM accounts LIMIT 1`).Scan(&accID)
	fix := store.Transaction{AccountID: accID, OccurredAt: "2026-09-28T13:20:04", AmountMinor: 1550, Currency: "GEL",
		Type: store.TypeOther, Status: store.StatusConfirmed, Sources: store.SourceManual, IsInternalTransfer: true}
	if err := store.InsertTransaction(ctx, db, &fix); err != nil {
		t.Fatal(err)
	}
	if a := load(t, db).Now(time.Date(2026, 10, 1, 12, 0, 0, 0, store.Tbilisi)).Accounts[0]; a.Balance != 360940 {
		t.Errorf("balance = %d, want the statement's 360940", a.Balance)
	}
}
