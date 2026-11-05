package connect

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/web"
)

const testToken = "test-token"

// now is when every test asks: a Thursday, with six full months behind it.
var now = time.Date(2026, 11, 5, 12, 0, 0, 0, store.Tbilisi)

// world is a small ledger with what's true of a real one: a salary, rent, bills,
// everyday spending, one big new purchase, a payment far above the usual, savings
// and a goal, a shared payment, a budget, a debt.
type world struct {
	t       *testing.T
	ctx     context.Context
	db      *store.DB
	h       http.Handler
	current int64
	savings int64
	usd     int64
	wolt200 int64 // the payment far above the usual
	shared  int64
}

func category(w *world, name string) sql.NullInt64 {
	w.t.Helper()
	id, err := store.CategoryIDByName(w.ctx, w.db, name)
	if err != nil {
		w.t.Fatal(err)
	}
	return sql.NullInt64{Int64: id, Valid: true}
}

// pay books a confirmed statement row in lari.
func (w *world) pay(account int64, at string, amount int64, merchant, cat, typ string) int64 {
	w.t.Helper()
	tx := store.Transaction{
		AccountID: account, OccurredAt: at, AmountMinor: amount, Currency: "GEL",
		AmountGELMinor: sql.NullInt64{Int64: amount, Valid: true}, Type: typ, MerchantRaw: merchant,
		Description: merchant, CategoryID: category(w, cat), CategoryOrigin: "user",
		Status: store.StatusConfirmed, Sources: store.SourceStatement,
	}
	if typ == store.TypePurchase {
		m, err := store.EnsureMerchant(w.ctx, w.db, merchant)
		if err != nil {
			w.t.Fatal(err)
		}
		tx.MerchantID = sql.NullInt64{Int64: m.ID, Valid: true}
	}
	if typ == store.TypeTransferOut || typ == store.TypeSalary {
		tx.Counterparty = merchant
	}
	if err := store.InsertTransaction(w.ctx, w.db, &tx); err != nil {
		w.t.Fatal(err)
	}
	return tx.ID
}

