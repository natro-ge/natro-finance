package networth_test

import (
	"context"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

func TestGoalProgress(t *testing.T) {
	ctx := context.Background()
	db := setup(t) // TBC: 1,000.00 on 31 Aug, 3,609.40 on 30 Sep
	var acc int64
	db.QueryRow(`SELECT id FROM accounts`).Scan(&acc)
	item, err := store.AddManualItem(ctx, db, "Savings elsewhere", "asset", "GEL", "2026-08-01", 50000)
	if err != nil {
		t.Fatal(err)
	}

	g := store.Goal{Name: "Trip", TargetMinor: 800000, Currency: "GEL", StartDate: "2026-09-01", TargetDate: "2026-12-01",
		Accounts: []int64{acc}, Items: []int64{item}}
	if _, err := store.SaveGoal(ctx, db, store.Goal{Name: "No links", TargetMinor: 100, Currency: "GEL", StartDate: "2026-09-01"}); err == nil {
		t.Error("a goal without links was saved")
	}
	if g.ID, err = store.SaveGoal(ctx, db, g); err != nil {
		t.Fatal(err)
	}
	g, _ = store.GetGoal(ctx, db, g.ID)
	if len(g.Accounts) != 1 || len(g.Items) != 1 {
		t.Fatalf("links: %+v", g)
	}

	now := time.Date(2026, 10, 1, 12, 0, 0, 0, store.Tbilisi)
	p := load(t, db).Goal(g, now)
	if p.Start != 150000 || p.Current != 410940 || p.Saved != 260940 {
		t.Fatalf("start %d, now %d, saved %d", p.Start, p.Current, p.Saved)
	}
	if p.Left != 389060 || p.Percent != 51 || p.Reached {
		t.Errorf("left %d, %d%%", p.Left, p.Percent)
	}
	// 61 days to go: about two months.
	if p.DaysLeft != 61 || p.PerMonth != 194148 {
		t.Errorf("%d days left, %d a month", p.DaysLeft, p.PerMonth)
	}
	// A steady line from 1,500 on 31 Aug to 8,000 on 1 Dec passes 30 Sep at a third of the way.
	if p.Status() != "on track" || p.Expected < 360000 || p.Expected > 370000 {
		t.Errorf("status %q, expected %d", p.Status(), p.Expected)
	}
	if p.Pace <= 0 || p.ETA.IsZero() || !p.ETA.After(now) {
		t.Errorf("pace %d, ETA %v", p.Pace, p.ETA)
	}
	if n := len(p.Chart.Labels); n < 90 || len(p.Chart.Values) != n || len(p.Chart.Plan) != n {
		t.Errorf("chart: %d labels, %d values, %d plan", n, len(p.Chart.Values), len(p.Chart.Plan))
	}
	if last := p.Chart.Values[len(p.Chart.Values)-1]; last != nil {
		t.Errorf("the chart has a value after today: %v", *last)
	}

	// Reached.
	g.TargetMinor = 400000
	if p := load(t, db).Goal(g, now); !p.Reached || p.Left != 0 || p.Percent != 100 || p.Status() != "reached" {
		t.Errorf("reached: %+v", p)
	}
}
