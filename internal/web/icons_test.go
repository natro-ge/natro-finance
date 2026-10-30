package web

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tuxa.ge/finance/internal/store"
)

// TestAndroidIconsCurrent checks the app's copies of the icons match
// icons.go: after changing it, run go generate ./internal/web.
func TestAndroidIconsCurrent(t *testing.T) {
	files, kotlin, err := AndroidIcons()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(categoryIcons)+len(uiIcons)+1 {
		t.Errorf("%d drawables", len(files))
	}
	stale := func(path string, want []byte) {
		if got, err := os.ReadFile(filepath.Join("..", "..", path)); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s isn't current: run go generate ./internal/web", path)
		}
	}
	for name, body := range files {
		stale(filepath.Join(AndroidDrawableDir, name), body)
	}
	stale(AndroidGlyphsFile, kotlin)
}

func TestCategoryIcons(t *testing.T) {
	db, h := setup(t)
	ctx := context.Background()
	cats, err := store.Categories(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	colors := map[string]string{}
	for _, c := range cats {
		if _, ok := categoryIcons[c.Icon]; !ok {
			t.Errorf("%s: icon %q isn't in the icon set", c.Name, c.Icon)
		}
		if other, ok := colors[c.Icon]; ok {
			t.Errorf("%s and %s share an icon", c.Name, other)
		}
		colors[c.Icon] = c.Name
	}

	rec := do(t, h, "GET", "/static/icons.svg", nil, "")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `<symbol id="c-cart"`) || !strings.Contains(body, `<symbol id="i-menu"`) ||
		!strings.Contains(body, `<symbol id="c-none"`) {
		t.Fatalf("sprite = %d %.200s", rec.Code, body)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("sprite Cache-Control = %q", cc)
	}

	// Unknown icons fall back to the tag.
	form := url.Values{"name": {"Pets"}, "icon": {"🐶"}, "kind": {"expense"}}
	do(t, h, "POST", "/categories", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var icon string
	db.QueryRow(`SELECT icon FROM categories WHERE name = 'Pets'`).Scan(&icon)
	if icon != "tag" {
		t.Errorf("new category icon = %q", icon)
	}
}