func (w *world) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.db.ExecContext(w.ctx, query, args...); err != nil {
		w.t.Fatal(err)
	}
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	w := &world{t: t, ctx: ctx, db: db}
	account := func(bank, iban, currency, kind string) int64 {
		id, _, err := store.EnsureAccount(ctx, db, bank, iban, currency)
		if err != nil {
			t.Fatal(err)
		}
		w.exec(`UPDATE accounts SET type = ? WHERE id = ?`, kind, id)
		return id
	}
	w.current = account("TBC", "GE00TB00000008", "GEL", "current")
	w.savings = account("BOG", "GE00BG00000009", "GEL", "savings")
	w.usd = account("TBC", "GE00TB00000008", "USD", "current")

	for _, month := range []string{"2026-05", "2026-06", "2026-07", "2026-08", "2026-09", "2026-10"} {
		w.pay(w.current, month+"-01T10:00:00", -150000, "LANDLORD", "Rent", store.TypeTransferOut)
		w.pay(w.current, month+"-03T09:00:00", -4000, "NETFLIX", "Subscriptions", store.TypePurchase)
		for _, day := range []string{"06", "13", "20", "27"} {
			w.pay(w.current, month+"-"+day+"T18:00:00", -10000, "NIKORA", "Groceries", store.TypePurchase)
			w.pay(w.current, month+"-"+day+"T21:00:00", -3000, "WOLT", "Food delivery", store.TypePurchase)
		}
		w.pay(w.current, month+"-25T11:00:00", 500000, "EMPLOYER LLC", "Income: Salary", store.TypeSalary)
	}
	w.wolt200 = w.pay(w.current, "2026-10-21T23:00:00", -20000, "WOLT", "Food delivery", store.TypePurchase)
	w.pay(w.current, "2026-10-12T15:00:00", -120000, "ZOOMMER", "Shopping", store.TypePurchase)
	w.pay(w.current, "2026-11-01T10:00:00", -150000, "LANDLORD", "Rent", store.TypeTransferOut)
	w.pay(w.current, "2026-11-03T09:00:00", -4000, "NETFLIX", "Subscriptions", store.TypePurchase)
	w.pay(w.current, "2026-11-04T21:00:00", -9000, "WOLT", "Food delivery", store.TypePurchase)
	w.shared = w.pay(w.current, "2026-11-04T20:00:00", -10000, "STAMBA CAFE", "Restaurants & Cafés", store.TypePurchase)
	if _, err := store.AddShare(ctx, db, w.shared, "Nino", 4000); err != nil {
		t.Fatal(err)
	}
	// A payment captured from an SMS, which no statement has confirmed yet.
	pending := store.Transaction{AccountID: w.current, OccurredAt: "2026-11-05T09:00:00", AmountMinor: -1500, Currency: "GEL",
		AmountGELMinor: sql.NullInt64{Int64: -1500, Valid: true}, Type: store.TypePurchase, MerchantRaw: "COFFEE LAB",
		CategoryID: category(w, "Restaurants & Cafés"), Status: store.StatusPending, Sources: store.SourceTBCSMS}
	if err := store.InsertTransaction(ctx, db, &pending); err != nil {
		t.Fatal(err)
	}
	balance := func(account, minor int64) {
		w.exec(`INSERT INTO balance_snapshots (account_id, at, balance_minor, source) VALUES (?, '2026-10-31T23:59:59', ?, 'statement')`, account, minor)
	}
	balance(w.current, 600000)
	balance(w.savings, 300000)
	balance(w.usd, 10000)
	w.exec(`INSERT INTO fx_rates (date, currency, rate_to_gel) VALUES ('2026-11-01', 'USD', 2.75)`)
	w.exec(`INSERT INTO imports (filename, bank, imported_at) VALUES ('tbc.xlsx', 'TBC', '2026-11-02T09:00:00')`)
	w.exec(`INSERT INTO raw_events (received_at, source, body, parse_status) VALUES ('2026-11-05T09:00:00', 'tbc_sms', 'x', 'parsed')`)

	charge := func(name, cat string, amount int64, next, status string) {
		w.exec(`INSERT INTO recurring (match_key, name, category_id, typical_amount_minor, currency, typical_gel_minor, period, charges, first_seen, last_seen, next_expected, status)
			VALUES (?, ?, ?, ?, 'GEL', ?, 'monthly', 6, '2026-05-01', '2026-11-01', ?, ?)`,
			"c:"+name, name, category(w, cat), amount, amount, next, status)
	}
	charge("LANDLORD", "Rent", 150000, "2026-12-01", store.RecurringConfirmed)
	charge("NETFLIX", "Subscriptions", 4000, "2026-12-03", store.RecurringConfirmed)
	charge("MAGTI", "Mobile & Internet", 4500, "2026-11-10", store.RecurringConfirmed)
	charge("OLD GYM", "Health & Pharmacy", 9000, "2026-08-01", store.RecurringConfirmed) // stopped long ago
	charge("SPOTIFY", "Subscriptions", 1800, "2026-11-20", store.RecurringCandidate)

	limit := func(name string, minor int64) {
		if err := store.SetBudget(ctx, db, category(w, name).Int64, minor); err != nil {
			t.Fatal(err)
		}
	}
	limit("Food delivery", 10000)
	limit("Groceries", 50000)
	if _, err := store.SaveGoal(ctx, db, store.Goal{Name: "Car", TargetMinor: 2000000, Currency: "GEL", TargetDate: "2027-11-05",
		StartDate: "2026-10-01", Accounts: []int64{w.savings}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddManualItem(ctx, db, "Liberty savings", "asset", "GEL", "2026-10-01", 100000); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddManualItem(ctx, db, "Loan from Dato", "debt", "GEL", "2026-10-01", 50000); err != nil {
		t.Fatal(err)
	}
	if _, err := store.TagMany(ctx, db, []int64{w.wolt200}, "Birthday"); err != nil {
		t.Fatal(err)
	}

	s := New(db, testToken)
	s.Now = func() time.Time { return now }
	w.h = s.Handler()
	return w
}

func (w *world) raw(target, token string) *httptest.ResponseRecorder {
	w.t.Helper()
	r := httptest.NewRequest("GET", Prefix+target, nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, r)
	return rec
}

// get asks with the token and returns the answer as plain JSON.
func (w *world) get(target string) map[string]any {
	w.t.Helper()
	rec := w.raw(target, testToken)
	if rec.Code != 200 {
		w.t.Fatalf("GET %s: %d %s", target, rec.Code, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		w.t.Fatal(err)
	}
	return out
}

// at walks a JSON answer: at(v, "until_pay", "bills", 0, "name").
func at(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("no %v in %v", p, v)
			}
			if v, ok = m[k]; !ok {
				t.Fatalf("no field %q in %v", k, m)
			}
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				t.Fatalf("no element %d in %v", k, v)
			}
			v = a[k]
		}
	}
	return v
}

