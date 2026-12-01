package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// apiSetup is setup's fixture ledger with login required, and an app
// session's token for /api/v1.
func apiSetup(t *testing.T) (*store.DB, *Server, http.Handler, string) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, sheets := range [][]parse.Sheet{parse.FixtureTBC(), parse.FixtureBOG()} {
		st, err := parse.ParseSheets(sheets, "fixture.xlsx", "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ledger.Import(ctx, db, st); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := New(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Now = func() time.Time { return time.Date(2026, 9, 29, 12, 0, 0, 0, store.Tbilisi) }
	token, err := srv.Auth.AppSession(ctx, 0, "192.0.2.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	return db, srv, srv.Handler([]string{"localhost", "example.com"}), token
}

func apiGet(t *testing.T, h http.Handler, token, target string, out any) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("GET", target, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if out != nil && rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
	}
	return rec
}

func TestAPIAuth(t *testing.T) {
	_, srv, h, token := apiSetup(t)

	// No token: nothing there, as for any path a visitor can't use.
	if rec := apiGet(t, h, "", "/api/v1/meta", nil); rec.Code != 404 {
		t.Errorf("without a token = %d", rec.Code)
	}
	// A browser's session cookie doesn't open the API.
	cookie, _ := srv.Auth.AppSession(context.Background(), 0, "192.0.2.1", "browser")
	r := httptest.NewRequest("GET", "/api/v1/meta", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 404 {
		t.Errorf("with a cookie = %d", rec.Code)
	}
	// A wrong token: the app is told to lock.
	rec = apiGet(t, h, "not-a-session", "/api/v1/meta", nil)
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), `"session"`) {
		t.Errorf("wrong token = %d %s", rec.Code, rec.Body.String())
	}
	var m apiMeta
	if rec := apiGet(t, h, token, "/api/v1/meta", &m); rec.Code != 200 || len(m.Accounts) == 0 || len(m.Categories) == 0 || len(m.Ranges) == 0 {
		t.Fatalf("meta = %d %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if rec := apiGet(t, h, token, "/api/v1/nothing", nil); rec.Code != 404 {
		t.Errorf("unknown path = %d", rec.Code)
	}

	// Locking logs the session out.
	r = httptest.NewRequest("POST", "/api/v1/logout", nil)
	r.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNoContent {
		t.Errorf("logout = %d", rec.Code)
	}
	if rec := apiGet(t, h, token, "/api/v1/meta", nil); rec.Code != 401 {
		t.Errorf("after logout = %d", rec.Code)
	}
}

func TestAPIOverviewMatchesPage(t *testing.T) {
	db, srv, h, token := apiSetup(t)
	var o apiOverview
	if rec := apiGet(t, h, token, "/api/v1/overview", &o); rec.Code != 200 {
		t.Fatalf("overview = %d %s", rec.Code, rec.Body.String())
	}
	ctx := context.Background()
	from := time.Date(2026, 9, 1, 0, 0, 0, 0, store.Tbilisi)
	want, err := store.PeriodTotals(ctx, db, from, from.AddDate(0, 1, 0))
	if err != nil {
		t.Fatal(err)
	}
	if o.Month != "2026-09" || o.ThisMonth.SpendingMinor != want.Spending || o.ThisMonth.IncomeMinor != want.Income || want.Spending == 0 {
		t.Errorf("this month = %s %+v, want %+v", o.Month, o.ThisMonth, want)
	}
	var sum int64
	for _, c := range o.Spent.Categories {
		sum += c.AmountMinor
	}
	if o.Spent.Range.Value != "this-month" || o.Spent.Range.From != "2026-09-01" || o.Spent.Range.To != "2026-09-29" || sum != o.Spent.TotalMinor {
		t.Errorf("spent = %+v (categories add up to %d)", o.Spent.Range, sum)
	}
	if o.Flow.Range.Value != "6m" || len(o.Flow.Points) != 6 || o.Flow.Points[5].SpendingMinor != want.Spending {
		t.Errorf("flow = %+v", o.Flow)
	}
	if len(o.Latest) == 0 || len(o.Latest) > 10 || o.Latest[0].OccurredAt == "" || !o.HasData {
		t.Errorf("latest = %d", len(o.Latest))
	}

	// The page shows the same numbers.
	srv.NoAuth = true
	page := do(t, h, "GET", "/", nil, "").Body.String()
	for _, v := range []int64{o.ThisMonth.SpendingMinor, o.NetWorth.TotalMinor} {
		if s := money.FormatCurrency(v, "GEL"); !strings.Contains(page, s) {
			t.Errorf("page doesn't show %s", s)
		}
	}
	srv.NoAuth = false

	// Each card keeps its own range.
	if apiGet(t, h, token, "/api/v1/overview?spent=last-month&flow=12m", &o); o.Spent.Range.From != "2026-08-01" || o.Spent.Range.To != "2026-08-31" || len(o.Flow.Points) != 12 {
		t.Errorf("ranges = %+v, %d points", o.Spent.Range, len(o.Flow.Points))
	}
}

func TestAPITransactions(t *testing.T) {
	db, _, h, token := apiSetup(t)
	var p apiTxPage
	if rec := apiGet(t, h, token, "/api/v1/transactions", &p); rec.Code != 200 {
		t.Fatalf("transactions = %d %s", rec.Code, rec.Body.String())
	}
	_, total, err := store.ListTransactions(context.Background(), db, store.TxFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if p.Total != total || p.Page != 1 || p.Pages != (total+apiPageSize-1)/apiPageSize || len(p.Rows) != min(total, apiPageSize) {
		t.Errorf("page = %d rows of %d, page %d of %d; want %d in all", len(p.Rows), p.Total, p.Page, p.Pages, total)
	}

	// The page's filters work the same.
	if apiGet(t, h, token, "/api/v1/transactions?q=bolt&from=2026-09-01&to=2026-09-30", &p); p.Total == 0 {
		t.Fatal("no bolt rides")
	}
	for _, r := range p.Rows {
		if !strings.Contains(strings.ToLower(r.Payee+r.Description), "bolt") || r.OccurredAt < "2026-09-01" {
			t.Errorf("row outside the filter: %+v", r)
		}
	}

	// A card's transactions: all of its currency accounts, not another card's.
	ctx := context.Background()
	accs, err := store.Accounts(ctx, db)
	if err != nil || len(accs) == 0 {
		t.Fatal(err)
	}
	first := accs[0]
	usd, _, err := store.EnsureAccount(ctx, db, first.Bank, first.IBANMasked, "USD")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertTransaction(ctx, db, &store.Transaction{AccountID: usd, OccurredAt: "2026-09-10T10:00:00", AmountMinor: -299,
		Currency: "USD", Type: store.TypePurchase, Status: store.StatusConfirmed, Sources: store.SourceStatement}); err != nil {
		t.Fatal(err)
	}
	other, _, _ := store.EnsureAccount(ctx, db, "TBC", "GE••TB••••9999", "GEL")
	store.InsertTransaction(ctx, db, &store.Transaction{AccountID: other, OccurredAt: "2026-09-10T10:00:00", AmountMinor: -100,
		Currency: "GEL", Type: store.TypePurchase, Status: store.StatusConfirmed, Sources: store.SourceStatement})
	accs, _ = store.Accounts(ctx, db)
	want := 0
	for _, a := range accs {
		if a.Bank == first.Bank && a.IBANMasked == first.IBANMasked {
			apiGet(t, h, token, "/api/v1/transactions?account="+strconv.FormatInt(a.ID, 10), &p)
			want += p.Total
		}
	}
	if apiGet(t, h, token, "/api/v1/transactions?card="+strconv.FormatInt(first.ID, 10), &p); want < 2 || p.Total != want {
		t.Errorf("card's transactions = %d, want %d", p.Total, want)
	}
	var o apiOverview
	apiGet(t, h, token, "/api/v1/overview", &o)
	if len(o.Cards) == 0 || len(o.Cards[0].Lines) == 0 || o.Cards[0].Lines[0].AccountID == 0 {
		t.Errorf("card lines without their account: %+v", o.Cards)
	}

	var d apiTxDetail
	id := p.Rows[0].ID
	if rec := apiGet(t, h, token, "/api/v1/transactions/"+strconv.FormatInt(id, 10), &d); rec.Code != 200 || d.ID != id || d.Sources == "" {
		t.Errorf("detail = %d %+v", rec.Code, d)
	}
	if rec := apiGet(t, h, token, "/api/v1/transactions/999999", nil); rec.Code != 404 || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("missing = %d %s", rec.Code, rec.Body.String())
	}
}

// A readable message still unread after an hour shows on Health, on the
// web page and in the app's API.
func TestHealthShowsStall(t *testing.T) {
	db, srv, h, token := apiSetup(t)
	srv.NoAuth = true
	if page := do(t, h, "GET", "/health", nil, "").Body.String(); strings.Contains(page, "being read") {
		t.Fatal("stall banner with nothing stuck")
	}
	srv.NoAuth = false
	old := store.FormatTime(srv.Now().Add(-3 * time.Hour))
	if _, err := db.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, body) VALUES ('stuck', ?, 'tbc_sms', 'x')`, old); err != nil {
		t.Fatal(err)
	}
	srv.NoAuth = true
	if page := do(t, h, "GET", "/health", nil, "").Body.String(); !strings.Contains(page, "being read") {
		t.Error("no stall banner on the page")
	}
	srv.NoAuth = false
	var p apiHealthPage
	if apiGet(t, h, token, "/api/v1/health", &p); p.StuckCount != 1 || p.StuckSince == "" {
		t.Errorf("api stuck = %d since %q", p.StuckCount, p.StuckSince)
	}
}
