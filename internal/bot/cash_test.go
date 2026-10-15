package bot

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

func TestParseCash(t *testing.T) {
	cases := []struct {
		in, ccy, rest string
		amt           int64
	}{
		{"15 taxi home", "GEL", "taxi home", 1500},
		{"20 usd dinner", "USD", "dinner", 2000},
		{"20$ dinner", "USD", "dinner", 2000},
		{"$20", "USD", "", 2000},
		{"€ 5.5 coffee", "EUR", "coffee", 550},
		{"80", "GEL", "", 8000},
		{"12,50 gel", "GEL", "", 1250},
	}
	for _, c := range cases {
		amt, ccy, rest, err := parseCash(c.in)
		if err != nil || amt != c.amt || ccy != c.ccy || rest != c.rest {
			t.Errorf("parseCash(%q) = %d %s %q %v", c.in, amt, ccy, rest, err)
		}
	}
	if _, _, _, err := parseCash("taxi"); err == nil {
		t.Error("no amount accepted")
	}
}

func TestCashCommands(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 11, 20, 30, 0, 0, store.Tbilisi) // a Sunday
	c, _ := setup(t, now)

	if msg, _ := c.Cash(ctx, ""); !strings.Contains(msg, "isn't on yet") {
		t.Errorf("/cash before the wallet: %q", msg)
	}
	q, ok, err := c.CashQuestion(ctx)
	if err != nil || !ok || !q.ForceText || !strings.Contains(q.Text, "start tracking") {
		t.Fatalf("invitation: %+v %v %v", q, ok, err)
	}
	if _, ok, _ := c.CashQuestion(ctx); ok {
		t.Error("invited twice")
	}

	msg, err := c.Cash(ctx, "120")
	if err != nil || !strings.Contains(msg, "started with 120.00 ₾") {
		t.Fatalf("first count: %q %v", msg, err)
	}
	c.Now = func() time.Time { return now.Add(time.Hour) }
	if msg, err := c.AddCash(ctx, "15 taxi"); err != nil || !strings.Contains(msg, "105.00 ₾ left") {
		t.Errorf("/add with the wallet on: %q %v", msg, err)
	}
	if msg, err := c.AddCash(ctx, "10 usd souvenir"); err != nil || !strings.Contains(msg, "−10.00 $") {
		t.Errorf("/add in dollars: %q %v", msg, err)
	}
	c.Now = func() time.Time { return now.Add(2 * time.Hour) }
	q, ok, _ = c.CashQuestion(ctx)
	if !ok || !strings.Contains(q.Text, "expects 105.00 ₾") {
		t.Errorf("Sunday question: %q", q.Text)
	}
	if msg, _ := c.Cash(ctx, "100"); !strings.Contains(msg, "5.00 ₾ less than expected") {
		t.Errorf("count: %q", msg)
	}
	if msg, _ := c.Undo(ctx); msg != "Cash count undone." {
		t.Errorf("undo: %q", msg)
	}
	if msg, _ := c.Cash(ctx, ""); !strings.Contains(msg, "105.00 ₾") {
		t.Errorf("/cash after undo: %q", msg)
	}
}

func TestOwedAndRepayment(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 11, 20, 30, 0, 0, store.Tbilisi)
	c, db := setup(t, now)
	if msg, _ := c.Owed(ctx); !strings.Contains(msg, "Nobody owes you") {
		t.Errorf("/owed empty: %q", msg)
	}
	payment := txByRef(t, db, "T1") // −34.50 at NIKORA
	share, err := store.AddShare(ctx, db, payment, "Nino", 1500)
	if err != nil {
		t.Fatal(err)
	}
	if msg, _ := c.Owed(ctx); !strings.Contains(msg, "<b>Nino</b> 15.00 ₾") || !strings.Contains(msg, "NIKORA") {
		t.Errorf("/owed: %q", msg)
	}

	var acc int64
	db.QueryRow(`SELECT account_id FROM transactions WHERE id = ?`, payment).Scan(&acc)
	back := store.Transaction{AccountID: acc, OccurredAt: "2026-10-05T10:00:00", AmountMinor: 1500, Currency: "GEL",
		AmountGELMinor: sql.NullInt64{Int64: 1500, Valid: true}, Type: store.TypeTransferIn, Counterparty: "NINO FRIEND",
		Status: store.StatusConfirmed, Sources: store.SourceStatement}
	if err := store.InsertTransaction(ctx, db, &back); err != nil {
		t.Fatal(err)
	}
	qs, err := c.RepaymentQuestions(ctx)
	if err != nil || len(qs) != 1 || !strings.Contains(qs[0].Text, "Is this Nino paying back NIKORA (15.00 ₾)?") {
		t.Fatalf("questions: %+v %v", qs, err)
	}
	if again, _ := c.RepaymentQuestions(ctx); len(again) != 0 {
		t.Error("asked twice")
	}
	data := qs[0].Keyboard[0][0].Data
	parts := strings.Split(data, ":")
	if _, err := c.ConfirmRepayment(ctx, back.ID, parts[2]); err != nil {
		t.Fatal(err)
	}
	sh, _ := store.GetShare(ctx, db, share)
	if sh.Status != store.SharePaid || sh.RepaidBy.Int64 != back.ID {
		t.Errorf("share after yes: %+v", sh)
	}
}
