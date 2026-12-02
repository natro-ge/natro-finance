package web

import (
	"net/http"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/store"
)

type subsData struct {
	Now        time.Time
	Confirmed  []store.Recurring
	Candidates []store.Recurring
	Dismissed  []store.Recurring
	Monthly    int64 // confirmed, GEL per month
	Next       *store.Recurring
}

func (s *Server) subscriptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now().In(store.Tbilisi)
	// Detection is cheap, so the page always reflects the latest imports.
	if _, err := ledger.DetectSubscriptions(ctx, s.DB, now); err != nil {
		s.fail(w, err)
		return
	}
	all, err := store.RecurringList(ctx, s.DB, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	d := subsData{Now: now}
	for i, rc := range all {
		switch rc.Status {
		case store.RecurringConfirmed:
			d.Confirmed = append(d.Confirmed, rc)
			d.Monthly += rc.MonthlyGEL()
			if d.Next == nil && rc.DaysUntil(now) >= 0 {
				d.Next = &all[i]
			}
		case store.RecurringCandidate:
			d.Candidates = append(d.Candidates, rc)
		default:
			d.Dismissed = append(d.Dismissed, rc)
		}
	}
	s.render(w, r, "subscriptions", page{Title: "Subscriptions", Active: "subscriptions", D: d})
}

func (s *Server) subscriptionStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	status := r.FormValue("status")
	if err := ledger.SetSubscriptionStatus(r.Context(), s.DB, id, status); err != nil {
		redirectFlash(w, r, "/subscriptions", err.Error())
		return
	}
	msg := map[string]string{
		store.RecurringConfirmed: "Confirmed: you'll get a reminder two days before each charge.",
		store.RecurringDismissed: "Dismissed: it won't be suggested again.",
		store.RecurringCandidate: "Moved back to suggestions.",
	}[status]
	redirectFlash(w, r, "/subscriptions", msg)
}
