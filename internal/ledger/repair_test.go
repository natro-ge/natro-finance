package ledger

import (
	"context"
	"testing"
	"time"

	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func TestRepairCardConversions(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	desc := "გადახდა - თანხა: GEL10.29; ობიექტი: GOOGLE *YouTube, United States of America; MCC:5815; თარიღი: 10/09/2026 00:00; " +
		"ბარათის No: ****2567; გადახდის ოპერაციის თანხა და ვალუტა: 10.29 GEL; ბანკის კონვერტაციის კურსი (USD-GEL): 2.7213"
	day := time.Date(2026, 9, 10, 0, 0, 0, 0, store.Tbilisi)
	// What the old parser made of a converted card payment and its fee.
	st := &parse.Statement{Bank: "BOG", Source: "bog_xlsx", Filename: "bog.xlsx", PeriodFrom: day, PeriodTo: day}
	for i, amt := range []int64{-1029, -15} {
		st.Rows = append(st.Rows, parse.Row{AccountIBAN: "GE00BG••••0001", Currency: "GEL", Date: day, Amount: amt,
			Description: desc, Type: store.TypeFX, Ref: string(rune('A' + i))})
	}
	if _, err := Import(ctx, db, st); err != nil {
		t.Fatal(err)
	}
	n, err := RepairCardConversions(ctx, db)
	if err != nil || n != 2 {
		t.Fatalf("repaired %d, %v", n, err)
	}
	pay, _ := store.QueryTransactions(ctx, db, `amount_minor = -1029`)
	if p := pay[0]; p.Type != store.TypePurchase || p.IsInternalTransfer || p.MerchantRaw != "GOOGLE *YouTube" || p.MCC != "5815" ||
		categoryOf(t, db, `t.id = ?`, p.ID) != "Subscriptions" {
		t.Errorf("payment = %+v, %s", p, categoryOf(t, db, `t.id = ?`, p.ID))
	}
	fee, _ := store.QueryTransactions(ctx, db, `amount_minor = -15`)
	if f := fee[0]; f.Type != store.TypeFee || f.IsInternalTransfer || categoryOf(t, db, `t.id = ?`, f.ID) != store.CatFees {
		t.Errorf("fee = %+v", f)
	}
	var cards int
	db.QueryRow(`SELECT COUNT(*) FROM cards WHERE last4 = '2567'`).Scan(&cards)
	if cards != 1 {
		t.Errorf("card not learned")
	}
	if n, _ := RepairCardConversions(ctx, db); n != 0 {
		t.Errorf("second run changed %d", n)
	}
}

func TestRepairUnpairsWrongLeg(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	desc := "გადახდა - თანხა: GEL10.29; ობიექტი: GOOGLE *YouTube, United States of America; MCC:5815; თარიღი: 10/10/2026 00:00; " +
		"ბარათის No: ****2567; ბანკის კონვერტაციის კურსი (USD-GEL): 2.7213"
	day := time.Date(2026, 10, 10, 0, 0, 0, 0, store.Tbilisi)
	gel, _, _ := store.EnsureAccount(ctx, db, "BOG", "GE00BG••••0001", "GEL")
	usd, _, _ := store.EnsureAccount(ctx, db, "BOG", "GE00BG••••0001", "USD")
	fee := store.Transaction{AccountID: gel, OccurredAt: store.FormatTime(day), AmountMinor: -15, Currency: "GEL", Type: store.TypeFX,
		Description: desc, Status: store.StatusConfirmed, Sources: store.SourceStatement, IsInternalTransfer: true}
	leg := store.Transaction{AccountID: usd, OccurredAt: store.FormatTime(day), AmountMinor: 636, Currency: "USD", Type: store.TypeFX,
		Description: "ჩარიცხვა - თანხა USD6.36; ავტომატური კონვერტაცია", Status: store.StatusConfirmed, Sources: store.SourceStatement, IsInternalTransfer: true}
	store.InsertTransaction(ctx, db, &fee)
	store.InsertTransaction(ctx, db, &leg)
	db.Exec(`UPDATE transactions SET transfer_pair_id = ? WHERE id = ?`, leg.ID, fee.ID)
	db.Exec(`UPDATE transactions SET transfer_pair_id = ? WHERE id = ?`, fee.ID, leg.ID)

	if n, err := RepairCardConversions(ctx, db); err != nil || n != 1 {
		t.Fatalf("repaired %d, %v", n, err)
	}
	f, _ := store.GetTransaction(ctx, db, fee.ID)
	l, _ := store.GetTransaction(ctx, db, leg.ID)
	if f.Type != store.TypeFee || f.TransferPairID.Valid || f.IsInternalTransfer {
		t.Errorf("fee = %+v", f)
	}
	if l.TransferPairID.Valid || !l.IsInternalTransfer || l.Type != store.TypeFX {
		t.Errorf("exchange leg = %+v", l)
	}
}
