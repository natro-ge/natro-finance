// Package web serves the dashboard: server-rendered html/template pages with
// htmx for inline edits and Chart.js for trends, all embedded in the binary.
package web

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"tuxa.ge/finance/internal/auth"
	"tuxa.ge/finance/internal/device"
	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Server is the dashboard HTTP handler.
type Server struct {
	DB  *store.DB
	FX  *fx.Client
	Now func() time.Time

	// Auth guards every page. NoAuth (local development on loopback only)
	// skips it. TrustCloudflare takes the client IP from CF-Connecting-IP,
	// which is only safe when Cloudflare alone can reach the app (a Cloudflare
	// Tunnel to a loopback address, or a Cloudflare-only firewall).
	Auth            *auth.Manager
	NoAuth          bool
	TrustCloudflare bool
	// Ingest, when set, serves the phone-capture endpoints. IngestTokenOn says
	// whether MacroDroid's shared token is accepted there.
	Ingest        http.Handler
	IngestTokenOn bool
	// Devices pairs and checks the own Android app.
	Devices *device.Registry
	// AppDir holds the app's published release (appupdate.go); "" = none.
	AppDir string
	// PublicURL is the dashboard's address as phones reach it ("" = the
	// address a page was opened on).
	PublicURL string
	// BotOn is shown on the Health page; OnRetry wakes the message processor.
	BotOn   bool
	OnRetry func()
	// LastBackup reports when the nightly backup last succeeded (Health page).
	LastBackup func() (time.Time, bool)

	pages map[string]*template.Template

	mu       sync.Mutex
	apkSum   string // the published APK's SHA-256, for the file seen at apkTime/apkSize
	apkTime  time.Time
	apkSize  int64
	previews map[string]*pendingImport
}

type pendingImport struct {
	st      *parse.Statement
	created time.Time
}

// New parses templates and returns a ready server.
func New(db *store.DB, fxc *fx.Client) (*Server, error) {
	s := &Server{DB: db, FX: fxc, Now: time.Now, Auth: auth.New(db), Devices: device.New(db), previews: map[string]*pendingImport{}}
	if err := s.parseTemplates(); err != nil {
		return nil, err
	}
	return s, nil
}

var funcs = template.FuncMap{
	"money":   money.FormatCurrency,
	"decimal": money.Decimal,
	"budgetClass": func(pct int64) string {
		switch {
		case pct >= 100:
			return "over"
		case pct >= 80:
			return "warn"
		}
		return ""
	},
	"mul64":     func(a, b int64) int64 { return a * b },
	"icon":      uiIcon,
	"catIcon":   categoryBadge,
	"iconAttrs": iconAttrs,
	"catColor":  categoryColor,
	"asset":     assetURL,
	"sprite":    func() string { buildSprite(); return spriteURL },
	// pctChange is the relative change from before to now ("+12%"), or "" without a base.
	"pctChange": func(now, before int64) string {
		if before <= 0 {
			return ""
		}
		p := (now - before) * 100 / before
		if p > 0 {
			return fmt.Sprintf("+%d%%", p)
		}
		return fmt.Sprintf("%d%%", p)
	},
	"inDays": func(d int) string {
		switch {
		case d == 0:
			return "today"
		case d == 1:
			return "tomorrow"
		case d > 1:
			return "in " + textutil.Plural(d, "day")
		case d == -1:
			return "due yesterday"
		}
		return "due " + textutil.Plural(-d, "day") + " ago"
	},
	"perDay": func(left int64, days int) int64 {
		if days <= 0 || left <= 0 {
			return 0
		}
		return left / int64(days)
	},
	"gel": func(minor int64) string { return money.FormatCurrency(minor, "GEL") },
	"gelSigned": func(minor int64) string {
		return money.FormatSigned(minor) + " ₾"
	},
	"amountClass": func(minor int64) string {
		if minor > 0 {
			return "pos"
		}
		return "neg"
	},
	"date":     fmtDate,
	"dayLabel": dayLabel,
	"dateLong": fmtDateLong,
	"clock":    fmtClock,
	"sources":  store.SourceLabel,
	"typeLabel": func(t string) string {
		return typeLabels[t]
	},
	"pct": func(part, whole int64) int64 {
		if whole <= 0 {
			return 0
		}
		return part * 100 / whole
	},
	"widthPct": func(part, max int64) string { // bar width, at least a sliver
		if max <= 0 || part <= 0 {
			return "0%"
		}
		p := float64(part) * 100 / float64(max)
		if p < 1 {
			p = 1
		}
		return fmt.Sprintf("%.1f%%", p)
	},
	"nullInt": func(v sql.NullInt64) int64 { return v.Int64 },
	"nullStr": func(v sql.NullString) string { return v.String },
	"add":     func(a, b int) int { return a + b },
	"sub":     func(a, b int) int { return a - b },
	"neg":     func(a int64) int64 { return -a },
	"sub64":   func(a, b int64) int64 { return a - b },
	"abs64": func(a int64) int64 {
		if a < 0 {
			return -a
		}
		return a
	},
	"eq64": func(a, b int64) bool { return a == b },
	// catOf makes a category name and icon into what "catname" draws.
	"catOf":  func(name, icon string) struct{ Name, Icon string } { return struct{ Name, Icon string }{name, icon} },
	"itoa":   store.Itoa,
	"join":   strings.Join,
	"plural": textutil.Plural,
	"monthLabel": func(ym string) string {
		t, err := time.Parse("2006-01", ym)
		if err != nil {
			return ym
		}
		return t.Format("Jan 2006")
	},
}

