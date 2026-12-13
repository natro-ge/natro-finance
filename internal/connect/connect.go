// Package connect is the ledger's read-only door for the owner's other programs:
// Natro, first (docs/CONNECT.md).
//
// It is a contract, and the rest of the app is free to change behind it. Answers
// are this package's own structs, never the store's types. Within /connect/v1,
// fields are only ever added: contract_test.go fails when one goes missing, and
// deploy.ps1 won't deploy a failing test. It only reads, through the same store
// functions as the dashboard, so its numbers are the dashboard's numbers.
//
// It runs on a listener of its own, on a loopback address, which the Cloudflare
// tunnel doesn't forward to: it can't be reached from outside the server, and
// the dashboard's listener doesn't serve it.
package connect

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

// Prefix is where the contract's first version lives.
const Prefix = "/connect/v1"

// Version is the contract's version, as /about says it.
const Version = 1

// Amount is money in the JSON: a decimal string ("1234.50") in the currency its
// field names, "_gel" for lari. Never minor units, which a reader could take for
// a hundred times the money.
type Amount int64

func (a Amount) MarshalJSON() ([]byte, error) { return json.Marshal(money.Decimal(int64(a))) }

// Server answers the contract.
type Server struct {
	DB    *store.DB
	Token string
	// WriteToken lets in the few writes (actions.go); "" keeps them off.
	WriteToken string
	Now        func() time.Time
}

// New returns a server that takes token as its bearer token.
func New(db *store.DB, token string) *Server {
	return &Server{DB: db, Token: token, Now: time.Now}
}

// failure is an answer that says what was wrong with the question.
type failure struct {
	Status  int
	Kind    string
	Message string
	Choices []string
}

func (f *failure) Error() string { return f.Message }

func badRequest(kind, message string, choices ...string) *failure {
	return &failure{http.StatusBadRequest, kind, message, choices}
}

// request is one question being answered.
type request struct {
	ctx   context.Context
	db    *store.DB
	http  *http.Request
	now   time.Time // in Tbilisi
	today time.Time // the start of today
}

func (r *request) param(name string) string { return strings.TrimSpace(r.http.URL.Query().Get(name)) }

type endpoint func(*request) (any, error)

// Handler serves the contract. Its reads are GETs with the token; the few
// writes (actions.go) are POSTs with the write token, and nothing else changes
// the ledger.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for path, answer := range map[string]endpoint{
		"/about":             about,
		"/position":          position,
		"/habits":            habits,
		"/afford":            afford,
		"/spending":          spending,
		"/transactions":      transactions,
		"/transactions/{id}": purchase,
		"/review":            review,
		"/section/{what}":    section,
		"/events":            events,
	} {
		mux.HandleFunc("GET "+Prefix+path, s.serve(answer))
	}
	writes := http.NewServeMux()
	s.actions(writes)
	outer := http.NewServeMux()
	outer.Handle(Prefix+"/actions/", writes)
	outer.Handle("/", s.guard(mux))
	return outer
}

// guard lets in only requests with the token: without one there's nothing here,
// as for any path of the app a visitor can't use, and a wrong one says so.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" || s.Token == "" {
			http.NotFound(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.Token)) != 1 {
			writeFailure(w, &failure{http.StatusUnauthorized, "token", "That isn't the connector's token.", nil})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) serve(answer endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		now := s.Now().In(store.Tbilisi)
		v, err := answer(&request{
			ctx: r.Context(), db: s.DB, http: r, now: now,
			today: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi),
		})
		if err != nil {
			var f *failure
			if !errors.As(err, &f) {
				log.Printf("connect: %s: %v", r.URL.Path, err)
				f = &failure{http.StatusInternalServerError, "server", "Something went wrong in the finance app: " + err.Error(), nil}
			}
			writeFailure(w, f)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("connect: write: %v", err)
	}
}

func writeFailure(w http.ResponseWriter, f *failure) {
	choices := f.Choices
	if choices == nil {
		choices = []string{}
	}
	writeJSON(w, f.Status, map[string]any{"error": f.Kind, "message": f.Message, "choices": choices})
}

// CheckAddr refuses an address other machines could reach: the token is the only
// other thing between this and the owner's whole ledger.
func CheckAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("connector address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("connector address %q isn't a loopback address", addr)
	}
	return nil
}

// Serve listens on addr, a loopback address, until ctx ends.
func (s *Server) Serve(ctx context.Context, addr string) error {
	if err := CheckAddr(addr); err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdown)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ---------- Periods ----------

// Period is a stretch of days, as an answer says it (both ends included).
type Period struct {
	Label string `json:"label"`
	From  string `json:"from"`
	To    string `json:"to"`
	Days  int    `json:"days"`
}

// span is a resolved period: [from, to) in whole Tbilisi days.
type span struct {
	label    string
	from, to time.Time
}

func (s span) out() Period {
	return Period{s.label, s.from.Format(store.DateLayout), s.toDay(), s.days()}
}
func (s span) toDay() string { return s.to.AddDate(0, 0, -1).Format(store.DateLayout) }
func (s span) days() int     { return int(s.to.Sub(s.from).Hours()/24 + 0.5) }

