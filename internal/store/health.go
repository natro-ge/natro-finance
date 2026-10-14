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
	{"gwallet", "Google Wallet"}, {"unknown", "Other senders (ignored)"},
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
				COUNT(*) FILTER (WHERE parse_status = 'ignored' AND received_at >= ?)
			FROM raw_events WHERE source = ?`, since, since, since, s.Source).
			Scan(&h.Last, &h.Parsed, &h.Failed, &h.Pending, &h.Ignored)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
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
