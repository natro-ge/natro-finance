package ledger

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
)

// addTx books a transaction straight into the ledger, categorized as usual.
func addTx(t *testing.T, db *store.DB, tx store.Transaction) int64 {
	t.Helper()
	ctx := context.Background()
	if tx.Status == "" {
		tx.Status = store.StatusConfirmed
	}
	if tx.Currency == "" {
		tx.Currency = "GEL"
	}
	if tx.Currency == "GEL" && !tx.AmountGELMinor.Valid {
		tx.AmountGELMinor = sql.NullInt64{Int64: tx.AmountMinor, Valid: true}
	}
	if tx.Sources == 0 {
		tx.Sources = store.SourceStatement
	}
	err := db.InTx(ctx, func(q *sql.Tx) error {
		eng, err := categorize.Load(ctx, q)
		if err != nil {
			return err
		}
		if err := applyCategory(ctx, q, eng, &tx); err != nil {
			return err
		}
		return store.InsertTransaction(ctx, q, &tx)
	})
	if err != nil {
		t.Fatal(err)
	}
	return tx.ID
}

func spent(t *testing.T, db *store.DB) store.Totals {
	t.Helper()
	tot, err := store.PeriodTotals(context.Background(), db, time.Date(2026, 1, 1, 0, 0, 0, 0, store.Tbilisi), time.Date(2027, 1, 1, 0, 0, 0, 0, store.Tbilisi))
	if err != nil {
		t.Fatal(err)
	}
	return tot
}

