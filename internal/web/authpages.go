package web

import (
	"errors"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"

	"tuxa.ge/finance/internal/auth"
)

// __Host- cookies must be Secure, Path=/ and host-only, so no other subdomain
// of tuxa.ge can set or overwrite them. Browsers treat localhost as secure.
const sessionCookie = "__Host-fin_session"

// ClientIP is the visitor's address (Cloudflare's header when trusted).
func (s *Server) ClientIP(r *http.Request) string {
	if s.TrustCloudflare {
		if ip := r.Header.Get("CF-Connecting-IP"); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) loggedIn(r *http.Request) bool {
	if s.NoAuth {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	return err == nil && s.Auth.Check(r.Context(), c.Value)
}

// requireAuth sends visitors without a session to the login (or first-run
// setup) page. Paths the app doesn't have get a plain 404 either way.
func (s *Server) requireAuth(app *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := app.Handler(r); pattern == "" {
			http.NotFound(w, r)
			return
		}
		if s.loggedIn(r) {
			app.ServeHTTP(w, r)
			return
		}
		target := "/login?next=" + url.QueryEscape(r.URL.RequestURI())
		if ok, err := s.Auth.Configured(r.Context()); err == nil && !ok {
			target = "/setup"
		}
		switch {
		case r.Header.Get("HX-Request") == "true":
			w.Header().Set("HX-Redirect", target)
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			http.Redirect(w, r, target, http.StatusSeeOther)
		default:
			http.Error(w, "log in first", http.StatusUnauthorized)
		}
	})
}

func setSessionCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

// safeNext only allows redirects to a local path.
func safeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, "/\\") {
		return "/"
	}
	return next
}

type loginData struct {
	Next  string
	Error string
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if ok, err := s.Auth.Configured(r.Context()); err == nil && !ok && !s.NoAuth {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if s.loggedIn(r) {
		http.Redirect(w, r, safeNext(r.URL.Query().Get("next")), http.StatusSeeOther)
		return
	}
	s.render(w, r, "login", page{Title: "Log in", Bare: true, D: loginData{Next: safeNext(r.URL.Query().Get("next"))}})
}

func (s *Server) loginPost(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.FormValue("next"))
	token, err := s.Auth.Login(r.Context(), s.ClientIP(r), r.UserAgent(), r.FormValue("password"), r.FormValue("code"))
	if err != nil {
		msg := "Wrong password or code."
		switch {
		case errors.Is(err, auth.ErrLocked):
			msg = "Too many failed attempts. Try again in 15 minutes."
		case !errors.Is(err, auth.ErrBadCredentials):
			log.Printf("login: %v", err)
			msg = "Login failed: " + err.Error()
		}
		log.Printf("login failed from %s", s.ClientIP(r))
		w.WriteHeader(http.StatusUnauthorized)
		s.render(w, r, "login", page{Title: "Log in", Bare: true, D: loginData{Next: next, Error: msg}})
		return
	}
	setSessionCookie(w, token, int(auth.SessionTTL.Seconds()))
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.Auth.Logout(r.Context(), c.Value)
	}
	setSessionCookie(w, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) logoutAll(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Auth.LogoutAll(r.Context()); err != nil {
		s.fail(w, err)
		return
	}
	setSessionCookie(w, "", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

type setupData struct {
	Token   string
	Info    auth.SetupInfo
	QR      template.URL // generated here, not user input
	Error   string
	Codes   []string // after success
	BadLink bool
	MinLen  int
}

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request) {
	if ok, err := s.Auth.Configured(r.Context()); err != nil || ok {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	token := r.URL.Query().Get("token")
	info, err := s.Auth.BeginSetup(r.Context(), token)
	d := setupData{Token: token, Info: info, QR: template.URL(info.QRDataURI), MinLen: auth.MinPasswordLen}
	if err != nil {
		d.BadLink = true
	}
	s.render(w, r, "setup", page{Title: "Set up login", Bare: true, D: d})
}

func (s *Server) setupPost(w http.ResponseWriter, r *http.Request) {
	token := r.FormValue("token")
	d := setupData{Token: token, MinLen: auth.MinPasswordLen}
	if r.FormValue("password") != r.FormValue("password2") {
		d.Error = "The two passwords don't match."
	} else if codes, err := s.Auth.CompleteSetup(r.Context(), token, r.FormValue("password"), r.FormValue("code")); err != nil {
		d.Error = err.Error()
	} else {
		d.Codes = codes
		log.Printf("login set up")
		s.render(w, r, "setup", page{Title: "Recovery codes", Bare: true, D: d})
		return
	}
	info, err := s.Auth.BeginSetup(r.Context(), token)
	d.Info, d.QR, d.BadLink = info, template.URL(info.QRDataURI), err != nil
	w.WriteHeader(http.StatusBadRequest)
	s.render(w, r, "setup", page{Title: "Set up login", Bare: true, D: d})
}

func (s *Server) recoveryRegenerate(w http.ResponseWriter, r *http.Request) {
	codes, err := s.Auth.RegenerateRecoveryCodes(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "setup", page{Title: "New recovery codes", Bare: true, D: setupData{Codes: codes}})
}
