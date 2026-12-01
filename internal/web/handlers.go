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
	"tuxa.ge/finance/internal/money"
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
	Latest           []store.TxView
	Coverage         store.Coverage
	NetWorth         networth.Summary
	NetWorthPrev     int64 // at the end of last month
	Cards            []bankCard
	Budgets          store.BudgetMonth
	BudgetTop        []store.BudgetLine // the fullest few
	BudgetMore       int
	HasData          bool
	MonthFrom        string

	// "Where it went": spending by category over its own range.
	Spent     breakdown
	SpentCtl  rangeCtl
	PrevLabel string // what each category's comparison is with

	// Income and spending per month over its own range, and each month's
	// gain or loss.
	FlowCtl rangeCtl
	Flow    flowData
	Months  []monthNet
}

// breakdown is spending by category over a period: a donut and its legend.
type breakdown struct {
	P     period
	Total int64
	Rows  []catRow
	Donut donutData
}

type donutData struct {
	Labels  []string  `json:"labels"`
	Values  []float64 `json:"values"`
	Colors  []string  `json:"colors"`
	Queries []string  `json:"queries"` // detail filters per slice
	Range   string    `json:"range"`
}

type flowData struct {
	Labels   []string       `json:"labels"`
	Income   []float64      `json:"income"`
	Spending []float64      `json:"spending"`
	Ranges   [][2]string    `json:"ranges"`
	Totals   []store.Totals `json:"-"` // the same in minor units, for the app's API
}

type catRow struct {
	store.CategoryTotal
	Prev  int64
	Query template.URL // its detail filter
}

// monthNet is one month's gain or loss.
type monthNet struct {
	Month time.Time
	store.Totals
}

const maxSlices = 8 // the rest fold into "Other"

// spendBreakdown is spending by category over p within a scope (a tag),
// compared with the stretch before it.
func (s *Server) spendBreakdown(ctx context.Context, p period, sc store.Scope) (breakdown, string, error) {
	b := breakdown{P: p}
	cats, err := store.CategoryTotalsIn(ctx, s.DB, p.From, p.To, "expense", sc)
	if err != nil {
		return b, "", err
	}
	pf, pt, label := previous(p)
	prevCats, err := store.CategoryTotalsIn(ctx, s.DB, pf, pt, "expense", sc)
	if err != nil {
		return b, "", err
	}
	prevBy := map[int64]int64{}
	for _, c := range prevCats {
		prevBy[c.CategoryID] = c.Amount
	}
	b.Donut.Range = string(p.Query())
	var rest int64
	var restIDs []int64
	for i, c := range cats {
		b.Total += c.Amount
		q := "category=" + store.Itoa(c.CategoryID) + tagQuery(sc)
		if c.CategoryID == 0 {
			q = "category=none" + tagQuery(sc)
		}
		if i >= maxSlices {
			rest += c.Amount
			if c.CategoryID > 0 {
				restIDs = append(restIDs, c.CategoryID)
			}
		} else {
			b.Donut.Labels = append(b.Donut.Labels, c.Name)
			b.Donut.Values = append(b.Donut.Values, float64(c.Amount)/100)
			b.Donut.Colors = append(b.Donut.Colors, categoryColor(c.Icon))
			b.Donut.Queries = append(b.Donut.Queries, q)
		}
		b.Rows = append(b.Rows, catRow{c, prevBy[c.CategoryID], template.URL(q)})
	}
	if rest > 0 {
		b.Donut.Labels = append(b.Donut.Labels, "Other")
		b.Donut.Values = append(b.Donut.Values, float64(rest)/100)
		b.Donut.Colors = append(b.Donut.Colors, "")
		b.Donut.Queries = append(b.Donut.Queries, "cats="+joinIDs(restIDs)+tagQuery(sc))
	}
	return b, label, nil
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	d, err := s.overviewPage(r.Context(), r.URL)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "overview", page{Title: "Overview", Active: "overview", D: d})
}

