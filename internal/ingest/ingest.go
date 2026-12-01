// Package ingest receives SMS and notifications from the phone (MacroDroid,
// later the Android app), logs them raw, and turns them into transactions
// (PLAN.md sections 4 and 10).
package ingest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"tuxa.ge/finance/internal/device"
	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

const (
	maxSingle  = 64 << 10
	maxBatch   = 1 << 20
	maxEvents  = 500
	ratePerMin = 120
)

// Payload is one captured message, as MacroDroid or the app sends it.
type Payload struct {
	ClientEventID string `json:"client_event_id"`
	Type          string `json:"type"` // "sms" or "notification"
	Sender        string `json:"sender"`
	Package       string `json:"package"`
	Title         string `json:"title"`
	Text          string `json:"text"`
	Body          string `json:"body"`
	ReceivedAt    string `json:"received_at"`
}

// Result is the per-event answer.
type Result struct {
	ClientEventID string `json:"client_event_id"`
	Status        string `json:"status"` // stored, duplicate, ignored, error
	ID            int64  `json:"id,omitempty"`
	Error         string `json:"error,omitempty"`
}

// Handler serves POST /ingest and POST /ingest/batch. Anything without the
// right token or a paired phone's signature (or not a POST) gets a plain
// 404, so the endpoint can't be discovered by probing.
type Handler struct {
	DB       *store.DB
	Token    string // shared secret in the X-Token header (MacroDroid); "" = off
	Devices  *device.Registry
	ClientIP func(*http.Request) string
	Now      func() time.Time
	// Notify is called after new events were stored (wakes the processor).
	Notify func()

	mu    sync.Mutex
	rates map[string][]time.Time
}

func (h *Handler) tokenOn() bool { return len(h.Token) >= 24 }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var deviceID int64
	if h.Devices != nil && device.Signed(r) {
		// The signature covers the body, so it's read before anything else.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBatch))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		d, err := h.Devices.Verify(r.Context(), r, body)
		switch {
		case errors.Is(err, device.ErrRevoked):
			device.WriteRevoked(w)
			return
		case err != nil:
			log.Printf("ingest: rejected a signed POST: %v", err)
			http.NotFound(w, r)
			return
		}
		deviceID = d.ID
		r.Body = io.NopCloser(bytes.NewReader(body))
	} else {
		if !h.tokenOn() {
			http.NotFound(w, r)
			return
		}
		// Spaces sneak in when the token is pasted into MacroDroid.
		got := strings.TrimSpace(r.Header.Get("X-Token"))
		if subtle.ConstantTimeCompare([]byte(got), []byte(h.Token)) != 1 {
			if got != "" {
				// A mistyped token in MacroDroid would otherwise fail silently.
				// Never log the value: a near miss would reveal most of the real one.
				log.Printf("ingest: rejected a POST with a wrong X-Token (%d characters, expected %d)", len(got), len(h.Token))
			}
			http.NotFound(w, r)
			return
		}
	}
	ip := r.RemoteAddr
	if h.ClientIP != nil {
		ip = h.ClientIP(r)
	}
	if !h.allow(ip) {
		http.Error(w, "slow down", http.StatusTooManyRequests)
		return
	}

	var payloads []Payload
	switch r.URL.Path {
	case "/ingest":
		var p Payload
		var err error
		if ct := r.Header.Get("Content-Type"); strings.HasPrefix(ct, "application/x-www-form-urlencoded") || strings.HasPrefix(ct, "multipart/form-data") {
			r.Body = http.MaxBytesReader(w, r.Body, maxSingle)
			if err := r.ParseForm(); err != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			p = Payload{ClientEventID: r.PostForm.Get("client_event_id"), Type: r.PostForm.Get("type"),
				Sender: r.PostForm.Get("sender"), Package: r.PostForm.Get("package"), Title: r.PostForm.Get("title"),
				Text: r.PostForm.Get("text"), Body: r.PostForm.Get("body"), ReceivedAt: r.PostForm.Get("received_at")}
		} else if p, err = decodePayload(w, r); err != nil {
			log.Printf("ingest: rejected a body: %v (Content-Type %q)", err, r.Header.Get("Content-Type"))
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		payloads = []Payload{p}
	case "/ingest/batch":
		var b struct {
			Events []Payload `json:"events"`
		}
		if err := decode(w, r, maxBatch, &b); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if len(b.Events) > maxEvents {
			http.Error(w, "too many events in one batch", http.StatusRequestEntityTooLarge)
			return
		}
		payloads = b.Events
	default:
		http.NotFound(w, r)
		return
	}

	results := make([]Result, len(payloads))
	stored := false
	for i, p := range payloads {
		res, err := h.store(r.Context(), p, deviceID)
		if err != nil {
			log.Printf("ingest: %v", err)
			res = Result{ClientEventID: p.ClientEventID, Status: "error", Error: "internal error"}
		}
		results[i] = res
		stored = stored || res.Status == "stored"
	}
	if stored && h.Notify != nil {
		h.Notify()
	}
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/ingest" {
		json.NewEncoder(w).Encode(results[0])
		return
	}
	json.NewEncoder(w).Encode(map[string]any{"results": results})
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		return errors.New("body too large or unreadable")
	}
	if err := json.Unmarshal(body, v); err != nil {
		// MacroDroid pastes message text into the JSON template unescaped, so
		// a multi-line SMS arrives with raw newlines inside strings.
		if err2 := json.Unmarshal(escapeControlChars(body), v); err2 != nil {
			return errors.New("body must be JSON")
		}
	}
	return nil
}

