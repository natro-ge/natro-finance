package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

func TestWeeklyReport(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 9, 6, 20, 30, 0, 0, store.Tbilisi) // Sunday
	c, db := setup(t, now)
	taxi, _ := store.CategoryIDByName(ctx, db, "Taxi")
	store.SetBudget(ctx, db, taxi, 1000) // 12.00 spent
	db.Exec(`INSERT INTO recurring (match_key, name, typical_amount_minor, currency, typical_gel_minor, period, charges,
		first_seen, last_seen, next_expected, status) VALUES ('m:1', 'NETFLIX', 1549, 'USD', 4210, 'monthly', 3,
		'2026-07-09', '2026-08-09', '2026-09-09', 'confirmed')`)

	text, err := c.WeeklyReport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Week 31 Aug – 6 Sep", "Spent <b>188.60 ₾</b>", // groceries, taxi, Netflix, ATM
		"• Groceries  34.50 ₾", "• Taxi 120%, over budget", "NETFLIX: 15.49 $ ≈ 42.10 ₾ on Wed 9 Sep",
		"Net worth", "Time to import this week's statements",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("weekly report lacks %q:\n%s", want, text)
		}
	}
}

func TestMonthlyReport(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 10, 1, 9, 0, 0, 0, store.Tbilisi))
	groceries, _ := store.CategoryIDByName(ctx, db, "Groceries")
	taxi, _ := store.CategoryIDByName(ctx, db, "Taxi")
	store.SetBudget(ctx, db, groceries, 5000)
	store.SetBudget(ctx, db, taxi, 1000)

	text, err := c.MonthlyReport(ctx, time.Date(2026, 9, 1, 0, 0, 0, 0, store.Tbilisi))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<b>September 2026</b>", "income 3,025.00 ₾", "saved <b>", "Top categories",
		"<b>Budgets</b> · 1 of 2 kept\nOver: Taxi (+2.00 ₾)", "<b>Net worth</b> · 3,609.40 ₾ at the end of September",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("monthly report lacks %q:\n%s", want, text)
		}
	}
	// Nothing to compare with: no "than August".
	if strings.Contains(text, "than August") {
		t.Errorf("compares with a month without data:\n%s", text)
	}
	if empty, _ := c.MonthlyReport(ctx, time.Date(2026, 5, 1, 0, 0, 0, 0, store.Tbilisi)); !strings.Contains(empty, "No transactions") {
		t.Errorf("empty month: %s", empty)
	}
}
