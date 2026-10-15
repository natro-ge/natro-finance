package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// ---------- Categories: rename, icon and colour, remove or merge ----------

// categoryPalette are the colours offered for a category's disc, besides
// its icon's own and any colour.
var categoryPalette = []struct{ Hex, Name string }{
	{"#34b25e", "Green"}, {"#27a599", "Teal"}, {"#24aacc", "Cyan"}, {"#2086f3", "Blue"}, {"#5466de", "Indigo"},
	{"#9d5ed4", "Purple"}, {"#d449a6", "Magenta"}, {"#e9496f", "Pink"}, {"#e7423c", "Red"}, {"#f48525", "Orange"},
	{"#e9ae0c", "Yellow"}, {"#9b7350", "Brown"}, {"#7a8190", "Grey"},
}

type categoryRow struct {
	store.Category
	Use      store.CategoryUse
	IconKey  string
	Color    string // the colour picked for it ("" = its icon's)
	Shown    string // the colour it's drawn in
	Custom   bool   // the picked colour isn't a preset
	Swatches []swatch
	Targets  []store.Category // same kind: what it can merge into
}

type categoryGroup struct {
	Title, Kind string
	Rows        []categoryRow
}

type categoriesData struct {
	Groups []categoryGroup
	Icons  []iconChoice
}

var kindTitles = []struct{ Kind, Title string }{{"expense", "Spending"}, {"income", "Income"}, {"transfer", "Neither (transfers)"}}

func (s *Server) categoriesPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	uses, err := store.CategoryUses(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := categoriesData{Icons: iconChoices()}
	for _, k := range kindTitles {
		g := categoryGroup{Title: k.Title, Kind: k.Kind}
		for _, c := range cats {
			if c.Kind != k.Kind {
				continue
			}
			row := categoryRow{Category: c, Use: uses[c.ID]}
			row.IconKey, row.Color = store.SplitIcon(c.Icon)
			row.Shown = lookupIcon(c.Icon).Color
			row.Custom = row.Color != ""
			for _, p := range categoryPalette {
				on := strings.EqualFold(p.Hex, row.Color)
				row.Custom = row.Custom && !on
				row.Swatches = append(row.Swatches, swatch{Hex: p.Hex, Name: p.Name, On: on, Style: template.CSS("--sw:" + p.Hex)})
			}
			for _, t := range cats {
				if t.Kind == c.Kind && t.ID != c.ID {
					row.Targets = append(row.Targets, t)
				}
			}
			g.Rows = append(g.Rows, row)
		}
		d.Groups = append(d.Groups, g)
	}
	s.render(w, r, "categories", page{Title: "Categories", Active: "categories", D: d})
}

// categoryColorForm reads the colour choice of the category form: a preset,
// any colour ("custom" with the picker's value), or "" for the icon's own.
func categoryColorForm(r *http.Request) (string, error) {
	c := r.FormValue("color")
	if c == "custom" {
		c = r.FormValue("custom")
	}
	if c == "" {
		return "", nil
	}
	if !hexColor.MatchString(c) {
		return "", errors.New("not a colour")
	}
	return strings.ToLower(c), nil
}

func (s *Server) categoryCreate(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	kind := r.FormValue("kind")
	if kind != "income" && kind != "transfer" {
		kind = "expense"
	}
	if name == "" {
		redirectFlash(w, r, "/categories", "A category needs a name.")
		return
	}
	icon := r.FormValue("icon")
	if _, ok := categoryIcons[icon]; !ok {
		icon = "tag"
	}
	if _, err := store.InsertCategory(r.Context(), s.DB, name, icon, kind); err != nil {
		redirectFlash(w, r, "/categories", "Couldn't add category: "+err.Error())
		return
	}
	redirectFlash(w, r, "/categories", "Category “"+name+"” added.")
}

func (s *Server) categorySave(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	icon := r.FormValue("icon")
	if _, ok := categoryIcons[icon]; !ok {
		icon = "tag"
	}
	color, err := categoryColorForm(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	switch err := store.UpdateCategory(r.Context(), s.DB, id, name, store.JoinIcon(icon, color)); {
	case errors.Is(err, store.ErrNameTaken):
		redirectFlash(w, r, "/categories", "“"+name+"”: "+err.Error()+".")
	case err != nil:
		s.fail(w, err)
	default:
		redirectFlash(w, r, "/categories", "“"+name+"” saved.")
	}
}

func (s *Server) categoryRemove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	c, err := store.GetCategory(ctx, s.DB, id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	into, _ := strconv.ParseInt(r.FormValue("into"), 10, 64)
	n, err := store.RemoveCategory(ctx, s.DB, id, into)
	if err != nil {
		redirectFlash(w, r, "/categories", "“"+c.Name+"” wasn't removed: "+err.Error()+".")
		return
	}
	if into > 0 {
		t, _ := store.GetCategory(ctx, s.DB, into)
		redirectFlash(w, r, "/categories", fmt.Sprintf("Merged “%s” into “%s”: %s moved.", c.Name, t.Name, textutil.Plural(n, "transaction")))
		return
	}
	// Other rules, the merchant cache or the MCC may know a category for them.
	if _, err := ledger.Recategorize(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	cov, err := store.GetCoverage(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/categories", fmt.Sprintf("Removed “%s” (%s). %s uncategorized now.",
		c.Name, textutil.Plural(n, "transaction"), textutil.Plural(cov.Uncategorized, "transaction")))
}
