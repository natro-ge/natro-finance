package store

import (
	"context"
	"database/sql"
	"strings"
	"testing"
	"time"
)

func splitTestDB(t *testing.T) (*DB, func(at string, amount, cat int64) int64) {
	t.Helper()
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	acc, _, _ := EnsureAccount(ctx, db, "TBC", "GE00TB••••0001", "GEL")
	return db, func(at string, amount, cat int64) int64 {
		tx := Transaction{AccountID: acc, OccurredAt: at, AmountMinor: amount, Currency: "GEL", Type: TypePurchase,
			AmountGELMinor: sql.NullInt64{Int64: amount, Valid: true}, Status: StatusConfirmed, Sources: SourceStatement,
			CategoryID: sql.NullInt64{Int64: cat, Valid: cat > 0}}
		if err := InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
		return tx.ID
	}
}

func catAmounts(t *testing.T, db *DB, sc Scope) map[string]int64 {
	t.Helper()
	cs, err := CategoryTotalsIn(context.Background(), db, oct, nov, "expense", sc)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, c := range cs {
		out[c.Name] = c.Amount
	}
	return out
}

var (
	oct = time.Date(2026, 10, 1, 0, 0, 0, 0, Tbilisi)
	nov = time.Date(2026, 11, 1, 0, 0, 0, 0, Tbilisi)
)

func TestSplits(t *testing.T) {
	ctx := context.Background()
	db, add := splitTestDB(t)
	groceries, _ := CategoryIDByName(ctx, db, "Groceries")
	shopping, _ := CategoryIDByName(ctx, db, "Shopping")
	gifts, _ := CategoryIDByName(ctx, db, "Gifts")
	bill := add("2026-10-05T12:00:00", -10000, groceries)
	add("2026-10-06T12:00:00", -2000, shopping)

	if err := AddSplit(ctx, db, bill, shopping, 3000); err != nil {
		t.Fatal(err)
	}
	if got := catAmounts(t, db, Scope{}); got["Groceries"] != 7000 || got["Shopping"] != 5000 {
		t.Errorf("by category after a split: %v", got)
	}
	tot, _ := PeriodTotals(ctx, db, oct, nov)
	if tot.Spending != 12000 || tot.Payments != 2 || tot.Count != 2 {
		t.Errorf("totals count a split payment once: %+v", tot)
	}
	if s, _ := Spending(ctx, db, oct, nov, Scope{CategoryID: shopping}); s != 5000 {
		t.Errorf("Shopping spending = %d", s)
	}
	// The Transactions filter finds it under either category; the sum is the part.
	rows, n, _ := ListTransactions(ctx, db, TxFilter{CategoryID: shopping})
	if n != 2 || len(rows) != 2 {
		t.Fatalf("Shopping lists %d", n)
	}
	for _, r := range rows {
		if r.ID == bill && (r.SplitMinor != -3000 || r.MainPart() != -7000 || strings.Join(r.SplitCats, ",") != "Shopping") {
			t.Errorf("row: split %d, main %d, cats %v", r.SplitMinor, r.MainPart(), r.SplitCats)
		}
	}
	if _, sum, _ := TxSum(ctx, db, TxFilter{CategoryID: shopping}); sum != -5000 {
		t.Errorf("Shopping sum = %d", sum)
	}
	if _, sum, _ := TxSum(ctx, db, TxFilter{}); sum != -12000 {
		t.Errorf("unfiltered sum = %d", sum)
	}

	// A second part into the same category adds up; limits hold.
	if err := AddSplit(ctx, db, bill, shopping, 1000); err != nil {
		t.Fatal(err)
	}
	if ss, _ := SplitsOf(ctx, db, bill); len(ss) != 1 || ss[0].Minor != -4000 {
		t.Errorf("splits = %+v", ss)
	}
	if err := AddSplit(ctx, db, bill, gifts, 6001); err == nil || !strings.Contains(err.Error(), "60.00") {
		t.Errorf("more than is left: %v", err)
	}
	if err := AddSplit(ctx, db, bill, groceries, 100); err == nil {
		t.Error("split into its own category accepted")
	}

	// Shared with someone: every part counts only your share.
	if _, err := AddShare(ctx, db, bill, "Nino", 5000); err != nil {
		t.Fatal(err)
	}
	if got := catAmounts(t, db, Scope{}); got["Groceries"] != 3000 || got["Shopping"] != 2000+2000 {
		t.Errorf("split and shared: %v", got)
	}

	// The statement settles lower than the splits: they shrink to fit.
	if _, err := db.Exec(`UPDATE transactions SET amount_minor = -2000, amount_gel_minor = -2000 WHERE id = ?`, bill); err != nil {
		t.Fatal(err)
	}
	b, _ := GetTransaction(ctx, db, bill)
	if ss, _ := SplitsOf(ctx, db, bill); len(ss) != 1 || ss[0].Minor != -2000 || b.SplitMinor != -2000 {
		t.Errorf("after the amount fell: split_minor %d, splits %+v", b.SplitMinor, ss)
	}
	// A small change stays with the transaction's own category.
	if _, err := db.Exec(`UPDATE transactions SET amount_minor = -9000, amount_gel_minor = -9000 WHERE id = ?`, bill); err != nil {
		t.Fatal(err)
	}
	if b, _ = GetTransaction(ctx, db, bill); b.SplitMinor != -2000 || b.MainPart() != -7000 {
		t.Errorf("after the amount rose: split %d, main %d", b.SplitMinor, b.MainPart())
	}

	// Removing the category the part went to gives it back.
	sid := mustSplit(t, db, bill)
	if _, err := RemoveSplit(ctx, db, sid); err != nil {
		t.Fatal(err)
	}
	if b, _ = GetTransaction(ctx, db, bill); b.SplitMinor != 0 {
		t.Errorf("after removing the split: %d", b.SplitMinor)
	}
}

