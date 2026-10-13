package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"tuxa.ge/finance/internal/store"
)

func TestAuthFlow(t *testing.T) {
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
	clock := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	srv.Auth.Now = func() time.Time { return clock }
	h := srv.Handler([]string{"localhost", "example.com"})

	req := func(method, target, body string, cookie *http.Cookie, hx bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if hx {
			r.Header.Set("HX-Request", "true")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}

	// Not set up yet: pages go to /setup, unknown paths are 404.
	if rec := req("GET", "/", "", nil, false); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
		t.Fatalf("GET / before setup = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := req("GET", "/wp-admin", "", nil, false); rec.Code != http.StatusNotFound {
		t.Errorf("unknown path = %d", rec.Code)
	}
	if rec := req("GET", "/setup", "", nil, false); !strings.Contains(rec.Body.String(), "setup link printed") {
		t.Errorf("setup without token should ask for the link")
	}
	token := srv.Auth.SetupToken()
	rec := req("GET", "/setup?token="+token, "", nil, false)
	if !strings.Contains(rec.Body.String(), "data:image/png;base64,") {
		t.Fatalf("setup page has no QR: %s", rec.Body.String())
	}
	body := rec.Body.String()
	i := strings.Index(body, `class="secret">`)
	secret := body[i+len(`class="secret">`):]
	secret = secret[:strings.Index(secret, "<")]

	code := func() string {
		c, err := totp.GenerateCodeCustom(secret, clock, totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	form := url.Values{"token": {token}, "password": {"correct horse battery"}, "password2": {"correct horse battery"}, "code": {code()}}
	rec = req("POST", "/setup", form.Encode(), nil, false)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "recovery codes") {
		t.Fatalf("setup = %d %s", rec.Code, rec.Body.String())
	}

	// Set up: pages go to the login, keeping where you were going.
	if rec := req("GET", "/trends?months=6", "", nil, false); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/login?next=%2Ftrends%3Fmonths%3D6" {
		t.Fatalf("GET /trends logged out = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := req("GET", "/transactions/1/edit", "", nil, true); rec.Code != http.StatusUnauthorized || rec.Header().Get("HX-Redirect") == "" {
		t.Errorf("htmx logged out = %d %q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	if rec := req("POST", "/recategorize", "", nil, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST logged out = %d", rec.Code)
	}

	clock = clock.Add(time.Minute)
	bad := url.Values{"password": {"wrong password"}, "code": {code()}, "next": {"/trends"}}
	if rec := req("POST", "/login", bad.Encode(), nil, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad login = %d", rec.Code)
	}
	good := url.Values{"password": {"correct horse battery"}, "code": {code()}, "next": {"https://evil.example/"}}
	rec = req("POST", "/login", good.Encode(), nil, false)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("login = %d %q (an external next must become /)", rec.Code, rec.Header().Get("Location"))
	}
	var session *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			session = c
		}
	}
	if session == nil || !session.HttpOnly || !session.Secure || session.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie = %+v", session)
	}
	if rec := req("GET", "/", "", session, false); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Log out") {
		t.Fatalf("GET / logged in = %d", rec.Code)
	}
	if rec := req("GET", "/settings", "", session, false); !strings.Contains(rec.Body.String(), "10 of 10 recovery codes left") {
		t.Errorf("settings security section missing")
	}

	req("POST", "/logout", "", session, false)
	if rec := req("GET", "/", "", session, false); rec.Code != http.StatusSeeOther {
		t.Errorf("after logout = %d", rec.Code)
	}
}
