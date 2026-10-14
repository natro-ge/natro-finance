package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

func TestBudgetsAndAlerts(t *testing.T) {
	ctx := context.Background()
	c, db := setup(t, time.Date(2026, 9, 30, 12, 0, 0, 0, store.Tbilisi))
	if text, _ := c.Budget(ctx); !strings.Contains(text, "No budgets yet") {
		t.Errorf("no budgets: %q", text)
	}
	groceries, _ := store.CategoryIDByName(ctx, db, "Groceries")
	taxi, _ := store.CategoryIDByName(ctx, db, "Taxi")
	store.SetBudget(ctx, db, groceries, 4000) // 34.50 spent: 86%
	store.SetBudget(ctx, db, taxi, 1000)      // 12.00 spent: 120%

	alerts, err := c.BudgetAlerts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 2 || !strings.Contains(alerts[0], "Taxi</b> is over budget") || !strings.Contains(alerts[0], "120%") ||
		!strings.Contains(alerts[1], "Groceries</b>: 86%") {
		t.Fatalf("alerts = %q", alerts)
	}
	if again, _ := c.BudgetAlerts(ctx); len(again) != 0 {
		t.Errorf("repeated: %q", again)
	}
	// A new limit re-arms the alerts: 34.50 of 35 crosses 80% again.
	store.SetBudget(ctx, db, groceries, 3500)
	if again, _ := c.BudgetAlerts(ctx); len(again) != 1 || !strings.Contains(again[0], "98%") {
		t.Errorf("after a limit change: %q", again)
	}

	text, err := c.Budget(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Budgets · September", "Taxi <b>120%</b>", "▓▓▓▓▓▓▓▓▓▓", "over by 2.00 ₾", "Groceries <b>98%</b>"} {
		if !strings.Contains(text, want) {
			t.Errorf("/budget lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "Taxi") > strings.Index(text, "Groceries") {
		t.Errorf("not fullest first:\n%s", text)
	}

	// The scheduler sends them too.
	store.SetBudget(ctx, db, groceries, 3000)
	var sent []string
	s := &Scheduler{Core: c, Send: func(ctx context.Context, text string) { sent = append(sent, text) }}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || !strings.Contains(sent[0], "Groceries</b> is over budget") {
		t.Errorf("scheduler sent %q", sent)
	}
}

func TestBudgetAverages(t *testing.T) {
	ctx := context.Background()
	_, db := setup(t, time.Time{})
	m, err := store.Budgets(ctx, db, time.Date(2026, 10, 15, 12, 0, 0, 0, store.Tbilisi))
	if err != nil {
		t.Fatal(err)
	}
	// Data starts in September, so the average is over that month alone.
	if m.Months != 1 || m.DaysLeft != 17 {
		t.Errorf("months = %d, days left = %d", m.Months, m.DaysLeft)
	}
	for _, l := range m.Lines {
		if l.Name == "Groceries" && (l.Average != 3450 || l.LastMonth != 3450 || l.Suggest() != 4000 || l.Spent != 0) {
			t.Errorf("groceries = %+v, suggest %d", l, l.Suggest())
		}
	}
}

func TestBackupOverdue(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, store.Tbilisi)
	c, _ := setup(t, now)
	var sent []string
	s := &Scheduler{Core: c, Send: func(ctx context.Context, text string) { sent = append(sent, text) }}
	last, ok := now.Add(-30*time.Hour), true
	s.LastBackup = func() (time.Time, bool) { return last, ok }
	s.Tick(ctx)
	if len(sent) != 0 {
		t.Fatalf("warned about a recent backup: %q", sent)
	}
	last = now.Add(-73 * time.Hour)
	s.Tick(ctx)
	s.Tick(ctx)
	if len(sent) != 1 || !strings.Contains(sent[0], "last backup was 3 days ago") {
		t.Fatalf("sent = %q", sent)
	}
	ok = false // not set up: nothing to say
	c.Now = func() time.Time { return now.AddDate(0, 0, 1) }
	s.Tick(ctx)
	if len(sent) != 1 {
		t.Errorf("warned without backups set up: %q", sent)
	}
}
