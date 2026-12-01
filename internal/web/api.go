package web

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/store"
)

// ---------- The app's dashboard API: /api/v1/… ----------
//
// The phone app's native screens (PLAN.md section 10.2). Every request
// carries the session token of a fingerprint login as a bearer token. One
// without gets a plain 404, like any path a visitor can't use; one whose token
// is wrong or expired gets 401 {"error":"session"}, so the app locks. Cookies
// aren't read here, so there are no cross-site requests to guard against.
//
// The data comes from the same functions as the web pages. Amounts are minor
// units as stored, days YYYY-MM-DD, times RFC 3339.

// apiPageSize is how many transactions one page of Activity holds.
const apiPageSize = 50

func (s *Server) apiV1() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/meta", s.apiMeta)
	mux.HandleFunc("GET /api/v1/overview", s.apiOverview)
	mux.HandleFunc("GET /api/v1/transactions", s.apiTransactions)
	mux.HandleFunc("GET /api/v1/transactions/{id}", s.apiTransaction)
	mux.HandleFunc("POST /api/v1/logout", s.apiLogout)
	s.apiRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		if _, pattern := mux.Handler(r); pattern == "" || (!ok && !s.NoAuth) {
			http.NotFound(w, r)
			return
		}
		if !s.NoAuth && !s.Auth.Check(r.Context(), token) {
			appError(w, http.StatusUnauthorized, "session", "The session ended: open the app with your fingerprint again.")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func bearerToken(r *http.Request) (string, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return token, ok && token != ""
}

func apiFail(w http.ResponseWriter, err error) {
	log.Printf("api: %v", err)
	appError(w, http.StatusInternalServerError, "server", "Something went wrong on the server: "+err.Error())
}

// apiLogout ends the app's session when it locks.
func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	if token, ok := bearerToken(r); ok {
		if err := s.Auth.Logout(r.Context(), token); err != nil {
			apiFail(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- Meta: what the pickers need ----------

type apiChoice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type apiAccount struct {
	ID       int64  `json:"id"`
	Bank     string `json:"bank"`
	Name     string `json:"name"`
	Number   string `json:"number"` // the end of the account number ("7720")
	Currency string `json:"currency"`
	Type     string `json:"type"`
	Color    string `json:"color"` // its card's colour
}

type apiCategory struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Icon     string `json:"icon"` // a key of the app's icon set
	Color    string `json:"color"`
	ParentID int64  `json:"parent_id,omitempty"`
}

type apiTag struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type apiMeta struct {
	Accounts   []apiAccount  `json:"accounts"`
	Categories []apiCategory `json:"categories"`
	Tags       []apiTag      `json:"tags"`
	People     []string      `json:"people"` // named in shares before
	Currencies []string      `json:"currencies"`
	Types      []apiChoice   `json:"types"`
	Statuses   []string      `json:"statuses"`
	Ranges     []apiChoice   `json:"ranges"`    // the range presets; a month ("2026-07") works too
	FirstDay   string        `json:"first_day"` // the ledger's first day, "" when it's empty
	Today      string        `json:"today"`
}

func (s *Server) apiMeta(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	accs, err := store.Accounts(ctx, s.DB)
	if err != nil {
		apiFail(w, err)
		return
	}
	cats, err := store.Categories(ctx, s.DB)
	if err != nil {
		apiFail(w, err)
		return
	}
	tags, err := store.TagNames(ctx, s.DB)
	if err != nil {
		apiFail(w, err)
		return
	}
	people, err := store.People(ctx, s.DB)
	if err != nil {
		apiFail(w, err)
		return
	}
	first, err := store.FirstTransaction(ctx, s.DB)
	if err != nil {
		apiFail(w, err)
		return
	}
	m := apiMeta{Accounts: []apiAccount{}, Categories: []apiCategory{}, Tags: apiTags(tags), People: people,
		Currencies: nwCurrencies, Statuses: store.Statuses, Today: s.Now().In(store.Tbilisi).Format(store.DateLayout)}
	if m.People == nil {
		m.People = []string{}
	}
	for _, a := range accs {
		color := a.Color
		if color == "" {
			color = bankColor(a.Bank)
		}
		m.Accounts = append(m.Accounts, apiAccount{a.ID, a.Bank, a.Name, a.Number(), a.Currency, a.Type, color})
	}
	for _, c := range cats {
		m.Categories = append(m.Categories, apiCategory{ID: c.ID, Name: c.Name, Kind: c.Kind, Icon: iconID(c.Icon),
			Color: categoryColor(c.Icon), ParentID: c.ParentID.Int64})
	}
	for _, t := range store.Types {
		m.Types = append(m.Types, apiChoice{t, typeLabels[t]})
	}
	for _, p := range presets {
		m.Ranges = append(m.Ranges, apiChoice{p.Value, p.Label})
	}
	if !first.IsZero() {
		m.FirstDay = first.Format(store.DateLayout)
	}
	writeJSON(w, http.StatusOK, m)
}

func apiTags(tags []store.Tag) []apiTag {
	out := make([]apiTag, 0, len(tags))
	for _, t := range tags {
		out = append(out, apiTag{t.ID, t.Name})
	}
	return out
}

// ---------- Overview ----------

type apiTotals struct {
	SpendingMinor int64 `json:"spending_minor"`
	IncomeMinor   int64 `json:"income_minor"`
	Count         int   `json:"count"`
	Unconverted   int   `json:"unconverted"` // foreign payments without a GEL amount yet
}

func toAPITotals(t store.Totals) apiTotals {
	return apiTotals{t.Spending, t.Income, t.Count, t.Unconverted}
}

type apiRange struct {
	Value string `json:"value"` // a preset, a month ("2026-07") or "custom"
	Label string `json:"label"`
	From  string `json:"from"`
	To    string `json:"to"` // inclusive
}

func toAPIRange(p period) apiRange { return apiRange{p.Value, p.Label, p.FromDay(), p.ToDay()} }

type apiNetWorth struct {
	TotalMinor        int64    `json:"total_minor"`
	LastMonthEndMinor int64    `json:"last_month_end_minor"`
	AssetsMinor       int64    `json:"assets_minor"`
	DebtsMinor        int64    `json:"debts_minor"`
	OwedMinor         int64    `json:"owed_minor"` // what people owe you
	NoRate            []string `json:"no_rate"`    // currencies without an NBG rate yet
}

type apiCard struct {
	ID       int64         `json:"id"` // its first account: the colour form's
	Bank     string        `json:"bank"`
	Name     string        `json:"name"`
	Number   string        `json:"number"`
	Color    string        `json:"color"`
	GELMinor int64         `json:"gel_minor"`
	Lines    []apiCardLine `json:"lines"`
}

type apiCardLine struct {
	AccountID    int64  `json:"account_id"` // filters its transactions (card= takes the card's first)
	Currency     string `json:"currency"`
	Known        bool   `json:"known"`
	BalanceMinor int64  `json:"balance_minor"`
	GELMinor     int64  `json:"gel_minor"`
	HasRate      bool   `json:"has_rate"`
	AnchorAt     string `json:"anchor_at"` // when the bank last stated the balance
	Source       string `json:"source"`    // where that came from
	After        int    `json:"after"`     // captures since, not yet in a statement
}

func apiCards(cards []bankCard) []apiCard {
	out := []apiCard{}
	for _, c := range cards {
		ac := apiCard{ID: c.ID, Bank: c.Bank, Name: c.Name, Number: c.Number, Color: c.Color, GELMinor: c.GEL, Lines: []apiCardLine{}}
		for _, l := range c.Lines {
			ac.Lines = append(ac.Lines, apiCardLine{l.AccountID, l.Currency, l.Known, l.Balance, l.GEL, l.HasRate, apiTime(l.AnchorAt), l.Source, l.After})
		}
		out = append(out, ac)
	}
	return out
}

type apiBudget struct {
	CategoryID int64  `json:"category_id"`
	Name       string `json:"name"`
	Icon       string `json:"icon"`
	Color      string `json:"color"`
	LimitMinor int64  `json:"limit_minor"`
	SpentMinor int64  `json:"spent_minor"`
	Percent    int64  `json:"percent"`
}

type apiCategoryTotal struct {
	CategoryID  int64  `json:"category_id"` // 0 = uncategorized
	Name        string `json:"name"`
	Icon        string `json:"icon"`
	Color       string `json:"color"`
	AmountMinor int64  `json:"amount_minor"`
	PrevMinor   int64  `json:"prev_minor"` // over the stretch before
	Count       int    `json:"count"`
}

type apiSpent struct {
	Range        apiRange           `json:"range"`
	TotalMinor   int64              `json:"total_minor"`
	ComparedWith string             `json:"compared_with"` // "the month before"
	Categories   []apiCategoryTotal `json:"categories"`
}

func toAPISpent(b breakdown, comparedWith string) apiSpent {
	s := apiSpent{Range: toAPIRange(b.P), TotalMinor: b.Total, ComparedWith: comparedWith, Categories: []apiCategoryTotal{}}
	for _, c := range b.Rows {
		s.Categories = append(s.Categories, apiCategoryTotal{c.CategoryID, c.Name, iconID(c.Icon), categoryColor(c.Icon), c.Amount, c.Prev, c.Count})
	}
	return s
}

func toAPIBudget(b store.BudgetLine) apiBudget {
	return apiBudget{b.CategoryID, b.Name, iconID(b.Icon), categoryColor(b.Icon), b.Limit, b.Spent, b.Percent()}
}

type apiFlowPoint struct {
	Label         string `json:"label"`
	From          string `json:"from"`
	To            string `json:"to"`
	IncomeMinor   int64  `json:"income_minor"`
	SpendingMinor int64  `json:"spending_minor"`
}

type apiFlow struct {
	Range  apiRange       `json:"range"`
	Points []apiFlowPoint `json:"points"`
}

type apiMonth struct {
	Month         string `json:"month"` // "2026-10"
	IncomeMinor   int64  `json:"income_minor"`
	SpendingMinor int64  `json:"spending_minor"`
}

type apiOverview struct {
	Month          string      `json:"month"` // "2026-10"
	ThisMonth      apiTotals   `json:"this_month"`
	LastMonth      apiTotals   `json:"last_month"`
	LastMonthSoFar apiTotals   `json:"last_month_so_far"` // up to the same day
	YearAgoMinor   *int64      `json:"year_ago_minor"`    // spent this month a year ago, to the same day; null before the ledger
	NetWorth       apiNetWorth `json:"net_worth"`
	Cards          []apiCard   `json:"cards"`
	Budgets        []apiBudget `json:"budgets"` // the fullest few
	BudgetsMore    int         `json:"budgets_more"`
	BudgetDaysLeft int         `json:"budget_days_left"`
	Spent          apiSpent    `json:"spent"`
	Flow           apiFlow     `json:"flow"`
	Months         []apiMonth  `json:"months"` // newest first
	Latest         []apiTx     `json:"latest"`
	Uncategorized  int         `json:"uncategorized"`
	HasData        bool        `json:"has_data"`
}

// apiOverview is the Overview. Like the page, it takes each card's range as
// spent=… and flow=… (with spent_from/spent_to for "custom").
func (s *Server) apiOverview(w http.ResponseWriter, r *http.Request) {
	d, err := s.overviewPage(r.Context(), r.URL)
	if err != nil {
		apiFail(w, err)
		return
	}
	o := apiOverview{
		Month: d.MonthFrom[:7], ThisMonth: toAPITotals(d.This), LastMonth: toAPITotals(d.Prev), LastMonthSoFar: toAPITotals(d.PrevSamePoint),
		NetWorth: apiNetWorth{d.NetWorth.Total, d.NetWorthPrev, d.NetWorth.Assets, d.NetWorth.Debts, d.NetWorth.Owed, d.NetWorth.NoRate},
		Cards:    apiCards(d.Cards), Budgets: []apiBudget{}, BudgetsMore: d.BudgetMore, BudgetDaysLeft: d.Budgets.DaysLeft,
		Spent: toAPISpent(d.Spent, d.PrevLabel),
		Flow:  apiFlow{Range: toAPIRange(d.FlowCtl.P), Points: []apiFlowPoint{}}, Months: []apiMonth{},
		Latest: apiTxs(d.Latest), Uncategorized: d.Coverage.Uncategorized, HasData: d.HasData,
	}
	if o.NetWorth.NoRate == nil {
		o.NetWorth.NoRate = []string{}
	}
	if d.YearAgoLabel != "" {
		o.YearAgoMinor = &d.YearAgo
	}
	for _, b := range d.BudgetTop {
		o.Budgets = append(o.Budgets, toAPIBudget(b))
	}
	for i, t := range d.Flow.Totals {
		o.Flow.Points = append(o.Flow.Points, apiFlowPoint{d.Flow.Labels[i], d.Flow.Ranges[i][0], d.Flow.Ranges[i][1], t.Income, t.Spending})
	}
	for _, m := range d.Months {
		o.Months = append(o.Months, apiMonth{m.Month.Format("2006-01"), m.Income, m.Spending})
	}
	writeJSON(w, http.StatusOK, o)
}

// ---------- Transactions ----------

type apiTx struct {
	ID               int64    `json:"id"`
	OccurredAt       string   `json:"occurred_at"`
	Payee            string   `json:"payee"` // the merchant, the other party, or the kind of payment
	Description      string   `json:"description"`
	AmountMinor      int64    `json:"amount_minor"` // signed: spending is negative
	Currency         string   `json:"currency"`
	AmountMissing    bool     `json:"amount_missing"`           // seen without an amount: one to fill in
	GELMinor         *int64   `json:"gel_minor,omitempty"`      // a foreign amount in GEL, once converted
	OriginalMinor    *int64   `json:"original_minor,omitempty"` // what was charged before conversion
	OriginalCurrency string   `json:"original_currency,omitempty"`
	OwnMinor         *int64   `json:"own_minor,omitempty"` // your part, when people owe part of it
	AccountID        int64    `json:"account_id"`
	Account          string   `json:"account"`
	Bank             string   `json:"bank"`
	CardLast4        string   `json:"card_last4,omitempty"`
	Type             string   `json:"type"`
	Status           string   `json:"status"`
	Internal         bool     `json:"internal"` // an own transfer: not spending or income
	CategoryID       int64    `json:"category_id"`
	Category         string   `json:"category"`
	CategoryOrigin   string   `json:"category_origin"` // "ai" is a suggestion to confirm
	Icon             string   `json:"icon"`
	Color            string   `json:"color"`
	MerchantID       int64    `json:"merchant_id"`
	Note             string   `json:"note"`
	Tags             []apiTag `json:"tags"`
	SplitCategories  []string `json:"split_categories"` // other categories part of it is booked to
}

func toAPITx(t store.TxView) apiTx {
	a := apiTx{
		ID: t.ID, OccurredAt: apiTime(t.OccurredAt), Payee: payee(t), Description: t.Description,
		AmountMinor: t.AmountMinor, Currency: t.Currency, AmountMissing: t.Status == store.StatusMissing && t.AmountMinor == 0,
		AccountID: t.AccountID, Account: t.AccountLabel, Bank: t.Bank, CardLast4: t.CardLast4, Type: t.Type, Status: t.Status,
		Internal: t.IsInternalTransfer, CategoryID: t.CategoryID.Int64, Category: t.CategoryName, CategoryOrigin: t.CategoryOrigin,
		Icon: iconID(t.CategoryIcon), Color: categoryColor(t.CategoryIcon), MerchantID: t.MerchantID.Int64, Note: t.Note,
		Tags: apiTags(t.Tags), SplitCategories: t.SplitCats,
	}
	if t.IsInternalTransfer && t.CategoryName == "" {
		a.Icon, a.Color = iconID("arrows"), categoryColor("arrows")
	}
	if t.Currency != "GEL" && t.AmountGELMinor.Valid {
		a.GELMinor = &t.AmountGELMinor.Int64
	}
	if t.OriginalCurrency.Valid {
		a.OriginalMinor, a.OriginalCurrency = &t.OriginalAmountMinor.Int64, t.OriginalCurrency.String
	}
	if t.SharedMinor != 0 {
		own := t.OwnAmount()
		a.OwnMinor = &own
	}
	if a.SplitCategories == nil {
		a.SplitCategories = []string{}
	}
	return a
}

func apiTxs(rows []store.TxView) []apiTx {
	out := make([]apiTx, 0, len(rows))
	for _, t := range rows {
		out = append(out, toAPITx(t))
	}
	return out
}

// payee is what a transaction row is titled with, as the page's "payee".
func payee(t store.TxView) string {
	switch {
	case t.MerchantName != "":
		return t.MerchantName
	case t.Counterparty != "":
		return t.Counterparty
	}
	return typeLabels[t.Type]
}

// apiTime is a stored time (Tbilisi, no zone) in RFC 3339.
func apiTime(stored string) string {
	t, err := store.ParseTime(stored)
	if err != nil {
		return stored
	}
	return t.Format(time.RFC3339)
}

type apiTxPage struct {
	Rows  []apiTx `json:"rows"`
	Total int     `json:"total"`
	Page  int     `json:"page"`
	Pages int     `json:"pages"`
}

// apiTransactions is Activity: the Transactions page's filters (q, from, to,
// account, category, tag, status, …) and page=N, newest first.
func (s *Server) apiTransactions(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := parseFilter(q)
	pg, _ := strconv.Atoi(q.Get("page"))
	if pg < 1 {
		pg = 1
	}
	f.Limit, f.Offset = apiPageSize, (pg-1)*apiPageSize
	rows, total, err := store.ListTransactions(r.Context(), s.DB, f)
	if err != nil {
		apiFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiTxPage{Rows: apiTxs(rows), Total: total, Page: pg, Pages: (total + apiPageSize - 1) / apiPageSize})
}

type apiSplit struct {
	ID          int64  `json:"id"`
	CategoryID  int64  `json:"category_id"`
	Category    string `json:"category"`
	Icon        string `json:"icon"`
	Color       string `json:"color"`
	AmountMinor int64  `json:"amount_minor"` // signed like the payment
}

type apiShare struct {
	ID          int64  `json:"id"`
	Person      string `json:"person"`
	AmountMinor int64  `json:"amount_minor"` // positive, in the payment's currency
	Status      string `json:"status"`
}

type apiTxDetail struct {
	apiTx
	Merchant     string     `json:"merchant"`
	Counterparty string     `json:"counterparty"`
	Sources      string     `json:"sources"` // where it was seen: "statement, SMS"
	Splits       []apiSplit `json:"splits"`
	Shares       []apiShare `json:"shares"`
}

// apiTransaction is one payment with its splits and shares.
func (s *Server) apiTransaction(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		appError(w, http.StatusNotFound, "not_found", "No such transaction.")
		return
	}
	d, err := s.txDetail(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		appError(w, http.StatusNotFound, "not_found", "No such transaction.")
		return
	} else if err != nil {
		apiFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// txDetail is a transaction as its details screen shows it; the editor's
// forms answer with it too.
func (s *Server) txDetail(ctx context.Context, id int64) (apiTxDetail, error) {
	t, err := store.GetTxView(ctx, s.DB, id)
	if err != nil {
		return apiTxDetail{}, err
	}
	splits, err := store.SplitsOf(ctx, s.DB, id)
	if err != nil {
		return apiTxDetail{}, err
	}
	shares, err := store.SharesOf(ctx, s.DB, id)
	if err != nil {
		return apiTxDetail{}, err
	}
	d := apiTxDetail{apiTx: toAPITx(t), Merchant: t.MerchantName, Counterparty: t.Counterparty, Sources: store.SourceLabel(t.Sources),
		Splits: []apiSplit{}, Shares: []apiShare{}}
	for _, sp := range splits {
		d.Splits = append(d.Splits, apiSplit{sp.ID, sp.CategoryID, sp.CategoryName, iconID(sp.CategoryIcon), categoryColor(sp.CategoryIcon), sp.Minor})
	}
	for _, sh := range shares {
		d.Shares = append(d.Shares, apiShare{sh.ID, sh.Person, sh.Minor, sh.Status})
	}
	return d, nil
}
