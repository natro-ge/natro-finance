package recurring

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

type ledger struct {
	t   *testing.T
	db  *store.DB
	acc int64
}

func newLedger(t *testing.T) *ledger {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	acc, _, err := store.EnsureAccount(ctx, db, "TBC", "GE00TB••••0001", "GEL")
	if err != nil {
		t.Fatal(err)
	}
	return &ledger{t, db, acc}
}

func day(s string) time.Time {
	t, err := time.ParseInLocation(store.DateLayout, s, store.Tbilisi)
	if err != nil {
		panic(err)
	}
	return t.Add(14 * time.Hour)
}

// pay records a card payment of gel tetri at merchant; usd > 0 makes it a
// foreign charge of that many cents.
func (l *ledger) pay(date, merchant string, gel, usd int64) {
	l.t.Helper()
	ctx := context.Background()
	m, err := store.EnsureMerchant(ctx, l.db, merchant)
	if err != nil {
		l.t.Fatal(err)
	}
	tx := store.Transaction{AccountID: l.acc, OccurredAt: store.FormatTime(day(date)), AmountMinor: -gel, Currency: "GEL",
		AmountGELMinor: sql.NullInt64{Int64: -gel, Valid: true}, Type: store.TypePurchase, MerchantRaw: merchant,
		MerchantID: sql.NullInt64{Int64: m.ID, Valid: true}, Status: store.StatusConfirmed, Sources: store.SourceStatement}
	if usd > 0 {
		tx.OriginalAmountMinor = sql.NullInt64{Int64: usd, Valid: true}
		tx.OriginalCurrency = sql.NullString{String: "USD", Valid: true}
	}
	if err := store.InsertTransaction(ctx, l.db, &tx); err != nil {
		l.t.Fatal(err)
	}
}

func (l *ledger) transfer(date, who, iban string, gel int64) {
	l.t.Helper()
	tx := store.Transaction{AccountID: l.acc, OccurredAt: store.FormatTime(day(date)), AmountMinor: -gel, Currency: "GEL",
		AmountGELMinor: sql.NullInt64{Int64: -gel, Valid: true}, Type: store.TypeTransferOut, Counterparty: who,
		CounterpartyAccount: iban, Status: store.StatusConfirmed, Sources: store.SourceStatement}
	if err := store.InsertTransaction(context.Background(), l.db, &tx); err != nil {
		l.t.Fatal(err)
	}
}

func byName(fs []Found) map[string]Found {
	out := map[string]Found{}
	for _, f := range fs {
		out[f.Name] = f
	}
	return out
}

