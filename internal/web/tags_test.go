package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func post(t *testing.T, h http.Handler, target string, form url.Values) string {
	t.Helper()
	rec := do(t, h, "POST", target, strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	if rec.Code >= 400 {
		t.Fatalf("POST %s = %d: %s", target, rec.Code, rec.Body.String())
	}
	return rec.Body.String() + rec.Header().Get("HX-Redirect") + rec.Header().Get("Location")
}

func TestTagsAndSplitsInTheEditor(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	var id, cat int64
	if err := db.QueryRow(`SELECT id, category_id FROM transactions WHERE amount_minor < -1000 AND is_internal_transfer = 0
		AND category_id IS NOT NULL ORDER BY id LIMIT 1`).Scan(&id, &cat); err != nil {
		t.Fatal(err)
	}
	path := "/transactions/" + store.Itoa(id)

	// Tags typed in the editor; then one unticked.
	post(t, h, path, url.Values{"category": {store.Itoa(cat)}, "tags_shown": {"1"}, "new_tags": {"Batumi trip, Work"}})
	if tags, _ := store.TagsOf(ctx, db, id); len(tags) != 2 {
		t.Fatalf("tags = %+v", tags)
	}
	row := post(t, h, path, url.Values{"category": {store.Itoa(cat)}, "tags_shown": {"1"}, "tag": {"Batumi trip"}})
	if tags, _ := store.TagsOf(ctx, db, id); len(tags) != 1 || tags[0].Name != "Batumi trip" {
		t.Errorf("after unticking: %+v", tags)
	}
	if !strings.Contains(row, "Batumi trip") {
		t.Errorf("row lacks its tag")
	}
	if body := post(t, h, path, url.Values{"category": {store.Itoa(cat)}, "tags_shown": {"1"}, "new_tags": {strings.Repeat("x", 50)}}); !strings.Contains(body, "too long") {
		t.Errorf("long tag: %s", body)
	}

	edit := do(t, h, "GET", path+"/edit", nil, "").Body.String()
	for _, want := range []string{"Split across categories", "Batumi trip", `name="tags_shown"`} {
		if !strings.Contains(edit, want) {
			t.Errorf("editor lacks %q", want)
		}
	}

	// Splits.
	gifts, _ := store.CategoryIDByName(ctx, db, "Gifts")
	if body := post(t, h, path+"/splits", url.Values{"category": {store.Itoa(gifts)}, "amount": {"abc"}}); !strings.Contains(body, "Type the part") {
		t.Errorf("bad amount: no message")
	}
	body := post(t, h, path+"/splits", url.Values{"category": {store.Itoa(gifts)}, "amount": {"5"}})
	if !strings.Contains(body, "the rest") {
		t.Errorf("editor after a split lacks its list")
	}
	splits, _ := store.SplitsOf(ctx, db, id)
	if len(splits) != 1 || splits[0].Minor != -500 {
		t.Fatalf("splits = %+v", splits)
	}
	if row := do(t, h, "GET", path+"/row", nil, "").Body.String(); !strings.Contains(row, "+ Gifts") {
		t.Errorf("row lacks the split note")
	}
	if rec := do(t, h, "POST", "/transactions/999999/splits/"+store.Itoa(splits[0].ID)+"/remove", nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("removing another transaction's split = %d", rec.Code)
	}
	post(t, h, path+"/splits/"+store.Itoa(splits[0].ID)+"/remove", nil)
	if splits, _ = store.SplitsOf(ctx, db, id); len(splits) != 0 {
		t.Errorf("split not removed")
	}
}

func TestTagPages(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	rows, _, err := store.ListTransactions(ctx, db, store.TxFilter{Kind: "spending", Limit: 3})
	if err != nil || len(rows) < 2 {
		t.Fatalf("rows: %d, %v", len(rows), err)
	}
	form := url.Values{"ids": {store.Itoa(rows[0].ID), store.Itoa(rows[1].ID)}, "bulk_tag": {"#Sea"}, "tag_action": {"add"},
		"back": {"/transactions?from=2026-09-01"}}
	if got := post(t, h, "/transactions/bulk-tag", form); !strings.Contains(got, "/transactions?from=2026-09-01&flash=") ||
		!strings.Contains(got, url.QueryEscape("Tagged 2 more transactions “Sea”.")) {
		t.Errorf("bulk tag redirect = %q", got)
	}
	tags, _ := store.TagNames(ctx, db)
	if len(tags) != 1 || tags[0].Name != "Sea" {
		t.Fatalf("tags = %+v", tags)
	}
	id := store.Itoa(tags[0].ID)
	pages := map[string]string{
		"/tags":                            "Sea",
		"/tags/" + id:                      "By category",
		"/tags/" + id + "?range=all":       "tag-data",
		"/trends?tag=" + id:                "All tags",
		"/trends?view=yoy&tag=" + id:       "yoy-data",
		"/trends?view=merchants&tag=" + id: "m-list",
		"/transactions?tag=" + id:          "plural",
		"/detail?kind=spending&tag=" + id:  "Sea",
	}
	for path, want := range pages {
		rec := do(t, h, "GET", path, nil, "")
		if rec.Code != 200 {
			t.Errorf("GET %s = %d: %s", path, rec.Code, rec.Body.String())
			continue
		}
		if want == "plural" {
			want = "2 transactions"
		}
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("GET %s: missing %q", path, want)
		}
	}
	if rec := do(t, h, "GET", "/tags/999", nil, ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown tag = %d", rec.Code)
	}

	post(t, h, "/tags/"+id, url.Values{"name": {"Sea trip"}})
	if tg, _ := store.GetTag(ctx, db, tags[0].ID); tg.Name != "Sea trip" {
		t.Errorf("renamed to %q", tg.Name)
	}
	form.Set("tag_action", "remove")
	form.Set("bulk_tag", "sea trip")
	if got := post(t, h, "/transactions/bulk-tag", form); !strings.Contains(got, url.QueryEscape("off 2 transactions")) {
		t.Errorf("bulk untag = %q", got)
	}
	if tags, _ = store.TagNames(ctx, db); len(tags) != 0 {
		t.Errorf("tag left after untagging everything: %+v", tags)
	}
	empty := do(t, h, "GET", "/tags", nil, "").Body.String()
	if !strings.Contains(empty, "No tags yet") {
		t.Errorf("empty tags page")
	}
}
