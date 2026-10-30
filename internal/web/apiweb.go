package web

import (
	"bytes"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
)

// ---------- The dashboard's own handlers, answering the app in JSON ----------
//
// Every page and form of the web dashboard is also an /api/v1 route (PLAN.md
// section 10.2), served by the same handler, so the app and the browser run
// the same code. The app posts the same form fields the web forms send. The
// handler writes into an apiWriter, and what it would have sent a browser
// becomes JSON:
//
//   - a page (render): the page's data, through its converter in apiViews
//   - a redirect with a flash message: {"message": …}, whether it's news or
//     a problem, as the browser shows either
//   - a transaction editor (renderPartial): the transaction, or 400 with
//     the editor's message
//   - an error: {"error": …, "message": …} with the same status

// apiWriter collects a handler's answer for api.
type apiWriter struct {
	s      *Server
	r      *http.Request
	header http.Header
	status int
	body   bytes.Buffer
}

func (a *apiWriter) Header() http.Header { return a.header }

func (a *apiWriter) WriteHeader(code int) {
	if a.status == 0 {
		a.status = code
	}
}

func (a *apiWriter) Write(b []byte) (int, error) {
	if a.status == 0 {
		a.status = http.StatusOK
	}
	return a.body.Write(b)
}

// apiOf is the apiWriter when the app called the handler, else nil.
func apiOf(w http.ResponseWriter) *apiWriter {
	a, _ := w.(*apiWriter)
	return a
}

// api serves a dashboard handler to the app.
func (s *Server) api(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a := &apiWriter{s: s, r: r, header: http.Header{}}
		h(a, r)
		a.finish(w)
	}
}

func (a *apiWriter) finish(w http.ResponseWriter) {
	status := a.status
	if status == 0 {
		status = http.StatusOK
	}
	switch {
	case strings.HasPrefix(a.header.Get("Content-Type"), "application/json"):
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write(a.body.Bytes())
	case a.header.Get("HX-Redirect") != "":
		writeJSON(w, http.StatusOK, map[string]string{"message": flashOf(a.header.Get("HX-Redirect"))})
	case status >= 300 && status < 400:
		writeJSON(w, http.StatusOK, map[string]string{"message": flashOf(a.header.Get("Location"))})
	case status == http.StatusNotFound:
		appError(w, status, "not_found", "That isn't there any more.")
	case status >= 400 && status < 500:
		appError(w, status, "bad_request", upperFirst(strings.TrimSpace(a.body.String())))
	case status >= 500:
		appError(w, status, "server", strings.TrimSpace(a.body.String()))
	case status == http.StatusNoContent:
		writeJSON(w, http.StatusOK, map[string]string{"message": ""})
	default:
		log.Printf("api: %s %s answered %s without JSON", a.r.Method, a.r.URL.Path, a.header.Get("Content-Type"))
		appError(w, http.StatusInternalServerError, "server", "This page has no answer for the app yet.")
	}
}

// flashOf is the flash message in a redirect's address.
func flashOf(location string) string {
	u, err := url.Parse(location)
	if err != nil {
		return ""
	}
	return u.Query().Get("flash")
}

// page answers a page's render with its data, through its converter.
func (a *apiWriter) page(name string, d any) {
	conv := apiViews[name]
	if conv == nil {
		a.header.Set("Content-Type", "text/plain")
		a.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(a, "no JSON view for %q", name)
		return
	}
	v, err := conv(a.s, a.r, d)
	if err != nil {
		a.s.fail(a, err)
		return
	}
	writeJSON(a, http.StatusOK, v)
}

// partial answers the transaction row and editor partials: the transaction
// as Activity shows it, or the editor's message.
func (a *apiWriter) partial(name string, data any) {
	d, ok := data.(txRowData)
	if !ok {
		a.page(name, data)
		return
	}
	for _, msg := range []string{d.AmountError, d.TagError, d.SplitError, d.ShareError} {
		if msg != "" {
			appError(a, http.StatusBadRequest, "invalid", msg)
			return
		}
	}
	detail, err := a.s.txDetail(a.r.Context(), d.T.ID)
	if err != nil {
		a.s.fail(a, err)
		return
	}
	writeJSON(a, http.StatusOK, detail)
}