func wantField(t *testing.T, v any, want any, path ...any) {
	t.Helper()
	if got := at(t, v, path...); got != want {
		t.Errorf("%v = %v (%T), want %v", path, got, got, want)
	}
}

func TestOnlyTheTokenGetsIn(t *testing.T) {
	w := newWorld(t)
	if rec := w.raw("/about", ""); rec.Code != 404 {
		t.Errorf("no token: %d, want a plain 404", rec.Code)
	}
	if rec := w.raw("/about", "wrong"); rec.Code != 401 {
		t.Errorf("wrong token: %d, want 401", rec.Code)
	}
	if rec := w.raw("/about", testToken); rec.Code != 200 {
		t.Errorf("the token: %d", rec.Code)
	}
	// With no token set up nothing gets in, whatever it sends.
	off := New(w.db, "")
	r := httptest.NewRequest("GET", Prefix+"/about", nil)
	r.Header.Set("Authorization", "Bearer anything")
	rec := httptest.NewRecorder()
	off.Handler().ServeHTTP(rec, r)
	if rec.Code != 404 {
		t.Errorf("no token set: %d", rec.Code)
	}
}

func TestItOnlyReads(t *testing.T) {
	w := newWorld(t)
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		for _, path := range []string{"/position", "/transactions", "/section/goals", "/transactions/1"} {
			r := httptest.NewRequest(method, Prefix+path, strings.NewReader("{}"))
			r.Header.Set("Authorization", "Bearer "+testToken)
			rec := httptest.NewRecorder()
			w.h.ServeHTTP(rec, r)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: %d, want 405", method, path, rec.Code)
			}
		}
	}
}

func TestThePublicDashboardDoesntServeIt(t *testing.T) {
	w := newWorld(t)
	srv, err := web.New(w.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", Prefix+"/position", nil)
	r.Host = "localhost"
	r.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	srv.Handler([]string{"localhost"}).ServeHTTP(rec, r)
	if rec.Code == 200 {
		t.Errorf("the dashboard's listener answered the connector's path: %s", rec.Body)
	}
}

func TestItListensAndStops(t *testing.T) {
	w := newWorld(t)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	free.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New(w.db, testToken).Serve(ctx, addr) }()

	var res *http.Response
	r, _ := http.NewRequest("GET", "http://"+addr+Prefix+"/about", nil)
	r.Header.Set("Authorization", "Bearer "+testToken)
	for i := 0; i < 50; i++ {
		if res, err = http.DefaultClient.Do(r); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Errorf("about: %d", res.StatusCode)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("stopping: %v", err)
	}
	if err := New(w.db, testToken).Serve(context.Background(), "0.0.0.0:0"); err == nil {
		t.Error("it listened on every address")
	}
}

func TestOnlyALoopbackAddress(t *testing.T) {
	for addr, ok := range map[string]bool{
		"127.0.0.1:8090": true, "localhost:8090": true, "[::1]:8090": true,
		"0.0.0.0:8090": false, ":8090": false, "100.101.107.5:8090": false, "example.com:8090": false, "8090": false,
	} {
		if err := CheckAddr(addr); (err == nil) != ok {
			t.Errorf("CheckAddr(%q) = %v", addr, err)
		}
	}
}

// Numbers are decimal strings in lari, never minor units a reader could take for a
// hundred times the money, and nothing of an account's number leaves but its end.
func TestAmountsAndWhatStaysIn(t *testing.T) {
	w := newWorld(t)
	wantField(t, w.get("/position"), "5000.00", "typical", "income_gel")
	for _, target := range []string{"/position", "/transactions?period=all", "/review?period=2026-10"} {
		body := w.raw(target, testToken).Body.String()
		if strings.Contains(body, "minor") {
			t.Errorf("%s: minor units in %s", target, body)
		}
		if strings.Contains(body, "GE00TB") || strings.Contains(body, "iban") {
			t.Errorf("%s: an account number in %s", target, body)
		}
	}
}

