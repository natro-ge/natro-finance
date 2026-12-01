package ingest

import (
	"context"
	"encoding/json"
	"errors"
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

const token = "test-token-0123456789abcdef"

func setup(t *testing.T) (*store.DB, *Handler, *Processor) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// Accounts and card numbers come from a statement import.
	st, err := parse.ParseSheets(parse.FixtureTBC(), "tbc.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Import(ctx, db, st); err != nil {
		t.Fatal(err)
	}
	h := &Handler{DB: db, Token: token}
	return db, h, NewProcessor(db)
}

func post(h http.Handler, path, tok, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	if tok != "" {
		r.Header.Set("X-Token", tok)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestIngestAccessControl(t *testing.T) {
	_, h, _ := setup(t)
	if rec := post(h, "/ingest", "", `{}`); rec.Code != 404 {
		t.Errorf("no token = %d", rec.Code)
	}
	if rec := post(h, "/ingest", "wrong-token-wrong-token-xx", `{}`); rec.Code != 404 {
		t.Errorf("wrong token = %d", rec.Code)
	}
	r := httptest.NewRequest("GET", "/ingest", nil)
	r.Header.Set("X-Token", token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != 404 {
		t.Errorf("GET = %d", rec.Code)
	}
	if rec := post(h, "/ingest", " "+token+" ", `{"type":"sms","sender":"x","body":"y"}`); rec.Code != 200 {
		t.Errorf("token with pasted spaces = %d", rec.Code)
	}
	if rec := post(h, "/ingest", token, `not json`); rec.Code != 400 {
		t.Errorf("bad body = %d", rec.Code)
	}
	weak := &Handler{DB: h.DB, Token: "short"}
	if rec := post(weak, "/ingest", "short", `{}`); rec.Code != 404 {
		t.Errorf("a short configured token must disable ingest, got %d", rec.Code)
	}
}

func TestIngestStoreAndFilter(t *testing.T) {
	db, h, _ := setup(t)
	sms := `{"type":"sms","sender":"TBC Bank","body":"გადახდა 12.50 GEL NIKORA ბარათი 4169738512345678","received_at":"2026-10-13 14:32:00"}`
	var res Result
	rec := post(h, "/ingest", token, sms)
	json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != 200 || res.Status != "stored" {
		t.Fatalf("store = %d %+v", rec.Code, res)
	}
	// MacroDroid retrying the same message is a duplicate.
	json.Unmarshal(post(h, "/ingest", token, sms).Body.Bytes(), &res)
	if res.Status != "duplicate" {
		t.Errorf("retry = %+v", res)
	}
	var body, source string
	db.QueryRow(`SELECT body, source FROM raw_events WHERE source = 'tbc_sms'`).Scan(&body, &source)
	if strings.Contains(body, "4169738512345678") || !strings.Contains(body, "••••5678") {
		t.Errorf("card not masked at ingest: %q", body)
	}

	otp := `{"type":"sms","sender":"BOG","body":"Your code: 482913. Do not share it. Amount 25.00 GEL"}`
	json.Unmarshal(post(h, "/ingest", token, otp).Body.Bytes(), &res)
	if res.Status != "ignored" {
		t.Errorf("OTP = %+v", res)
	}
	friend := `{"type":"sms","sender":"+995555123456","body":"see you at 8"}`
	json.Unmarshal(post(h, "/ingest", token, friend).Body.Bytes(), &res)
	if res.Status != "ignored" {
		t.Errorf("personal SMS = %+v", res)
	}
	var leaked int
	db.QueryRow(`SELECT COUNT(*) FROM raw_events WHERE body LIKE '%482913%' OR body LIKE '%see you%'`).Scan(&leaked)
	if leaked != 0 {
		t.Error("OTP or personal text was stored")
	}

	batch := `{"events":[
		{"client_event_id":"a1","type":"notification","package":"com.google.android.apps.walletnfcrel","title":"Google Wallet","text":"NIKORA"},
		{"client_event_id":"a1","type":"notification","package":"com.google.android.apps.walletnfcrel","title":"Google Wallet","text":"NIKORA"},
		{"client_event_id":"a2","type":"notification","package":"ge.bog.mobilebank","title":"Bank of Georgia","text":"-8.40 GEL SPAR"}]}`
	var br struct{ Results []Result }
	json.Unmarshal(post(h, "/ingest/batch", token, batch).Body.Bytes(), &br)
	if len(br.Results) != 3 || br.Results[0].Status != "stored" || br.Results[1].Status != "duplicate" || br.Results[2].Status != "stored" {
		t.Errorf("batch = %+v", br.Results)
	}
}

func TestLenientBodies(t *testing.T) {
	db, h, _ := setup(t)
	// Raw newline inside a JSON string, as MacroDroid sends a multi-line SMS.
	raw := "{\"type\":\"sms\",\"sender\":\"BOG\",\"body\":\"Payment 8.40 GEL\nSPAR\nBalance 100 GEL\"}"
	var res Result
	json.Unmarshal(post(h, "/ingest", token, raw).Body.Bytes(), &res)
	if res.Status != "stored" {
		t.Fatalf("multi-line JSON = %+v", res)
	}
	var body string
	db.QueryRow(`SELECT body FROM raw_events WHERE id = ?`, res.ID).Scan(&body)
	if body != "Payment 8.40 GEL\nSPAR\nBalance 100 GEL" {
		t.Errorf("body = %q", body)
	}
	// Unescaped quotes too: BoG writes company names as შპს "…".
	quoted := "{\"type\":\"sms\",\"sender\":\"4444\",\"body\":\"Payment: GEL 5.00\nშპს \"ნიკორა\", \"x\"\n13.10.2026\",\"received_at\":\"2026-10-13 14:00:00\"}"
	json.Unmarshal(post(h, "/ingest", token, quoted).Body.Bytes(), &res)
	if res.Status != "stored" {
		t.Fatalf("quoted JSON = %+v", res)
	}
	var sender, received string
	db.QueryRow(`SELECT body, sender_or_package, received_at FROM raw_events WHERE id = ?`, res.ID).Scan(&body, &sender, &received)
	if body != "Payment: GEL 5.00\nშპს \"ნიკორა\", \"x\"\n13.10.2026" || sender != "4444" || !strings.HasPrefix(received, "2026-10-13T14:00") {
		t.Errorf("quoted body = %q, sender %q, received %q", body, sender, received)
	}
	notif := `{"type":"notification","package":"com.google.android.apps.walletnfcrel","title":"Paid "SPAR"","text":"₾8.40 with Visa "x""}`
	json.Unmarshal(post(h, "/ingest", token, notif).Body.Bytes(), &res)
	if res.Status != "stored" {
		t.Errorf("quoted notification = %+v", res)
	}
	if rec := post(h, "/ingest", token, `{"type":"sms","body":"unterminated}`); rec.Code != 400 {
		t.Errorf("broken body = %d", rec.Code)
	}
	// Form-encoded.
	r := httptest.NewRequest("POST", "/ingest", strings.NewReader("type=sms&sender=TBC&body=12.00+GEL+NIKORA"))
	r.Header.Set("X-Token", token)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Status != "stored" {
		t.Errorf("form = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRateLimit(t *testing.T) {
	_, h, _ := setup(t)
	for i := 0; i < ratePerMin; i++ {
		post(h, "/ingest", token, `{"type":"sms","sender":"x","body":"y"}`)
	}
	if rec := post(h, "/ingest", token, `{"type":"sms","sender":"x","body":"y"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("over the limit = %d", rec.Code)
	}
}

// A stand-in for the real TBC/BoG SMS parsers (built from samples):
// "<amount> <ccy> <merchant> card <last4>".
func fakeParser(m parse.Message) (*parse.Event, error) {
	f := strings.Fields(m.Body)
	if len(f) < 5 {
		return nil, errors.New("unrecognized format")
	}
	amt, err := money.Parse(f[0])
	if err != nil {
		return nil, err
	}
	return &parse.Event{Amount: -amt, Currency: f[1], Merchant: f[2], CardLast4: f[4], Type: store.TypePurchase}, nil
}

func TestProcessMergeAndConfirm(t *testing.T) {
	ctx := context.Background()
	db, h, p := setup(t)
	// Stand-ins with a trivial format, so the test exercises the pipeline, not the bank parsers.
	prevTBC := parse.RegisterMessageParser("tbc_sms", fakeParser)
	prevBOG := parse.RegisterMessageParser("bog_sms", fakeParser)
	prevWallet := parse.RegisterMessageParser("gwallet", func(m parse.Message) (*parse.Event, error) {
		return &parse.Event{Merchant: "WOLT", CardLast4: "1234", Type: store.TypePurchase}, nil // no amount
	})
	t.Cleanup(func() {
		parse.RegisterMessageParser("tbc_sms", prevTBC)
		parse.RegisterMessageParser("bog_sms", prevBOG)
		parse.RegisterMessageParser("gwallet", prevWallet)
	})
	var failures int
	p.OnFailure = func(ctx context.Context, rawID int64, source string, err error) { failures++ }

	// Google Wallet first (no amount) → placeholder; the SMS a minute later fills it in.
	post(h, "/ingest", token, `{"type":"notification","package":"com.google.android.apps.walletnfcrel","text":"WOLT","received_at":"2026-10-13 20:10:00"}`)
	post(h, "/ingest", token, `{"type":"sms","sender":"TBC","body":"23.90 GEL WOLT card 1234","received_at":"2026-10-13 20:11:00"}`)
	// A message the parser can't read.
	post(h, "/ingest", token, `{"type":"sms","sender":"TBC","body":"something new","received_at":"2026-10-13 21:00:00"}`)
	// A BoG card, but no BoG statement imported yet: can't be booked.
	post(h, "/ingest", token, `{"type":"sms","sender":"BOG","body":"5.00 GEL SHOP card 9999","received_at":"2026-10-13 22:00:00"}`)

	n, err := p.ProcessPending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.QueryTransactions(ctx, db, `(sources & ?) != 0`, store.SourceGWallet|store.SourceTBCSMS|store.SourceBOGSMS)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 || len(created) != 1 || failures != 2 {
		t.Fatalf("handled %d, created %v, failures %d", n, created, failures)
	}
	tx := created[0]
	if tx.Status != store.StatusPending || tx.AmountMinor != -2390 || tx.Sources != store.SourceGWallet|store.SourceTBCSMS {
		t.Errorf("merged wallet + SMS = %+v", tx)
	}
	var cat string
	db.QueryRow(`SELECT c.name FROM categories c WHERE c.id = ?`, tx.CategoryID).Scan(&cat)
	if cat != "Food delivery" {
		t.Errorf("category = %q", cat)
	}
	var statuses string
	db.QueryRow(`SELECT group_concat(parse_status, ',') FROM (SELECT parse_status FROM raw_events WHERE source IN ('tbc_sms','bog_sms','gwallet') ORDER BY id)`).Scan(&statuses)
	if statuses != "parsed,parsed,failed,failed" {
		t.Errorf("raw statuses = %s", statuses)
	}
	// Nothing left to do; failures aren't retried until the parser version changes.
	if n, _ := p.ProcessPending(ctx); n != 0 {
		t.Errorf("second run handled %d", n)
	}
}

// More than a batch of messages waiting for a parser (BoG pushes) must not
// hold back the SMS that arrive after them.
func TestWaitingMessagesDontBlockOthers(t *testing.T) {
	ctx := context.Background()
	db, h, p := setup(t)
	prevTBC := parse.RegisterMessageParser("tbc_sms", fakeParser)
	prevPush := parse.RegisterMessageParser("bog_push", nil)
	t.Cleanup(func() {
		parse.RegisterMessageParser("tbc_sms", prevTBC)
		parse.RegisterMessageParser("bog_push", prevPush)
	})
	for i := 0; i < 250; i++ {
		if _, err := db.Exec(`INSERT INTO raw_events (client_event_id, received_at, source, sender_or_package, body)
			VALUES (?, '2026-10-13T10:00:00', 'bog_push', 'ge.bog.mobilebank', 'x')`, "push"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	post(h, "/ingest", token, `{"type":"sms","sender":"TBC","body":"23.90 GEL WOLT card 1234","received_at":"2026-10-13 20:11:00"}`)
	if n, err := p.ProcessPending(ctx); err != nil || n != 1 {
		t.Fatalf("handled %d, %v", n, err)
	}
	var status string
	db.QueryRow(`SELECT parse_status FROM raw_events WHERE source = 'tbc_sms'`).Scan(&status)
	if status != "parsed" {
		t.Errorf("SMS behind the waiting pushes = %s", status)
	}
	var waiting int
	db.QueryRow(`SELECT COUNT(*) FROM raw_events WHERE source = 'bog_push' AND parse_status = 'pending'`).Scan(&waiting)
	if waiting != 250 {
		t.Errorf("pushes still waiting = %d", waiting)
	}
}

func TestParseReceivedAt(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Time{
		"":                          now,
		"1791893723":                time.Unix(1791893723, 0),
		"1791893723000":             time.UnixMilli(1791893723000),
		"2026-10-13T14:32:00+04:00": time.Date(2026, 10, 13, 10, 32, 0, 0, time.UTC),
		"13/10/2026 14:32:05":       time.Date(2026, 10, 13, 14, 32, 5, 0, store.Tbilisi),
		"garbage":                   now,
	}
	for in, want := range cases {
		if got := ParseReceivedAt(in, now); !got.Equal(want) {
			t.Errorf("ParseReceivedAt(%q) = %v, want %v", in, got, want)
		}
	}
}
