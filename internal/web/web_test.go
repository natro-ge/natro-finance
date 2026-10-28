package web

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func setup(t *testing.T) (*store.DB, http.Handler) {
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
	srv.NoAuth = true
	srv.LastBackup = func() (time.Time, bool) { return time.Date(2026, 9, 29, 3, 40, 0, 0, store.Tbilisi), true }
	return db, srv.Handler([]string{"localhost", "example.com"})
}

func do(t *testing.T, h http.Handler, method, target string, body io.Reader, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPagesRender(t *testing.T) {
	_, h := setup(t)
	pages := map[string]string{
		"/":                           "Spent this month",
		"/transactions":               "NIKORA",
		"/transactions?category=none": "Transactions",
		"/transactions?q=bolt&from=2026-09-01&to=2026-09-30": "BOLTTAXI",
		"/trends":                     "trend-data",
		"/trends?category=1&months=6": "Monthly spending",
		"/import":                     "Statement file",
		"/rules":                      "All rules",
		"/settings":                   "GE••TB••••0008",
		"/transactions/1/edit":        "Use this category for every transaction",
		"/transactions/1/row":         "tx-1",
		"/health":                     "Last backup",
		"/api/summary":                "spent_minor",
		"/networth":                   "networth-data",
		"/networth?range=all":         "Bank accounts",
		"/budgets":                    "Monthly budgets",
		"/subscriptions":              "Nothing confirmed yet",
		"/categories":                 "Add a category",
		"/owed":                       "Nobody owes you anything",
		"/goals":                      "No goals yet",
		"/reports/2026-09":            "Spending by category",
		"/networth?range=1y":          "Start with a count",
		"/trends?view=yoy":            "yoy-data",
		"/trends?view=yoy&category=1": "Year over year",
	}
	for path, want := range pages {
		rec := do(t, h, "GET", path, nil, "")
		if rec.Code != 200 {
			t.Errorf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
			continue
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s: missing %q", path, want)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("GET %s: Cache-Control = %q", path, cc)
		}
	}
}

func TestNetWorthManualItems(t *testing.T) {
	db, h := setup(t)
	form := url.Values{"name": {"Car loan"}, "kind": {"debt"}, "currency": {"GEL"}, "value": {"1,200.50"}, "date": {"2026-09-20"}}
	rec := do(t, h, "POST", "/networth/items", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("add: %d %s", rec.Code, rec.Body.String())
	}
	var id, value int64
	if err := db.QueryRow(`SELECT i.id, v.value_minor FROM manual_items i JOIN manual_values v ON v.item_id = i.id`).Scan(&id, &value); err != nil || value != 120050 {
		t.Fatalf("stored value %d, %v", value, err)
	}
	body := do(t, h, "GET", "/networth", nil, "").Body.String()
	if !strings.Contains(body, "Car loan") || !strings.Contains(body, "1,200.50") {
		t.Errorf("page lacks the item")
	}
	form = url.Values{"value": {"1000"}, "date": {"2026-09-28"}}
	do(t, h, "POST", "/networth/items/"+store.Itoa(id)+"/value", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM manual_values WHERE item_id = ?`, id).Scan(&n)
	if n != 2 {
		t.Errorf("values after update = %d, want history kept", n)
	}
	do(t, h, "POST", "/networth/items/"+store.Itoa(id)+"/delete", nil, "")
	db.QueryRow(`SELECT COUNT(*) FROM manual_items`).Scan(&n)
	if n != 0 {
		t.Errorf("items after delete = %d", n)
	}
}

func TestBudgetsSave(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	groceries, _ := store.CategoryIDByName(ctx, db, "Groceries")
	taxi, _ := store.CategoryIDByName(ctx, db, "Taxi")
	form := url.Values{"limit_" + store.Itoa(groceries): {"40"}, "limit_" + store.Itoa(taxi): {"1,000.5"}}
	rec := do(t, h, "POST", "/budgets", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	var n int
	var sum int64
	db.QueryRow(`SELECT COUNT(*), SUM(monthly_limit_gel_minor) FROM budgets`).Scan(&n, &sum)
	if n != 2 || sum != 4000+100050 {
		t.Fatalf("budgets = %d, %d", n, sum)
	}
	body := do(t, h, "GET", "/budgets", nil, "").Body.String()
	if !strings.Contains(body, "Budgeted") || !strings.Contains(body, `value="40.00"`) {
		t.Errorf("page doesn't show the budgets")
	}
	if !strings.Contains(do(t, h, "GET", "/", nil, "").Body.String(), "Budgets</h2>") {
		t.Errorf("overview lacks the budget card")
	}
	// An empty box removes the budget; a bad amount is refused.
	form = url.Values{"limit_" + store.Itoa(taxi): {""}}
	do(t, h, "POST", "/budgets", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	form = url.Values{"limit_" + store.Itoa(groceries): {"lots"}}
	rec = do(t, h, "POST", "/budgets", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	db.QueryRow(`SELECT COUNT(*), SUM(monthly_limit_gel_minor) FROM budgets`).Scan(&n, &sum)
	if n != 1 || sum != 4000 || !strings.Contains(rec.Header().Get("Location"), "isn") {
		t.Errorf("after removing: %d budgets, %d; redirect %s", n, sum, rec.Header().Get("Location"))
	}
}

func TestSubscriptionsPage(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	var acc int64
	db.QueryRow(`SELECT id FROM accounts LIMIT 1`).Scan(&acc)
	m, _ := store.EnsureMerchant(ctx, db, "MEGOGO")
	for _, d := range []string{"2026-08-16", "2026-09-16"} {
		tx := store.Transaction{AccountID: acc, OccurredAt: d + "T09:00:00", AmountMinor: -1500, Currency: "GEL",
			AmountGELMinor: sql.NullInt64{Int64: -1500, Valid: true}, Type: store.TypePurchase, MerchantRaw: "MEGOGO",
			MerchantID: sql.NullInt64{Int64: m.ID, Valid: true}, Status: store.StatusConfirmed, Sources: store.SourceStatement}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
	}
	body := do(t, h, "GET", "/subscriptions", nil, "").Body.String()
	if !strings.Contains(body, "Found in your payments") || !strings.Contains(body, "MEGOGO") {
		t.Fatalf("candidate not shown")
	}
	var id int64
	db.QueryRow(`SELECT id FROM recurring`).Scan(&id)
	form := url.Values{"status": {"confirmed"}}
	rec := do(t, h, "POST", "/subscriptions/"+store.Itoa(id), strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("confirm: %d", rec.Code)
	}
	body = do(t, h, "GET", "/subscriptions", nil, "").Body.String()
	if !strings.Contains(body, "Confirmed</h2>") || !strings.Contains(body, "15.00 ₾") || strings.Contains(body, "Found in your payments") {
		t.Errorf("after confirming the page is wrong")
	}
	form = url.Values{"status": {"bogus"}}
	rec = do(t, h, "POST", "/subscriptions/"+store.Itoa(id), strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if !strings.Contains(rec.Header().Get("Location"), "bad+status") {
		t.Errorf("bad status accepted: %s", rec.Header().Get("Location"))
	}
}

func TestSecurityChecks(t *testing.T) {
	_, h := setup(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = "evil.test"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("foreign Host header: %d", rec.Code)
	}

	req = httptest.NewRequest("POST", "/recategorize", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site POST: %d", rec.Code)
	}
}

func TestEditCreatesRule(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	var id int64
	db.QueryRow(`SELECT id FROM transactions WHERE statement_ref = 'T1'`).Scan(&id) // NIKORA
	gifts, _ := store.CategoryIDByName(ctx, db, "Gifts")

	form := url.Values{"category": {store.Itoa(gifts)}, "note": {"birthday cake"}, "apply": {"on"}}
	rec := do(t, h, "POST", "/transactions/"+store.Itoa(id), strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Gifts") || !strings.Contains(rec.Body.String(), "birthday cake") {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	var rules int
	db.QueryRow(`SELECT COUNT(*) FROM rules WHERE origin = 'user' AND pattern = 'NIKORA'`).Scan(&rules)
	if rules != 1 {
		t.Errorf("user rules = %d", rules)
	}
	tx, _ := store.GetTransaction(ctx, db, id)
	if tx.CategoryOrigin != "user" {
		t.Errorf("origin = %s", tx.CategoryOrigin)
	}

	// Marking it internal via the same form.
	form = url.Values{"category": {store.Itoa(gifts)}, "internal": {"on"}}
	do(t, h, "POST", "/transactions/"+store.Itoa(id), strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	tx, _ = store.GetTransaction(ctx, db, id)
	if !tx.IsInternalTransfer || tx.InternalOrigin != "user" {
		t.Errorf("internal = %v %s", tx.IsInternalTransfer, tx.InternalOrigin)
	}
}

func TestEditFillsAmount(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	var acc int64
	db.QueryRow(`SELECT id FROM accounts WHERE bank = 'BOG' AND currency = 'GEL'`).Scan(&acc)
	tap := store.Transaction{AccountID: acc, OccurredAt: "2026-09-28T19:05:00", Currency: "GEL", Type: store.TypePurchase,
		Status: store.StatusMissing, Sources: store.SourceGWallet, MerchantRaw: "WOLT"}
	if err := store.InsertTransaction(ctx, db, &tap); err != nil {
		t.Fatal(err)
	}
	id := store.Itoa(tap.ID)
	if body := do(t, h, "GET", "/transactions/"+id+"/edit", nil, "").Body.String(); !strings.Contains(body, "Amount paid, GEL") || !strings.Contains(body, "amount?") {
		t.Fatalf("editor lacks the amount field:\n%s", body)
	}
	save := func(amount string) string {
		form := url.Values{"amount": {amount}, "note": {"dinner"}}
		return do(t, h, "POST", "/transactions/"+id, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded").Body.String()
	}
	if body := save("abc"); !strings.Contains(body, "Type the amount paid") {
		t.Errorf("bad amount accepted:\n%s", body)
	}
	if got, _ := store.GetTransaction(ctx, db, tap.ID); got.Note != "" || got.AmountMinor != 0 {
		t.Errorf("saved despite the error: %+v", got)
	}
	if body := save("23.90"); !strings.Contains(body, "23.90") {
		t.Errorf("row after saving:\n%s", body)
	}
	got, _ := store.GetTransaction(ctx, db, tap.ID)
	if got.AmountMinor != -2390 || got.AmountGELMinor.Int64 != -2390 || got.Status != store.StatusPending ||
		got.Sources != store.SourceGWallet|store.SourceManual || got.Note != "dinner" {
		t.Errorf("filled = %+v", got)
	}
	// It has an amount now: the field is gone.
	if body := do(t, h, "GET", "/transactions/"+id+"/edit", nil, "").Body.String(); strings.Contains(body, "Amount paid") {
		t.Error("amount field on a payment that has one")
	}
}

func TestImportUploadFlow(t *testing.T) {
	db, h := setup(t)

	f := excelize.NewFile()
	f.SetCellValue("Sheet1", "A1", "Bank of Georgia GE60BG0000000123456789GEL")
	f.SetSheetRow("Sheet1", "A3", &[]any{"Date", "Description", "Amount"})
	f.SetSheetRow("Sheet1", "A4", &[]any{"20.09.2026", "Payment - GLOVO", "-18.40"})
	var xlsx bytes.Buffer
	f.Write(&xlsx)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("bank", "auto")
	fw, _ := mw.CreateFormFile("file", "bog-sept.xlsx")
	fw.Write(xlsx.Bytes())
	mw.Close()

	rec := do(t, h, "POST", "/import/preview", &body, mw.FormDataContentType())
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "GLOVO") {
		t.Fatalf("preview = %d %s", rec.Code, rec.Body.String())
	}
	html := rec.Body.String()
	i := strings.Index(html, `name="token" value="`)
	if i < 0 {
		t.Fatal("no token in preview")
	}
	token := html[i+len(`name="token" value="`):]
	token = token[:strings.Index(token, `"`)]

	var before int
	db.QueryRow(`SELECT COUNT(*) FROM transactions`).Scan(&before)
	rec = do(t, h, "POST", "/import/confirm", strings.NewReader("token="+token), "application/x-www-form-urlencoded")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Imported BOG statement") {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	var after int
	db.QueryRow(`SELECT COUNT(*) FROM transactions`).Scan(&after)
	if after != before+1 {
		t.Errorf("transactions %d -> %d", before, after)
	}
	// The token is single-use.
	rec = do(t, h, "POST", "/import/confirm", strings.NewReader("token="+token), "application/x-www-form-urlencoded")
	if !strings.Contains(rec.Body.String(), "expired") {
		t.Error("token reused")
	}
}