// overviewPage is the Overview's data, for the page and the app's API alike.
// The address carries each card's range (spent, flow).
func (s *Server) overviewPage(ctx context.Context, u *url.URL) (overviewData, error) {
	now := s.Now().In(store.Tbilisi)
	thisStart := store.MonthStart(now)
	prevStart := thisStart.AddDate(0, -1, 0)
	nextStart := thisStart.AddDate(0, 1, 0)

	d := overviewData{Month: thisStart.Format("January 2006"), PrevMonth: prevStart.Format("January"),
		MonthFrom: thisStart.Format(store.DateLayout)}
	rg, err := s.ranges(ctx, u)
	if err != nil {
		return d, err
	}
	if d.This, err = store.PeriodTotals(ctx, s.DB, thisStart, nextStart); err != nil {
		return d, err
	}
	if d.Prev, err = store.PeriodTotals(ctx, s.DB, prevStart, thisStart); err != nil {
		return d, err
	}
	samePoint := prevStart.Add(now.Sub(thisStart))
	if samePoint.After(thisStart) {
		samePoint = thisStart
	}
	if d.PrevSamePoint, err = store.PeriodTotals(ctx, s.DB, prevStart, samePoint); err != nil {
		return d, err
	}
	yearAgo := thisStart.AddDate(-1, 0, 0)
	if first, err := store.FirstTransaction(ctx, s.DB); err != nil {
		return d, err
	} else if !first.IsZero() && !yearAgo.Before(first) {
		if d.YearAgo, err = store.Spending(ctx, s.DB, yearAgo, yearAgo.Add(now.Sub(thisStart)), store.Scope{}); err != nil {
			return d, err
		}
		d.YearAgoLabel = yearAgo.Format("Jan 2006")
	}
	spent := rg.get("spent", "this-month", false)
	d.SpentCtl = rg.ctl(spent, "spent-card")
	if d.Spent, d.PrevLabel, err = s.spendBreakdown(ctx, spent, store.Scope{}); err != nil {
		return d, err
	}

	// Income and spending: the chart's months, plus a gain-or-loss row for
	// each of the last two years' months (as many as fit are shown).
	flow := rg.get("flow", "6m", true)
	d.FlowCtl = rg.ctl(flow, "flow-card")
	listFrom := maxTime(thisStart.AddDate(0, -23, 0), store.MonthStart(rg.first))
	byMonth, err := store.MonthlyTotals(ctx, s.DB, minTime(flow.From, listFrom), maxTime(flow.To, nextStart))
	if err != nil {
		return d, err
	}
	if flow.Days() > 31 {
		for _, b := range buckets(flow.From, flow.To, "month") {
			t := byMonth[b.From.Format("2006-01")]
			if b.From.Day() != 1 || b.To.Day() != 1 { // a partial month counts only its days
				if t, err = store.PeriodTotals(ctx, s.DB, b.From, b.To); err != nil {
					return d, err
				}
			}
			d.Flow.add(b, t, b.From.Format("Jan ’06"))
		}
	} else {
		for _, b := range buckets(flow.From, flow.To, "day") {
			t, err := store.PeriodTotals(ctx, s.DB, b.From, b.To)
			if err != nil {
				return d, err
			}
			d.Flow.add(b, t, b.From.Format("2 Jan"))
		}
	}
	for m := thisStart; !m.Before(listFrom); m = m.AddDate(0, -1, 0) {
		d.Months = append(d.Months, monthNet{m, byMonth[m.Format("2006-01")]})
	}

	if d.Latest, _, err = store.ListTransactions(ctx, s.DB, store.TxFilter{Limit: 10}); err != nil {
		return d, err
	}
	if d.Coverage, err = store.GetCoverage(ctx, s.DB); err != nil {
		return d, err
	}
	book, err := networth.Load(ctx, s.DB)
	if err != nil {
		return d, err
	}
	d.NetWorth = book.Now(now)
	d.Cards = bankCards(d.NetWorth, u.RequestURI(), false)
	if d.Budgets, err = store.Budgets(ctx, s.DB, now); err != nil {
		return d, err
	}
	d.BudgetTop = d.Budgets.Budgeted()
	if n := len(d.BudgetTop); n > 6 {
		d.BudgetTop, d.BudgetMore = d.BudgetTop[:6], n-6
	}
	d.NetWorthPrev = book.TotalAt(thisStart.AddDate(0, 0, -1).Format(store.DateLayout))
	d.HasData = d.Coverage.Total+d.Coverage.Internal > 0
	return d, nil
}

func (f *flowData) add(b bucket, t store.Totals, label string) {
	f.Labels = append(f.Labels, label)
	f.Income = append(f.Income, float64(t.Income)/100)
	f.Spending = append(f.Spending, float64(t.Spending)/100)
	f.Ranges = append(f.Ranges, [2]string{b.From.Format(store.DateLayout), b.To.AddDate(0, 0, -1).Format(store.DateLayout)})
	f.Totals = append(f.Totals, t)
}

// ---------- Transactions ----------

type txListData struct {
	F           store.TxFilter
	Rows        []txRowData
	Total       int
	Page, Last  int
	Accounts    []store.Account
	Categories  []store.Category
	Tags        []store.Tag
	Types       []string
	Statuses    []string
	QueryNoPage template.URL
	Quick       []quickLink
	Cats        string // a chart's "Other" categories, carried through the filters
}

