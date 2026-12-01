package store

import (
	"context"
	"testing"
	"time"
)

func TestStuckMessages(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, r := range []struct{ id, at, source, status string }{
		{"a", "2026-11-13T18:00:00", "bog_sms", "pending"},  // stuck
		{"b", "2026-11-14T09:00:00", "bog_sms", "pending"},  // stuck
		{"c", "2026-12-01T13:30:00", "bog_sms", "pending"},  // just arrived
		{"d", "2026-11-01T10:00:00", "bog_push", "pending"}, // no parser: waits by design
		{"e", "2026-11-10T10:00:00", "tbc_sms", "parsed"},
	} {
		if _, err := db.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, body, parse_status) VALUES (?, ?, ?, 'x', ?)`,
			r.id, r.at, r.source, r.status); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 1, 13, 40, 0, 0, Tbilisi)
	n, oldest, err := StuckMessages(ctx, db, []string{"bog_sms", "tbc_sms"}, now.Add(-time.Hour))
	if err != nil || n != 2 || oldest != "2026-11-13T18:00:00" {
		t.Errorf("stuck = %d since %q, %v", n, oldest, err)
	}
	if n, _, _ := StuckMessages(ctx, db, nil, now); n != 0 {
		t.Errorf("no sources = %d", n)
	}
}
