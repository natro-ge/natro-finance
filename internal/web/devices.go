package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"image/png"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"

	"tuxa.ge/finance/internal/auth"
	"tuxa.ge/finance/internal/device"
	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

// ---------- Devices page: pair the phone app (PLAN.md section 10.1) ----------

// AppScheme is the link scheme the Android app opens (pairing QR codes, and
// the dashboard's link to the app's own settings).
const AppScheme = "ge.tuxa.finance"

// AppUserAgent is in the user agent of the app's WebView.
const AppUserAgent = "FinanceApp/"

type devicesData struct {
	Devices []device.Device
	Pairing *pairingView
}

type pairingView struct {
	Code    string // grouped for typing
	Server  string
	QR      template.URL // data:image/png
	Expires string       // "14:32"
}

func (s *Server) devicesPage(w http.ResponseWriter, r *http.Request) {
	s.renderDevices(w, r, nil)
}

func (s *Server) renderDevices(w http.ResponseWriter, r *http.Request, p *pairingView) {
	ctx := r.Context()
	d := devicesData{Pairing: p}
	var err error
	if d.Devices, err = s.Devices.List(ctx); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "devices", page{Title: "Devices", Active: "devices", D: d})
}

func (s *Server) devicePair(w http.ResponseWriter, r *http.Request) {
	code, expires, err := s.Devices.NewPairingCode(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	base := s.baseURL(r)
	link := AppScheme + "://pair?" + url.Values{"server": {base}, "code": {code}}.Encode()
	img, err := qrPNG(link, 260)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.renderDevices(w, r, &pairingView{Code: device.FormatCode(code), Server: base, QR: template.URL(img),
		Expires: expires.In(store.Tbilisi).Format("15:04")})
}

func (s *Server) deviceRevoke(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := s.Devices.Revoke(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/devices", "Removed. That phone can't send messages or open the dashboard any more.")
}

// baseURL is the address the phone should use: -public-url when given, else
// the address this page was opened on.
func (s *Server) baseURL(r *http.Request) string {
	if s.PublicURL != "" {
		return strings.TrimSuffix(s.PublicURL, "/")
	}
	scheme := "http"
	if r.TLS != nil || s.TrustCloudflare {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func qrPNG(text string, size int) (string, error) {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return "", err
	}
	if code, err = barcode.Scale(code, size, size); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, code); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// ---------- The app's API: /api/app/… ----------
//
// Everything but pairing is signed with the phone's upload key (see package
// device). Like /ingest, a request that isn't gets a plain 404.

const appBodyLimit = 64 << 10

type appHandler func(w http.ResponseWriter, r *http.Request, d device.Device, body []byte)

func (s *Server) appSigned(next appHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Devices == nil {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, appBodyLimit))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		d, err := s.Devices.Verify(r.Context(), r, body)
		switch {
		case errors.Is(err, device.ErrRevoked):
			device.WriteRevoked(w)
			return
		case err != nil:
			log.Printf("app api: rejected %s: %v", r.URL.Path, err)
			http.NotFound(w, r)
			return
		}
		next(w, r, d, body)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func appError(w http.ResponseWriter, code int, kind, msg string) {
	writeJSON(w, code, map[string]string{"error": kind, "message": msg})
}

// appPair registers a phone with a code from the Devices page.
func (s *Server) appPair(w http.ResponseWriter, r *http.Request) {
	if s.Devices == nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Code      string `json:"code"`
		Name      string `json:"name"`
		UploadKey string `json:"upload_key"`
		LoginKey  string `json:"login_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, appBodyLimit)).Decode(&req); err != nil {
		appError(w, http.StatusBadRequest, "bad_request", "body must be JSON")
		return
	}
	d, err := s.Devices.Pair(r.Context(), req.Code, req.Name, req.UploadKey, req.LoginKey)
	switch {
	case errors.Is(err, device.ErrBadCode), errors.Is(err, device.ErrTooManyCodes):
		log.Printf("app api: pairing refused from %s: %v", s.ClientIP(r), err)
		appError(w, http.StatusForbidden, "bad_code", err.Error())
		return
	case errors.Is(err, device.ErrBadKey):
		appError(w, http.StatusBadRequest, "bad_key", err.Error())
		return
	case err != nil:
		s.fail(w, err)
		return
	}
	log.Printf("paired a phone: device %d (%s)", d.ID, d.Name)
	writeJSON(w, http.StatusOK, map[string]any{"device_id": d.ID, "name": d.Name})
}

// appChallenge hands out a one-time text for the login key to sign.
func (s *Server) appChallenge(w http.ResponseWriter, r *http.Request, d device.Device, _ []byte) {
	writeJSON(w, http.StatusOK, map[string]any{"challenge": s.Devices.NewChallenge(d.ID),
		"expires_in": int(device.ChallengeTTL.Seconds())})
}

// appLogin turns a fingerprint-signed challenge into a dashboard session for
// the app's WebView.
func (s *Server) appLogin(w http.ResponseWriter, r *http.Request, d device.Device, body []byte) {
	var req struct {
		Challenge string `json:"challenge"`
		Signature string `json:"signature"`
		// "token": the session token itself, for the native screens'
		// /api/v1 (api.go). Otherwise a ticket for the WebView.
		Session string `json:"session"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		appError(w, http.StatusBadRequest, "bad_request", "body must be JSON")
		return
	}
	if err := s.Devices.CheckLogin(d, req.Challenge, req.Signature); err != nil {
		log.Printf("app api: login refused for device %d: %v", d.ID, err)
		appError(w, http.StatusForbidden, "bad_login", err.Error())
		return
	}
	token, err := s.Auth.AppSession(r.Context(), d.ID, s.ClientIP(r), "Finance app · "+d.Name)
	if err != nil {
		s.fail(w, err)
		return
	}
	if req.Session == "token" {
		writeJSON(w, http.StatusOK, map[string]any{"token": token, "expires_in": int(auth.AppSessionTTL.Seconds())})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ticket": s.putTicket(token), "expires_in": int(ticketTTL.Seconds())})
}

// ticketTTL is how long the WebView has to trade a login ticket for its cookie.
const ticketTTL = time.Minute

type ticket struct {
	token   string
	expires time.Time
}

// putTicket keeps a new session behind a one-time ticket. The WebView posts
// it to /api/app/session, and the server sets the cookie itself, exactly as
// for a browser login.
func (s *Server) putTicket(token string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.tickets == nil {
		s.tickets = map[string]ticket{}
	}
	for k, t := range s.tickets {
		if now.After(t.expires) {
			delete(s.tickets, k)
		}
	}
	k := newToken()
	s.tickets[k] = ticket{token: token, expires: now.Add(ticketTTL)}
	return k
}

// appSession is the WebView's first page after a fingerprint login: the
// ticket becomes the session cookie, then the dashboard opens.
func (s *Server) appSession(w http.ResponseWriter, r *http.Request) {
	// WebView.postUrl may not label its body as a form, so it's read as one regardless.
	body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	vals, _ := url.ParseQuery(string(body))
	k := vals.Get("ticket")
	s.mu.Lock()
	t, ok := s.tickets[k]
	delete(s.tickets, k)
	s.mu.Unlock()
	if !ok || time.Now().After(t.expires) {
		log.Printf("app api: no valid login ticket from %s (%d bytes, Content-Type %q)", s.ClientIP(r), len(body), r.Header.Get("Content-Type"))
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	setSessionCookie(w, t.token, int(auth.AppSessionTTL.Seconds()))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// appSummary is the widget's and quick-add's data: this month's spending,
// budgets, capture times, and the categories a cash expense can go to.
func (s *Server) appSummary(w http.ResponseWriter, r *http.Request, d device.Device, _ []byte) {
	ctx := r.Context()
	sum, err := s.summary(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	type category struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	list := []category{}
	for _, c := range cats {
		if c.Kind == "expense" {
			list = append(list, category{c.ID, c.Name, categoryColor(c.Icon)})
		}
	}
	sum["categories"] = list
	sum["currencies"] = nwCurrencies
	sum["device"] = d.Name
	writeJSON(w, http.StatusOK, sum)
}

// appCash logs a cash expense from the quick-add tile. The app's event id
// makes a retry after a lost answer harmless.
func (s *Server) appCash(w http.ResponseWriter, r *http.Request, d device.Device, body []byte) {
	ctx := r.Context()
	var req struct {
		ClientEventID string `json:"client_event_id"`
		AmountMinor   int64  `json:"amount_minor"`
		Currency      string `json:"currency"`
		CategoryID    int64  `json:"category_id"`
		Note          string `json:"note"`
		At            int64  `json:"at"` // Unix milliseconds; 0 = now
	}
	if err := json.Unmarshal(body, &req); err != nil {
		appError(w, http.StatusBadRequest, "bad_request", "body must be JSON")
		return
	}
	cid := strings.TrimSpace(req.ClientEventID)
	if cid == "" || len(cid) > 100 {
		appError(w, http.StatusBadRequest, "bad_request", "client_event_id is missing")
		return
	}
	ccy := strings.ToUpper(req.Currency)
	if !contains(nwCurrencies, ccy) {
		ccy = "GEL"
	}
	var txID int64
	err := s.DB.QueryRowContext(ctx, `SELECT COALESCE(transaction_id, 0) FROM raw_events WHERE client_event_id = ?`, cid).Scan(&txID)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"status": "duplicate", "transaction_id": txID})
		return
	}
	at := s.Now()
	if req.At > 0 {
		if t := time.UnixMilli(req.At); at.Sub(t) < 30*24*time.Hour && t.Sub(at) < time.Hour {
			at = t // logged offline and sent later
		}
	}
	txID, cat, err := ledger.AddCashExpense(ctx, s.DB, ccy, req.AmountMinor, req.Note, req.CategoryID, at)
	if err != nil {
		appError(w, http.StatusBadRequest, "not_saved", err.Error())
		return
	}
	text := "cash " + money.FormatCurrency(req.AmountMinor, ccy)
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO raw_events (client_event_id, received_at, source, sender_or_package, body,
		parse_status, transaction_id, device_id) VALUES (?, ?, 'manual', 'app', ?, 'parsed', ?, ?)`,
		cid, store.FormatTime(at), text, txID, d.ID); err != nil {
		log.Printf("app api: cash %d saved, but not its event id: %v", txID, err)
	}
	msg := "Logged " + money.FormatCurrency(req.AmountMinor, ccy) + " cash"
	if cat != "" {
		msg += " (" + cat + ")"
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "stored", "transaction_id": txID, "message": msg + "."})
}

// summary is this month's spending, budgets and capture times (the widget's
// data; /api/summary serves it to a logged-in browser).
func (s *Server) summary(ctx context.Context) (map[string]any, error) {
	now := s.Now().In(store.Tbilisi)
	start := store.MonthStart(now)
	tot, err := store.PeriodTotals(ctx, s.DB, start, start.AddDate(0, 1, 0))
	if err != nil {
		return nil, err
	}
	sources, err := store.CaptureHealth(ctx, s.DB, now)
	if err != nil {
		return nil, err
	}
	bm, err := store.Budgets(ctx, s.DB, now)
	if err != nil {
		return nil, err
	}
	type budget struct {
		Category string `json:"category"`
		Limit    int64  `json:"limit_minor"`
		Spent    int64  `json:"spent_minor"`
	}
	budgets := []budget{}
	for _, l := range bm.Budgeted() {
		budgets = append(budgets, budget{l.Name, l.Limit, l.Spent})
	}
	last := map[string]string{}
	for _, src := range sources {
		if src.Last != "" && src.Source != "unknown" {
			if t, err := store.ParseTime(src.Last); err == nil {
				last[src.Source] = t.Format(time.RFC3339)
			}
		}
	}
	return map[string]any{
		"month":        start.Format("2006-01"),
		"currency":     "GEL",
		"spent_minor":  tot.Spending,
		"income_minor": tot.Income,
		"transactions": tot.Count,
		"unconverted":  tot.Unconverted,
		"budgets":      budgets,
		"days_left":    bm.DaysLeft,
		"last_capture": last,
		"generated_at": now.Format(time.RFC3339),
	}, nil
}