type quickLink struct {
	Label string
	Href  template.URL
}

// txRowData is what the row/edit partials receive.
type txRowData struct {
	T          store.TxView
	Categories []store.Category
	// The editor only:
	Shares      []store.Share // who owes part of it
	People      []string      // names used before, for the share form
	HalfLeft    string        // half of what isn't shared yet: the share form's hint
	Splits      []store.Split // parts booked to other categories
	AllTags     []store.Tag   // for the tag field's suggestions
	ShareError  string
	SplitError  string
	TagError    string
	AmountError string
}

// editErrors are messages for the editor's parts.
type editErrors struct{ Share, Split, Tag, Amount string }

func parseFilter(q url.Values) store.TxFilter {
	f := store.TxFilter{
		Query:       q.Get("q"),
		From:        q.Get("from"),
		To:          q.Get("to"),
		Status:      q.Get("status"),
		Type:        q.Get("type"),
		Internal:    q.Get("internal"),
		CategoryIDs: parseIDs(q.Get("cats")),
	}
	if k := q.Get("kind"); contains(store.Kinds, k) {
		f.Kind = k
	}
	f.AccountID, _ = strconv.ParseInt(q.Get("account"), 10, 64)
	f.CardOf, _ = strconv.ParseInt(q.Get("card"), 10, 64)
	if c := q.Get("category"); c == "none" {
		f.CategoryID = -1
	} else {
		f.CategoryID, _ = strconv.ParseInt(c, 10, 64)
	}
	f.MerchantID, _ = strconv.ParseInt(q.Get("merchant"), 10, 64)
	f.TagID, _ = strconv.ParseInt(q.Get("tag"), 10, 64)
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
	tags, err := store.TagNames(ctx, s.DB)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := txListData{F: f, Total: total, Page: pg, Last: (total + pageSize - 1) / pageSize,
		Accounts: accs, Categories: cats, Tags: tags, Types: store.Types, Statuses: store.Statuses, Cats: joinIDs(f.CategoryIDs)}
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
	s.renderEdit(w, r, id, editErrors{})
}

// renderEdit shows a transaction's editor, with its shares, splits and tags.
func (s *Server) renderEdit(w http.ResponseWriter, r *http.Request, id int64, errs editErrors) {
	ctx := r.Context()
	d, err := s.loadRow(ctx, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if d.Shares, err = store.SharesOf(ctx, s.DB, id); err != nil {
		s.fail(w, err)
		return
	}
	if d.People, err = store.People(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	if d.Splits, err = store.SplitsOf(ctx, s.DB, id); err != nil {
		s.fail(w, err)
		return
	}
	if d.AllTags, err = store.TagNames(ctx, s.DB); err != nil {
		s.fail(w, err)
		return
	}
	d.ShareError, d.SplitError, d.TagError, d.AmountError = errs.Share, errs.Split, errs.Tag, errs.Amount
	d.HalfLeft = money.Decimal((-d.T.AmountMinor - d.T.SharedMinor) / 2)
	s.renderPartial(w, "txedit", d)
}

// txSave handles the inline edit form: category, note, internal flag,
// "apply to all from this merchant" (which creates a user rule), and the
// amount of a payment seen without one.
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
	// Tags: the ones left ticked, plus any typed (when the form shows them).
	tagsShown := r.Form["tags_shown"] != nil
	tags := append(r.Form["tag"], store.SplitTagList(r.FormValue("new_tags"))...)
	if err := store.CheckTags(tags); tagsShown && err != nil {
		s.renderEdit(w, r, id, editErrors{Tag: upperFirst(err.Error()) + "."})
		return
	}
	if v := strings.TrimSpace(r.FormValue("amount")); v != "" && t.Status == store.StatusMissing && t.AmountMinor == 0 {
		amount, err := money.Parse(v)
		if err != nil || amount <= 0 {
			s.renderEdit(w, r, id, editErrors{Amount: "Type the amount paid, e.g. 3.50."})
			return
		}
		if err := ledger.FillAmount(ctx, s.DB, id, amount); err != nil {
			s.fail(w, err)
			return
		}
	}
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
	if tagsShown {
		if err := store.SetTags(ctx, s.DB, id, tags); err != nil {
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
	bulkDone(w, r, fmt.Sprintf("Recategorized %d transactions", n))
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
			msg += ". The column names in this file aren't known yet — run the inspect tool on it (see docs/STATEMENTS.md) so the parser can be taught this format."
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
