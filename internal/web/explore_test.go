package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func TestChartPages(t *testing.T) {
	_, h := setup(t)
	pages := map[string][]string{
		// Each card keeps its own range; a custom one shows its dates.
		"/trends?period=2026-09&daily=custom&daily_from=2026-09-01&daily_to=2026-09-15&top=all": {
			`id="t-sum"`, `id="daily-data"`, `value="2026-09-15"`, `<option value="2026-09" selected>`, "NIKORA"},
		"/trends?view=merchants":                                           {`id="m-list"`, "NIKORA", "/merchants/"},
		"/trends?view=merchants&q=nikora":                                  {"NIKORA"},
		"/trends?monthly=last-year":                                        {"No spending in this period yet."},
		"/?spent=last-month&flow=12m":                                      {`id="flow-data"`, "Where it went", "September 2026"},
		"/networth?range=custom&range_from=2026-09-01&range_to=2026-09-29": {`id="nw-chart"`, "bank-card"},
	}
	for path, wants := range pages {
		rec := do(t, h, "GET", path, nil, "")
		if rec.Code != 200 {
			t.Errorf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
			continue
		}
		for _, want := range wants {
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("GET %s: missing %q", path, want)
			}
		}
	}
	// A search that matches nothing says so.
	if body := do(t, h, "GET", "/trends?view=merchants&q=zzz", nil, "").Body.String(); !strings.Contains(body, "No merchant matches") {
		t.Errorf("empty search")
	}
}

func TestDetailPanel(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	groceries, _ := store.CategoryIDByName(ctx, db, "Groceries")
	q := url.Values{"from": {"2026-09-01"}, "to": {"2026-09-30"}, "kind": {"spending"}, "category": {store.Itoa(groceries)}}
	rec := do(t, h, "GET", "/detail?"+q.Encode(), nil, "")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Groceries · September 2026") || !strings.Contains(body, "NIKORA") {
		t.Fatalf("detail = %d %s", rec.Code, body)
	}
	if strings.Contains(body, "<html") {
		t.Error("the panel is a fragment, not a page")
	}
	if !strings.Contains(body, "/transactions?category=") || !strings.Contains(body, "kind=spending") {
		t.Error("no link to the same rows on Transactions")
	}
	// The panel's total matches the summary's spending.
	tot, _ := store.PeriodTotalsIn(ctx, db, day("2026-09-01"), day("2026-10-01"), store.Scope{CategoryID: groceries})
	if !strings.Contains(body, gelString(tot.Spending)+" spent") {
		t.Errorf("total %s not in %s", gelString(tot.Spending), body)
	}
	// The same filters on the Transactions page.
	if !strings.Contains(do(t, h, "GET", "/transactions?"+q.Encode(), nil, "").Body.String(), "NIKORA") {
		t.Error("transactions page ignores kind")
	}
}

func gelString(minor int64) string { return funcs["gel"].(func(int64) string)(minor) }

func TestMerchantPage(t *testing.T) {
	db, h := setup(t)
	var id int64
	if err := db.QueryRow(`SELECT id FROM merchants WHERE normalized_name = 'NIKORA'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	body := do(t, h, "GET", "/merchants/"+store.Itoa(id), nil, "").Body.String()
	for _, want := range []string{"<h1>NIKORA</h1>", `id="merchant-data"`, "34.50", "Groceries", `id="merchant-body"`} {
		if !strings.Contains(body, want) {
			t.Errorf("merchant page lacks %q", want)
		}
	}
	if rec := do(t, h, "GET", "/merchants/99999", nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown merchant = %d", rec.Code)
	}

	// The edit row links to the merchant's page. htmx children inherit hx-target
	// and hx-swap, so without hx-disinherit on the form the whole page would be
	// swapped into the table row.
	var tx int64
	db.QueryRow(`SELECT id FROM transactions WHERE merchant_id = ? LIMIT 1`, id).Scan(&tx)
	edit := do(t, h, "GET", "/transactions/"+store.Itoa(tx)+"/edit", nil, "").Body.String()
	if !strings.Contains(edit, `href="/merchants/`+store.Itoa(id)+`"`) || !strings.Contains(edit, `hx-disinherit="hx-target hx-swap"`) {
		t.Errorf("edit row: merchant link or hx-disinherit missing:\n%s", edit)
	}
}

func TestAccountColor(t *testing.T) {
	db, h := setup(t)
	var id int64
	var n int
	db.QueryRow(`SELECT MIN(id), COUNT(*) FROM accounts WHERE bank = 'BOG'`).Scan(&id, &n)
	post := func(form url.Values) *httptest.ResponseRecorder {
		return do(t, h, "POST", "/accounts/"+store.Itoa(id)+"/color", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	}
	rec := post(url.Values{"color": {"#5E5CE6"}, "custom": {"#000000"}, "back": {"/networth?range=all"}})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/networth?range=all" {
		t.Fatalf("save = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	var colored int
	db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE bank = 'BOG' AND color = '#5e5ce6'`).Scan(&colored)
	if colored != n {
		t.Errorf("%d of %d BOG accounts coloured", colored, n)
	}
	if !strings.Contains(do(t, h, "GET", "/", nil, "").Body.String(), "--bc:#5e5ce6") {
		t.Error("overview card not in the new colour")
	}
	// The free picker, a bad colour, an outside "back", and the default.
	post(url.Values{"custom": {"#123456"}, "back": {"//evil.test"}})
	var c string
	db.QueryRow(`SELECT color FROM accounts WHERE id = ?`, id).Scan(&c)
	if c != "#123456" {
		t.Errorf("custom colour = %q", c)
	}
	if rec := post(url.Values{"color": {"red; background: url(x)"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("bad colour = %d", rec.Code)
	}
	post(url.Values{"color": {"default"}})
	db.QueryRow(`SELECT color FROM accounts WHERE id = ?`, id).Scan(&c)
	if c != "" {
		t.Errorf("default colour = %q", c)
	}
}
