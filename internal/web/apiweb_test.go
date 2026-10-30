package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func apiPost(t *testing.T, h http.Handler, token, target string, form url.Values) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	r := httptest.NewRequest("POST", target, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("POST %s: not JSON (%d): %s", target, rec.Code, rec.Body.String())
	}
	return rec, out
}

// TestAPIPages checks every page the app shows answers JSON from the same
// handler as the web page.
func TestAPIPages(t *testing.T) {
	db, _, h, token := apiSetup(t)
	var merchant int64
	db.QueryRow(`SELECT merchant_id FROM transactions WHERE merchant_id IS NOT NULL LIMIT 1`).Scan(&merchant)
	pages := map[string]string{
		"/api/v1/budgets":                           `"lines"`,
		"/api/v1/networth":                          `"month_ends"`,
		"/api/v1/networth?range=all":                `"cards"`,
		"/api/v1/subscriptions":                     `"confirmed"`,
		"/api/v1/owed":                              `"people"`,
		"/api/v1/goals":                             `"links"`,
		"/api/v1/reports/2026-09":                   `"categories"`,
		"/api/v1/import":                            `"recent"`,
		"/api/v1/health":                            `"sources"`,
		"/api/v1/rules":                             `"coverage"`,
		"/api/v1/categories":                        `"palette"`,
		"/api/v1/tags":                              `"tags"`,
		"/api/v1/trends":                            `"monthly"`,
		"/api/v1/trends?view=yoy":                   `"yoy"`,
		"/api/v1/trends?view=merchants":             `"merchants"`,
		"/api/v1/trends?category=1":                 `"in_category"`,
		"/api/v1/devices":                           `"devices"`,
		"/api/v1/settings":                          `"accounts"`,
		"/api/v1/merchants/" + store.Itoa(merchant): `"stats"`,
	}
	for path, want := range pages {
		rec := apiGet(t, h, token, path, nil)
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s = %d %s: %.200s", path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
		if rec := apiGet(t, h, "", path, nil); rec.Code != 404 {
			t.Errorf("GET %s without a token = %d", path, rec.Code)
		}
	}
	if rec := apiGet(t, h, token, "/api/v1/merchants/999999", nil); rec.Code != 404 || !strings.Contains(rec.Body.String(), "not_found") {
		t.Errorf("missing merchant = %d %s", rec.Code, rec.Body.String())
	}

	// Pages keep their numbers: Budgets' lines are every spending category.
	var b apiBudgetsPage
	apiGet(t, h, token, "/api/v1/budgets", &b)
	if len(b.Lines) == 0 || b.Month == "" {
		t.Errorf("budgets = %+v", b)
	}
}