func TestFind(t *testing.T) {
	l := newLedger(t)
	// A dollar subscription: the GEL amount moves with the rate, the price doesn't.
	for i, d := range []string{"2026-07-03", "2026-08-03", "2026-09-03", "2026-10-03"} {
		l.pay(d, "NETFLIX", 4180+int64(i)*15, 1549)
	}
	// Rent by transfer, twice so far.
	l.transfer("2026-09-01", "LANDLORD NAME", "GE11TB••••0042", 120000)
	l.transfer("2026-10-01", "LANDLORD NAME", "GE11TB••••0042", 120000)
	// Weekly gym class.
	for _, d := range []string{"2026-09-20", "2026-09-27", "2026-10-04", "2026-10-11"} {
		l.pay(d, "GYM CLASS", 2000, 0)
	}
	// Irregular coffee, and two different restaurant bills a month apart.
	for _, d := range []string{"2026-09-02", "2026-09-04", "2026-09-11", "2026-09-30", "2026-10-02", "2026-10-09"} {
		l.pay(d, "COFFEE LAB", 650, 0)
	}
	l.pay("2026-09-05", "RESTAURANT", 5000, 0)
	l.pay("2026-10-05", "RESTAURANT", 5800, 0)
	// A subscription that ended in the spring.
	for _, d := range []string{"2026-01-10", "2026-02-10", "2026-03-10"} {
		l.pay(d, "OLD APP", 999, 0)
	}
	// A price rise: 9.99 → 11.99 from September.
	for _, d := range []string{"2026-06-15", "2026-07-15", "2026-08-15"} {
		l.pay(d, "SPOTIFY", 999, 0)
	}
	l.pay("2026-09-15", "SPOTIFY", 1199, 0)
	l.pay("2026-10-15", "SPOTIFY", 1199, 0)
	// A monthly plan, plus a one-off purchase from the same shop the day before
	// a renewal that came 26 days after the previous one.
	l.pay("2026-07-20", "APP STORE", 590, 0)
	l.pay("2026-08-20", "APP STORE", 590, 0)
	l.pay("2026-09-14", "APP STORE", 708, 0)
	l.pay("2026-09-15", "APP STORE", 595, 0)
	// One month skipped (a failed payment).
	for _, d := range []string{"2026-07-05", "2026-08-05", "2026-10-05"} {
		l.pay(d, "ICLOUD", 299, 0)
	}

	fs, err := Find(context.Background(), l.db, day("2026-10-16"))
	if err != nil {
		t.Fatal(err)
	}
	got := byName(fs)
	if f := got["APP STORE"]; f.Period != "monthly" || f.Charges != 3 || f.Amount != 590 {
		t.Errorf("app store = %+v", f)
	}
	if len(fs) != 6 {
		t.Errorf("found %d: %+v", len(fs), fs)
	}
	if f := got["NETFLIX"]; f.Period != "monthly" || f.Currency != "USD" || f.Amount != 1549 || f.Charges != 4 ||
		f.Next.Format(store.DateLayout) != "2026-11-03" || f.AmountGEL < 4180 {
		t.Errorf("netflix = %+v", f)
	}
	if f := got["LANDLORD NAME"]; f.Period != "monthly" || f.Amount != 120000 || f.Key != "c:GE11TB••••0042" {
		t.Errorf("rent = %+v", f)
	}
	if f := got["GYM CLASS"]; f.Period != "weekly" || f.Next.Format(store.DateLayout) != "2026-10-18" {
		t.Errorf("gym = %+v", f)
	}
	if f := got["SPOTIFY"]; f.Amount != 1199 || f.Charges != 2 {
		t.Errorf("spotify after the price rise = %+v", f)
	}
	if f := got["ICLOUD"]; f.Period != "monthly" || f.Next.Format(store.DateLayout) != "2026-11-05" {
		t.Errorf("icloud = %+v", f)
	}
	for _, name := range []string{"COFFEE LAB", "RESTAURANT", "OLD APP"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s detected as recurring", name)
		}
	}
}

func TestDetectKeepsDecisions(t *testing.T) {
	ctx := context.Background()
	l := newLedger(t)
	for _, d := range []string{"2026-08-03", "2026-09-03", "2026-10-03"} {
		l.pay(d, "NETFLIX", 4200, 1549)
		l.pay(d, "SOME GAME", 500, 0)
	}
	now := day("2026-10-10")
	res, err := Detect(ctx, l.db, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.New) != 2 {
		t.Fatalf("first run: %+v", res)
	}
	list, _ := store.RecurringList(ctx, l.db, store.RecurringCandidate)
	ids := map[string]int64{}
	for _, r := range list {
		ids[r.Name] = r.ID
	}
	store.SetRecurringStatus(ctx, l.db, ids["NETFLIX"], store.RecurringConfirmed)
	store.SetRecurringStatus(ctx, l.db, ids["SOME GAME"], store.RecurringDismissed)

	l.pay("2026-11-03", "NETFLIX", 4250, 1549)
	res, err = Detect(ctx, l.db, day("2026-11-04"))
	if err != nil || len(res.New) != 0 || res.Updated != 2 {
		t.Fatalf("second run: %+v %v", res, err)
	}
	r, _ := store.GetRecurring(ctx, l.db, ids["NETFLIX"])
	if r.Status != store.RecurringConfirmed || r.Charges != 4 || r.NextExpected != "2026-12-03" || r.MonthlyGEL() < 4200 {
		t.Errorf("netflix after a new charge = %+v", r)
	}
	if g, _ := store.GetRecurring(ctx, l.db, ids["SOME GAME"]); g.Status != store.RecurringDismissed {
		t.Errorf("dismissal not kept: %+v", g)
	}

	// Months later both stopped: the confirmed one stays (it shows as late),
	// a candidate that no longer qualifies is dropped.
	store.SetRecurringStatus(ctx, l.db, ids["SOME GAME"], store.RecurringCandidate)
	res, _ = Detect(ctx, l.db, day("2027-03-01"))
	if res.Removed != 1 {
		t.Errorf("stale run: %+v", res)
	}
	if r, err := store.GetRecurring(ctx, l.db, ids["NETFLIX"]); err != nil || r.DaysUntil(day("2027-03-01")) >= 0 {
		t.Errorf("confirmed one: %+v %v", r, err)
	}
}