// decodePayload reads one event. Besides valid JSON it accepts what a
// MacroDroid template produces: message text pasted in unescaped, so raw
// newlines and double quotes (BoG's შპს "…" names) can sit inside strings.
func decodePayload(w http.ResponseWriter, r *http.Request) (Payload, error) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSingle))
	if err != nil {
		return Payload{}, errors.New("body too large or unreadable")
	}
	for _, b := range [][]byte{body, escapeControlChars(body)} {
		var p Payload
		if json.Unmarshal(b, &p) == nil {
			return p, nil
		}
	}
	if p, ok := flatPayload(body); ok {
		return p, nil
	}
	return Payload{}, errors.New("body must be JSON")
}

// payloadKeyRe finds `"key":"` for the fields a template can contain.
var payloadKeyRe = regexp.MustCompile(`"(client_event_id|type|sender|package|title|text|body|received_at)"\s*:\s*"`)

// valueEndRe is the end of a value followed by the next field: `", `.
var valueEndRe = regexp.MustCompile(`"\s*,\s*$`)

// flatPayload parses {"key":"value",…} whose values may hold unescaped
// quotes: a value runs to the quote that closes it right before the next
// known key, or before the closing brace. Values are taken as raw text.
func flatPayload(b []byte) (Payload, bool) {
	s := strings.TrimSpace(string(b))
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return Payload{}, false
	}
	s = strings.TrimSpace(s[1 : len(s)-1])
	type field struct {
		name       string
		start, end int // value bounds in s
	}
	var fields []field
	for _, m := range payloadKeyRe.FindAllStringSubmatchIndex(s, -1) {
		if len(fields) == 0 {
			if m[0] != 0 {
				return Payload{}, false
			}
		} else {
			last := &fields[len(fields)-1]
			sep := valueEndRe.FindStringIndex(s[last.start:m[0]])
			if sep == nil {
				continue // the key text is inside a value
			}
			last.end = last.start + sep[0]
		}
		fields = append(fields, field{name: s[m[2]:m[3]], start: m[1]})
	}
	if len(fields) == 0 {
		return Payload{}, false
	}
	last := &fields[len(fields)-1]
	tail := strings.TrimRight(s[last.start:], " \t\r\n")
	if !strings.HasSuffix(tail, `"`) {
		return Payload{}, false
	}
	last.end = last.start + len(tail) - 1

	var p Payload
	for _, f := range fields {
		v := s[f.start:f.end]
		switch f.name {
		case "client_event_id":
			p.ClientEventID = v
		case "type":
			p.Type = v
		case "sender":
			p.Sender = v
		case "package":
			p.Package = v
		case "title":
			p.Title = v
		case "text":
			p.Text = v
		case "body":
			p.Body = v
		case "received_at":
			p.ReceivedAt = v
		}
	}
	return p, true
}

