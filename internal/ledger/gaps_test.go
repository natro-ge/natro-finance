package ledger

import (
	"context"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func at(day, hour, min int) time.Time {
	return time.Date(2026, 10, day, hour, min, 0, 0, store.Tbilisi)
}

// sms is a TBC card payment SMS that states the balance after it.
func sms(t time.Time, amount, balance int64, merchant, ccy string) *parse.Event {
	return &parse.Event{Source: "tbc_sms", At: t, Amount: amount, Currency: ccy, Type: store.TypePurchase,
		Merchant: merchant, CardLast4: "1234", Balance: &balance, BalanceCcy: "GEL"}
}

func addSMS(t *testing.T, db *store.DB, ev *parse.Event) RealtimeResult {
	t.Helper()
	res, err := AddRealtime(context.Background(), db, ev)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestBalanceGaps(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if _, err := Import(ctx, db, mustParse(t, parse.FixtureTBC())); err != nil { // closes at 3,609.40
		t.Fatal(err)
	}
	// The first SMS has nothing to compare with.
	if r := addSMS(t, db, sms(at(2, 12, 0), -1000, 359940, "SPAR", "GEL")); r.GapTxID != 0 {
		t.Fatalf("gap on the first SMS")
	}
	// 15.00 left, but this SMS only explains 5.00.
	r := addSMS(t, db, sms(at(2, 15, 0), -500, 358440, "WOLT", "GEL"))
	if r.GapTxID == 0 {
		t.Fatal("no gap found")
	}
	gap, _ := store.GetTransaction(ctx, db, r.GapTxID)
	if gap.AmountMinor != -1000 || gap.Status != store.StatusMissing || gap.Sources != store.SourceGap ||
		gap.OccurredAt != "2026-10-02T14:59:59" || !strings.Contains(gap.Description, "between 02 Oct 12:00 and 15:00") {
		t.Fatalf("placeholder = %+v", gap)
	}
	// The missing SMS arrives late: it fills the placeholder.
	late := addSMS(t, db, sms(at(2, 13, 30), -1000, 358940, "NIKORA", "GEL"))
	if late.TxID != gap.ID || !late.Created || late.GapTxID != 0 {
		t.Fatalf("late SMS = %+v", late)
	}
	filled, _ := store.GetTransaction(ctx, db, gap.ID)
	if filled.Status != store.StatusPending || filled.OccurredAt != "2026-10-02T13:30:00" || filled.Description != "" ||
		filled.Sources != store.SourceTBCSMS || categoryOf(t, db, `t.id = ?`, gap.ID) != "Groceries" {
		t.Errorf("filled = %+v", filled)
	}

	// Money coming in, and small differences, are left alone.
	if r := addSMS(t, db, sms(at(3, 10, 0), -100, 360000, "SPAR", "GEL")); r.GapTxID != 0 {
		t.Error("gap for money coming in")
	}
	if r := addSMS(t, db, sms(at(3, 11, 0), -100, 359850, "SPAR", "GEL")); r.GapTxID != 0 {
		t.Error("gap for 0.50")
	}
	// A dollar payment converted at an unknown rate: can't check.
	if r := addSMS(t, db, sms(at(3, 12, 0), -500, 358000, "STEAM", "USD")); r.GapTxID != 0 {
		t.Error("gap across a foreign payment")
	}
	// Two more gaps: 7.00 the statement will explain, 20.00 it books differently.
	if addSMS(t, db, sms(at(4, 10, 0), -200, 357100, "SPAR", "GEL")).GapTxID == 0 { // 3,580.00 − 2.00 − 7.00
		t.Fatal("7.00 gap not found")
	}
	if addSMS(t, db, sms(at(4, 18, 0), -100, 355000, "SPAR", "GEL")).GapTxID == 0 { // − 1.00 − 20.00
		t.Fatal("20.00 gap not found")
	}
	// A payment another source saw a minute after the SMS time: the SMS's
	// own transaction still counts.
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	push := store.Transaction{AccountID: acc, OccurredAt: "2026-10-04T19:01:00", AmountMinor: -300, Currency: "GEL",
		Type: store.TypePurchase, Status: store.StatusPending, Sources: store.SourceBOGPush}
	if err := store.InsertTransaction(ctx, db, &push); err != nil {
		t.Fatal(err)
	}
	if r := addSMS(t, db, sms(at(4, 19, 0), -300, 354700, "SPAR", "GEL")); r.TxID != push.ID || r.GapTxID != 0 {
		t.Errorf("merged SMS: %+v", r)
	}
	// A week later than the last SMS: too long ago to check.
	if r := addSMS(t, db, sms(at(12, 9, 0), -100, 100, "SPAR", "GEL")); r.GapTxID != 0 {
		t.Error("gap over a long silence")
	}

	// The statement for 1–10 Oct: 7.00 at a pharmacy confirms that
	// placeholder; the 20.00 one shows up as two 10.00 rows instead.
	var iban string
	db.QueryRow(`SELECT iban_masked FROM accounts`).Scan(&iban)
	st := &parse.Statement{Bank: "TBC", Source: "tbc_xlsx", Filename: "oct.xlsx",
		PeriodFrom: time.Date(2026, 10, 1, 0, 0, 0, 0, store.Tbilisi), PeriodTo: time.Date(2026, 10, 10, 0, 0, 0, 0, store.Tbilisi)}
	for i, row := range []struct {
		when     time.Time
		amount   int64
		merchant string
	}{{at(4, 9, 30), -700, "AVERSI 12"}, {at(4, 14, 0), -1000, "GLOVO"}, {at(4, 16, 0), -1000, "GLOVO"}} {
		st.Rows = append(st.Rows, parse.Row{AccountIBAN: iban, Currency: "GEL", Date: row.when,
			Amount: row.amount, Merchant: row.merchant, Description: "POS - " + row.merchant, Type: store.TypePurchase,
			Ref: "OCT" + string(rune('1'+i)), CardLast4: "1234", MCC: "5912"})
	}
	res, err := Import(ctx, db, st)
	if err != nil {
		t.Fatal(err)
	}
	if res.Matched != 1 || res.New != 2 || res.GapsDropped != 1 {
		t.Errorf("import = %+v", res)
	}
	confirmed, err := store.QueryTransactions(ctx, db, `statement_ref = 'OCT1'`)
	if err != nil || len(confirmed) != 1 {
		t.Fatalf("OCT1: %v %v", confirmed, err)
	}
	c := confirmed[0]
	if c.Status != store.StatusConfirmed || c.Type != store.TypePurchase || c.Description != "POS - AVERSI 12" ||
		c.Sources != store.SourceStatement || c.OccurredAt != "2026-10-04T09:30:00" ||
		categoryOf(t, db, `t.id = ?`, c.ID) != "Health & Pharmacy" {
		t.Errorf("confirmed placeholder = %+v", c)
	}
	var open, dropped int
	db.QueryRow(`SELECT COUNT(*) FILTER (WHERE status = 'missing'), COUNT(*) FILTER (WHERE status = 'not_in_statement')
		FROM transactions WHERE amount_minor = -2000`).Scan(&open, &dropped)
	if open != 0 || dropped != 1 {
		t.Errorf("20.00 placeholder: %d open, %d dropped", open, dropped)
	}
}