var typeLabels = map[string]string{
	store.TypePurchase: "Purchase", store.TypeATM: "ATM", store.TypeTransferIn: "Transfer in",
	store.TypeTransferOut: "Transfer out", store.TypeFX: "Exchange", store.TypeFee: "Fee",
	store.TypeInterest: "Interest", store.TypeRefund: "Refund", store.TypeSalary: "Salary", store.TypeOther: "Other",
}

func fmtDate(s string) string {
	t, err := store.ParseTime(s)
	if err != nil {
		return s
	}
	return t.Format("02 Jan")
}

// dayLabel heads a day's transactions: "Today", "Yesterday", "Monday, 12 October".
func dayLabel(s string) string {
	t, err := store.ParseTime(s)
	if err != nil {
		return s
	}
	now := time.Now().In(store.Tbilisi)
	t = t.In(store.Tbilisi)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, store.Tbilisi)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
	switch {
	case day.Equal(today):
		return "Today"
	case day.Equal(today.AddDate(0, 0, -1)):
		return "Yesterday"
	case t.Year() == now.Year():
		return t.Format("Monday, 2 January")
	}
	return t.Format("Monday, 2 January 2006")
}

func fmtDateLong(s string) string {
	t, err := store.ParseTime(s)
	if err != nil {
		return s
	}
	return t.Format("02 Jan 2006")
}

// fmtClock shows the time of day, or nothing when the source had only a date.
func fmtClock(s string) string {
	t, err := store.ParseTime(s)
	if err != nil || (t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0) {
		return ""
	}
	return t.Format("15:04")
}

func (s *Server) parseTemplates() error {
	base, err := template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/partials.html")
	if err != nil {
		return err
	}
	s.pages = map[string]*template.Template{}
	entries, err := fs.ReadDir(templateFS, "templates")
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if name == "layout.html" || name == "partials.html" {
			continue
		}
		t, err := base.Clone()
		if err != nil {
			return err
		}
		if _, err := t.ParseFS(templateFS, "templates/"+name); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		s.pages[strings.TrimSuffix(name, ".html")] = t
	}
	s.pages["partials"] = base
	return nil
}