// escapeControlChars escapes raw newlines/tabs/CRs and other control
// characters, which JSON forbids inside strings.
func escapeControlChars(b []byte) []byte {
	var out []byte
	for _, c := range b {
		switch {
		case c == '\n':
			out = append(out, '\\', 'n')
		case c == '\r':
			out = append(out, '\\', 'r')
		case c == '\t':
			out = append(out, '\\', 't')
		case c < 0x20:
			out = append(out, ' ')
		default:
			out = append(out, c)
		}
	}
	return out
}

func (h *Handler) allow(ip string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.rates == nil {
		h.rates = map[string][]time.Time{}
	}
	now := h.now()
	kept := h.rates[ip][:0]
	for _, t := range h.rates[ip] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= ratePerMin {
		h.rates[ip] = kept
		return false
	}
	h.rates[ip] = append(kept, now)
	return true
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// Well-known Android packages (BoG's is ge.bog.mobilebank).
const (
	pkgGoogleWallet = "com.google.android.apps.walletnfcrel"
	pkgTBC          = "com.icomvision.bsc.tbc"
)

// DetectSource decides which parser a message belongs to; "" means it isn't
// from a bank we follow.
func DetectSource(p Payload) string {
	switch strings.ToLower(strings.TrimSpace(p.Type)) {
	case "sms":
		s := textutil.Fold(p.Sender)
		switch {
		case strings.Contains(s, "TBC"):
			return "tbc_sms"
		case strings.Contains(s, "BOG") || strings.Contains(s, "BANK OF GEORGIA") || strings.Contains(s, "BANKOFGEORGIA") ||
			strings.TrimSpace(s) == "4444": // BoG's SMS short code
			return "bog_sms"
		}
	case "notification":
		pkg := strings.ToLower(strings.TrimSpace(p.Package))
		switch {
		case pkg == pkgGoogleWallet:
			return "gwallet"
		case strings.Contains(pkg, "bog") || strings.Contains(pkg, "bankofgeorgia"):
			return "bog_push"
		case pkg == pkgTBC || strings.Contains(pkg, "tbc"):
			return "tbc_push"
		}
	}
	return ""
}

// ParseReceivedAt accepts RFC 3339, "2006-01-02 15:04:05", "02/01/2006 15:04:05"
// and Unix seconds or milliseconds.
func ParseReceivedAt(s string, now time.Time) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return now
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e12 {
			return time.UnixMilli(n)
		}
		return time.Unix(n, 0)
	}
	for _, l := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04",
		"02/01/2006 15:04:05", "02/01/2006 15:04", "02.01.2006 15:04:05", "02.01.2006 15:04"} {
		if t, err := time.ParseInLocation(l, s, store.Tbilisi); err == nil {
			return t
		}
	}
	return now
}

