package web

import (
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// ---------- Splits (in the transaction editor) ----------

// splitAdd books part of a transaction to another category.
func (s *Server) splitAdd(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	catID, _ := strconv.ParseInt(r.FormValue("category"), 10, 64)
	amount, err := money.Parse(r.FormValue("amount"))
	if err != nil || amount <= 0 {
		s.renderEdit(w, r, id, editErrors{Split: "Type the part as an amount, e.g. 12.50."})
		return
	}
	if err := store.AddSplit(r.Context(), s.DB, id, catID, amount); err != nil {
		s.renderEdit(w, r, id, editErrors{Split: upperFirst(err.Error()) + "."})
		return
	}
	s.renderEdit(w, r, id, editErrors{})
}

// splitRemove gives a split part back to the transaction's own category.
func (s *Server) splitRemove(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	sid, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	var owner int64
	if err := s.DB.QueryRowContext(r.Context(), `SELECT transaction_id FROM splits WHERE id = ?`, sid).Scan(&owner); err != nil || owner != id {
		http.NotFound(w, r)
		return
	}
	if _, err := store.RemoveSplit(r.Context(), s.DB, sid); err != nil {
		s.fail(w, err)
		return
	}
	s.renderEdit(w, r, id, editErrors{})
}

// ---------- Bulk tagging ----------

// bulkDone sends the Transactions page back to where it was, with a message.
func bulkDone(w http.ResponseWriter, r *http.Request, msg string) {
	back := r.FormValue("back")
	if !strings.HasPrefix(back, "/transactions") {
		back = "/transactions"
	}
	sep := "?"
	if strings.Contains(back, "?") {
		sep = "&"
	}
	w.Header().Set("HX-Redirect", back+sep+"flash="+url.QueryEscape(msg))
	w.WriteHeader(http.StatusNoContent)
}

// txBulkTag adds a tag to the selected transactions, or takes it off.
func (s *Server) txBulkTag(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	name := store.CleanTag(r.FormValue("bulk_tag"))
	if name == "" {
		bulkDone(w, r, "Type the tag to add or remove first.")
		return
	}
	var ids []int64
	for _, v := range r.Form["ids"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	if r.FormValue("tag_action") == "remove" {
		n, err := store.UntagMany(r.Context(), s.DB, ids, name)
		if err != nil {
			s.fail(w, err)
			return
		}
		bulkDone(w, r, fmt.Sprintf("Took “%s” off %s.", name, textutil.Plural(n, "transaction")))
		return
	}
	if err := store.CheckTags([]string{name}); err != nil {
		bulkDone(w, r, upperFirst(err.Error())+".")
		return
	}
	n, err := store.TagMany(r.Context(), s.DB, ids, name)
	if err != nil {
		s.fail(w, err)
		return
	}
	bulkDone(w, r, fmt.Sprintf("Tagged %s “%s”.", textutil.Plural(n, "more transaction"), name))
}

// ---------- Tags pages ----------

type tagsData struct {
	Tags []store.TagStat
}

func (s *Server) tagsPage(w http.ResponseWriter, r *http.Request) {
	tags, err := store.TagStats(r.Context(), s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "tags", page{Title: "Tags", Active: "tags", D: tagsData{Tags: tags}})
}

type tagData struct {
	T         store.Tag
	P         period
	Ctl       rangeCtl
	Sum       store.Totals
	Days      int
	Spent     breakdown
	Chart     barChart
	Merchants []store.MerchantTotal
	TopMax    int64
	Rows      []txRowData
	Total     int
	TxLink    template.URL
	Trends    template.URL
}

// tagRows is how many of a tag's transactions its page lists.
const tagRows = 300

// tagPage is one tag: what it adds up to, by category, over time and by
// merchant, and its transactions. The range starts as the tag's own span.
func (s *Server) tagPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	t, err := store.GetTag(ctx, s.DB, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	rg, err := s.ranges(ctx, r.URL)
	if err != nil {
		s.fail(w, err)
		return
	}
	if rg.q.Get("range") == "" {
		first, last, err := store.TagSpan(ctx, s.DB, id)
		if err != nil {
			s.fail(w, err)
			return
		}
		if first != "" {
			rg.q.Set("range", "custom")
			rg.q.Set("range_from", first[:10])
			rg.q.Set("range_to", last[:10])
		}
	}
	p := rg.get("range", "all", false)
	sc := store.Scope{TagID: id}
	d := tagData{T: t, P: p, Ctl: rg.ctl(p, "tag-body"), Days: p.Days()}
	if d.Sum, err = store.PeriodTotalsIn(ctx, s.DB, p.From, p.To, sc); err != nil {
		s.fail(w, err)
		return
	}
	if d.Spent, _, err = s.spendBreakdown(ctx, p, sc); err != nil {
		s.fail(w, err)
		return
	}
	for i := range d.Spent.Rows {
		d.Spent.Rows[i].Prev = 0 // a tag's stretch has no "before"
	}
	days, err := store.DailySpending(ctx, s.DB, p.From, p.To, sc)
	if err != nil {
		s.fail(w, err)
		return
	}
	unit := "month"
	switch n := p.Days(); {
	case n <= 92:
		unit = "day"
	case n <= 370:
		unit = "week"
	}
	d.Chart, _ = spendChart(days, p.From, p.To, unit, "kind=spending&tag="+store.Itoa(id))
	if d.Merchants, err = store.TopMerchants(ctx, s.DB, p.From, p.To, sc, 10); err != nil {
		s.fail(w, err)
		return
	}
	if len(d.Merchants) > 0 {
		d.TopMax = d.Merchants[0].Amount
	}
	rows, total, err := store.ListTransactions(ctx, s.DB, store.TxFilter{TagID: id, From: p.FromDay(), To: p.ToDay(), Limit: tagRows})
	if err != nil {
		s.fail(w, err)
		return
	}
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, t := range rows {
		d.Rows = append(d.Rows, txRowData{T: t, Categories: cats})
	}
	d.Total = total
	d.TxLink = template.URL("/transactions?tag=" + store.Itoa(id) + "&" + string(p.Query()))
	d.Trends = template.URL("/trends?tag=" + store.Itoa(id) + "&" + string(p.As("period")))
	s.render(w, r, "tag", page{Title: t.Name, Active: "tags", D: d})
}

// tagRename renames a tag; a name another tag has merges them.
func (s *Server) tagRename(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	keep, err := store.RenameTag(r.Context(), s.DB, id, r.FormValue("name"))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
		return
	case err != nil:
		redirectFlash(w, r, "/tags/"+store.Itoa(id), upperFirst(err.Error())+".")
		return
	case keep != id:
		redirectFlash(w, r, "/tags/"+store.Itoa(keep), "Merged into the tag that already had that name.")
		return
	}
	redirectFlash(w, r, "/tags/"+store.Itoa(id), "Renamed.")
}

// tagDelete takes a tag off every transaction.
func (s *Server) tagDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	t, err := store.GetTag(r.Context(), s.DB, id)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	if err := store.DeleteTag(r.Context(), s.DB, id); err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/tags", "Removed the tag “"+t.Name+"”. The transactions themselves are unchanged.")
}
