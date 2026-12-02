package ledger

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

// A merchant with a subscription that also sells other things: once the plan
// is confirmed, only its own charges stay under Subscriptions.
func TestOnlyThePlanIsASubscription(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	acc, _, err := store.EnsureAccount(ctx, db, "TBC", "GE00TB••••0001", "GEL")
	if err != nil {
		t.Fatal(err)
	}
	pay := func(date string, gel int64, mcc string) int64 {
		t.Helper()
		at, _ := time.ParseInLocation(store.DateLayout, date, store.Tbilisi)
		tx := store.Transaction{AccountID: acc, OccurredAt: store.FormatTime(at.Add(14 * time.Hour)), AmountMinor: -gel,
			Currency: "GEL", AmountGELMinor: sql.NullInt64{Int64: -gel, Valid: true}, Type: store.TypePurchase,
			MerchantRaw: "GOOGLE", MCC: mcc, Status: store.StatusConfirmed, Sources: store.SourceStatement}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
		return tx.ID
	}
	var plan, other []int64
	for _, m := range []string{"06", "07", "08", "09", "10"} {
		plan = append(plan, pay("2026-"+m+"-10", 999, "5817"))
	}
	other = append(other, pay("2026-07-22", 4500, "5816"), pay("2026-09-03", 1500, "5817"))
	if _, err := Recategorize(ctx, db); err != nil {
		t.Fatal(err)
	}
	// Before any plan is confirmed, the merchant rule puts everything under Subscriptions.
	for _, id := range append(append([]int64(nil), plan...), other...) {
		if got := categoryOf(t, db, `t.id = ?`, id); got != store.CatSubscriptions {
			t.Fatalf("before: %d is %q", id, got)
		}
	}

	if _, err := DetectSubscriptions(ctx, db, time.Date(2026, 10, 20, 12, 0, 0, 0, store.Tbilisi)); err != nil {
		t.Fatal(err)
	}
	list, _ := store.RecurringList(ctx, db, store.RecurringCandidate)
	if len(list) != 1 || list[0].Amount != 999 {
		t.Fatalf("candidates = %+v", list)
	}
	if err := SetSubscriptionStatus(ctx, db, list[0].ID, store.RecurringConfirmed); err != nil {
		t.Fatal(err)
	}
	for _, id := range plan {
		if got := categoryOf(t, db, `t.id = ?`, id); got != store.CatSubscriptions {
			t.Errorf("plan charge %d is %q", id, got)
		}
	}
	// The rest fall through to what the card network says (5816: games).
	if got := categoryOf(t, db, `t.id = ?`, other[0]); got != "Entertainment" {
		t.Errorf("game purchase is %q", got)
	}
	if got := categoryOf(t, db, `t.id = ?`, other[1]); got == store.CatSubscriptions {
		t.Errorf("other digital purchase is still %q", got)
	}

	// Dismissing the plan brings the merchant rule back for all of them.
	if err := SetSubscriptionStatus(ctx, db, list[0].ID, store.RecurringDismissed); err != nil {
		t.Fatal(err)
	}
	if got := categoryOf(t, db, `t.id = ?`, other[0]); got != store.CatSubscriptions {
		t.Errorf("after dismissing: %q", got)
	}
}