func TestCashWallet(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	acc, _, _ := store.EnsureAccount(ctx, db, "TBC", "GE00TB0000000000000001", "GEL")
	day := func(d, h int) time.Time { return time.Date(2026, 10, d, h, 0, 0, 0, store.Tbilisi) }

	// Before the wallet starts, ATM cash is spending, as it always was.
	addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: store.FormatTime(day(1, 10)), AmountMinor: -5000, Type: store.TypeATM})
	if got := spent(t, db).Spending; got != 5000 {
		t.Fatalf("spending before the wallet = %d", got)
	}

	c, err := CountCash(ctx, db, "GEL", 10000, day(2, 9))
	if err != nil {
		t.Fatal(err)
	}
	if !c.Started || !c.First || c.Diff != 0 || c.TxID != 0 {
		t.Fatalf("first count: %+v", c)
	}
	if got := spent(t, db).Spending; got != 5000 {
		t.Errorf("the first count changed spending: %d", got)
	}

	// A withdrawal after the start goes into the wallet.
	atm := addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: store.FormatTime(day(3, 12)), AmountMinor: -20000, Type: store.TypeATM})
	if _, err := DetectTransfers(ctx, db, day(3, 0), day(4, 0)); err != nil {
		t.Fatal(err)
	}
	w, _ := store.GetTransaction(ctx, db, atm)
	if !w.IsInternalTransfer || !w.TransferPairID.Valid {
		t.Fatalf("ATM after the start: %+v", w)
	}
	leg, _ := store.GetTransaction(ctx, db, w.TransferPairID.Int64)
	if leg.AmountMinor != 20000 || leg.TransferPairID.Int64 != atm || leg.Sources != store.SourceCash {
		t.Errorf("cash leg: %+v", leg)
	}
	if got := spent(t, db).Spending; got != 5000 {
		t.Errorf("ATM cash counted as spending: %d", got)
	}

	id, cat, err := AddCashExpense(ctx, db, "GEL", 3000, "taxi home", 0, day(4, 20))
	if err != nil || cat != "Taxi" || id == 0 {
		t.Fatalf("cash expense: %d %q %v", id, cat, err)
	}
	lines, err := CashExpected(ctx, db, day(5, 9))
	if err != nil || len(lines) != 1 || lines[0].Expected != 27000 {
		t.Fatalf("expected cash: %+v %v", lines, err)
	}

	// Counting 250 books the 20 nobody logged.
	c, err = CountCash(ctx, db, "GEL", 25000, day(5, 9))
	if err != nil || c.Started || c.First || c.Expected != 27000 || c.Diff != -2000 || c.TxID == 0 {
		t.Fatalf("second count: %+v %v", c, err)
	}
	if got := categoryOf(t, db, `t.id = ?`, c.TxID); got != store.CatCash {
		t.Errorf("unlogged cash category = %q", got)
	}
	if got := spent(t, db).Spending; got != 5000+3000+2000 {
		t.Errorf("spending after the count = %d", got)
	}
	if lines, _ := CashExpected(ctx, db, day(5, 10)); lines[0].Expected != 25000 {
		t.Errorf("after the count the wallet expects %d", lines[0].Expected)
	}
	if err := UndoCashCount(ctx, db, c); err != nil {
		t.Fatal(err)
	}
	if lines, _ := CashExpected(ctx, db, day(5, 10)); lines[0].Expected != 27000 {
		t.Errorf("after undoing the count the wallet expects %d", lines[0].Expected)
	}

	// A withdrawal abroad: the wallet gets the currency the ATM paid out.
	usdATM := addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: store.FormatTime(day(6, 12)), AmountMinor: -27500,
		Type: store.TypeATM, OriginalAmountMinor: sql.NullInt64{Int64: 10000, Valid: true}, OriginalCurrency: sql.NullString{String: "USD", Valid: true}})
	if _, err := DetectTransfers(ctx, db, day(6, 0), day(7, 0)); err != nil {
		t.Fatal(err)
	}
	w, _ = store.GetTransaction(ctx, db, usdATM)
	leg, _ = store.GetTransaction(ctx, db, w.TransferPairID.Int64)
	if leg.Currency != "USD" || leg.AmountMinor != 10000 {
		t.Errorf("USD cash leg: %+v", leg)
	}

	// A reversed withdrawal takes its cash back out.
	if _, err := db.Exec(`UPDATE transactions SET status = 'not_in_statement' WHERE id = ?`, atm); err != nil {
		t.Fatal(err)
	}
	if _, err := DetectTransfers(ctx, db, day(3, 0), day(4, 0)); err != nil {
		t.Fatal(err)
	}
	if lines, _ := CashExpected(ctx, db, day(7, 10)); lines[0].Expected != 7000 {
		t.Errorf("after the reversal the wallet expects %d", lines[0].Expected)
	}

	// Undoing the first count switches the wallet off: ATM cash is spending again.
	first := CashCount{Started: true, Account: lines[0].AccountID, At: store.FormatTime(day(2, 9))}
	if err := UndoCashCount(ctx, db, first); err != nil {
		t.Fatal(err)
	}
	w, _ = store.GetTransaction(ctx, db, usdATM)
	if w.IsInternalTransfer || w.TransferPairID.Valid || categoryOf(t, db, `t.id = ?`, usdATM) != store.CatCash {
		t.Errorf("ATM after switching the wallet off: %+v", w)
	}
}

