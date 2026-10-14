package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"tuxa.ge/finance/internal/store"
)

type healthData struct {
	IngestOn    bool
	BotOn       bool
	Sources     []store.SourceHealth
	Failed      []store.FailedEvent
	Missing     []store.TxView // Wallet taps / gaps waiting for an amount
	OldPending  []store.TxView // real-time captures no statement has confirmed yet
	LastImports map[string]string
	BackupOn    bool   // the nightly backup has run at least once
	LastBackup  string // stored time format
	BackupLate  bool
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now()
	d := healthData{IngestOn: s.Ingest != nil, BotOn: s.BotOn}
	var err error
	if d.Sources, err = store.CaptureHealth(ctx, s.DB, now); err != nil {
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
	ctx := r.Context()
	now := s.Now().In(store.Tbilisi)
	start := store.MonthStart(now)
	tot, err := store.PeriodTotals(ctx, s.DB, start, start.AddDate(0, 1, 0))
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	sources, err := store.CaptureHealth(ctx, s.DB, now)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	bm, err := store.Budgets(ctx, s.DB, now)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	type budget struct {
		Category string `json:"category"`
		Limit    int64  `json:"limit_minor"`
		Spent    int64  `json:"spent_minor"`
	}
	budgets := []budget{}
	for _, l := range bm.Budgeted() {
		budgets = append(budgets, budget{l.Name, l.Limit, l.Spent})
	}
	last := map[string]string{}
	for _, src := range sources {
		if src.Last != "" && src.Source != "unknown" {
			if t, err := store.ParseTime(src.Last); err == nil {
				last[src.Source] = t.Format(time.RFC3339)
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"month":        start.Format("2006-01"),
		"currency":     "GEL",
		"spent_minor":  tot.Spending,
		"income_minor": tot.Income,
		"transactions": tot.Count,
		"unconverted":  tot.Unconverted,
		"budgets":      budgets,
		"days_left":    bm.DaysLeft,
		"last_capture": last,
		"generated_at": now.Format(time.RFC3339),
	})
}
