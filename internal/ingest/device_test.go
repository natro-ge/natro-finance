package ingest

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/device"
	"tuxa.ge/finance/internal/parse"
)

type testPhone struct {
	id  int64
	key *ecdsa.PrivateKey
	n   int
}

func pairPhone(t *testing.T, h *Handler) *testPhone {
	t.Helper()
	ctx := context.Background()
	if h.Devices == nil {
		h.Devices = device.New(h.DB)
	}
	code, _, err := h.Devices.NewPairingCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	up, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	login, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	b64 := func(k *ecdsa.PrivateKey) string {
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		return base64.StdEncoding.EncodeToString(der)
	}
	d, err := h.Devices.Pair(ctx, code, "Test phone", b64(up), b64(login))
	if err != nil {
		t.Fatal(err)
	}
	return &testPhone{id: d.ID, key: up}
}

func (p *testPhone) post(h *Handler, path, body string) *httptest.ResponseRecorder {
	p.n++
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	nonce := "test-nonce-" + strconv.Itoa(p.n) + "-0123456789"
	sum := sha256.Sum256([]byte(device.Canonical("POST", path, ts, nonce, []byte(body))))
	sig, _ := ecdsa.SignASN1(rand.Reader, p.key, sum[:])
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set(device.HeaderDevice, strconv.FormatInt(p.id, 10))
	r.Header.Set(device.HeaderTimestamp, ts)
	r.Header.Set(device.HeaderNonce, nonce)
	r.Header.Set(device.HeaderSignature, base64.StdEncoding.EncodeToString(sig))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func batchResults(t *testing.T, rec *httptest.ResponseRecorder) []Result {
	t.Helper()
	var br struct{ Results []Result }
	if err := json.Unmarshal(rec.Body.Bytes(), &br); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return br.Results
}

func TestSignedUploads(t *testing.T) {
	db, h, _ := setup(t)
	h.Token = "" // MacroDroid's token off: phones still get in
	phone := pairPhone(t, h)
	body := `{"events":[{"client_event_id":"sms:1","type":"sms","sender":"TBC SMS","body":"12.50 GEL NIKORA card 5678","received_at":"2026-10-20T12:00:00+04:00"},
		{"client_event_id":"t1","type":"test"}]}`
	res := batchResults(t, phone.post(h, "/ingest/batch", body))
	if len(res) != 2 || res[0].Status != "stored" || res[1].Status != "test" {
		t.Fatalf("results = %+v", res)
	}
	var dev int64
	db.QueryRow(`SELECT device_id FROM raw_events WHERE client_event_id = 'sms:1'`).Scan(&dev)
	if dev != phone.id {
		t.Errorf("device_id = %d", dev)
	}
	var tests int
	db.QueryRow(`SELECT COUNT(*) FROM raw_events WHERE client_event_id = 't1'`).Scan(&tests)
	if tests != 0 {
		t.Error("a test capture was stored")
	}
	// The same events again (a retry after a lost answer).
	if res := batchResults(t, phone.post(h, "/ingest/batch", body)); res[0].Status != "duplicate" {
		t.Errorf("retry = %+v", res)
	}
	// Without the token, an unsigned POST is a 404.
	if rec := post(h, "/ingest/batch", "", body); rec.Code != 404 {
		t.Errorf("unsigned without token = %d", rec.Code)
	}
	// A removed phone is told so.
	h.Devices.Revoke(context.Background(), phone.id)
	rec := phone.post(h, "/ingest/batch", body)
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), `"revoked"`) {
		t.Errorf("revoked = %d %s", rec.Code, rec.Body.String())
	}
}

func TestAppAndMacroDroidSideBySide(t *testing.T) {
	ctx := context.Background()
	db, h, p := setup(t)
	prev := parse.RegisterMessageParser("tbc_sms", fakeParser)
	t.Cleanup(func() { parse.RegisterMessageParser("tbc_sms", prev) })
	phone := pairPhone(t, h)

	// Two identical bus fares a minute apart, sent by both capturers, plus
	// one payment only MacroDroid caught. Line breaks differ between them.
	md := func(at string) Result {
		var r Result
		json.Unmarshal(post(h, "/ingest", token, `{"type":"sms","sender":"TBC SMS","body":"1.00 GEL BUS card 1234","received_at":"`+at+`"}`).Body.Bytes(), &r)
		return r
	}
	app := func(id, at string) Result {
		res := batchResults(t, phone.post(h, "/ingest/batch", `{"events":[{"client_event_id":"`+id+`","type":"sms","sender":"TBC SMS","body":"1.00 GEL\nBUS card 1234","received_at":"`+at+`"}]}`))
		return res[0]
	}
	if r := md("2026-10-20 08:00:05"); r.Status != "stored" {
		t.Fatalf("MacroDroid 1 = %+v", r)
	}
	if r := app("a1", "2026-10-20T08:00:03+04:00"); r.Status != "copy" {
		t.Errorf("app copy of fare 1 = %+v", r)
	}
	if r := app("a2", "2026-10-20T08:01:10+04:00"); r.Status != "stored" {
		t.Errorf("app fare 2 (first to arrive) = %+v", r)
	}
	if r := md("2026-10-20 08:01:12"); r.Status != "copy" {
		t.Errorf("MacroDroid copy of fare 2 = %+v", r)
	}
	// A third fare only MacroDroid saw: not a copy of the two already paired.
	if r := md("2026-10-20 08:02:00"); r.Status != "stored" {
		t.Errorf("MacroDroid fare 3 = %+v", r)
	}
	if _, err := p.ProcessPending(ctx); err != nil {
		t.Fatal(err)
	}
	var txs int
	db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE amount_minor = -100`).Scan(&txs)
	if txs != 3 {
		t.Errorf("%d transactions for three fares", txs)
	}
	var both, mdOnly, appOnly int
	db.QueryRow(`SELECT COUNT(*) FILTER (WHERE EXISTS (SELECT 1 FROM raw_events d WHERE d.duplicate_of = r.id)),
			COUNT(*) FILTER (WHERE device_id IS NULL AND NOT EXISTS (SELECT 1 FROM raw_events d WHERE d.duplicate_of = r.id)),
			COUNT(*) FILTER (WHERE device_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM raw_events d WHERE d.duplicate_of = r.id))
		FROM raw_events r WHERE duplicate_of IS NULL AND source = 'tbc_sms'`).Scan(&both, &mdOnly, &appOnly)
	if both != 2 || mdOnly != 1 || appOnly != 0 {
		t.Errorf("both %d, MacroDroid only %d, app only %d", both, mdOnly, appOnly)
	}
}

func TestSameMessage(t *testing.T) {
	for _, c := range []struct {
		a, b  string
		notif bool
		want  bool
	}{
		{"Paid 5.00\nSPAR", "Paid 5.00 SPAR", false, true},
		{"Paid 5.00 SPAR", "Paid 5.10 SPAR", false, false},
		{"", "", false, false},
		{"Payment GEL 12.00 at NIKORA TBILISI…", "Payment GEL 12.00 at NIKORA TBILISI SAKARTVELO", true, true},
		{"Payment GEL 12.00 at NIKORA TBILISI…", "Payment GEL 12.00 at NIKORA TBILISI SAKARTVELO", false, false},
		{"short…", "short text that goes on", true, false},
	} {
		if got := sameMessage(c.a, c.b, c.notif); got != c.want {
			t.Errorf("sameMessage(%q, %q, %v) = %v", c.a, c.b, c.notif, got)
		}
	}
}