// Presets are the period names the contract takes, with a month ("2026-07"), a
// year ("2026"), or from and to.
var Presets = []string{"7d", "30d", "this-month", "last-month", "3m", "6m", "12m", "24m", "ytd", "last-year", "all"}

// span reads the question's period: from and to (days, both included), else
// period, else def.
func (r *request) span(def string) (span, error) {
	if from, to := r.param("from"), r.param("to"); from != "" || to != "" {
		return r.customSpan(from, to)
	}
	v := r.param("period")
	if v == "" {
		v = def
	}
	today, end := r.today, r.today.AddDate(0, 0, 1)
	month := store.MonthStart(today)
	back := func(months int) span { return span{v, today.AddDate(0, -months, 1), end} }
	switch v {
	case "7d":
		return span{v, today.AddDate(0, 0, -6), end}, nil
	case "30d":
		return span{v, today.AddDate(0, 0, -29), end}, nil
	case "this-month":
		return span{v, month, end}, nil
	case "last-month":
		return span{v, month.AddDate(0, -1, 0), month}, nil
	case "3m":
		return back(3), nil
	case "6m":
		return back(6), nil
	case "12m":
		return back(12), nil
	case "24m":
		return back(24), nil
	case "ytd":
		return span{v, time.Date(today.Year(), 1, 1, 0, 0, 0, 0, store.Tbilisi), end}, nil
	case "last-year":
		year := time.Date(today.Year(), 1, 1, 0, 0, 0, 0, store.Tbilisi)
		return span{v, year.AddDate(-1, 0, 0), year}, nil
	case "all":
		first, err := store.FirstTransaction(r.ctx, r.db)
		if err != nil {
			return span{}, err
		}
		if first.IsZero() {
			first = today
		}
		first = first.In(store.Tbilisi)
		return span{v, time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, store.Tbilisi), end}, nil
	}
	if t, err := time.ParseInLocation("2006-01", v, store.Tbilisi); err == nil {
		return span{v, t, t.AddDate(0, 1, 0)}, nil
	}
	if t, err := time.ParseInLocation("2006", v, store.Tbilisi); err == nil {
		return span{v, t, t.AddDate(1, 0, 0)}, nil
	}
	return span{}, badRequest("period", fmt.Sprintf("%q isn't a period: use one of these, a month (2026-07), a year (2026), or from and to.", v), Presets...)
}

func (r *request) customSpan(from, to string) (span, error) {
	parse := func(name, v string, otherwise time.Time) (time.Time, error) {
		if v == "" {
			return otherwise, nil
		}
		t, err := time.ParseInLocation(store.DateLayout, v, store.Tbilisi)
		if err != nil {
			return t, badRequest("period", fmt.Sprintf("%s %q isn't a day (2026-07-31).", name, v))
		}
		return t, nil
	}
	start, err := parse("from", from, time.Time{})
	if err != nil {
		return span{}, err
	}
	if start.IsZero() {
		first, err := store.FirstTransaction(r.ctx, r.db)
		if err != nil {
			return span{}, err
		}
		start = first.In(store.Tbilisi)
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, store.Tbilisi)
	}
	last, err := parse("to", to, r.today)
	if err != nil {
		return span{}, err
	}
	if last.Before(start) {
		return span{}, badRequest("period", "from is after to.")
	}
	return span{"custom", start, last.AddDate(0, 0, 1)}, nil
}

// ---------- Names ----------

// fold is a name as it's compared.
func fold(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// category finds a category by its name, the name it was seeded with, or a
// part of a name that only one has. A name it can't place says what there is.
func (r *request) category(name string) (int64, error) {
	if name == "" {
		return 0, nil
	}
	cats, err := store.Categories(r.ctx, r.db)
	if err != nil {
		return 0, err
	}
	want := fold(name)
	var names []string
	var partly []int64
	for _, c := range cats {
		if fold(c.Name) == want || fold(c.Builtin) == want {
			return c.ID, nil
		}
		if strings.Contains(fold(c.Name), want) {
			partly = append(partly, c.ID)
		}
		names = append(names, c.Name)
	}
	if len(partly) == 1 {
		return partly[0], nil
	}
	return 0, badRequest("category", fmt.Sprintf("There's no one category called %q: these are the categories.", name), names...)
}

// tag finds a tag by its name.
func (r *request) tag(name string) (int64, error) {
	if name == "" {
		return 0, nil
	}
	tags, err := store.TagNames(r.ctx, r.db)
	if err != nil {
		return 0, err
	}
	var names []string
	for _, t := range tags {
		if fold(t.Name) == fold(name) {
			return t.ID, nil
		}
		names = append(names, t.Name)
	}
	return 0, badRequest("tag", fmt.Sprintf("There's no tag called %q: these are the tags.", name), names...)
}

// clean makes text other people wrote (a merchant's name, a transfer's
// description) short and all on one line.
func clean(s string, most int) string {
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > most {
		return string(runes[:most]) + "…"
	}
	return s
}