func TestPriceChangeKeepsConfirmation(t *testing.T) {
	ctx := context.Background()
	l := newLedger(t)
	for _, d := range []string{"2026-06-15", "2026-07-15", "2026-08-15"} {
		l.pay(d, "SPOTIFY", 999, 0)
	}
	Detect(ctx, l.db, day("2026-08-20"))
	list, _ := store.RecurringList(ctx, l.db, "")
	if len(list) != 1 {
		t.Fatalf("list = %+v", list)
	}
	store.SetRecurringStatus(ctx, l.db, list[0].ID, store.RecurringConfirmed)
	l.pay("2026-09-15", "SPOTIFY", 1199, 0)
	l.pay("2026-10-15", "SPOTIFY", 1199, 0)
	res, err := Detect(ctx, l.db, day("2026-10-20"))
	if err != nil || len(res.New) != 0 {
		t.Fatalf("after the price rise: %+v %v", res, err)
	}
	r, _ := store.GetRecurring(ctx, l.db, list[0].ID)
	if r.Status != store.RecurringConfirmed || r.Amount != 1199 || r.NextExpected != "2026-11-15" {
		t.Errorf("spotify = %+v", r)
	}
	// The old price stays in the plan's range, so its charges are still the plan's.
	if r.Low != 999 || r.High != 1199 || !res.PlansChanged {
		t.Errorf("range = %d..%d, plans changed = %v", r.Low, r.High, res.PlansChanged)
	}
	if !r.Covers(-999, "GEL") || !r.Covers(-1199, "GEL") || r.Covers(-2500, "GEL") || r.Covers(-1199, "USD") {
		t.Error("Covers")
	}
	// Once the old charges leave the lookback, the range doesn't narrow.
	for m := day("2026-11-15"); !m.After(day("2028-09-15")); m = m.AddDate(0, 1, 0) {
		l.pay(m.Format(store.DateLayout), "SPOTIFY", 1199, 0)
	}
	now := day("2028-09-20")
	if !now.AddDate(0, 0, -lookback).After(day("2026-08-15")) {
		t.Fatal("the 9.99 charges are still in the lookback")
	}
	if res, _ := Detect(ctx, l.db, now); res.PlansChanged {
		t.Error("an unchanged plan reported a change")
	}
	if r, _ = store.GetRecurring(ctx, l.db, list[0].ID); r.Low != 999 || r.High != 1199 || r.NextExpected != "2028-10-15" {
		t.Errorf("after the lookback: %+v", r)
	}
}

func TestPlanAmongOtherPurchases(t *testing.T) {
	l := newLedger(t)
	// A 9.99 plan; the same merchant also sells things at other prices.
	for i, d := range []string{"2026-06-10", "2026-07-10", "2026-08-10", "2026-09-10", "2026-10-10"} {
		l.pay(d, "GOOGLE", 999, 0)
		l.pay(d[:8]+"2"+string(rune('0'+i)), "GOOGLE", int64(3000+700*i), 0)
	}
	found, err := Find(context.Background(), l.db, day("2026-10-20"))
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Amount != 999 || found[0].Low != 999 || found[0].High != 999 || found[0].Varies {
		t.Fatalf("found = %+v", found)
	}
}