func mustSplit(t *testing.T, db *DB, txID int64) int64 {
	t.Helper()
	ss, err := SplitsOf(context.Background(), db, txID)
	if err != nil || len(ss) == 0 {
		t.Fatalf("no split: %v", err)
	}
	return ss[0].ID
}

func TestSplitsFollowCategoryRemoval(t *testing.T) {
	ctx := context.Background()
	db, add := splitTestDB(t)
	groceries, _ := CategoryIDByName(ctx, db, "Groceries")
	pets, _ := InsertCategory(ctx, db, "Pets", "paw", "expense")
	toys, _ := InsertCategory(ctx, db, "Toys", "gift", "expense")
	bill := add("2026-10-05T12:00:00", -10000, groceries)
	if err := AddSplit(ctx, db, bill, pets, 2500); err != nil {
		t.Fatal(err)
	}
	uses, _ := CategoryUses(ctx, db)
	if uses[pets].Splits != 1 {
		t.Errorf("uses = %+v", uses[pets])
	}
	// Merged: the part moves along.
	if _, err := RemoveCategory(ctx, db, pets, toys); err != nil {
		t.Fatal(err)
	}
	if got := catAmounts(t, db, Scope{}); got["Toys"] != 2500 || got["Groceries"] != 7500 {
		t.Errorf("after merging: %v", got)
	}
	// Removed outright: the part goes back to the payment's own category.
	if _, err := RemoveCategory(ctx, db, toys, 0); err != nil {
		t.Fatal(err)
	}
	b, _ := GetTransaction(ctx, db, bill)
	if got := catAmounts(t, db, Scope{}); got["Groceries"] != 10000 || len(got) != 1 || b.SplitMinor != 0 {
		t.Errorf("after removing: %v, split %d", got, b.SplitMinor)
	}
}

func TestTags(t *testing.T) {
	ctx := context.Background()
	db, add := splitTestDB(t)
	groceries, _ := CategoryIDByName(ctx, db, "Groceries")
	taxi, _ := CategoryIDByName(ctx, db, "Taxi")
	a := add("2026-10-05T12:00:00", -4000, groceries)
	b := add("2026-10-06T12:00:00", -1500, taxi)
	c := add("2026-10-20T12:00:00", -9900, groceries)

	if got := SplitTagList(" #Batumi  trip, batumi trip ,, Work "); strings.Join(got, "|") != "Batumi trip|Work" {
		t.Errorf("SplitTagList = %q", got)
	}
	if err := SetTags(ctx, db, a, []string{"Batumi trip", "Work"}); err != nil {
		t.Fatal(err)
	}
	// Names match without regard to case: the existing tag is reused.
	if n, err := TagMany(ctx, db, []int64{a, b}, "BATUMI TRIP"); err != nil || n != 1 {
		t.Errorf("TagMany = %d, %v", n, err)
	}
	tags, _ := TagNames(ctx, db)
	if len(tags) != 2 || tags[0].Name != "Batumi trip" {
		t.Fatalf("tags = %+v", tags)
	}
	trip := tags[0].ID

	tot, _ := PeriodTotalsIn(ctx, db, oct, nov, Scope{TagID: trip})
	if tot.Spending != 5500 || tot.Count != 2 {
		t.Errorf("trip totals = %+v", tot)
	}
	if got := catAmounts(t, db, Scope{TagID: trip}); got["Groceries"] != 4000 || got["Taxi"] != 1500 {
		t.Errorf("trip by category: %v", got)
	}
	if rows, n, _ := ListTransactions(ctx, db, TxFilter{TagID: trip}); n != 2 || len(rows[0].Tags) == 0 {
		t.Errorf("trip lists %d", n)
	}
	v, _ := GetTxView(ctx, db, a)
	if len(v.Tags) != 2 || v.Tags[0].Name != "Batumi trip" || v.Tags[1].Name != "Work" {
		t.Errorf("view tags = %+v", v.Tags)
	}
	stats, _ := TagStats(ctx, db)
	if len(stats) != 2 || stats[0].Spent != 5500 || stats[0].Count != 2 || stats[0].Last[:10] != "2026-10-06" {
		t.Errorf("stats = %+v", stats)
	}

	// Untagging the last transaction removes the tag.
	if err := SetTags(ctx, db, a, []string{"Batumi trip"}); err != nil {
		t.Fatal(err)
	}
	if tags, _ = TagNames(ctx, db); len(tags) != 1 {
		t.Errorf("Work should be gone: %+v", tags)
	}
	// Renaming onto another tag merges them.
	if _, err := TagMany(ctx, db, []int64{c}, "Sea"); err != nil {
		t.Fatal(err)
	}
	tags, _ = TagNames(ctx, db)
	sea := tags[1].ID
	keep, err := RenameTag(ctx, db, sea, "batumi trip")
	if err != nil || keep != trip {
		t.Fatalf("merge = %d, %v", keep, err)
	}
	if _, n, _ := ListTransactions(ctx, db, TxFilter{TagID: trip}); n != 3 {
		t.Errorf("after merging, trip has %d", n)
	}
	if n, _ := UntagMany(ctx, db, []int64{a, b, c}, "Batumi Trip"); n != 3 {
		t.Errorf("UntagMany = %d", n)
	}
	if tags, _ = TagNames(ctx, db); len(tags) != 0 {
		t.Errorf("tags left: %+v", tags)
	}
	if err := SetTags(ctx, db, a, []string{strings.Repeat("x", 41)}); err == nil {
		t.Error("over-long tag accepted")
	}
}