// page is what every full page template receives.
type page struct {
	Title      string
	Active     string
	Flash      string
	Bare       bool // login/setup: no navigation
	ShowLogout bool
	D          any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, p page) {
	if a := apiOf(w); a != nil {
		a.page(name, p.D)
		return
	}
	t, ok := s.pages[name]
	if !ok {
		http.Error(w, "no template "+name, http.StatusInternalServerError)
		return
	}
	if p.Flash == "" {
		p.Flash = r.URL.Query().Get("flash")
	}
	p.ShowLogout = !p.Bare && !s.NoAuth
	var buf bytes.Buffer
	if err := t.ExecuteTemplate(&buf, "layout", p); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

// renderPartial renders a named template from partials.html (htmx swaps).
func (s *Server) renderPartial(w http.ResponseWriter, name string, data any) {
	if a := apiOf(w); a != nil {
		a.partial(name, data)
		return
	}
	var buf bytes.Buffer
	if err := s.pages["partials"].ExecuteTemplate(&buf, name, data); err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	buf.WriteTo(w)
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	log.Printf("web: %v", err)
	http.Error(w, "Something went wrong: "+err.Error(), http.StatusInternalServerError)
}

// Handler returns the full HTTP handler with security middleware.
func (s *Server) Handler(allowedHosts []string) http.Handler {
	// Public: login, first-run setup, static files, the PWA files and /ingest.
	root := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	root.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	root.HandleFunc("GET /static/icons.svg", s.iconSprite)
	root.HandleFunc("GET /static/icon-192.png", s.iconPNG(192))
	root.HandleFunc("GET /static/icon-512.png", s.iconPNG(512))
	root.HandleFunc("GET /manifest.webmanifest", s.manifest)
	root.HandleFunc("GET /sw.js", s.serviceWorker)
	root.HandleFunc("GET /login", s.loginPage)
	root.HandleFunc("POST /login", s.loginPost)
	root.HandleFunc("GET /setup", s.setupPage)
	root.HandleFunc("POST /setup", s.setupPost)
	root.HandleFunc("POST /api/app/pair", s.appPair)
	root.HandleFunc("POST /api/app/challenge", s.appSigned(s.appChallenge))
	root.HandleFunc("POST /api/app/login", s.appSigned(s.appLogin))
	root.HandleFunc("POST /api/app/summary", s.appSigned(s.appSummary))
	root.HandleFunc("POST /api/app/cash", s.appSigned(s.appCash))
	root.HandleFunc("POST /api/app/update", s.appSigned(s.appUpdate))
	root.HandleFunc("POST /api/app/update/apk", s.appSigned(s.appUpdateAPK))
	root.Handle("/api/v1/", s.apiV1())
	if s.Ingest != nil {
		root.Handle("/ingest", s.Ingest)
		root.Handle("/ingest/", s.Ingest)
	}

	// Everything else needs a session.
	mux := http.NewServeMux()
	root.Handle("/", s.requireAuth(mux))
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("POST /settings/recovery", s.recoveryRegenerate)
	mux.HandleFunc("POST /settings/logout-all", s.logoutAll)
	mux.HandleFunc("GET /{$}", s.overview)
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("POST /health/retry", s.healthRetry)
	mux.HandleFunc("GET /api/summary", s.apiSummary)
	mux.HandleFunc("GET /devices", s.devicesPage)
	mux.HandleFunc("POST /devices/pair", s.devicePair)
	mux.HandleFunc("POST /devices/{id}/revoke", s.deviceRevoke)
	mux.HandleFunc("GET /transactions", s.transactions)
	mux.HandleFunc("GET /transactions/{id}/row", s.txRow)
	mux.HandleFunc("GET /transactions/{id}/edit", s.txEdit)
	mux.HandleFunc("POST /transactions/{id}", s.txSave)
	mux.HandleFunc("POST /transactions/bulk", s.txBulk)
	mux.HandleFunc("POST /transactions/bulk-tag", s.txBulkTag)
	mux.HandleFunc("POST /transactions/{id}/splits", s.splitAdd)
	mux.HandleFunc("POST /transactions/{id}/splits/{sid}/remove", s.splitRemove)
	mux.HandleFunc("GET /tags", s.tagsPage)
	mux.HandleFunc("GET /tags/{id}", s.tagPage)
	mux.HandleFunc("POST /tags/{id}", s.tagRename)
	mux.HandleFunc("POST /tags/{id}/delete", s.tagDelete)
	mux.HandleFunc("POST /transactions/{id}/shares", s.shareAdd)
	mux.HandleFunc("POST /transactions/{id}/shares/{sid}/remove", s.shareRemoveInEdit)
	mux.HandleFunc("GET /reports", s.reportsIndex)
	mux.HandleFunc("GET /reports/{month}", s.report)
	mux.HandleFunc("GET /goals", s.goalsPage)
	mux.HandleFunc("POST /goals", s.goalSave)
	mux.HandleFunc("POST /goals/{id}", s.goalSave)
	mux.HandleFunc("POST /goals/{id}/archive", s.goalAction("archive"))
	mux.HandleFunc("POST /goals/{id}/restore", s.goalAction("restore"))
	mux.HandleFunc("POST /goals/{id}/delete", s.goalAction("delete"))
	mux.HandleFunc("GET /owed", s.owedPage)
	mux.HandleFunc("POST /owed/settle", s.owedSettle)
	mux.HandleFunc("POST /owed/cash", s.owedCash)
	mux.HandleFunc("POST /shares/{id}/forgive", s.shareAction("forgive"))
	mux.HandleFunc("POST /shares/{id}/reopen", s.shareAction("reopen"))
	mux.HandleFunc("POST /shares/{id}/remove", s.shareAction("remove"))
	mux.HandleFunc("GET /trends", s.trends)
	mux.HandleFunc("GET /detail", s.detail)
	mux.HandleFunc("GET /merchants/{id}", s.merchantPage)
	mux.HandleFunc("POST /accounts/{id}/color", s.accountColor)
	mux.HandleFunc("GET /networth", s.networth)
	mux.HandleFunc("GET /budgets", s.budgets)
	mux.HandleFunc("GET /subscriptions", s.subscriptions)
	mux.HandleFunc("POST /subscriptions/{id}", s.subscriptionStatus)
	mux.HandleFunc("POST /budgets", s.budgetsSave)
	mux.HandleFunc("POST /networth/items", s.manualAdd)
	mux.HandleFunc("POST /cash/count", s.cashCount)
	mux.HandleFunc("POST /cash/expense", s.cashExpense)
	mux.HandleFunc("POST /networth/items/{id}/value", s.manualValue)
	mux.HandleFunc("POST /networth/items/{id}/delete", s.manualDelete)
	mux.HandleFunc("GET /import", s.importPage)
	mux.HandleFunc("POST /import/preview", s.importPreview)
	mux.HandleFunc("POST /import/confirm", s.importConfirm)
	mux.HandleFunc("GET /rules", s.rulesPage)
	mux.HandleFunc("POST /rules", s.ruleCreate)
	mux.HandleFunc("POST /rules/{id}/delete", s.ruleDelete)
	mux.HandleFunc("POST /merchants/{id}/category", s.merchantCategory)
	mux.HandleFunc("GET /categories", s.categoriesPage)
	mux.HandleFunc("POST /categories", s.categoryCreate)
	mux.HandleFunc("POST /categories/{id}", s.categorySave)
	mux.HandleFunc("POST /categories/{id}/remove", s.categoryRemove)
	mux.HandleFunc("POST /recategorize", s.recategorize)
	mux.HandleFunc("GET /settings", s.settingsPage)
	mux.HandleFunc("POST /settings", s.settingsSave)
	mux.HandleFunc("POST /settings/accounts/{id}", s.accountSave)
	mux.HandleFunc("POST /settings/salary", s.salarySave)
	mux.HandleFunc("POST /settings/detect-transfers", s.detectTransfers)
	mux.HandleFunc("POST /settings/fx", s.fetchFX)

	var h http.Handler = root
	h = http.NewCrossOriginProtection().Handler(h)
	h = securityHeaders(h)
	h = hostCheck(allowedHosts, h)
	return h
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		switch {
		case !strings.HasPrefix(r.URL.Path, "/static/"):
			h.Set("Cache-Control", "no-store") // never cache financial data
		case r.URL.Query().Has("v"): // versioned by content (assetURL)
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}

// hostCheck rejects requests whose Host header isn't ours, which blocks DNS
// rebinding attacks against the local dashboard.
func hostCheck(allowed []string, next http.Handler) http.Handler {
	ok := map[string]bool{}
	for _, h := range allowed {
		ok[strings.ToLower(h)] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if len(ok) > 0 && !ok[strings.ToLower(host)] {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

var (
	assetMu   sync.Mutex
	assetURLs = map[string]string{}
)

// assetURL links a static file with a hash of its content, so browsers
// cache it for good and fetch the new one after a deploy.
func assetURL(name string) string {
	assetMu.Lock()
	defer assetMu.Unlock()
	if u, ok := assetURLs[name]; ok {
		return u
	}
	u := "/static/" + name
	if b, err := staticFS.ReadFile("static/" + name); err == nil {
		sum := sha256.Sum256(b)
		u += "?v=" + hex.EncodeToString(sum[:4])
	}
	assetURLs[name] = u
	return u
}

func newToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) putPreview(st *parse.Statement) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.previews {
		if time.Since(p.created) > 30*time.Minute {
			delete(s.previews, k)
		}
	}
	tok := newToken()
	s.previews[tok] = &pendingImport{st: st, created: time.Now()}
	return tok
}

func (s *Server) takePreview(tok string) *parse.Statement {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.previews[tok]
	delete(s.previews, tok)
	if p == nil || time.Since(p.created) > 30*time.Minute {
		return nil
	}
	return p.st
}
