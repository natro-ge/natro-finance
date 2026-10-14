package store

import (
	"context"
	"testing"
)

// Migration 0008 turns the old emoji icons into icon keys.
func TestIconKeyMigration(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Rows as they looked before the migration.
	if _, err := db.ExecContext(ctx, `INSERT INTO categories (name, icon, kind) VALUES ('Old pets', '🐶', 'expense'), ('Odd', '🦄', 'expense');
		UPDATE categories SET icon = '🍽️' WHERE name = 'Restaurants & Cafés';
		UPDATE categories SET icon = '🛒' WHERE name = 'Groceries'`); err != nil {
		t.Fatal(err)
	}
	sql, err := migrationFS.ReadFile("migrations/0008_icon_keys.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Old pets": "paw", "Odd": "tag", "Restaurants & Cafés": "utensils", "Groceries": "cart"} {
		var icon string
		db.QueryRowContext(ctx, `SELECT icon FROM categories WHERE name = ?`, name).Scan(&icon)
		if icon != want {
			t.Errorf("%s: icon %q, want %q", name, icon, want)
		}
	}
}