func TestWhereHeStands(t *testing.T) {
	w := newWorld(t)
	v := w.get("/position")
	// 6000 at the end of October, less November's rent 1500, Netflix 40, Wolt 90, the cafe 100, a coffee 15;
	// and 100 dollars at 2.75.
	wantField(t, v, "4530.00", "spendable_gel")
	wantField(t, v, "3000.00", "set_aside_gel") // linked to the car, and a savings account
	wantField(t, v, "1000.00", "other_assets_gel")
	wantField(t, v, "500.00", "debts_gel")
	wantField(t, v, "40.00", "owed_to_you_gel")

	wantField(t, v, 1.0, "as_of", "pending")
	wantField(t, v, "2026-11-05T09:00:00", "as_of", "last_capture")
	wantField(t, v, "2026-11-02T09:00:00", "as_of", "last_statement", "TBC")

	wantField(t, v, 25.0, "salary", "usual_day")
	wantField(t, v, "2026-11-25", "salary", "next_expected")
	wantField(t, v, 20.0, "salary", "days_until")
	wantField(t, v, false, "salary", "received_this_month")
	wantField(t, v, "5000.00", "salary", "typical_gel")

	// Only Magti falls before the pay: rent and Netflix are after it, the old gym stopped, Spotify isn't confirmed.
	wantField(t, v, "next salary", "until_pay", "basis")
	bills := at(t, v, "until_pay", "bills").([]any)
	if len(bills) != 1 || at(t, bills[0], "name") != "MAGTI" {
		t.Errorf("bills: %v", bills)
	}
	wantField(t, v, "45.00", "until_pay", "bills_gel")

	wantField(t, v, 6.0, "typical", "months_counted")
	// A month's median: rent 1500, Netflix 40, groceries 400, Wolt 120 (October's extras don't move a median).
	wantField(t, v, "2060.00", "typical", "spending_gel")
	wantField(t, v, "2940.00", "typical", "net_gel")

	// Food delivery has 90 of its 100 spent, 90%.
	near := at(t, v, "budgets_near_or_over").([]any)
	if len(near) != 1 || at(t, near[0], "name") != "Food delivery" {
		t.Errorf("budgets near: %v", near)
	}
}

// What's free at the next pay is what's spendable, less the bills before it and the
// typical day's spending for each day to it.
func TestTheStretchToTheNextPayAddsUp(t *testing.T) {
	w := newWorld(t)
	v := w.get("/position")
	recurring := at(t, v, "typical", "recurring_per_month_gel")
	if recurring != "1675.00" { // rent 1500, Netflix 40, Magti 45, the old gym 90
		t.Errorf("recurring: %v", recurring)
	}
	// (2060 - 1675) / 30.44 = 12.64 a day, for 20 days.
	wantField(t, v, "12.64", "typical", "everyday_per_day_gel")
	wantField(t, v, "252.80", "until_pay", "everyday_gel")
	wantField(t, v, "297.80", "until_pay", "expected_spending_gel")
	wantField(t, v, "4232.20", "until_pay", "free_after_gel")
}

