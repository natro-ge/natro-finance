package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestYearOverYear(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, _, _ := EnsureAccount(ctx, db, "TBC", "GE00TB••••0001", "GEL")
	groceries, _ := CategoryIDByName(ctx, db, "Groceries")
	taxi, _ := CategoryIDByName(ctx, db, "Taxi")
	add := func(at string, amount, cat int64) {
		tx := Transaction{AccountID: acc, OccurredAt: at, AmountMinor: -amount, Currency: "GEL", Type: TypePurchase,
			AmountGELMinor: sql.NullInt64{Int64: -amount, Valid: true}, Status: StatusConfirmed, Sources: SourceStatement,
			CategoryID: sql.NullInt64{Int64: cat, Valid: true}}
		if err := InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
	}
	add("2024-12-01T09:00:00", 500, taxi) // the ledger starts here: December 2024 is covered
	add("2025-03-10T12:00:00", 10000, groceries)
	add("2026-03-12T12:00:00", 15000, groceries)
	add("2025-10-05T12:00:00", 4000, groceries)
	add("2025-10-20T12:00:00", 99900, groceries) // after "to date" a year ago
	add("2026-10-05T12:00:00", 6000, taxi)

	now := time.Date(2026, 10, 14, 18, 0, 0, 0, Tbilisi)
	y, err := YearOverYear(ctx, db, now, Scope{})
	if err != nil {
		t.Fatal(err)
	}
	if len(y.Months) != 12 || y.Months[0].Month.Format("2006-01") != "2025-11" {
		t.Fatalf("months = %+v", y.Months)
	}
	if m := y.Months[0]; m.HasLast { // November 2024: before the ledger starts
		t.Errorf("Nov 2024 covered: %+v", m)
	}
	if m := y.Months[1]; !m.HasLast || m.Last != 500 { // December
		t.Errorf("December = %+v", m)
	}
	mar := y.Months[4]
	if mar.This != 15000 || mar.Last != 10000 || mar.Change() != 5000 {
		t.Errorf("March = %+v", mar)
	}
	oct := y.Months[11]
	if !oct.ToDate || oct.This != 6000 || oct.Last != 4000 {
		t.Errorf("October to date = %+v", oct)
	}
	if y.Compared != 11 || y.This != 21000 || y.Last != 14500 {
		t.Errorf("totals: %d months, %d vs %d", y.Compared, y.This, y.Last)
	}
	// Rolling comparison starts where last year is covered.
	if y.PrevFrom.Format("2006-01-02") != "2025-01-01" || y.From.Format("2006-01-02") != "2026-01-01" {
		t.Errorf("window %s / %s", y.PrevFrom, y.From)
	}
	if len(y.Items) != 2 || y.Items[0].Name != "Taxi" || y.Items[0].Change() != 6000 {
		t.Errorf("items = %+v", y.Items)
	}

	// One category: merchants instead of categories, months for it only.
	g, err := YearOverYear(ctx, db, now, Scope{CategoryID: groceries})
	if err != nil || g.Months[11].This != 0 || g.Months[4].This != 15000 {
		t.Errorf("groceries = %+v %v", g.Months, err)
	}
}
