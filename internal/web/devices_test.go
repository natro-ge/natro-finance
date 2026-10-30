package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/device"
	"tuxa.ge/finance/internal/store"
)

func TestAppAPI(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv, err := New(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := srv.Handler([]string{"localhost", "example.com"})

	do := func(r *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	upload, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	login, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	b64key := func(k *ecdsa.PrivateKey) string {
		der, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
		return base64.StdEncoding.EncodeToString(der)
	}
	sign := func(k *ecdsa.PrivateKey, text string) string {
		sum := sha256.Sum256([]byte(text))
		sig, _ := ecdsa.SignASN1(rand.Reader, k, sum[:])
		return base64.StdEncoding.EncodeToString(sig)
	}

	// Pairing with a code from the Devices page.
	pairBody := func(code string) string {
		b, _ := json.Marshal(map[string]string{"code": code, "name": "Test phone", "upload_key": b64key(upload), "login_key": b64key(login)})
		return string(b)
	}
	if rec := do(httptest.NewRequest("POST", "/api/app/pair", strings.NewReader(pairBody("WRONGWRONG")))); rec.Code != http.StatusForbidden {
		t.Errorf("wrong code = %d %s", rec.Code, rec.Body.String())
	}
	code, _, err := srv.Devices.NewPairingCode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rec := do(httptest.NewRequest("POST", "/api/app/pair", strings.NewReader(pairBody(code))))
	var paired struct {
		DeviceID int64 `json:"device_id"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &paired); rec.Code != 200 || paired.DeviceID == 0 {
		t.Fatalf("pair = %d %s", rec.Code, rec.Body.String())
	}

	n := 0
	signed := func(path, body string) *httptest.ResponseRecorder {
		n++
		ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
		nonce := "web-test-nonce-" + strconv.Itoa(n)
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set(device.HeaderDevice, strconv.FormatInt(paired.DeviceID, 10))
		r.Header.Set(device.HeaderTimestamp, ts)
		r.Header.Set(device.HeaderNonce, nonce)
		r.Header.Set(device.HeaderSignature, sign(upload, device.Canonical("POST", path, ts, nonce, []byte(body))))
		return do(r)
	}

	// Not signed, or not a POST: nothing there.
	if rec := do(httptest.NewRequest("POST", "/api/app/summary", strings.NewReader("{}"))); rec.Code != 404 {
		t.Errorf("unsigned summary = %d", rec.Code)
	}
	if rec := do(httptest.NewRequest("GET", "/api/app/summary", nil)); rec.Code != 404 {
		t.Errorf("GET summary = %d", rec.Code)
	}

	// Fingerprint login: challenge, signed by the login key, gives a session.
	var ch struct{ Challenge string }
	json.Unmarshal(signed("/api/app/challenge", "{}").Body.Bytes(), &ch)
	if ch.Challenge == "" {
		t.Fatal("no challenge")
	}
	bad, _ := json.Marshal(map[string]string{"challenge": ch.Challenge, "signature": sign(upload, device.LoginText(paired.DeviceID, ch.Challenge))})
	if rec := signed("/api/app/login", string(bad)); rec.Code != http.StatusForbidden {
		t.Errorf("login signed by the upload key = %d", rec.Code)
	}
	json.Unmarshal(signed("/api/app/challenge", "{}").Body.Bytes(), &ch)
	good, _ := json.Marshal(map[string]string{"challenge": ch.Challenge, "signature": sign(login, device.LoginText(paired.DeviceID, ch.Challenge))})
	rec = signed("/api/app/login", string(good))
	var issued struct{ Ticket string }
	if json.Unmarshal(rec.Body.Bytes(), &issued); rec.Code != 200 || issued.Ticket == "" {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	// The WebView trades the ticket for the cookie; a ticket works once.
	session := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/app/session", strings.NewReader("ticket="+issued.Ticket))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return do(r)
	}
	rec = session()
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" || cookie == nil || cookie.MaxAge != 12*3600 || !cookie.HttpOnly {
		t.Fatalf("session = %d %q %+v", rec.Code, rec.Header().Get("Location"), cookie)
	}
	if rec := session(); rec.Header().Get("Location") != "/login" {
		t.Errorf("ticket used twice: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	page := httptest.NewRequest("GET", "/devices", nil)
	page.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	page.Header.Set("User-Agent", "Mozilla/5.0 (Linux; Android 16) "+AppUserAgent+"1.0")
	rec = do(page)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Test phone") || !strings.Contains(rec.Body.String(), AppScheme+"://settings") {
		t.Errorf("dashboard with the app's session = %d", rec.Code)
	}

	// The native screens ask for the token itself and use it on /api/v1.
	json.Unmarshal(signed("/api/app/challenge", "{}").Body.Bytes(), &ch)
	tokenLogin, _ := json.Marshal(map[string]string{"challenge": ch.Challenge, "signature": sign(login, device.LoginText(paired.DeviceID, ch.Challenge)), "session": "token"})
	var appToken struct {
		Token     string
		ExpiresIn int `json:"expires_in"`
	}
	if rec := signed("/api/app/login", string(tokenLogin)); json.Unmarshal(rec.Body.Bytes(), &appToken) != nil || appToken.Token == "" || appToken.ExpiresIn != 12*3600 {
		t.Fatalf("token login = %d %s", rec.Code, rec.Body.String())
	}
	api := func() int {
		r := httptest.NewRequest("GET", "/api/v1/meta", nil)
		r.Header.Set("Authorization", "Bearer "+appToken.Token)
		return do(r).Code
	}
	if code := api(); code != 200 {
		t.Errorf("api with the app's token = %d", code)
	}

	// Widget data.
	rec = signed("/api/app/summary", "{}")
	var sum struct {
		Categories []struct{ ID int64 }
		Device     string
	}
	if json.Unmarshal(rec.Body.Bytes(), &sum); rec.Code != 200 || len(sum.Categories) == 0 || sum.Device != "Test phone" {
		t.Errorf("summary = %d %s", rec.Code, rec.Body.String())
	}

	// Cash from the quick-add tile; the retry after a lost answer is harmless.
	cash := `{"client_event_id":"cash:1","amount_minor":1500,"currency":"GEL","note":"taxi"}`
	var cr struct {
		Status        string
		TransactionID int64 `json:"transaction_id"`
	}
	if json.Unmarshal(signed("/api/app/cash", cash).Body.Bytes(), &cr); cr.Status != "stored" || cr.TransactionID == 0 {
		t.Fatalf("cash = %+v", cr)
	}
	first := cr.TransactionID
	if json.Unmarshal(signed("/api/app/cash", cash).Body.Bytes(), &cr); cr.Status != "duplicate" || cr.TransactionID != first {
		t.Errorf("cash retry = %+v", cr)
	}
	var count int
	db.QueryRow(`SELECT COUNT(*) FROM transactions WHERE amount_minor = -1500`).Scan(&count)
	if count != 1 {
		t.Errorf("%d cash transactions", count)
	}

	// Removed on the Devices page: the app is told, and its open dashboard
	// session ends at once.
	srv.Devices.Revoke(ctx, paired.DeviceID)
	if rec := signed("/api/app/summary", "{}"); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "revoked") {
		t.Errorf("revoked = %d %s", rec.Code, rec.Body.String())
	}
	// (No password was set up here, so a visitor without a session goes to /setup.)
	page = httptest.NewRequest("GET", "/devices", nil)
	page.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	if rec := do(page); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
		t.Errorf("dashboard after the phone was removed = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if code := api(); code != http.StatusUnauthorized {
		t.Errorf("api after the phone was removed = %d", code)
	}
}
