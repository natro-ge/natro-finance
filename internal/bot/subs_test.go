package bot

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

func addMonthly(t *testing.T, db *store.DB, merchant string, gel int64, dates ...string) {
	t.Helper()
	ctx := context.Background()
	var acc int64
	db.QueryRow(`SELECT id FROM accounts LIMIT 1`).Scan(&acc)
	m, err := store.EnsureMerchant(ctx, db, merchant)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range dates {
		tx := store.Transaction{AccountID: acc, OccurredAt: d + "T09:00:00", AmountMinor: -gel, Currency: "GEL",
			AmountGELMinor: sql.NullInt64{Int64: -gel, Valid: true}, Type: store.TypePurchase, MerchantRaw: merchant,
			MerchantID: sql.NullInt64{Int64: m.ID, Valid: true}, Status: store.StatusConfirmed, Sources: store.SourceStatement}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSubsFlow(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 14, 11, 0, 0, 0, store.Tbilisi)
	c, db := setup(t, now)
	addMonthly(t, db, "MEGOGO", 1500, "2026-08-16", "2026-09-16")

	var replies []Reply
	var texts []string
	s := &Scheduler{Core: c, Send: func(ctx context.Context, text string) { texts = append(texts, text) },
		SendReply: func(ctx context.Context, r Reply) { replies = append(replies, r) }}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(replies) != 1 || !strings.Contains(replies[0].Text, "Found 1 new payment pattern") ||
		!strings.Contains(replies[0].Text, "MEGOGO: 15.00 ₾ monthly, 2 charges since 16 Aug") {
		t.Fatalf("announcement = %+v", replies)
	}
	kb := replies[0].Keyboard
	if len(kb) != 1 || !strings.HasPrefix(kb[0][0].Data, "rc:") || !strings.HasPrefix(kb[0][1].Data, "rd:") {
		t.Fatalf("keyboard = %+v", kb)
	}
	s.Tick(ctx)
	if len(replies) != 1 {
		t.Errorf("announced twice")
	}

	var id int64
	db.QueryRow(`SELECT id FROM recurring`).Scan(&id)
	r, note, err := c.SetSubStatus(ctx, id, store.RecurringConfirmed)
	if err != nil || !strings.Contains(note, "Confirmed") {
		t.Fatalf("confirm: %q %v", note, err)
	}
	if !strings.Contains(r.Text, "15.00 ₾ a month") || !strings.Contains(r.Text, "next 16 Oct (in 2 days)") || len(r.Keyboard) != 0 {
		t.Errorf("after confirming: %+v", r)
	}

	// Two days before the charge: one reminder.
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(texts) != 1 || !strings.Contains(texts[0], "Coming up") || !strings.Contains(texts[0], "MEGOGO: 15.00 ₾ in 2 days") {
		t.Fatalf("reminders = %q", texts)
	}
	s.Tick(ctx)
	if len(texts) != 1 {
		t.Errorf("reminded twice: %q", texts)
	}

	c.Detail = "minimal"
	if r, _ := c.Subs(ctx); strings.Contains(r.Text, "MEGOGO") {
		t.Errorf("minimal detail shows the payee: %s", r.Text)
	}
}