// TestAPIForms checks the dashboard's forms answer the app with a message,
// and the transaction editor with the transaction.
func TestAPIForms(t *testing.T) {
	db, _, h, token := apiSetup(t)
	ctx := context.Background()
	cats, _ := store.Categories(ctx, db)
	var catID int64
	for _, c := range cats {
		if c.Kind == "expense" {
			catID = c.ID
			break
		}
	}
	cat := store.Itoa(catID)

	// A form's flash becomes the message, problems included.
	if _, out := apiPost(t, h, token, "/api/v1/budgets", url.Values{"limit_" + cat: {"300"}}); !strings.Contains(out["message"].(string), "Saved") {
		t.Errorf("budget = %v", out)
	}
	if _, out := apiPost(t, h, token, "/api/v1/budgets", url.Values{"limit_" + cat: {"lots"}}); !strings.Contains(out["message"].(string), "isn't an amount") {
		t.Errorf("bad budget = %v", out)
	}
	var b apiBudgetsPage
	apiGet(t, h, token, "/api/v1/budgets", &b)
	for _, l := range b.Lines {
		if l.CategoryID == catID && l.LimitMinor != 30000 {
			t.Errorf("limit = %d", l.LimitMinor)
		}
	}

	// The editor answers with the transaction.
	var id int64
	db.QueryRow(`SELECT id FROM transactions WHERE amount_minor < 0 AND is_internal_transfer = 0 LIMIT 1`).Scan(&id)
	txPath := "/api/v1/transactions/" + store.Itoa(id)
	rec, out := apiPost(t, h, token, txPath, url.Values{"category": {cat}, "note": {"lunch with A."}, "tags_shown": {"1"}, "new_tags": {"trip"}})
	if rec.Code != 200 || out["note"] != "lunch with A." || out["category_id"] != float64(catID) || !strings.Contains(rec.Body.String(), `"trip"`) {
		t.Errorf("save = %d %s", rec.Code, rec.Body.String())
	}
	if rec, out := apiPost(t, h, token, txPath+"/splits", url.Values{"category": {cat}, "amount": {"nope"}}); rec.Code != 400 || !strings.Contains(out["message"].(string), "amount") {
		t.Errorf("bad split = %d %v", rec.Code, out)
	}
	if rec, out := apiPost(t, h, token, txPath+"/shares", url.Values{"person": {"Nino"}, "amount": {"1.00"}}); rec.Code != 200 || len(out["shares"].([]any)) != 1 {
		t.Errorf("share = %d %v", rec.Code, out)
	}

	// Selecting several.
	if _, out := apiPost(t, h, token, "/api/v1/transactions/bulk-tag", url.Values{"ids": {store.Itoa(id)}, "bulk_tag": {"work"}}); !strings.Contains(out["message"].(string), "Tagged") {
		t.Errorf("bulk tag = %v", out)
	}

	// Goals, and a page that shows what a form did.
	if _, out := apiPost(t, h, token, "/api/v1/goals", url.Values{"name": {"Car"}, "target": {"5000"}, "currency": {"GEL"}}); !strings.HasPrefix(out["message"].(string), "Not saved") {
		t.Errorf("goal without a link = %v", out)
	}
	var g apiGoalsPage
	apiGet(t, h, token, "/api/v1/goals", &g)
	if len(g.Links) == 0 {
		t.Fatal("nothing for a goal to follow")
	}
	if _, out := apiPost(t, h, token, "/api/v1/goals", url.Values{"name": {"Car"}, "target": {"5000"}, "currency": {"GEL"}, "link": {g.Links[0].Value}}); out["message"] != "“Car” saved." {
		t.Errorf("goal = %v", out)
	}
	if apiGet(t, h, token, "/api/v1/goals", &g); len(g.Goals) != 1 || g.Goals[0].TargetMinor != 500000 {
		t.Fatalf("goals = %+v", g.Goals)
	}
	if rec, out := apiPost(t, h, token, "/api/v1/goals/"+strconv.FormatInt(g.Goals[0].ID, 10)+"/archive", nil); rec.Code != 200 || !strings.Contains(out["message"].(string), "archived") {
		t.Errorf("archive = %d %v", rec.Code, out)
	}

	// A form whose answer is a page: pairing shows the code.
	if rec, out := apiPost(t, h, token, "/api/v1/devices/pair", nil); rec.Code != 200 || out["pairing"] == nil {
		t.Errorf("pair = %d %v", rec.Code, out)
	}
	// Import without a file: the page with its message.
	if _, out := apiPost(t, h, token, "/api/v1/import/preview", nil); !strings.Contains(out["error"].(string), "Upload failed") && !strings.Contains(out["error"].(string), "xlsx") {
		t.Errorf("import = %v", out)
	}
	// Something that isn't there.
	if rec, out := apiPost(t, h, token, "/api/v1/shares/999999/forgive", nil); rec.Code != 404 || out["error"] != "not_found" {
		t.Errorf("missing share = %d %v", rec.Code, out)
	}
	// And nothing without the token.
	r := httptest.NewRequest("POST", "/api/v1/budgets", strings.NewReader("limit_"+cat+"=1"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, r)
	if rr.Code != 404 {
		t.Errorf("form without a token = %d", rr.Code)
	}
}
