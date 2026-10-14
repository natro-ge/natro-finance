package web

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// ---------- Overview ----------

type overviewData struct {
	Month, PrevMonth string
	This, Prev       store.Totals
	PrevSamePoint    store.Totals // last month up to the same day
	YearAgo          int64        // spent in the same month a year ago, up to the same day
	YearAgoLabel     string       // "Oct 2025"; "" when the ledger doesn't reach back
	Categories       []catRow
	MaxCategory      int64
	Latest           []store.TxView
	Coverage         store.Coverage
	NetWorth         networth.Summary
	NetWorthPrev     int64 // at the end of last month
	Budgets          store.BudgetMonth
	BudgetTop        []store.BudgetLine // the fullest few
	BudgetMore       int
	HasData          bool
	MonthFrom        string
	Donut            donutData // this month's spending by category
	Flow             flowData  // income and spending, last six months
}

type donutData struct {
	Labels []string  `json:"labels"`
	Values []float64 `json:"values"`
	Colors []string  `json:"colors"`
}

type flowData struct {
	Labels   []string  `json:"labels"`
	Income   []float64 `json:"income"`
	Spending []float64 `json:"spending"`
}

type catRow struct {
	store.CategoryTotal
	Prev int64
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := s.Now().In(store.Tbilisi)
	thisStart := store.MonthStart(now)
	prevStart := thisStart.AddDate(0, -1, 0)
	nextStart := thisStart.AddDate(0, 1, 0)

	d := overviewData{Month: thisStart.Format("January 2006"), PrevMonth: prevStart.Format("January"),
		MonthFrom: thisStart.Format(store.DateLayout)}
	var err error
	if d.This, err = store.PeriodTotals(ctx, s.DB, thisStart, nextStart); err != nil {
		s.fail(w, err)
		return
	}
	if d.Prev, err = store.PeriodTotals(ctx, s.DB, prevStart, thisStart); err != nil {
		s.fail(w, err)
		return
	}
	samePoint := prevStart.Add(now.Sub(thisStart))
	if samePoint.After(thisStart) {
		samePoint = thisStart
	}
	if d.PrevSamePoint, err = store.PeriodTotals(ctx, s.DB, prevStart, samePoint); err != nil {
		s.fail(w, err)
		return
	}
	yearAgo := thisStart.AddDate(-1, 0, 0)
	if first, err := store.FirstTransaction(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	} else if !first.IsZero() && !yearAgo.Before(first) {
		if d.YearAgo, err = store.Spending(ctx, s.DB, yearAgo, yearAgo.Add(now.Sub(thisStart)), 0); err != nil {
			s.fail(w, err)
			return
		}
		d.YearAgoLabel = yearAgo.Format("Jan 2006")
	}
	cats, err := store.CategoryTotals(ctx, s.DB, thisStart, nextStart, "expense")
	if err != nil {
		s.fail(w, err)
		return
	}
	prevCats, err := store.CategoryTotals(ctx, s.DB, prevStart, thisStart, "expense")
	if err != nil {
		s.fail(w, err)
		return
	}
	prevBy := map[int64]int64{}
	for _, c := range prevCats {
		prevBy[c.CategoryID] = c.Amount
	}
	var rest int64
	for i, c := range cats {
		if i >= 8 {
			rest += c.Amount
			continue
		}
		d.Categories = append(d.Categories, catRow{c, prevBy[c.CategoryID]})
		if c.Amount > d.MaxCategory {
			d.MaxCategory = c.Amount
		}
		d.Donut.Labels = append(d.Donut.Labels, c.Name)
		d.Donut.Values = append(d.Donut.Values, float64(c.Amount)/100)
		d.Donut.Colors = append(d.Donut.Colors, categoryColor(c.Icon))
	}
	if rest > 0 {
		d.Donut.Labels = append(d.Donut.Labels, "Other")
		d.Donut.Values = append(d.Donut.Values, float64(rest)/100)
		d.Donut.Colors = append(d.Donut.Colors, "")
	}
	for i := 5; i >= 0; i-- {
		ms := thisStart.AddDate(0, -i, 0)
		t := d.This
		if i > 0 {
			if t, err = store.PeriodTotals(ctx, s.DB, ms, ms.AddDate(0, 1, 0)); err != nil {
				s.fail(w, err)
				return
			}
		}
		d.Flow.Labels = append(d.Flow.Labels, ms.Format("Jan"))
		d.Flow.Income = append(d.Flow.Income, float64(t.Income)/100)
		d.Flow.Spending = append(d.Flow.Spending, float64(t.Spending)/100)
	}
	if d.Latest, _, err = store.ListTransactions(ctx, s.DB, store.TxFilter{Limit: 10}); err != nil {
		s.fail(w, err)
		return
	}
	if d.Coverage, err = store.GetCoverage(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	book, err := networth.Load(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d.NetWorth = book.Now(now)
	if d.Budgets, err = store.Budgets(ctx, s.DB, now); err != nil {
		s.fail(w, err)
		return
	}
	d.BudgetTop = d.Budgets.Budgeted()
	if n := len(d.BudgetTop); n > 6 {
		d.BudgetTop, d.BudgetMore = d.BudgetTop[:6], n-6
	}
	d.NetWorthPrev = book.TotalAt(thisStart.AddDate(0, 0, -1).Format(store.DateLayout))
	d.HasData = d.Coverage.Total+d.Coverage.Internal > 0
	s.render(w, r, "overview", page{Title: "Overview", Active: "overview", D: d})
}

// ---------- Transactions ----------

type txListData struct {
	F          store.TxFilter
	Rows       []txRowData
	Total      int
	Page, Last int
	Accounts   []store.Account
	Categories []store.Category
	Types      []string
	Statuses   []string
	Sources    []struct {
		Bit  int
		Name string
	}
	QueryNoPage template.URL
	Quick       []quickLink
}

type quickLink struct {
	Label string
	Href  template.URL
}

// txRowData is what the row/edit partials receive.
type txRowData struct {
	T          store.TxView
	Categories []store.Category
}

func parseFilter(q url.Values) store.TxFilter {
	f := store.TxFilter{
		Query:    q.Get("q"),
		From:     q.Get("from"),
		To:       q.Get("to"),
		Status:   q.Get("status"),
		Type:     q.Get("type"),
		Internal: q.Get("internal"),
	}
	f.AccountID, _ = strconv.ParseInt(q.Get("account"), 10, 64)
	if c := q.Get("category"); c == "none" {
		f.CategoryID = -1
	} else {
		f.CategoryID, _ = strconv.ParseInt(c, 10, 64)
	}
	f.MerchantID, _ = strconv.ParseInt(q.Get("merchant"), 10, 64)
	f.Source, _ = strconv.Atoi(q.Get("source"))
	return f
}

const pageSize = 100

func (s *Server) transactions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	f := parseFilter(q)
	pg, _ := strconv.Atoi(q.Get("page"))
	if pg < 1 {
		pg = 1
	}
	f.Limit, f.Offset = pageSize, (pg-1)*pageSize

	rows, total, err := store.ListTransactions(ctx, s.DB, f)
	if err != nil {
		s.fail(w, err)
		return
	}
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	accs, err := store.Accounts(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := txListData{F: f, Total: total, Page: pg, Last: (total + pageSize - 1) / pageSize,
		Accounts: accs, Categories: cats, Types: store.Types, Statuses: store.Statuses, Sources: store.SourceNames}
	for _, t := range rows {
		d.Rows = append(d.Rows, txRowData{T: t, Categories: cats})
	}
	q.Del("page")
	d.QueryNoPage = template.URL(q.Encode())

	now := s.Now().In(store.Tbilisi)
	ms := store.MonthStart(now)
	d.Quick = []quickLink{
		{"This month", template.URL("/transactions?from=" + ms.Format(store.DateLayout))},
		{"Last month", template.URL("/transactions?from=" + ms.AddDate(0, -1, 0).Format(store.DateLayout) + "&to=" + ms.AddDate(0, 0, -1).Format(store.DateLayout))},
		{"Uncategorized", "/transactions?category=none&internal=no"},
		{"Internal transfers", "/transactions?internal=yes"},
	}
	s.render(w, r, "transactions", page{Title: "Transactions", Active: "transactions", D: d})
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func (s *Server) loadRow(ctx context.Context, id int64) (txRowData, error) {
	t, err := store.GetTxView(ctx, s.DB, id)
	if err != nil {
		return txRowData{}, err
	}
	cats, err := store.Categories(ctx, s.DB)
	return txRowData{T: t, Categories: cats}, err
}

func (s *Server) txRow(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	d, err := s.loadRow(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.renderPartial(w, "txrow", d)
}

func (s *Server) txEdit(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	d, err := s.loadRow(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.renderPartial(w, "txedit", d)
}

// txSave handles the inline edit form: category, note, internal flag, and
// "apply to all from this merchant" (which creates a user rule).
func (s *Server) txSave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	t, err := store.GetTransaction(ctx, s.DB, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	internal := r.FormValue("internal") == "on"
	if internal != t.IsInternalTransfer {
		if err := ledger.SetInternal(ctx, s.DB, id, internal); err != nil {
			s.fail(w, err)
			return
		}
		if t, err = store.GetTransaction(ctx, s.DB, id); err != nil {
			s.fail(w, err)
			return
		}
	}
	if note := strings.TrimSpace(r.FormValue("note")); note != t.Note {
		if _, err := s.DB.ExecContext(ctx, `UPDATE transactions SET note = ? WHERE id = ?`, note, id); err != nil {
			s.fail(w, err)
			return
		}
	}

	refresh := false
	catID, _ := strconv.ParseInt(r.FormValue("category"), 10, 64)
	newCat := sql.NullInt64{Int64: catID, Valid: catID > 0}
	if !internal && newCat != t.CategoryID {
		n, err := ledger.SetUserCategory(ctx, s.DB, id, catID, r.FormValue("apply") == "on")
		if err != nil {
			s.fail(w, err)
			return
		}
		refresh = n > 0
	}

	if refresh {
		w.Header().Set("HX-Refresh", "true")
	}
	d, err := s.loadRow(ctx, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.renderPartial(w, "txrow", d)
}

func (s *Server) txBulk(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	catID, _ := strconv.ParseInt(r.FormValue("bulk_category"), 10, 64)
	learn := r.FormValue("bulk_apply") == "on"
	n := 0
	for _, v := range r.Form["ids"] {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			continue
		}
		if _, err := ledger.SetUserCategory(ctx, s.DB, id, catID, learn); err != nil {
			s.fail(w, err)
			return
		}
		n++
	}
	back := r.FormValue("back")
	if !strings.HasPrefix(back, "/transactions") {
		back = "/transactions"
	}
	sep := "?"
	if strings.Contains(back, "?") {
		sep = "&"
	}
	w.Header().Set("HX-Redirect", back+sep+"flash="+url.QueryEscape(fmt.Sprintf("Recategorized %d transactions", n)))
	w.WriteHeader(http.StatusNoContent)
}

// ---------- Trends ----------

type trendsData struct {
	Months     int
	CategoryID int64
	Category   string
	Series     store.MonthlySeries
	Chart      chartData
	Merchants  []store.MerchantTotal
	Categories []store.Category
	From, To   string
	MonthTotal []int64

	// View "yoy": this year against last year.
	View     string
	YoY      store.YoY
	YoYChart yoyChart
}

type yoyChart struct {
	Labels []string   `json:"labels"`
	This   []float64  `json:"this"`
	Last   []*float64 `json:"last"` // null where last year isn't covered
	Names  [2]string  `json:"names"`
}

type chartData struct {
	Labels []string      `json:"labels"`
	Sets   []chartSeries `json:"series"`
}

type chartSeries struct {
	Label  string    `json:"label"`
	Color  string    `json:"color"` // the category's colour; "" = neutral ("Other", uncategorized)
	Values []float64 `json:"values"`
}

const maxSeries = 7 // the rest fold into "Other"

func (s *Server) trends(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	months, _ := strconv.Atoi(r.URL.Query().Get("months"))
	switch months {
	case 6, 12, 24:
	default:
		months = 12
	}
	catID, _ := strconv.ParseInt(r.URL.Query().Get("category"), 10, 64)
	now := s.Now().In(store.Tbilisi)
	if r.URL.Query().Get("view") == "yoy" {
		s.trendsYoY(w, r, now, catID)
		return
	}

	ms, err := store.Monthly(ctx, s.DB, now, months, catID)
	if err != nil {
		s.fail(w, err)
		return
	}
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := trendsData{Months: months, CategoryID: catID, Series: ms, Categories: cats}
	for _, c := range cats {
		if c.ID == catID {
			d.Category = c.Name
		}
	}
	for _, m := range ms.Months {
		t, _ := time.Parse("2006-01", m)
		d.Chart.Labels = append(d.Chart.Labels, t.Format("Jan ’06"))
	}
	d.MonthTotal = make([]int64, len(ms.Months))
	var other []float64
	var uncat *chartSeries
	shown := 0
	for _, sr := range ms.Series {
		for j, v := range sr.Values {
			d.MonthTotal[j] += v
		}
		vals := make([]float64, len(sr.Values))
		for j, v := range sr.Values {
			vals[j] = float64(v) / 100
		}
		if sr.CategoryID == 0 { // neutral, and kept out of the categorical slots
			uncat = &chartSeries{Label: sr.Name, Values: vals}
			continue
		}
		if shown < maxSeries {
			shown++
			d.Chart.Sets = append(d.Chart.Sets, chartSeries{Label: sr.Name, Color: categoryColor(sr.Icon), Values: vals})
			continue
		}
		if other == nil {
			other = make([]float64, len(vals))
		}
		for j := range vals {
			other[j] += vals[j]
		}
	}
	if other != nil {
		d.Chart.Sets = append(d.Chart.Sets, chartSeries{Label: "Other", Values: other})
	}
	if uncat != nil {
		d.Chart.Sets = append(d.Chart.Sets, *uncat)
	}

	from := store.MonthStart(now).AddDate(0, -(months - 1), 0)
	to := store.MonthStart(now).AddDate(0, 1, 0)
	d.From, d.To = from.Format(store.DateLayout), to.AddDate(0, 0, -1).Format(store.DateLayout)
	if d.Merchants, err = store.TopMerchants(ctx, s.DB, from, to, catID, 15); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "trends", page{Title: "Trends", Active: "trends", D: d})
}

// trendsYoY is the Trends page's year-over-year view.
func (s *Server) trendsYoY(w http.ResponseWriter, r *http.Request, now time.Time, catID int64) {
	ctx := r.Context()
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := trendsData{View: "yoy", Months: 12, CategoryID: catID, Categories: cats}
	for _, c := range cats {
		if c.ID == catID {
			d.Category = c.Name
		}
	}
	if d.YoY, err = store.YearOverYear(ctx, s.DB, now, catID); err != nil {
		s.fail(w, err)
		return
	}
	if len(d.YoY.Months) > 0 {
		first := d.YoY.Months[0].Month
		d.YoYChart.Names = [2]string{
			first.AddDate(-1, 0, 0).Format("Jan 2006") + " – " + now.AddDate(-1, 0, 0).Format("Jan 2006"),
			first.Format("Jan 2006") + " – " + now.Format("Jan 2006"),
		}
	}
	for _, m := range d.YoY.Months {
		label := m.Month.Format("Jan")
		if m.ToDate {
			label += " (to date)"
		}
		d.YoYChart.Labels = append(d.YoYChart.Labels, label)
		d.YoYChart.This = append(d.YoYChart.This, float64(m.This)/100)
		if m.HasLast {
			v := float64(m.Last) / 100
			d.YoYChart.Last = append(d.YoYChart.Last, &v)
		} else {
			d.YoYChart.Last = append(d.YoYChart.Last, nil)
		}
	}
	s.render(w, r, "trends", page{Title: "Trends", Active: "trends", D: d})
}

// ---------- Import ----------

type importData struct {
	Recent  []store.Import
	Error   string
	Token   string
	St      *parse.Statement
	Preview []ledger.PreviewRow
	Counts  struct{ New, Dupe, Match, Uncat int }
	Result  *ledger.ImportResult
	Shown   int
	FXNote  string
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request) {
	s.renderImport(w, r, importData{})
}

func (s *Server) renderImport(w http.ResponseWriter, r *http.Request, d importData) {
	var err error
	if d.Recent, err = store.RecentImports(r.Context(), s.DB, 15); err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "import", page{Title: "Import", Active: "import", D: d})
}

const maxUpload = 20 << 20

func (s *Server) importPreview(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		s.renderImport(w, r, importData{Error: "Upload failed: " + err.Error()})
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		s.renderImport(w, r, importData{Error: "Choose a .xlsx statement file first."})
		return
	}
	defer file.Close()
	if ext := strings.ToLower(filepath.Ext(hdr.Filename)); ext != ".xlsx" {
		s.renderImport(w, r, importData{Error: fmt.Sprintf("%q is not an .xlsx file. If the bank gave you .xls or .csv, open it in Excel and save as .xlsx.", hdr.Filename)})
		return
	}
	st, err := parse.ParseXLSX(file, filepath.Base(hdr.Filename), r.FormValue("bank"))
	if err != nil {
		msg := err.Error()
		if errors.Is(err, parse.ErrNoHeader) {
			msg += ". The column names in this file aren't known yet — run the inspect tool on it (see docs/PHASE0.md) so the parser can be taught this format."
		}
		s.renderImport(w, r, importData{Error: msg})
		return
	}
	prev, err := ledger.Preview(r.Context(), s.DB, st)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := importData{St: st, Token: s.putPreview(st), Preview: prev}
	for _, p := range prev {
		switch {
		case p.Duplicate:
			d.Counts.Dupe++
		case p.MatchesID != 0:
			d.Counts.Match++
		default:
			d.Counts.New++
			if p.Category == "" {
				d.Counts.Uncat++
			}
		}
	}
	d.Shown = min(len(prev), 200)
	d.Preview = prev[:d.Shown]
	s.renderImport(w, r, d)
}

func (s *Server) importConfirm(w http.ResponseWriter, r *http.Request) {
	st := s.takePreview(r.FormValue("token"))
	if st == nil {
		s.renderImport(w, r, importData{Error: "This preview expired. Upload the file again."})
		return
	}
	res, err := ledger.Import(r.Context(), s.DB, st)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := importData{Result: &res}
	if s.FX != nil {
		if n, err := s.FX.FillMissing(r.Context()); err != nil {
			d.FXNote = "Couldn't fetch NBG exchange rates (" + err.Error() + "). Foreign-currency rows will be converted next time."
		} else if n > 0 {
			d.FXNote = fmt.Sprintf("Converted %d foreign-currency transactions to GEL at NBG rates.", n)
		}
	}
	s.renderImport(w, r, d)
}

// ---------- Rules & merchants ----------

type rulesData struct {
	Rules      []store.RuleView
	AI         []store.AISuggestion
	Review     []store.MerchantView
	Categories []store.Category
	Coverage   store.Coverage
	Icons      []iconChoice // for a new category
}

func (s *Server) rulesPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var d rulesData
	var err error
	if d.Rules, err = store.RuleViews(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	if d.AI, err = store.AISuggestions(ctx, s.DB, 50); err != nil {
		s.fail(w, err)
		return
	}
	if d.Review, err = store.MerchantsNeedingReview(ctx, s.DB, 50); err != nil {
		s.fail(w, err)
		return
	}
	if d.Categories, err = store.Categories(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	if d.Coverage, err = store.GetCoverage(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	d.Icons = iconChoices()
	s.render(w, r, "rules", page{Title: "Rules & merchants", Active: "rules", D: d})
}

func redirectFlash(w http.ResponseWriter, r *http.Request, path, msg string) {
	http.Redirect(w, r, path+"?flash="+url.QueryEscape(msg), http.StatusSeeOther)
}

func (s *Server) ruleCreate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pattern := strings.TrimSpace(r.FormValue("pattern"))
	catID, _ := strconv.ParseInt(r.FormValue("category"), 10, 64)
	field, match := r.FormValue("field"), r.FormValue("match")
	if pattern == "" || catID == 0 {
		redirectFlash(w, r, "/rules", "A rule needs a pattern and a category.")
		return
	}
	switch field {
	case "merchant", "description", "counterparty":
	default:
		field = "merchant"
	}
	switch match {
	case "contains", "equals":
		if field == "merchant" {
			pattern = categorize.Normalize(pattern)
		}
	case "regex":
	default:
		match = "contains"
	}
	if _, err := store.UpsertRule(ctx, s.DB, store.Rule{Field: field, MatchType: match, Pattern: pattern, CategoryID: catID, Origin: "user"}); err != nil {
		s.fail(w, err)
		return
	}
	n, err := ledger.Recategorize(ctx, s.DB)
	if err != nil {
		redirectFlash(w, r, "/rules", "Rule saved, but re-categorizing failed: "+err.Error())
		return
	}
	redirectFlash(w, r, "/rules", fmt.Sprintf("Rule saved. %d transactions re-categorized.", n))
}

func (s *Server) ruleDelete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := store.DeleteRule(r.Context(), s.DB, id); err != nil {
		s.fail(w, err)
		return
	}
	n, err := ledger.Recategorize(r.Context(), s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/rules", fmt.Sprintf("Rule deleted. %d transactions re-categorized.", n))
}

func (s *Server) merchantCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	catID, _ := strconv.ParseInt(r.FormValue("category"), 10, 64)
	if catID == 0 {
		redirectFlash(w, r, "/rules", "Pick a category.")
		return
	}
	var name string
	if err := s.DB.QueryRowContext(ctx, `SELECT normalized_name FROM merchants WHERE id = ?`, id).Scan(&name); err != nil {
		s.fail(w, err)
		return
	}
	if err := store.SetMerchantCategory(ctx, s.DB, id, catID, true); err != nil {
		s.fail(w, err)
		return
	}
	if _, err := store.UpsertRule(ctx, s.DB, store.Rule{Field: "merchant", MatchType: "equals", Pattern: name, CategoryID: catID, Origin: "user"}); err != nil {
		s.fail(w, err)
		return
	}
	n, err := ledger.Recategorize(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/rules", fmt.Sprintf("%s categorized; %d transactions updated.", name, n))
}

func (s *Server) categoryCreate(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	kind := r.FormValue("kind")
	if kind != "income" && kind != "transfer" {
		kind = "expense"
	}
	if name == "" {
		redirectFlash(w, r, "/rules", "A category needs a name.")
		return
	}
	icon := r.FormValue("icon")
	if _, ok := categoryIcons[icon]; !ok {
		icon = "tag"
	}
	if _, err := store.InsertCategory(r.Context(), s.DB, name, icon, kind); err != nil {
		redirectFlash(w, r, "/rules", "Couldn't add category: "+err.Error())
		return
	}
	redirectFlash(w, r, "/rules", "Category “"+name+"” added.")
}

func (s *Server) recategorize(w http.ResponseWriter, r *http.Request) {
	n, err := ledger.Recategorize(r.Context(), s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/rules", fmt.Sprintf("Re-ran categorization: %d transactions changed.", n))
}

// ---------- Settings ----------

type settingsData struct {
	OwnerNames string
	Accounts   []store.Account
	Types      []string
	Inflows    []store.InflowAccount

	AuthOn       bool
	RecoveryLeft int
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var d settingsData
	var err error
	if d.OwnerNames, err = store.Setting(ctx, s.DB, store.SettingOwnerNames); err != nil {
		s.fail(w, err)
		return
	}
	if d.Accounts, err = store.Accounts(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	d.Types = []string{"current", "card", "savings", "deposit", "cash"}
	if d.Inflows, err = store.OwnInflowAccounts(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	d.AuthOn = !s.NoAuth
	if d.AuthOn {
		d.RecoveryLeft = s.Auth.RecoveryCodesLeft(ctx)
	}
	s.render(w, r, "settings", page{Title: "Settings", Active: "settings", D: d})
}

// salarySave stores which untracked own accounts pay salary, and re-labels
// their transfers.
func (s *Server) salarySave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := store.SetSetting(r.Context(), s.DB, store.SettingSalaryAccounts, strings.Join(r.Form["salary"], ",")); err != nil {
		s.fail(w, err)
		return
	}
	n, err := ledger.ApplySalaryAccounts(r.Context(), s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/settings", fmt.Sprintf("Saved. %d transactions re-labelled.", n))
}

func (s *Server) settingsSave(w http.ResponseWriter, r *http.Request) {
	if err := store.SetSetting(r.Context(), s.DB, store.SettingOwnerNames, strings.TrimSpace(r.FormValue("owner_names"))); err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/settings", "Saved. Run “Detect own transfers” to apply the names to existing transactions.")
}

func (s *Server) accountSave(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	typ := r.FormValue("type")
	switch typ {
	case "current", "card", "savings", "deposit", "cash":
	default:
		typ = "current"
	}
	if _, err := s.DB.ExecContext(r.Context(), `UPDATE accounts SET name = ?, type = ? WHERE id = ?`,
		strings.TrimSpace(r.FormValue("name")), typ, id); err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/settings", "Account saved.")
}

func (s *Server) detectTransfers(w http.ResponseWriter, r *http.Request) {
	n, err := ledger.DetectTransfers(r.Context(), s.DB, time.Date(2000, 1, 1, 0, 0, 0, 0, store.Tbilisi), s.Now())
	if err != nil {
		s.fail(w, err)
		return
	}
	redirectFlash(w, r, "/settings", fmt.Sprintf("Own-transfer detection marked %d more transactions as internal.", n))
}

func (s *Server) fetchFX(w http.ResponseWriter, r *http.Request) {
	if s.FX == nil {
		redirectFlash(w, r, "/settings", "Exchange rates are disabled (-fx=false).")
		return
	}
	n, err := s.FX.FillMissing(r.Context())
	if err != nil {
		redirectFlash(w, r, "/settings", fmt.Sprintf("Converted %d, then failed: %v", n, err))
		return
	}
	redirectFlash(w, r, "/settings", fmt.Sprintf("Converted %d foreign-currency transactions to GEL.", n))
}