// apiRoutes adds every page and form of the dashboard to the app's API.
// Paths and their wildcards are the web's, under /api/v1.
func (s *Server) apiRoutes(mux *http.ServeMux) {
	page := func(path string, h http.HandlerFunc) { mux.HandleFunc("GET /api/v1"+path, s.api(h)) }
	form := func(path string, h http.HandlerFunc) { mux.HandleFunc("POST /api/v1"+path, s.api(h)) }

	// Activity: the editor and selecting several.
	form("/transactions/{id}", s.txSave)
	form("/transactions/bulk", s.txBulk)
	form("/transactions/bulk-tag", s.txBulkTag)
	form("/transactions/{id}/splits", s.splitAdd)
	form("/transactions/{id}/splits/{sid}/remove", s.splitRemove)
	form("/transactions/{id}/shares", s.shareAdd)
	form("/transactions/{id}/shares/{sid}/remove", s.shareRemoveInEdit)

	page("/trends", s.trends)
	page("/merchants/{id}", s.merchantPage)
	page("/budgets", s.budgets)
	form("/budgets", s.budgetsSave)

	page("/networth", s.networth)
	form("/networth/items", s.manualAdd)
	form("/networth/items/{id}/value", s.manualValue)
	form("/networth/items/{id}/delete", s.manualDelete)
	form("/cash/count", s.cashCount)
	form("/cash/expense", s.cashExpense)
	form("/accounts/{id}/color", s.accountColor)

	page("/subscriptions", s.subscriptions)
	form("/subscriptions/{id}", s.subscriptionStatus)

	page("/owed", s.owedPage)
	form("/owed/settle", s.owedSettle)
	form("/owed/cash", s.owedCash)
	form("/shares/{id}/forgive", s.shareAction("forgive"))
	form("/shares/{id}/reopen", s.shareAction("reopen"))
	form("/shares/{id}/remove", s.shareAction("remove"))

	page("/goals", s.goalsPage)
	form("/goals", s.goalSave)
	form("/goals/{id}", s.goalSave)
	form("/goals/{id}/archive", s.goalAction("archive"))
	form("/goals/{id}/restore", s.goalAction("restore"))
	form("/goals/{id}/delete", s.goalAction("delete"))

	page("/reports/{month}", s.report)

	page("/import", s.importPage)
	form("/import/preview", s.importPreview)
	form("/import/confirm", s.importConfirm)

	page("/health", s.health)
	form("/health/retry", s.healthRetry)

	page("/rules", s.rulesPage)
	form("/rules", s.ruleCreate)
	form("/rules/{id}/delete", s.ruleDelete)
	form("/merchants/{id}/category", s.merchantCategory)
	form("/recategorize", s.recategorize)

	page("/categories", s.categoriesPage)
	form("/categories", s.categoryCreate)
	form("/categories/{id}", s.categorySave)
	form("/categories/{id}/remove", s.categoryRemove)

	page("/tags", s.tagsPage)
	page("/tags/{id}", s.tagPage)
	form("/tags/{id}", s.tagRename)
	form("/tags/{id}/delete", s.tagDelete)

	page("/devices", s.devicesPage)
	form("/devices/pair", s.devicePair)
	form("/devices/{id}/revoke", s.deviceRevoke)

	page("/settings", s.settingsPage)
	form("/settings", s.settingsSave)
	form("/settings/accounts/{id}", s.accountSave)
	form("/settings/salary", s.salarySave)
	form("/settings/detect-transfers", s.detectTransfers)
	form("/settings/fx", s.fetchFX)
	form("/settings/recovery", s.recoveryRegenerate)
	form("/settings/logout-all", s.logoutAll)
}
