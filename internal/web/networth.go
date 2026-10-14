package web

import (
	"net/http"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

type networthData struct {
	S          networth.Summary
	MonthStart int64 // net worth at the end of last month
	MonthLabel string
	Range      string
	Chart      nwChart
	Points     []networth.Point // month ends, for the table view
	Today      string
	Currencies []string
}

type nwChart struct {
	Labels []string  `json:"labels"`
	Values []float64 `json:"values"`
}

var nwCurrencies = []string{"GEL", "USD", "EUR", "GBP"}

func (s *Server) networth(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now().In(store.Tbilisi)
	b, err := networth.Load(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := networthData{S: b.Now(now), Range: r.URL.Query().Get("range"), Today: now.Format(store.DateLayout),
		Currencies: nwCurrencies, MonthLabel: store.MonthStart(now).AddDate(0, 0, -1).Format("2 Jan")}
	d.MonthStart = b.TotalAt(store.MonthStart(now).AddDate(0, 0, -1).Format(store.DateLayout))

	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
	var from time.Time
	switch d.Range {
	case "3m":
		from = today.AddDate(0, -3, 0)
	case "12m":
		from = today.AddDate(-1, 0, 0)
	case "all":
		from = time.Date(2000, 1, 1, 0, 0, 0, 0, store.Tbilisi)
	default:
		d.Range, from = "6m", today.AddDate(0, -6, 0)
	}
	series := b.Series(from, today)
	chart := &d.Chart
	for i, p := range series {
		t, _ := time.ParseInLocation(store.DateLayout, p.Date, store.Tbilisi)
		chart.Labels = append(chart.Labels, t.Format("2 Jan ’06"))
		chart.Values = append(chart.Values, float64(p.Total)/100)
		// Month ends (and today) for the table view, newest first.
		if i == len(series)-1 || t.AddDate(0, 0, 1).Day() == 1 {
			d.Points = append([]networth.Point{p}, d.Points...)
		}
	}
	s.render(w, r, "networth", page{Title: "Net worth", Active: "networth", D: d})
}

func (s *Server) manualAdd(w http.ResponseWriter, r *http.Request) {
	value, date, err := manualValueForm(r)
	if err != nil {
		redirectFlash(w, r, "/networth", err.Error())
		return
	}
	ccy := strings.ToUpper(r.FormValue("currency"))
	if !contains(nwCurrencies, ccy) {
		ccy = "GEL"
	}
	if _, err := store.AddManualItem(r.Context(), s.DB, r.FormValue("name"), r.FormValue("kind"), ccy, date, value); err != nil {
		redirectFlash(w, r, "/networth", err.Error())
		return
	}
	redirectFlash(w, r, "/networth", "Added.")
}

func (s *Server) manualValue(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	value, date, err := manualValueForm(r)
	if err != nil {
		redirectFlash(w, r, "/networth", err.Error())
		return
	}
	if err := store.SetManualValue(r.Context(), s.DB, id, date, value); err != nil {
		redirectFlash(w, r, "/networth", err.Error())
		return
	}
	redirectFlash(w, r, "/networth", "Value updated.")
}

func (s *Server) manualDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := store.DeleteManualItem(r.Context(), s.DB, id); err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/networth", "Removed.")
}

// manualValueForm reads the "value" and "date" fields (date defaults to today).
func manualValueForm(r *http.Request) (int64, string, error) {
	value, err := money.Parse(r.FormValue("value"))
	if err != nil {
		return 0, "", err
	}
	if value < 0 {
		value = -value // debts are entered as what's owed
	}
	date := r.FormValue("date")
	if _, err := time.ParseInLocation(store.DateLayout, date, store.Tbilisi); err != nil {
		date = time.Now().In(store.Tbilisi).Format(store.DateLayout)
	}
	return value, date, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