func messageBody(p Payload) string {
	if strings.EqualFold(p.Type, "notification") {
		parts := []string{}
		for _, s := range []string{p.Title, p.Text, p.Body} {
			if s = strings.TrimSpace(s); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return strings.TrimSpace(firstNonEmpty(p.Body, p.Text))
}

// Store writes one message to raw_events (masked) and reports what happened.
// Messages from unknown senders and one-time codes are recorded without text.
func (h *Handler) Store(ctx context.Context, p Payload) (Result, error) {
	return h.store(ctx, p, 0)
}

// copyWindow is how far apart two capturers' copies of one message can be.
const copyWindow = 5 * time.Minute

// store records a message from a phone (deviceID) or the shared token (0).
func (h *Handler) store(ctx context.Context, p Payload, deviceID int64) (Result, error) {
	if strings.EqualFold(strings.TrimSpace(p.Type), "test") {
		// The app's test capture: it proves the phone gets through, nothing is stored.
		return Result{ClientEventID: p.ClientEventID, Status: "test"}, nil
	}
	now := h.now()
	at := ParseReceivedAt(p.ReceivedAt, now)
	source := DetectSource(p)
	body := messageBody(p)
	sender := firstNonEmpty(p.Sender, p.Package)

	status, errText := "pending", ""
	switch {
	case source == "":
		source, body, status, errText = "unknown", "", "ignored", "not a bank sender"
	case parse.IsOTPOrNoise(body):
		body, status = "[one-time code or notice removed]", "ignored"
	default:
		body = mask.Text(body)
	}
	cid := strings.TrimSpace(p.ClientEventID)
	if cid == "" {
		// MacroDroid retries the same POST: derive a stable id from the content.
		sum := sha256.Sum256([]byte(source + "|" + sender + "|" + messageBody(p) + "|" + at.UTC().Truncate(time.Minute).Format(time.RFC3339)))
		cid = "auto:" + hex.EncodeToString(sum[:12])
	}
	res := Result{ClientEventID: cid}
	var exists int
	if err := h.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM raw_events WHERE client_event_id = ?`, cid).Scan(&exists); err != nil {
		return res, err
	}
	if exists > 0 {
		res.Status = "duplicate" // a retry of something already received
		return res, nil
	}
	var copyOf int64
	if status == "pending" {
		var err error
		if copyOf, err = h.findCopy(ctx, source, body, at, deviceID); err != nil {
			return res, err
		}
		if copyOf != 0 {
			status, errText = "ignored", "a copy: another capturer sent it first"
		}
	}
	r, err := h.DB.ExecContext(ctx, `INSERT INTO raw_events (client_event_id, received_at, source, sender_or_package, body,
		parse_status, error, device_id, duplicate_of) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (client_event_id) DO NOTHING`,
		cid, store.FormatTime(at), source, mask.Text(sender), body, status, errText, nullID(deviceID), nullID(copyOf))
	if err != nil {
		return res, err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		res.Status = "duplicate"
		return res, nil
	}
	res.ID, _ = r.LastInsertId()
	switch {
	case copyOf != 0:
		res.Status = "copy"
	case status == "ignored":
		res.Status = "ignored"
	default:
		res.Status = "stored"
	}
	return res, nil
}

func nullID(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// findCopy looks for the same message from another capturer (MacroDroid and
// the app running side by side), so it isn't booked twice. Each message is
// matched to at most one copy per capturer: two identical payments a minute
// apart stay two payments.
func (h *Handler) findCopy(ctx context.Context, source, body string, at time.Time, deviceID int64) (int64, error) {
	rows, err := h.DB.QueryContext(ctx, `SELECT r.id, r.body FROM raw_events r
		WHERE r.source = ? AND r.received_at BETWEEN ? AND ?
		  AND r.duplicate_of IS NULL AND COALESCE(r.device_id, 0) != ?
		  AND NOT EXISTS (SELECT 1 FROM raw_events d WHERE d.duplicate_of = r.id AND COALESCE(d.device_id, 0) = ?)
		ORDER BY ABS(julianday(r.received_at) - julianday(?)), r.id`,
		source, store.FormatTime(at.Add(-copyWindow)), store.FormatTime(at.Add(copyWindow)), deviceID, deviceID, store.FormatTime(at))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	notification := source == "bog_push" || source == "gwallet"
	for rows.Next() {
		var id int64
		var other string
		if err := rows.Scan(&id, &other); err != nil {
			return 0, err
		}
		if sameMessage(body, other, notification) {
			return id, nil
		}
	}
	return 0, rows.Err()
}

// sameMessage compares two capturers' texts of a message. Line breaks and
// spacing may differ, and one may hold a notification's shortened text
// ("…") where the other has the expanded one.
func sameMessage(a, b string, notification bool) bool {
	a, b = squash(a), squash(b)
	if a == b {
		return a != ""
	}
	if !notification {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return len(a) >= 20 && strings.HasPrefix(b, a)
}

func squash(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimSuffix(s, "…")
	s = strings.TrimSuffix(s, "...")
	return strings.TrimSpace(s)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
