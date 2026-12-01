package bot

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func setup(t *testing.T, now time.Time) (*Core, *store.DB) {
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
	return &Core{DB: db, Detail: "full", Now: func() time.Time { return now }}, db
}

func txByRef(t *testing.T, db *store.DB, ref string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRow(`SELECT id FROM transactions WHERE statement_ref = ?`, ref).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestAddCash(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 10, 13, 18, 0, 0, 0, store.Tbilisi))
	msg, err := c.AddCash(ctx, "15 taxi home")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "−15.00 ₾") || !strings.Contains(msg, "Taxi") {
		t.Errorf("add = %s", msg)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM transactions t JOIN accounts a ON a.id = t.account_id WHERE a.bank = 'CASH'`).Scan(&n)
	if n != 1 {
		t.Fatalf("cash transactions = %d", n)
	}
	c.Undo(ctx)
	db.QueryRow(`SELECT COUNT(*) FROM transactions t JOIN accounts a ON a.id = t.account_id WHERE a.bank = 'CASH'`).Scan(&n)
	if n != 0 {
		t.Errorf("undo left %d cash transactions", n)
	}
	if _, err := c.AddCash(ctx, "taxi"); err == nil {
		t.Error("missing amount accepted")
	}
	if msg, _ := c.AddCash(ctx, "4.5 coffee"); !strings.Contains(msg, "Restaurants") {
		t.Errorf("coffee = %s", msg)
	}
}

func TestSummaries(t *testing.T) {
	ctx := context.Background()
	c, _ := setup(t, time.Date(2026, 9, 30, 12, 0, 0, 0, store.Tbilisi))
	m, err := c.Month(ctx, "")
	if err != nil || !strings.Contains(m, "September") || !strings.Contains(m, "Spent") || !strings.Contains(m, "Groceries") {
		t.Errorf("month = %q %v", m, err)
	}
	if m, _ := c.Month(ctx, "taxi"); !strings.Contains(m, "Taxi") {
		t.Errorf("month taxi = %q", m)
	}
	if b, _ := c.Balances(ctx); !strings.Contains(b, "3,609.40") || !strings.Contains(b, "<b>Net worth 3,609.40 ₾</b>") {
		t.Errorf("balances = %q", b)
	}
}

func TestScheduler(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 11, 20, 30, 0, 0, store.Tbilisi) // a Sunday
	c, db := setup(t, now)
	var sent []string
	s := &Scheduler{Core: c, Send: func(ctx context.Context, text string) { sent = append(sent, text) }}

	// No SMS for days, an over-budget category and an AI suggestion: none of
	// it is a message of its own, the last two are in the weekly report.
	db.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, body, parse_status) VALUES ('x', ?, 'tbc_sms', '', 'parsed')`,
		store.FormatTime(now.Add(-96*time.Hour)))
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	taxi, _ := store.CategoryIDByName(ctx, db, "Taxi")
	ride := store.Transaction{AccountID: acc, OccurredAt: store.FormatTime(now.Add(-time.Hour)), AmountMinor: -4000, Currency: "GEL",
		AmountGELMinor: sql.NullInt64{Int64: -4000, Valid: true}, Type: store.TypePurchase, Status: store.StatusPending,
		Sources: store.SourceBOGSMS, CategoryID: sql.NullInt64{Int64: taxi, Valid: true}, CategoryOrigin: "ai"}
	if err := store.InsertTransaction(ctx, db, &ride); err != nil {
		t.Fatal(err)
	}
	store.SetBudget(ctx, db, taxi, 3000)
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 {
		t.Fatalf("sent = %q", sent)
	}
	for _, want := range []string{"statements", "Taxi 133%, over budget", "1 suggested category to confirm"} {
		if !strings.Contains(sent[0], want) {
			t.Errorf("weekly report lacks %q:\n%s", want, sent[0])
		}
	}
	s.Tick(ctx)
	if len(sent) != 1 {
		t.Errorf("repeated: %q", sent)
	}
	s.ParseFailure(ctx, 7, "bog_sms", errors.New("unrecognized format"))
	c.Now = func() time.Time { return now.Add(2 * time.Hour) } // the next hour, same day
	s.ParseFailure(ctx, 8, "bog_sms", errors.New("unrecognized format"))
	if len(sent) != 2 || !strings.Contains(sent[1], "bog_sms") {
		t.Errorf("parse failure alerts = %q", sent)
	}
}
