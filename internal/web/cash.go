package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// ---------- Cash wallet (Net worth page) ----------

type cashData struct {
	On         bool
	Cards      []bankCard
	Categories []store.Category // spending categories, for a cash expense
	Currencies []string
}

// cashSection is the Net worth page's cash wallet: its card and the forms
// to count it and log spending.
func (s *Server) cashSection(ctx context.Context, sum networth.Summary, back string) (cashData, error) {
	d := cashData{Currencies: nwCurrencies}
	since, err := ledger.CashSince(ctx, s.DB)
	if err != nil {
		return d, err
	}
	d.On = since != ""
	var cash networth.Summary
	for _, a := range sum.Accounts {
		if a.Bank == "CASH" {
			cash.Accounts = append(cash.Accounts, a)
		}
	}
	d.Cards = bankCards(cash, back, true)
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		return d, err
	}
	for _, c := range cats {
		if c.Kind == "expense" {
			d.Categories = append(d.Categories, c)
		}
	}
	return d, nil
}

// cashForm reads an amount and a currency.
func cashForm(r *http.Request) (int64, string, bool) {
	amount, err := money.Parse(r.FormValue("amount"))
	ccy := strings.ToUpper(r.FormValue("currency"))
	if !contains(nwCurrencies, ccy) {
		ccy = "GEL"
	}
	return amount, ccy, err == nil && amount >= 0
}

func (s *Server) cashCount(w http.ResponseWriter, r *http.Request) {
	amount, ccy, ok := cashForm(r)
	if !ok {
		redirectFlash(w, r, "/networth", "Type how much cash you have, e.g. 85 or 85.50.")
		return
	}
	c, err := ledger.CountCash(r.Context(), s.DB, ccy, amount, s.Now())
	if err != nil {
		redirectFlash(w, r, "/networth", "Not saved: "+err.Error()+".")
		return
	}
	redirectFlash(w, r, "/networth", c.Describe(amount, ccy))
}

func (s *Server) cashExpense(w http.ResponseWriter, r *http.Request) {
	amount, ccy, ok := cashForm(r)
	if !ok || amount == 0 {
		redirectFlash(w, r, "/networth", "Type what you spent, e.g. 15.")
		return
	}
	catID, _ := strconv.ParseInt(r.FormValue("category"), 10, 64)
	_, cat, err := ledger.AddCashExpense(r.Context(), s.DB, ccy, amount, r.FormValue("description"), catID, s.Now())
	if err != nil {
		redirectFlash(w, r, "/networth", "Not saved: "+err.Error()+".")
		return
	}
	msg := "Logged " + money.FormatCurrency(amount, ccy) + " cash"
	if cat != "" {
		msg += " (" + cat + ")"
	}
	redirectFlash(w, r, "/networth", msg+".")
}
