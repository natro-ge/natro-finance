package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestCategoryEditing(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, _, _ := EnsureAccount(ctx, db, "TBC", "GE00TB••••0001", "GEL")
	taxi, _ := CategoryIDByName(ctx, db, "Taxi")
	transport, _ := CategoryIDByName(ctx, db, "Public transport")
	gifts, _ := CategoryIDByName(ctx, db, "Gifts")
	add := func(cat int64, origin string) int64 {
		tx := Transaction{AccountID: acc, OccurredAt: "2026-10-01T10:00:00", AmountMinor: -500, Currency: "GEL",
			AmountGELMinor: sql.NullInt64{Int64: -500, Valid: true}, Type: TypePurchase, Status: StatusConfirmed,
			CategoryID: sql.NullInt64{Int64: cat, Valid: true}, CategoryOrigin: origin}
		if err := InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
		return tx.ID
	}

	// Rename and recolour: the built-in identity stays.
	if err := UpdateCategory(ctx, db, taxi, "Rides", JoinIcon("car", "#e9496f")); err != nil {
		t.Fatal(err)
	}
	c, _ := GetCategory(ctx, db, taxi)
	if c.Name != "Rides" || c.Builtin != "Taxi" || c.Icon != "car #e9496f" {
		t.Errorf("after rename: %+v", c)
	}
	if id, _ := CategoryIDByName(ctx, db, "Taxi"); id != taxi {
		t.Errorf("seeded name no longer finds it")
	}
	if key, color := SplitIcon(c.Icon); key != "car" || color != "#e9496f" {
		t.Errorf("SplitIcon = %q %q", key, color)
	}
	if err := UpdateCategory(ctx, db, taxi, "Gifts", "car"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("duplicate name: %v", err)
	}

	// Protected categories can't go.
	cash, _ := CategoryIDByName(ctx, db, CatCash)
	if _, err := RemoveCategory(ctx, db, cash, 0); !errors.Is(err, ErrProtected) {
		t.Errorf("removing %s: %v", CatCash, err)
	}

	// Merge a user category into a built-in one: transactions, rules and the budget follow.
	mine, _ := InsertCategory(ctx, db, "Scooters", "scooter", "expense")
	t1 := add(mine, "user")
	if _, err := UpsertRule(ctx, db, Rule{Field: "merchant", MatchType: "contains", Pattern: "TOOLA", CategoryID: mine, Origin: "user"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO budgets (category_id, monthly_limit_gel_minor) VALUES (?, 5000)`, mine); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveCategory(ctx, db, mine, gifts); err != nil {
		t.Fatal(err)
	}
	tx, _ := GetTransaction(ctx, db, t1)
	if tx.CategoryID.Int64 != gifts || tx.CategoryOrigin != "user" {
		t.Errorf("merged transaction: %+v", tx)
	}
	var rules, budgets int
	db.QueryRow(`SELECT COUNT(*) FROM rules WHERE pattern = 'TOOLA' AND category_id = ?`, gifts).Scan(&rules)
	db.QueryRow(`SELECT COUNT(*) FROM budgets WHERE category_id = ?`, gifts).Scan(&budgets)
	if rules != 1 || budgets != 1 {
		t.Errorf("after merge: %d rules, %d budgets on the target", rules, budgets)
	}

	// Merging a built-in category into your own hands over its identity.
	own, _ := InsertCategory(ctx, db, "Getting around", "bus", "expense")
	if _, err := RemoveCategory(ctx, db, transport, own); err != nil {
		t.Fatal(err)
	}
	if id, _ := CategoryIDByName(ctx, db, "Public transport"); id != own {
		t.Errorf("Public transport's identity didn't move to the merged category (got %d, want %d)", id, own)
	}

	// Kinds don't mix.
	salary, _ := CategoryIDByName(ctx, db, CatSalary)
	if _, err := RemoveCategory(ctx, db, own, salary); err == nil {
		t.Error("merged spending into income")
	}

	// Removing to uncategorized drops rules and budget.
	t2 := add(taxi, "rule")
	if _, err := db.Exec(`INSERT INTO budgets (category_id, monthly_limit_gel_minor) VALUES (?, 3000)`, taxi); err != nil {
		t.Fatal(err)
	}
	n, err := RemoveCategory(ctx, db, taxi, 0)
	if err != nil || n != 1 {
		t.Fatalf("remove: %d, %v", n, err)
	}
	tx, _ = GetTransaction(ctx, db, t2)
	if tx.CategoryID.Valid || tx.CategoryOrigin != "none" {
		t.Errorf("removed category's transaction: %+v", tx)
	}
	db.QueryRow(`SELECT COUNT(*) FROM rules WHERE pattern = 'BOLT'`).Scan(&rules)
	db.QueryRow(`SELECT COUNT(*) FROM budgets WHERE category_id = ?`, taxi).Scan(&budgets)
	if rules != 0 || budgets != 0 {
		t.Errorf("after removing: %d rules, %d budgets left", rules, budgets)
	}
}