func TestMonthlyBills(t *testing.T) {
	ctx := context.Background()
	l := newLedger(t)
	// Electricity: monthly, a different amount each time.
	for i, d := range []string{"2026-07-15", "2026-08-14", "2026-09-16", "2026-10-15"} {
		l.pay(d, "TELASI", []int64{4500, 6200, 3800, 5100}[i], 0)
	}
	// Internet top-ups, sometimes several a month (a bill category).
	silk, _ := store.CategoryIDByName(ctx, l.db, "Mobile & Internet")
	for _, d := range []string{"2026-08-01", "2026-08-03", "2026-08-09", "2026-08-20", "2026-09-04", "2026-09-18", "2026-10-02", "2026-10-07", "2026-10-12"} {
		l.pay(d, "SILKNET", 700, 0)
	}
	l.db.Exec(`UPDATE transactions SET category_id = ? WHERE merchant_raw = 'SILKNET'`, silk)
	// Phone top-ups once or twice a month.
	for _, d := range []string{"2026-08-02", "2026-08-20", "2026-09-05", "2026-10-01", "2026-10-12"} {
		l.pay(d, "MAGTI", 1000, 0)
	}
	// Groceries several times a month, a bill that stopped, and one that's
	// only been paid for two months.
	for _, d := range []string{"2026-08-01", "2026-08-08", "2026-08-15", "2026-09-01", "2026-09-09", "2026-09-20", "2026-10-02", "2026-10-09", "2026-10-11"} {
		l.pay(d, "NIKORA", 3000, 0)
	}
	for _, d := range []string{"2026-04-03", "2026-05-04", "2026-06-02"} {
		l.pay(d, "OLD GYM", 9000, 0)
	}
	for _, d := range []string{"2026-09-03", "2026-10-03"} {
		l.pay(d, "NEW CLUB", 2000+1, 0)
	}
	l.pay("2026-08-25", "NEW CLUB", 9900, 0)
	// A fixed price paid late after declined attempts: monthly, irregular days.
	for _, d := range []string{"2026-07-26", "2026-08-27", "2026-09-10", "2026-10-10"} {
		l.pay(d, "SPOTIFY", 800, 299)
	}

	fs, err := Find(ctx, l.db, day("2026-10-16"))
	if err != nil {
		t.Fatal(err)
	}
	got := byName(fs)
	if f := got["TELASI"]; !f.Varies || f.Period != "monthly" || f.Amount != 5100 || f.Charges != 4 || f.Next.Format(store.DateLayout) != "2026-11-15" {
		t.Errorf("electricity = %+v", f)
	}
	if f := got["MAGTI"]; !f.Varies || f.Amount != 2000 || f.Charges != 5 {
		t.Errorf("top-ups = %+v", f)
	}
	if f := got["SILKNET"]; f.Period != "monthly" || f.Charges != 9 {
		t.Errorf("several top-ups a month = %+v", f)
	}
	for _, name := range []string{"NIKORA", "OLD GYM"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s suggested", name)
		}
	}
	if f := got["SPOTIFY"]; f.Varies || f.Period != "monthly" || f.Amount != 299 || f.Currency != "USD" || f.Charges != 4 {
		t.Errorf("late fixed price = %+v", f)
	}
	if f, ok := got["NEW CLUB"]; ok && f.Varies {
		t.Errorf("new club as a varying bill: %+v", f)
	}

	// Stored once, followed as the amount moves, and a dismissal sticks.
	res, err := Detect(ctx, l.db, day("2026-10-16"))
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	l.db.QueryRow(`SELECT id FROM recurring WHERE name = 'TELASI' AND amount_varies = 1`).Scan(&id)
	if id == 0 || len(res.New) != len(fs) {
		t.Fatalf("detect = %+v", res)
	}
	store.SetRecurringStatus(ctx, l.db, id, store.RecurringDismissed)
	l.pay("2026-11-14", "TELASI", 9000, 0)
	res, _ = Detect(ctx, l.db, day("2026-11-16"))
	r, _ := store.GetRecurring(ctx, l.db, id)
	if len(res.New) != 0 || r.Status != store.RecurringDismissed || r.Charges != 5 || r.Amount != 5100 {
		t.Errorf("after a bigger bill: %+v, %+v", res, r)
	}
}
