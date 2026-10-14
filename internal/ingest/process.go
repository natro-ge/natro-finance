package ingest

import (
	"context"
	"errors"
	"log"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// Processor parses pending raw events into transactions. Messages whose
// source has no parser yet stay pending and are retried after an upgrade;
// failures are retried when the parser version changes.
type Processor struct {
	DB *store.DB
	// OnTransaction is called for every event that created or updated a transaction.
	OnTransaction func(ctx context.Context, txID int64, created bool)
	// OnFailure is called when a message couldn't be parsed ("format changed?").
	OnFailure func(ctx context.Context, rawID int64, source string, err error)

	wake chan struct{}
}

func NewProcessor(db *store.DB) *Processor {
	return &Processor{DB: db, wake: make(chan struct{}, 1)}
}

// Notify asks the processor to run soon.
func (p *Processor) Notify() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run processes events when notified, and every minute as a safety net.
func (p *Processor) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if _, err := p.ProcessPending(ctx); err != nil && ctx.Err() == nil {
			log.Printf("ingest: process: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		case <-tick.C:
		}
	}
}

type rawEvent struct {
	id         int64
	receivedAt string
	source     string
	sender     string
	body       string
}

// ProcessPending parses up to 200 waiting events and returns how many it handled.
func (p *Processor) ProcessPending(ctx context.Context) (int, error) {
	rows, err := p.DB.QueryContext(ctx, `SELECT id, received_at, source, sender_or_package, body FROM raw_events
		WHERE source NOT IN ('tbc_xlsx', 'bog_xlsx')
		  AND (parse_status = 'pending' OR (parse_status = 'failed' AND parser_version < ?))
		ORDER BY id LIMIT 200`, parse.MessageParserVersion)
	if err != nil {
		return 0, err
	}
	var events []rawEvent
	for rows.Next() {
		var e rawEvent
		if err := rows.Scan(&e.id, &e.receivedAt, &e.source, &e.sender, &e.body); err != nil {
			rows.Close()
			return 0, err
		}
		events = append(events, e)
	}
	rows.Close()

	handled := 0
	for _, e := range events {
		at, _ := store.ParseTime(e.receivedAt)
		ev, err := parse.ParseMessage(parse.Message{Source: e.source, Sender: e.sender, Body: e.body, ReceivedAt: at})
		switch {
		case errors.Is(err, parse.ErrNoParser):
			continue // stays pending until a parser exists
		case errors.Is(err, parse.ErrNotTransaction):
			p.mark(ctx, e.id, "ignored", "", 0)
		case err != nil:
			p.mark(ctx, e.id, "failed", err.Error(), 0)
			if p.OnFailure != nil {
				p.OnFailure(ctx, e.id, e.source, err)
			}
		default:
			res, err := ledger.AddRealtime(ctx, p.DB, ev)
			if err != nil {
				p.mark(ctx, e.id, "failed", err.Error(), 0)
				if p.OnFailure != nil {
					p.OnFailure(ctx, e.id, e.source, err)
				}
				break
			}
			p.mark(ctx, e.id, "parsed", "", res.TxID)
			if p.OnTransaction != nil {
				p.OnTransaction(ctx, res.TxID, res.Created)
				if res.GapTxID != 0 {
					p.OnTransaction(ctx, res.GapTxID, true) // "what was this?"
				}
			}
		}
		handled++
	}
	return handled, nil
}

func (p *Processor) mark(ctx context.Context, id int64, status, errText string, txID int64) {
	var tx any
	if txID != 0 {
		tx = txID
	}
	if _, err := p.DB.ExecContext(ctx, `UPDATE raw_events SET parse_status = ?, error = ?, parser_version = ?, transaction_id = ? WHERE id = ?`,
		status, errText, parse.MessageParserVersion, tx, id); err != nil {
		log.Printf("ingest: mark %d: %v", id, err)
	}
}
