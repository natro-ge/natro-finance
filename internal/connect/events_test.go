package connect

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func (w *world) watch(when time.Time) *Watcher {
	w.t.Helper()
	watcher := &Watcher{DB: w.db, Now: func() time.Time { return when }}
	if err := watcher.Check(w.ctx); err != nil {
		w.t.Fatal(err)
	}
	return watcher
}

func TestWhatHappenedIsToldOnce(t *testing.T) {
	w := newWorld(t)
	start := w.get("/events")
	if len(at(t, start, "events").([]any)) != 0 {
		t.Fatalf("no backlog before a cursor: %v", start)
	}
	w.watch(now)
	w.watch(now.Add(time.Minute)) // nothing twice
	v := w.get("/events?since=0")
	lines := map[string]string{}
	for _, e := range at(t, v, "events").([]any) {
		kind := at(t, e, "kind").(string)
		if lines[kind] != "" {
			t.Errorf("%s twice: %v", kind, v)
		}
		lines[kind] = at(t, e, "line").(string)
	}
	for kind, want := range map[string]string{
		EventLargePayment: "WOLT",           // 90 at a 30 place, on the 4th
		EventNewMerchant:  "STAMBA CAFE",    // first paid this month
		EventBudget80:     "Food delivery",  // 90 of 100
		EventNewRecurring: "SPOTIFY",        // waiting for his yes
	} {
		if !strings.Contains(lines[kind], want) {
			t.Errorf("%s: %q, want %q in it", kind, lines[kind], want)
		}
	}
	if lines[EventWeekly] != "" || lines[EventSalaryLate] != "" {
		t.Errorf("not due yet: %v", lines)
	}
	cursor := int64(at(t, v, "cursor").(float64))
	if after := w.get(fmt.Sprintf("/events?since=%d", cursor)); len(at(t, after, "events").([]any)) != 0 {
		t.Errorf("past the cursor: %v", after)
	}
	if res := w.raw("/events?since=x", testToken); res.Code != 400 {
		t.Errorf("a bad cursor: %d", res.Code)
	}
}

func TestTheSummariesComeAsTheBotSendsThem(t *testing.T) {
	w := newWorld(t)
	sunday := time.Date(2026, 11, 8, 20, 30, 0, 0, now.Location())
	watcher := &Watcher{DB: w.db, Now: func() time.Time { return sunday },
		Weekly: func(context.Context) (string, error) { return "<b>Week 2 – 8 Nov</b>\nSpent <b>310.00 ₾</b> &amp; more", nil }}
	for range 2 {
		if err := watcher.Check(w.ctx); err != nil {
			t.Fatal(err)
		}
	}
	var weekly []any
	for _, e := range at(t, w.get("/events?since=0"), "events").([]any) {
		if at(t, e, "kind") == EventWeekly {
			weekly = append(weekly, e)
		}
	}
	if len(weekly) != 1 || at(t, weekly[0], "text") != "Week 2 – 8 Nov\nSpent 310.00 ₾ & more" {
		t.Errorf("weekly: %v", weekly)
	}
}
