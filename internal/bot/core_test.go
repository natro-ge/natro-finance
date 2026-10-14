package bot

import (
	"context"
	"errors"
	"strconv"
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

func TestTxMessage(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 9, 30, 12, 0, 0, 0, store.Tbilisi))
	id := txByRef(t, db, "T1")
	r, err := c.TxMessage(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"−34.50 ₾", "NIKORA", "TBC •1234", "Groceries"} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("message lacks %q:\n%s", want, r.Text)
		}
	}
	if len(r.Keyboard) != 1 || len(r.Keyboard[0]) != 3 || r.Keyboard[0][0].Data != "c:"+strconv.FormatInt(id, 10) {
		t.Errorf("keyboard = %+v", r.Keyboard)
	}
	c.Detail = "minimal"
	r, _ = c.TxMessage(ctx, id)
	if strings.Contains(r.Text, "NIKORA") {
		t.Errorf("minimal detail shows the merchant: %s", r.Text)
	}
}

func TestAISuggestionMessage(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 9, 30, 12, 0, 0, 0, store.Tbilisi))
	id := txByRef(t, db, "T1")
	db.Exec(`UPDATE transactions SET category_origin = 'ai' WHERE id = ?`, id)
	r, err := c.TxMessage(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Text, "<i>Groceries? (suggested)</i>") || r.Keyboard[0][0].Text != "Confirm" || !strings.HasPrefix(r.Keyboard[0][0].Data, "s:") {
		t.Errorf("AI message = %s %+v", r.Text, r.Keyboard)
	}
}

func TestCategoryFlowAndUndo(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 9, 30, 12, 0, 0, 0, store.Tbilisi))
	id := txByRef(t, db, "T1")
	pick, err := c.CategoryPicker(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	gifts, _ := store.CategoryIDByName(ctx, db, "Gifts")
	want := "s:" + strconv.FormatInt(id, 10) + ":" + strconv.FormatInt(gifts, 10)
	found := false
	for _, row := range pick.Keyboard {
		for _, b := range row {
			found = found || b.Data == want
		}
	}
	if !found {
		t.Fatalf("picker lacks %s: %+v", want, pick.Keyboard)
	}
	r, _, err := c.SetCategory(ctx, id, gifts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Text, "Gifts") {
		t.Errorf("after set: %s", r.Text)
	}
	var rules int
	db.QueryRow(`SELECT COUNT(*) FROM rules WHERE origin = 'user'`).Scan(&rules)
	if rules != 1 {
		t.Errorf("rule not learned: %d", rules)
	}
	if msg, err := c.Undo(ctx); err != nil || !strings.Contains(msg, "undone") {
		t.Fatalf("undo = %q %v", msg, err)
	}
	r, _ = c.TxMessage(ctx, id)
	if !strings.Contains(r.Text, "Groceries") {
		t.Errorf("undo didn't restore: %s", r.Text)
	}
	if msg, _ := c.Undo(ctx); msg != "Nothing to undo." {
		t.Errorf("second undo = %q", msg)
	}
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

	// An SMS source that went quiet four days ago.
	db.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, body) VALUES ('x', ?, 'tbc_sms', '')`,
		store.FormatTime(now.Add(-96*time.Hour)))
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || !strings.Contains(sent[0], "statements") || !strings.Contains(sent[1], "No TBC SMS for 4 days") {
		t.Fatalf("sent = %q", sent)
	}
	s.Tick(ctx)
	if len(sent) != 2 {
		t.Errorf("repeated alerts: %q", sent)
	}
	s.ParseFailure(ctx, 7, "bog_sms", errors.New("unrecognized format"))
	s.ParseFailure(ctx, 8, "bog_sms", errors.New("unrecognized format"))
	if len(sent) != 3 || !strings.Contains(sent[2], "bog_sms") {
		t.Errorf("parse failure alerts = %q", sent)
	}
}

func TestGapMessage(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 10, 2, 16, 0, 0, 0, store.Tbilisi))
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	gap := store.Transaction{AccountID: acc, OccurredAt: "2026-10-02T14:59:59", AmountMinor: -1000, Currency: "GEL",
		Type: store.TypeOther, Status: store.StatusMissing, Sources: store.SourceGap,
		Description: "Balance check: not in any message between 02 Oct 12:00 and 15:00"}
	if err := store.InsertTransaction(ctx, db, &gap); err != nil {
		t.Fatal(err)
	}
	r, err := c.TxMessage(ctx, gap.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<b>Balance gap</b>\n<b>−10.00 ₾</b>", "between 02 Oct 12:00 and 15:00", "What was it?"} {
		if !strings.Contains(r.Text, want) {
			t.Errorf("gap message lacks %q:\n%s", want, r.Text)
		}
	}
	if r.ForceText || len(r.Keyboard) != 1 || r.Keyboard[0][0].Text != "Choose category" {
		t.Errorf("gap buttons = %+v", r)
	}
	cat, _ := store.CategoryIDByName(ctx, db, "Restaurants & Cafés")
	r, _, err = c.SetCategory(ctx, gap.ID, cat)
	if err != nil || strings.Contains(r.Text, "What was it?") || !strings.Contains(r.Text, "Restaurants") {
		t.Errorf("after answering: %q %v", r.Text, err)
	}
}
