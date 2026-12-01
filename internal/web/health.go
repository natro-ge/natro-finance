package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

type healthData struct {
	IngestOn    bool
	TokenOn     bool // MacroDroid's shared token is set
	BotOn       bool
	Sources     []store.SourceHealth
	Failed      []store.FailedEvent
	Missing     []store.TxView // Wallet taps waiting for an amount, old balance gaps
	OldPending  []store.TxView // real-time captures no statement has confirmed yet
	LastImports map[string]string
	BackupOn    bool   // the nightly backup has run at least once
	LastBackup  string // stored time format
	BackupLate  bool
	// Compare counts who captured each bank message while the phone app and
	// MacroDroid run side by side (only once a phone is paired).
	Compare      []store.CaptureCompare
	CompareSince string
	// Bank messages a parser exists for, still unread after store.StuckAfter:
	// parsing has stalled (as from 13 Nov 2026).
	StuckCount int
	StuckSince string
}

// MissingGaps reports whether balance-check placeholders, booked before
// that check was turned off, are still waiting.
func (d healthData) MissingGaps() bool {
	for _, t := range d.Missing {
		if t.AmountMinor != 0 {
			return true
		}
	}
	return false
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now()
	d := healthData{IngestOn: s.Ingest != nil, TokenOn: s.IngestTokenOn, BotOn: s.BotOn}
	var err error
	if d.Sources, err = store.CaptureHealth(ctx, s.DB, now); err != nil {
		s.fail(w, err)
		return
	}
	if d.StuckCount, d.StuckSince, err = store.StuckMessages(ctx, s.DB, parse.ParserSources(), now.Add(-store.StuckAfter)); err != nil {
		s.fail(w, err)
		return
	}
	if d.Failed, err = store.FailedEvents(ctx, s.DB, 20); err != nil {
		s.fail(w, err)
		return
	}
	if d.Missing, _, err = store.ListTransactions(ctx, s.DB, store.TxFilter{Status: store.StatusMissing, Limit: 20}); err != nil {
		s.fail(w, err)
		return
	}
	if d.OldPending, _, err = store.ListTransactions(ctx, s.DB, store.TxFilter{Status: store.StatusPending,
		To: now.AddDate(0, 0, -7).Format(store.DateLayout), Limit: 20}); err != nil {
		s.fail(w, err)
		return
	}
	if d.LastImports, err = store.LastImports(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	if s.Devices != nil {
		devs, err := s.Devices.List(ctx)
		if err != nil {
			s.fail(w, err)
			return
		}
		if len(devs) > 0 {
			since := now.AddDate(0, 0, -14)
			d.CompareSince = store.FormatTime(since)
			if d.Compare, err = store.CompareCapturers(ctx, s.DB, since); err != nil {
				s.fail(w, err)
				return
			}
		}
	}
	if s.LastBackup != nil {
		if at, ok := s.LastBackup(); ok {
			d.BackupOn, d.LastBackup, d.BackupLate = true, store.FormatTime(at), now.Sub(at) > 48*time.Hour
		}
	}
	s.render(w, r, "health", page{Title: "Health", Active: "health", D: d})
}

func (s *Server) healthRetry(w http.ResponseWriter, r *http.Request) {
	n, err := store.RetryFailedEvents(r.Context(), s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.OnRetry != nil {
		s.OnRetry()
	}
	redirectFlash(w, r, "/health", fmt.Sprintf("%d messages queued to be read again.", n))
}

// apiSummary is small JSON for the phone widget (Phase 4): month spending,
// income and when each source last sent something.
func (s *Server) apiSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := s.summary(r.Context())
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sum)
}
