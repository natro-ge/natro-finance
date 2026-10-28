package ledger

import (
	"context"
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
	// 15.00 left between these two SMS, but the second only explains 5.00:
	// the check is off, so nothing is booked for the other 10.00, but both
	// balances are kept (net worth).
	addSMS(t, db, sms(at(2, 12, 0), -1000, 359940, "SPAR", "GEL"))
	addSMS(t, db, sms(at(2, 15, 0), -500, 358440, "WOLT", "GEL"))
	var missing, snapshots int
	db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE status = 'missing'`).Scan(&missing)
	db.QueryRow(`SELECT COUNT(*) FROM balance_snapshots WHERE source = 'tbc_sms'`).Scan(&snapshots)
	if missing != 0 || snapshots != 2 {
		t.Fatalf("%d placeholders, %d balances", missing, snapshots)
	}

	// Placeholders booked before the check was turned off: 7.00 the
	// statement explains, 20.00 it books differently.
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	for _, g := range []struct {
		at     string
		amount int64
	}{{"2026-10-04T09:59:59", -700}, {"2026-10-04T17:59:59", -2000}} {
		gap := store.Transaction{AccountID: acc, OccurredAt: g.at, AmountMinor: g.amount, Currency: "GEL",
			Type: store.TypeOther, Status: store.StatusMissing, Sources: store.SourceGap,
			Description: "Balance check: not in any message between 04 Oct 09:00 and 10:00"}
		if err := store.InsertTransaction(ctx, db, &gap); err != nil {
			t.Fatal(err)
		}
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
