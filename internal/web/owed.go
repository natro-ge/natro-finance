package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// ---------- Shared payments: who owes you what ----------

// shareAdd adds a share in the transaction editor.
func (s *Server) shareAdd(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	amount, err := money.Parse(r.FormValue("amount"))
	if err != nil || amount <= 0 {
		s.renderEdit(w, r, id, editErrors{Share: "Type their part as an amount, e.g. 12.50."})
		return
	}
	if _, err := store.AddShare(r.Context(), s.DB, id, r.FormValue("person"), amount); err != nil {
		s.renderEdit(w, r, id, editErrors{Share: upperFirst(err.Error()) + "."})
		return
	}
	s.renderEdit(w, r, id, editErrors{})
}

// shareRemoveInEdit removes a share from the transaction editor.
func (s *Server) shareRemoveInEdit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sid, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if sh, err := store.GetShare(r.Context(), s.DB, sid); err != nil || sh.TransactionID != id {
		http.NotFound(w, r)
		return
	}
	if _, err := ledger.RemoveShare(r.Context(), s.DB, sid); err != nil {
		s.fail(w, err)
		return
	}
	s.renderEdit(w, r, id, editErrors{})
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

type owedPerson struct {
	store.PersonOwed
	Candidates []ledger.RepaymentCandidate
}

type owedData struct {
	People   []owedPerson
	Total    int64
	Settled  []store.Share
	WalletOn bool
}

func (s *Server) owedPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	people, total, err := store.Owed(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := owedData{Total: total}
	for _, p := range people {
		op := owedPerson{PersonOwed: p}
		if op.Candidates, err = ledger.RepaymentCandidates(ctx, s.DB, p.Shares, 5); err != nil {
			s.fail(w, err)
			return
		}
		d.People = append(d.People, op)
	}
	all, err := store.ListShares(ctx, s.DB, "")
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, sh := range all {
		if sh.Status != store.ShareOpen && len(d.Settled) < 30 {
			d.Settled = append(d.Settled, sh)
		}
	}
	since, err := ledger.CashSince(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d.WalletOn = since != ""
	s.render(w, r, "owed", page{Title: "Owed to you", Active: "owed", D: d})
}

// formIDs reads the share ids ticked in a form.
func formIDs(r *http.Request) []int64 {
	r.ParseForm()
	var out []int64
	for _, v := range r.Form["ids"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) owedSettle(w http.ResponseWriter, r *http.Request) {
	ids := formIDs(r)
	repayment, _ := strconv.ParseInt(r.FormValue("repayment"), 10, 64)
	if repayment == 0 {
		redirectFlash(w, r, "/owed", "Pick the money that paid it back.")
		return
	}
	if err := ledger.SettleShares(r.Context(), s.DB, ids, repayment); err != nil {
		redirectFlash(w, r, "/owed", "Not saved: "+err.Error()+".")
		return
	}
	redirectFlash(w, r, "/owed", fmt.Sprintf("Marked %s as paid back.", textutil.Plural(len(ids), "share")))
}

func (s *Server) owedCash(w http.ResponseWriter, r *http.Request) {
	ids := formIDs(r)
	if err := ledger.SettleInCash(r.Context(), s.DB, ids, s.Now()); err != nil {
		redirectFlash(w, r, "/owed", "Not saved: "+err.Error()+".")
		return
	}
	redirectFlash(w, r, "/owed", fmt.Sprintf("Marked %s as paid back in cash.", textutil.Plural(len(ids), "share")))
}

// shareAction forgives, reopens or removes a share from the Owed page.
func (s *Server) shareAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id, err := pathID(r)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sh, err := store.GetShare(ctx, s.DB, id)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		var msg string
		switch action {
		case "forgive":
			err, msg = ledger.ForgiveShare(ctx, s.DB, id, s.Now()), sh.Person+"'s share is forgiven: it counts as your spending."
		case "reopen":
			err, msg = ledger.ReopenShare(ctx, s.DB, id), sh.Person+" owes it again."
		case "remove":
			_, err = ledger.RemoveShare(ctx, s.DB, id)
			msg = "Share removed."
		default:
			err = errors.New("unknown action")
		}
		if err != nil {
			s.fail(w, err)
			return
		}
		redirectFlash(w, r, "/owed", msg)
	}
}