func TestShares(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	acc, _, _ := store.EnsureAccount(ctx, db, "BOG", "GE00BG0000000000000001", "GEL")
	dinner := addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: "2026-10-03T21:00:00", AmountMinor: -10000,
		Type: store.TypePurchase, MerchantRaw: "CAFE LITERA"})
	before := spent(t, db).Spending

	if _, err := store.AddShare(ctx, db, dinner, "Nino", 12000); err == nil {
		t.Error("a share bigger than the payment was accepted")
	}
	share, err := store.AddShare(ctx, db, dinner, " Nino ", 4000)
	if err != nil {
		t.Fatal(err)
	}
	if got := spent(t, db).Spending; got != before-4000 {
		t.Errorf("spending with Nino's share = %d, want %d", got, before-4000)
	}
	cats, _ := store.CategoryTotals(ctx, db, time.Date(2026, 10, 1, 0, 0, 0, 0, store.Tbilisi), time.Date(2026, 11, 1, 0, 0, 0, 0, store.Tbilisi), "expense")
	if len(cats) != 1 || cats[0].Amount != 6000 {
		t.Errorf("category totals: %+v", cats)
	}
	owed, total, _ := store.Owed(ctx, db)
	if total != 4000 || len(owed) != 1 || owed[0].Person != "Nino" {
		t.Errorf("owed: %+v %d", owed, total)
	}

	// Nino pays back by transfer; a stranger's transfer of another amount isn't a match.
	addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: "2026-10-04T10:00:00", AmountMinor: 2500, Type: store.TypeTransferIn, Counterparty: "GIORGI EXAMPLE"})
	back := addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: "2026-10-05T10:00:00", AmountMinor: 4000, Type: store.TypeTransferIn, Counterparty: "NINO FRIEND"})
	shares, _ := store.SharesOf(ctx, db, dinner)
	cands, err := RepaymentCandidates(ctx, db, shares, 5)
	if err != nil || len(cands) != 1 || cands[0].ID != back || !cands[0].Sure() {
		t.Fatalf("candidates: %+v %v", cands, err)
	}
	income := spent(t, db).Income
	if err := SettleShares(ctx, db, cands[0].Covers, back); err != nil {
		t.Fatal(err)
	}
	if got := categoryOf(t, db, `t.id = ?`, back); got != store.CatRepayments {
		t.Errorf("repayment category = %q", got)
	}
	tot := spent(t, db)
	if tot.Income != income-4000 || tot.Spending != before-4000 {
		t.Errorf("after the repayment: %+v", tot)
	}
	if _, total, _ := store.Owed(ctx, db); total != 0 {
		t.Errorf("still owed %d", total)
	}

	// Reopening puts the transfer back where it was.
	if err := ReopenShare(ctx, db, share); err != nil {
		t.Fatal(err)
	}
	if got := categoryOf(t, db, `t.id = ?`, back); got != store.CatIncomeOther {
		t.Errorf("after reopening the transfer is %q", got)
	}

	// Forgiving makes the whole dinner your spending.
	if err := ForgiveShare(ctx, db, share, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := spent(t, db).Spending; got != before {
		t.Errorf("after forgiving: %d", got)
	}

	// Paid back in cash, with the wallet on: the cash goes into it.
	lunch := addTx(t, db, store.Transaction{AccountID: acc, OccurredAt: "2026-10-06T13:00:00", AmountMinor: -3000, Type: store.TypePurchase, MerchantRaw: "CAFE"})
	s2, _ := store.AddShare(ctx, db, lunch, "Nino", 1500)
	if _, err := CountCash(ctx, db, "GEL", 0, time.Date(2026, 10, 6, 9, 0, 0, 0, store.Tbilisi)); err != nil {
		t.Fatal(err)
	}
	if err := SettleInCash(ctx, db, []int64{s2}, time.Date(2026, 10, 7, 9, 0, 0, 0, store.Tbilisi)); err != nil {
		t.Fatal(err)
	}
	sh, _ := store.GetShare(ctx, db, s2)
	if sh.Status != store.SharePaid || !sh.RepaidBy.Valid {
		t.Fatalf("cash repayment: %+v", sh)
	}
	if lines, _ := CashExpected(ctx, db, time.Date(2026, 10, 8, 0, 0, 0, 0, store.Tbilisi)); len(lines) != 1 || lines[0].Expected != 1500 {
		t.Errorf("wallet after a cash repayment: %+v", lines)
	}
	if _, err := RemoveShare(ctx, db, s2); err != nil {
		t.Fatal(err)
	}
	if lines, _ := CashExpected(ctx, db, time.Date(2026, 10, 8, 0, 0, 0, 0, store.Tbilisi)); lines[0].Expected != 0 {
		t.Errorf("removing the share left %d in the wallet", lines[0].Expected)
	}
}