// The connector's numbers are the dashboard's: the two ask the same store.
func TestNumbersMatchTheDashboard(t *testing.T) {
	w := newWorld(t)
	srv, err := web.New(w.db, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv.Now = func() time.Time { return now }
	srv.NoAuth = true
	r := httptest.NewRequest("GET", "/api/v1/overview", nil)
	r.Host = "localhost"
	rec := httptest.NewRecorder()
	srv.Handler([]string{"localhost"}).ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body)
	}
	var overview struct {
		ThisMonth struct {
			SpendingMinor int64 `json:"spending_minor"`
		} `json:"this_month"`
		NetWorth struct {
			TotalMinor int64 `json:"total_minor"`
			OwedMinor  int64 `json:"owed_minor"`
		} `json:"net_worth"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &overview); err != nil {
		t.Fatal(err)
	}
	if overview.NetWorth.TotalMinor == 0 || overview.ThisMonth.SpendingMinor == 0 {
		t.Fatalf("the dashboard shows nothing to compare: %s", rec.Body)
	}
	v := w.get("/position")
	dec := func(minor int64) string { return fmt.Sprintf("%d.%02d", minor/100, minor%100) }
	wantField(t, v, dec(overview.NetWorth.TotalMinor), "net_worth_gel")
	wantField(t, v, dec(overview.ThisMonth.SpendingMinor), "this_month", "spent_gel")
	wantField(t, v, dec(overview.NetWorth.OwedMinor), "owed_to_you_gel")
}

func TestCanHeAffordIt(t *testing.T) {
	w := newWorld(t)
	v := w.get("/afford?price=2500")
	wantField(t, v, "2500.00", "price_gel")
	wantField(t, v, "2030.00", "pay_now", "spendable_after_gel")
	wantField(t, v, "1732.20", "pay_now", "free_at_next_pay_after_gel")
	wantField(t, v, nil, "by_date")
	wantField(t, v, "0.00", "save_up", "still_needed_gel")

	// Dearer than what's free: how long at his net, and with his goal kept up.
	v = w.get("/afford?price=10000&by=2027-03")
	wantField(t, v, "5767.80", "save_up", "still_needed_gel")
	wantField(t, v, 2.0, "save_up", "months_at_typical_net")
	wantField(t, v, "2027-01", "save_up", "earliest_month")
	wantField(t, v, "2027-03-31", "by_date", "by")
	wantField(t, v, true, "by_date", "reachable_at_typical_net")
	if got := at(t, v, "save_up", "goals_need_per_month_gel"); got == "0.00" {
		t.Errorf("the car's goal isn't counted: %v", got)
	}

	// Another currency, at the stored rate.
	wantField(t, w.get("/afford?price=100&currency=USD"), "275.00", "price_gel")

	for _, bad := range []string{"/afford", "/afford?price=x", "/afford?price=-5", "/afford?price=1&currency=XXX", "/afford?price=1&by=soon", "/afford?price=1&by=2020-01-01"} {
		if rec := w.raw(bad, testToken); rec.Code != 400 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
}

func TestAnsweringWithNoSalaryOrHistory(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, testToken)
	s.Now = func() time.Time { return now }
	w := &world{t: t, ctx: ctx, db: db, h: s.Handler()}
	for _, target := range []string{"/about", "/position", "/habits", "/afford?price=100", "/spending", "/transactions", "/review",
		"/section/budgets", "/section/subscriptions", "/section/goals", "/section/owed", "/section/networth", "/section/categories", "/section/tags"} {
		w.get(target)
	}
	v := w.get("/position")
	wantField(t, v, nil, "salary")
	wantField(t, v, "end of this month", "until_pay", "basis")
	wantField(t, w.get("/afford?price=100"), nil, "save_up", "months_at_typical_net")
}

func TestSpending(t *testing.T) {
	w := newWorld(t)
	v := w.get("/spending?period=2026-10")
	wantField(t, v, "3460.00", "spent_gel") // the median month, Zoommer's 1200 and Wolt's 200
	wantField(t, v, "2026-10-01", "period", "from")
	wantField(t, v, "2026-10-31", "period", "to")
	wantField(t, v, "Rent", "by_category", 0, "name")
	wantField(t, v, "LANDLORD", "biggest", 0, "payee")

	// A category's name in any case, or a part of it only one has.
	wantField(t, w.get("/spending?period=2026-10&category=groceries"), "400.00", "spent_gel")
	wantField(t, w.get("/spending?period=2026-10&category=delivery"), "320.00", "spent_gel")
	// One it can't place says what there is.
	rec := w.raw("/spending?category=yachts", testToken)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "Groceries") {
		t.Errorf("an unknown category: %d %s", rec.Code, rec.Body)
	}
	if rec := w.raw("/spending?period=someday", testToken); rec.Code != 400 || !strings.Contains(rec.Body.String(), "this-month") {
		t.Errorf("an unknown period: %d %s", rec.Code, rec.Body)
	}

	wantField(t, w.get("/spending?period=2026-10&merchant=wolt"), "320.00", "spent_gel")
	wantField(t, w.get("/spending?period=2026-10&merchant=nothing-like-it"), "0.00", "spent_gel")
	wantField(t, w.get("/spending?period=2026-10&tag=birthday"), "200.00", "spent_gel")

	long := w.get("/spending?from=2026-08-01&to=2026-10-31")
	if months := at(t, long, "by_month").([]any); len(months) != 3 {
		t.Errorf("by_month: %v", months)
	}
}

func TestPayments(t *testing.T) {
	w := newWorld(t)
	v := w.get("/transactions?period=2026-10&merchant=wolt")
	wantField(t, v, 5.0, "count")
	wantField(t, v, "-320.00", "total_gel")

	// "That 200 lari": by amount, either sign.
	v = w.get("/transactions?period=all&min=199&max=201")
	wantField(t, v, 1.0, "count")
	wantField(t, v, "WOLT", "listed", 0, "payee")
	wantField(t, v, "-200.00", "listed", 0, "gel")
	wantField(t, v, "Birthday", "listed", 0, "tags", 0)

	v = w.get("/transactions?period=2026-10&kind=spending&sort=largest&limit=1")
	wantField(t, v, "LANDLORD", "listed", 0, "payee")
	if listed := at(t, v, "listed").([]any); len(listed) != 1 {
		t.Errorf("limit: %v", listed)
	}

	// Of a payment shared with someone, his part.
	v = w.get("/transactions?period=this-month&merchant=stamba")
	wantField(t, v, "-60.00", "listed", 0, "your_part_gel")

	for _, bad := range []string{"/transactions?kind=x", "/transactions?sort=x", "/transactions?limit=x", "/transactions?min=x"} {
		if rec := w.raw(bad, testToken); rec.Code != 400 {
			t.Errorf("%s: %d", bad, rec.Code)
		}
	}
}

func TestOnePurchaseInItsContext(t *testing.T) {
	w := newWorld(t)
	v := w.get(fmt.Sprintf("/transactions/%d", w.wolt200))
	wantField(t, v, "WOLT", "transaction", "payee")
	wantField(t, v, "WOLT", "merchant", "name")
	wantField(t, v, "Food delivery", "category", "name")
	wantField(t, v, "220.00", "category", "over_budget_by_gel") // 320 against 100
	wantField(t, v, "2026-10", "month", "month")
	wantField(t, v, 4.0, "month", "this_one_pct_of_income")
	wantField(t, v, false, "is_a_known_subscription")
	if times := at(t, v, "merchant", "this_one_vs_average").(float64); times < 5 || times > 7 {
		t.Errorf("against the usual: %v", times)
	}
	if rec := w.raw("/transactions/999999", testToken); rec.Code != 404 {
		t.Errorf("no such transaction: %d", rec.Code)
	}
	if rec := w.raw("/transactions/nope", testToken); rec.Code != 400 {
		t.Errorf("not an id: %d", rec.Code)
	}
}

func TestAStretchGoneOver(t *testing.T) {
	w := newWorld(t)
	v := w.get("/review?period=2026-10")
	wantField(t, v, "3460.00", "spent_gel")
	wantField(t, v, "5000.00", "income_gel")
	wantField(t, v, 30.0, "saving_rate_pct")
	wantField(t, v, "ZOOMMER", "new_merchants", 0, "name")
	unusual := at(t, v, "unusual").([]any)
	if len(unusual) != 1 || at(t, unusual[0], "payee") != "WOLT" || !strings.Contains(at(t, unusual[0], "why").(string), "times your usual") {
		t.Errorf("unusual: %v", unusual)
	}
	var delivery any
	for _, c := range at(t, v, "categories").([]any) {
		if at(t, c, "name") == "Food delivery" {
			delivery = c
		}
	}
	wantField(t, delivery, true, "over_budget")
	wantField(t, v, "SPOTIFY", "new_recurring", 0, "name") // waiting for his yes
}

func TestSections(t *testing.T) {
	w := newWorld(t)
	wantField(t, w.get("/section/budgets"), "Food delivery", "lines", 0, "name")
	v := w.get("/section/subscriptions")
	wantField(t, v, "SPOTIFY", "suggested", 0, "name")
	wantField(t, v, "1675.00", "confirmed_per_month_gel") // the old gym is still confirmed: it's his to dismiss
	wantField(t, w.get("/section/goals"), "Car", "goals", 0, "name")
	v = w.get("/section/owed")
	wantField(t, v, "Nino", "people", 0, "person")
	wantField(t, v, "40.00", "total_gel")
	if ends := at(t, w.get("/section/networth"), "month_ends").([]any); len(ends) != 6 {
		t.Errorf("month ends: %v", ends)
	}
	if cats := at(t, w.get("/section/categories"), "categories").([]any); len(cats) < 10 {
		t.Errorf("categories: %v", cats)
	}
	wantField(t, w.get("/section/tags"), "Birthday", "tags", 0)
	rec := w.raw("/section/yachts", testToken)
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "budgets") {
		t.Errorf("an unknown section: %d %s", rec.Code, rec.Body)
	}
	for _, name := range Sections {
		w.get("/section/" + name)
	}
}

func TestLongTextIsCut(t *testing.T) {
	if got := clean("a  b\n\tc", 10); got != "a b c" {
		t.Errorf("clean: %q", got)
	}
	if got := clean(strings.Repeat("x", 300), 10); got != strings.Repeat("x", 10)+"…" {
		t.Errorf("clean: %q", got)
	}
}
