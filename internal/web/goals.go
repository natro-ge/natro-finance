package web

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// ---------- Savings goals ----------

// goalLink is an account or hand-added item a goal can follow.
type goalLink struct {
	ID       int64
	Item     bool
	Label    string
	Currency string
}

// Value is the checkbox value: "a12" for an account, "i3" for an item.
func (l goalLink) Value() string {
	if l.Item {
		return "i" + strconv.FormatInt(l.ID, 10)
	}
	return "a" + strconv.FormatInt(l.ID, 10)
}

type goalView struct {
	networth.GoalProgress
	Links []goalLink // what it follows
	Form  goalFormData
}

// goalFormData fills the add/edit form.
type goalFormData struct {
	Action     string
	Goal       store.Goal
	Links      []goalLink
	Currencies []string
	Today      string
	New        bool
}

type goalsData struct {
	Goals    []goalView
	Archived []goalView
	New      goalFormData
}

func (s *Server) goalsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now().In(store.Tbilisi)
	book, err := networth.Load(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	goals, err := store.Goals(ctx, s.DB, true)
	if err != nil {
		s.fail(w, err)
		return
	}
	links, err := s.goalLinks(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	today := now.Format(store.DateLayout)
	d := goalsData{New: goalFormData{Action: "/goals", Goal: store.Goal{Currency: "GEL", StartDate: today},
		Links: links, Currencies: nwCurrencies, Today: today, New: true}}
	for _, g := range goals {
		v := goalView{GoalProgress: book.Goal(g, now),
			Form: goalFormData{Action: "/goals/" + strconv.FormatInt(g.ID, 10), Goal: g, Links: links, Currencies: nwCurrencies, Today: today}}
		for _, l := range links {
			if g.Linked(l.ID, l.Item) {
				v.Links = append(v.Links, l)
			}
		}
		if g.Archived {
			d.Archived = append(d.Archived, v)
		} else {
			d.Goals = append(d.Goals, v)
		}
	}
	s.render(w, r, "goals", page{Title: "Goals", Active: "goals", D: d})
}

// goalLinks lists the bank and cash accounts and hand-added assets.
func (s *Server) goalLinks(r *http.Request) ([]goalLink, error) {
	ctx := r.Context()
	accs, err := store.Accounts(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	var out []goalLink
	for _, a := range accs {
		label := a.Label()
		if a.Name != "" && a.Bank != "CASH" {
			label += " (" + a.Bank + " •" + a.Number() + " " + a.Currency + ")"
		}
		out = append(out, goalLink{ID: a.ID, Label: label, Currency: a.Currency})
	}
	items, err := store.ManualItems(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.Kind == "asset" {
			out = append(out, goalLink{ID: it.ID, Item: true, Label: it.Name + " (" + it.Currency + ", by hand)", Currency: it.Currency})
		}
	}
	return out, nil
}

// goalForm reads the add/edit form.
func goalForm(r *http.Request, now time.Time) (store.Goal, error) {
	r.ParseForm()
	g := store.Goal{Name: r.FormValue("name"), TargetDate: r.FormValue("target_date"), StartDate: r.FormValue("start_date")}
	target, err := money.Parse(r.FormValue("target"))
	if err != nil || target <= 0 {
		return g, errors.New("type the target as an amount, e.g. 5000")
	}
	g.TargetMinor = target
	g.Currency = strings.ToUpper(r.FormValue("currency"))
	if !contains(nwCurrencies, g.Currency) {
		g.Currency = "GEL"
	}
	if g.StartDate == "" {
		g.StartDate = now.Format(store.DateLayout)
	}
	for _, v := range r.Form["link"] {
		if len(v) < 2 {
			continue
		}
		id, err := strconv.ParseInt(v[1:], 10, 64)
		if err != nil {
			continue
		}
		if v[0] == 'i' {
			g.Items = append(g.Items, id)
		} else {
			g.Accounts = append(g.Accounts, id)
		}
	}
	return g, nil
}

func (s *Server) goalSave(w http.ResponseWriter, r *http.Request) {
	g, err := goalForm(r, s.Now().In(store.Tbilisi))
	if err == nil && r.PathValue("id") != "" {
		g.ID, err = pathID(r)
	}
	if err == nil {
		_, err = store.SaveGoal(r.Context(), s.DB, g)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		redirectFlash(w, r, "/goals", "Not saved: "+err.Error()+".")
	default:
		redirectFlash(w, r, "/goals", "“"+strings.TrimSpace(g.Name)+"” saved.")
	}
}

// goalAction archives, restores or deletes a goal.
func (s *Server) goalAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		g, err := store.GetGoal(r.Context(), s.DB, id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var msg string
		switch action {
		case "archive":
			err, msg = store.ArchiveGoal(r.Context(), s.DB, id, true), "“"+g.Name+"” archived."
		case "restore":
			err, msg = store.ArchiveGoal(r.Context(), s.DB, id, false), "“"+g.Name+"” is back."
		case "delete":
			err, msg = store.DeleteGoal(r.Context(), s.DB, id), "“"+g.Name+"” deleted."
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		redirectFlash(w, r, "/goals", msg)
	}
}
