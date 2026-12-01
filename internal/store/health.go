package store

import (
	"context"
	"time"
)

// SourceHealth summarizes one capture source.
type SourceHealth struct {
	Source  string
	Name    string
	Last    string // received_at of the newest message, "" if never
	Parsed  int    // last 7 days
	Failed  int
	Pending int // waiting for a parser
	Ignored int
}

var sourceNames = []struct{ Source, Name string }{
	{"tbc_sms", "TBC SMS"}, {"bog_sms", "BoG SMS"}, {"bog_push", "BoG app notification"},
	{"tbc_push", "TBC app notification"}, {"gwallet", "Google Wallet"}, {"unknown", "Other senders (ignored)"},
}

// StuckAfter is how long a readable message may wait before parsing counts as stalled.
const StuckAfter = time.Hour

// StuckMessages counts messages from sources that have a parser (sources)
// still waiting to be read since before a time, and the oldest one's time.
// The processor reads them within a minute, so any is a stall (as from 13
// Nov 2026, when messages waiting for a parser filled every batch).
func StuckMessages(ctx context.Context, q Querier, sources []string, before time.Time) (int, string, error) {
	if len(sources) == 0 {
		return 0, "", nil
	}
	args := []any{FormatTime(before)}
	marks := ""
	for i, s := range sources {
		if i > 0 {
			marks += ", "
		}
		marks += "?"
		args = append(args, s)
	}
	var n int
	var oldest string
	err := q.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MIN(received_at), '') FROM raw_events
		WHERE parse_status = 'pending' AND received_at < ? AND source IN (`+marks+`)`, args...).Scan(&n, &oldest)
	return n, oldest, err
}

// CaptureHealth returns per-source counts for the last 7 days.
func CaptureHealth(ctx context.Context, q Querier, now time.Time) ([]SourceHealth, error) {
	since := FormatTime(now.AddDate(0, 0, -7))
	var out []SourceHealth
	for _, s := range sourceNames {
		h := SourceHealth{Source: s.Source, Name: s.Name}
		err := q.QueryRowContext(ctx, `SELECT COALESCE(MAX(received_at), ''),
				COUNT(*) FILTER (WHERE parse_status = 'parsed' AND received_at >= ?),
				COUNT(*) FILTER (WHERE parse_status = 'failed' AND received_at >= ?),
				COUNT(*) FILTER (WHERE parse_status = 'pending'),
				COUNT(*) FILTER (WHERE parse_status = 'ignored' AND duplicate_of IS NULL AND received_at >= ?)
			FROM raw_events WHERE source = ?`, since, since, since, s.Source).
			Scan(&h.Last, &h.Parsed, &h.Failed, &h.Pending, &h.Ignored)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// CaptureCompare counts one source's bank messages by who sent them: the
// phone app, MacroDroid (the shared token) or both, while the two run side
// by side (PLAN.md Phase 4).
type CaptureCompare struct {
	Source, Name string
	Both         int
	TokenOnly    int // MacroDroid only
	AppOnly      int
}

// CompareCapturers counts messages that became (or failed to become)
// transactions since a time. Copies the other capturer sent are matched to
// their first message by raw_events.duplicate_of.
func CompareCapturers(ctx context.Context, q Querier, since time.Time) ([]CaptureCompare, error) {
	var out []CaptureCompare
	for _, s := range sourceNames {
		if s.Source == "unknown" {
			continue
		}
		c := CaptureCompare{Source: s.Source, Name: s.Name}
		err := q.QueryRowContext(ctx, `SELECT
				COUNT(*) FILTER (WHERE copied),
				COUNT(*) FILTER (WHERE NOT copied AND device_id IS NULL),
				COUNT(*) FILTER (WHERE NOT copied AND device_id IS NOT NULL)
			FROM (SELECT r.device_id, EXISTS (SELECT 1 FROM raw_events d WHERE d.duplicate_of = r.id) AS copied
				FROM raw_events r
				WHERE r.source = ? AND r.received_at >= ? AND r.duplicate_of IS NULL
				  AND r.parse_status IN ('parsed', 'failed', 'pending'))`, s.Source, FormatTime(since)).
			Scan(&c.Both, &c.TokenOnly, &c.AppOnly)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// FailedEvent is a message no parser understood.
type FailedEvent struct {
	ID         int64
	ReceivedAt string
	Source     string
	Error      string
	Body       string
}

func FailedEvents(ctx context.Context, q Querier, limit int) ([]FailedEvent, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, received_at, source, error, body FROM raw_events
		WHERE parse_status = 'failed' ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FailedEvent
	for rows.Next() {
		var e FailedEvent
		if err := rows.Scan(&e.ID, &e.ReceivedAt, &e.Source, &e.Error, &e.Body); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// RetryFailedEvents puts failed messages back in the queue (after a parser fix).
func RetryFailedEvents(ctx context.Context, q Querier) (int64, error) {
	// Statement rows are read again by importing the file again.
	res, err := q.ExecContext(ctx, `UPDATE raw_events SET parse_status = 'pending', error = ''
		WHERE parse_status = 'failed' AND source NOT IN ('tbc_xlsx', 'bog_xlsx')`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LastImports returns the newest statement import per bank.
func LastImports(ctx context.Context, q Querier) (map[string]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT bank, MAX(imported_at) FROM imports GROUP BY bank`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var bank, at string
		if err := rows.Scan(&bank, &at); err != nil {
			return nil, err
		}
		out[bank] = at
	}
	return out, rows.Err()
}
