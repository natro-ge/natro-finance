package web

import (
	"math"
	"net/http"
	"time"

	"tuxa.ge/finance/internal/store"
)

// apiViews turn a page's template data into the app's JSON (apiweb.go), by
// template name. Amounts are minor units; days YYYY-MM-DD; times RFC 3339.
var apiViews map[string]func(s *Server, r *http.Request, d any) (any, error)

func init() {
	apiViews = map[string]func(s *Server, r *http.Request, d any) (any, error){
		"budgets":       apiBudgetsView,
		"networth":      apiNetWorthView,
		"subscriptions": apiSubscriptionsView,
		"owed":          apiOwedView,
		"goals":         apiGoalsView,
		"report":        apiReportView,
		"import":        apiImportView,
		"health":        apiHealthView,
		"rules":         apiRulesView,
		"categories":    apiCategoriesView,
		"tags":          apiTagsView,
		"tag":           apiTagView,
		"trends":        apiTrendsView,
		"merchant":      apiMerchantView,
		"devices":       apiDevicesView,
		"settings":      apiSettingsView,
		"setup":         apiSetupView,
	}
}

// toMinor is a chart value (whole units, as Chart.js takes them) in minor units.
func toMinor(v float64) int64 { return int64(math.Round(v * 100)) }

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// ---------- Shared pieces ----------

type apiBar struct {
	Label       string `json:"label"`
	Title       string `json:"title"`
	AmountMinor int64  `json:"amount_minor"`
	From        string `json:"from"`
	To          string `json:"to"`
}

type apiBars struct {
	Unit     string   `json:"unit"` // day, week, month
	Bars     []apiBar `json:"bars"`
	AvgMinor int64    `json:"avg_minor"` // per bar; 0 = no average line
}

func toAPIBars(c barChart) apiBars {
	b := apiBars{Unit: c.Unit, Bars: []apiBar{}, AvgMinor: toMinor(c.Avg)}
	for i, v := range c.Values {
		b.Bars = append(b.Bars, apiBar{c.Labels[i], c.Titles[i], toMinor(v), c.Ranges[i][0], c.Ranges[i][1]})
	}
	return b
}

type apiMerchantTotal struct {
	MerchantID  int64  `json:"merchant_id"`
	Name        string `json:"name"`
	AmountMinor int64  `json:"amount_minor"`
	Count       int    `json:"count"`
}

func toAPIMerchants(ms []store.MerchantTotal) []apiMerchantTotal {
	out := []apiMerchantTotal{}
	for _, m := range ms {
		out = append(out, apiMerchantTotal{m.MerchantID, m.Name, m.Amount, m.Count})
	}
	return out
}

func rowsTx(rows []txRowData) []apiTx {
	out := []apiTx{}
	for _, r := range rows {
		out = append(out, toAPITx(r.T))
	}
	return out
}

func apiDay(stored string) string {
	if len(stored) >= 10 {
		return stored[:10]
	}
	return stored
}

// ---------- Budgets ----------

type apiBudgetLine struct {
	CategoryID     int64  `json:"category_id"`
	Name           string `json:"name"`
	Icon           string `json:"icon"`
	Color          string `json:"color"`
	LimitMinor     int64  `json:"limit_minor"` // 0 = no budget
	SpentMinor     int64  `json:"spent_minor"`
	LastMonthMinor int64  `json:"last_month_minor"`
	AverageMinor   int64  `json:"average_minor"`
	Percent        int64  `json:"percent"`
}

type apiBudgetHistory struct {
	CategoryID int64   `json:"category_id"`
	Name       string  `json:"name"`
	Icon       string  `json:"icon"`
	Color      string  `json:"color"`
	LimitMinor int64   `json:"limit_minor"`
	Values     []int64 `json:"values"` // spent per month, oldest first
}

type apiBudgetsPage struct {
	Month         string             `json:"month"` // "October"
	LimitMinor    int64              `json:"limit_minor"`
	SpentMinor    int64              `json:"spent_minor"`
	PaceMinor     int64              `json:"pace_minor"` // what an even spread would have spent by today
	DaysLeft      int                `json:"days_left"`
	AverageMonths int                `json:"average_months"`
	Lines         []apiBudgetLine    `json:"lines"` // every spending category
	HistoryMonths []string           `json:"history_months"`
	History       []apiBudgetHistory `json:"history"`
}

func apiBudgetsView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(budgetsData)
	p := apiBudgetsPage{Month: d.Month, LimitMinor: d.Limit, SpentMinor: d.Spent, PaceMinor: d.Pace, DaysLeft: d.M.DaysLeft,
		AverageMonths: d.M.Months, Lines: []apiBudgetLine{}, HistoryMonths: orEmpty(d.HistMonths), History: []apiBudgetHistory{}}
	for _, l := range d.M.Lines {
		p.Lines = append(p.Lines, apiBudgetLine{l.CategoryID, l.Name, iconID(l.Icon), categoryColor(l.Icon), l.Limit, l.Spent, l.LastMonth, l.Average, l.Percent()})
	}
	for _, h := range d.History {
		p.History = append(p.History, apiBudgetHistory{h.CategoryID, h.Name, iconID(h.Icon), categoryColor(h.Icon), h.Limit, h.Values})
	}
	return p, nil
}

// ---------- Net worth and cash ----------

type apiPoint struct {
	Day        string `json:"day"`
	TotalMinor int64  `json:"total_minor"`
}

type apiItem struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // asset or debt
	Currency   string     `json:"currency"`
	ValueMinor int64      `json:"value_minor"` // positive, also for debts
	Date       string     `json:"date"`
	GELMinor   int64      `json:"gel_minor"` // signed: debts negative
	HasRate    bool       `json:"has_rate"`
	Values     []apiPoint `json:"values"` // its history, oldest first
}

type apiNetWorthPage struct {
	TotalMinor      int64      `json:"total_minor"`
	AssetsMinor     int64      `json:"assets_minor"`
	DebtsMinor      int64      `json:"debts_minor"`
	OwedMinor       int64      `json:"owed_minor"`
	MonthStartMinor int64      `json:"month_start_minor"` // at the end of last month
	MonthLabel      string     `json:"month_label"`       // that day: "30 Sep"
	NoRate          []string   `json:"no_rate"`
	Range           apiRange   `json:"range"`
	Chart           []apiPoint `json:"chart"`
	MonthEnds       []apiPoint `json:"month_ends"` // newest first
	Cards           []apiCard  `json:"cards"`
	Items           []apiItem  `json:"items"`
	CashOn          bool       `json:"cash_on"` // the cash wallet was started with a count
	CashCards       []apiCard  `json:"cash_cards"`
	Currencies      []string   `json:"currencies"`
	Today           string     `json:"today"`
}

func apiNetWorthView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(networthData)
	p := apiNetWorthPage{TotalMinor: d.S.Total, AssetsMinor: d.S.Assets, DebtsMinor: d.S.Debts, OwedMinor: d.S.Owed,
		MonthStartMinor: d.MonthStart, MonthLabel: d.MonthLabel, NoRate: orEmpty(d.S.NoRate), Range: toAPIRange(d.Ctl.P),
		Chart: []apiPoint{}, MonthEnds: []apiPoint{}, Cards: apiCards(d.Cards), Items: []apiItem{},
		CashOn: d.Cash.On, CashCards: apiCards(d.Cash.Cards), Currencies: d.Currencies, Today: d.Today}
	for i, day := range d.Chart.Days {
		p.Chart = append(p.Chart, apiPoint{day, toMinor(d.Chart.Values[i])})
	}
	for _, pt := range d.Points {
		p.MonthEnds = append(p.MonthEnds, apiPoint{pt.Date, pt.Total})
	}
	for _, it := range d.S.Items {
		ai := apiItem{ID: it.ID, Name: it.Name, Kind: it.Kind, Currency: it.Currency, ValueMinor: it.Value, Date: it.Date,
			GELMinor: it.GEL, HasRate: it.HasRate, Values: []apiPoint{}}
		for _, mv := range it.Values {
			ai.Values = append(ai.Values, apiPoint{mv.Date, mv.Minor})
		}
		p.Items = append(p.Items, ai)
	}
	return p, nil
}

// ---------- Subscriptions ----------

type apiRecurring struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	MerchantID      int64  `json:"merchant_id"`
	CategoryID      int64  `json:"category_id"`
	Category        string `json:"category"`
	Icon            string `json:"icon"`
	Color           string `json:"color"`
	AmountMinor     int64  `json:"amount_minor"` // typical charge, positive
	Currency        string `json:"currency"`
	AmountGELMinor  int64  `json:"amount_gel_minor"`
	Varies          bool   `json:"varies"` // a bill whose amount changes
	Period          string `json:"period"` // weekly, monthly, quarterly, yearly
	Charges         int    `json:"charges"`
	FirstSeen       string `json:"first_seen"`
	LastSeen        string `json:"last_seen"`
	NextExpected    string `json:"next_expected"`
	DaysUntil       int    `json:"days_until"` // negative once due
	MonthlyGELMinor int64  `json:"monthly_gel_minor"`
	Status          string `json:"status"` // candidate, confirmed, dismissed
}

func toAPIRecurring(rc store.Recurring, now time.Time) apiRecurring {
	return apiRecurring{rc.ID, rc.Name, rc.MerchantID.Int64, rc.CategoryID.Int64, rc.CategoryName, iconID(rc.CategoryIcon),
		categoryColor(rc.CategoryIcon), rc.Amount, rc.Currency, rc.AmountGEL, rc.AmountVaries, rc.Period, rc.Charges,
		rc.FirstSeen, rc.LastSeen, rc.NextExpected, rc.DaysUntil(now), rc.MonthlyGEL(), rc.Status}
}

func toAPIRecurrings(list []store.Recurring, now time.Time) []apiRecurring {
	out := []apiRecurring{}
	for _, rc := range list {
		out = append(out, toAPIRecurring(rc, now))
	}
	return out
}

type apiSubsPage struct {
	Confirmed    []apiRecurring `json:"confirmed"`
	Candidates   []apiRecurring `json:"candidates"`
	Dismissed    []apiRecurring `json:"dismissed"`
	MonthlyMinor int64          `json:"monthly_minor"` // confirmed, GEL per month
	NextID       int64          `json:"next_id"`       // the next confirmed charge, 0 = none
}

func apiSubscriptionsView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(subsData)
	p := apiSubsPage{Confirmed: toAPIRecurrings(d.Confirmed, d.Now), Candidates: toAPIRecurrings(d.Candidates, d.Now),
		Dismissed: toAPIRecurrings(d.Dismissed, d.Now), MonthlyMinor: d.Monthly}
	if d.Next != nil {
		p.NextID = d.Next.ID
	}
	return p, nil
}

// ---------- Owed to you ----------

type apiShareFull struct {
	ID            int64  `json:"id"`
	TransactionID int64  `json:"transaction_id"`
	Person        string `json:"person"`
	AmountMinor   int64  `json:"amount_minor"` // positive, in the payment's currency
	Currency      string `json:"currency"`
	Status        string `json:"status"` // open, paid, forgiven
	OccurredAt    string `json:"occurred_at"`
	Payee         string `json:"payee"`
	PaymentMinor  int64  `json:"payment_minor"` // the whole payment (negative)
	GELMinor      int64  `json:"gel_minor"`
	InCash        bool   `json:"in_cash"`
	SettledAt     string `json:"settled_at"`
}

func toAPIShares(list []store.Share) []apiShareFull {
	out := []apiShareFull{}
	for _, sh := range list {
		out = append(out, apiShareFull{sh.ID, sh.TransactionID, sh.Person, sh.Minor, sh.Currency, sh.Status, apiTime(sh.OccurredAt),
			sh.Payee, sh.PaymentMinor, sh.GEL, sh.InCash, apiTime(sh.SettledAt.String)})
	}
	return out
}

type apiCandidate struct {
	apiTx
	NameMatch bool    `json:"name_match"`
	Covers    []int64 `json:"covers"` // the shares its amount pays back exactly
}

type apiOwedPerson struct {
	Person     string         `json:"person"`
	GELMinor   int64          `json:"gel_minor"`
	Shares     []apiShareFull `json:"shares"`
	Candidates []apiCandidate `json:"candidates"` // payments that look like repayments
}

type apiOwedPage struct {
	People     []apiOwedPerson `json:"people"`
	TotalMinor int64           `json:"total_minor"`
	Settled    []apiShareFull  `json:"settled"`
	WalletOn   bool            `json:"wallet_on"`
}

func apiOwedView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(owedData)
	p := apiOwedPage{People: []apiOwedPerson{}, TotalMinor: d.Total, Settled: toAPIShares(d.Settled), WalletOn: d.WalletOn}
	for _, op := range d.People {
		ap := apiOwedPerson{Person: op.Person, GELMinor: op.GEL, Shares: toAPIShares(op.Shares), Candidates: []apiCandidate{}}
		for _, c := range op.Candidates {
			ap.Candidates = append(ap.Candidates, apiCandidate{toAPITx(c.TxView), c.NameMatch, orEmpty(c.Covers)})
		}
		p.People = append(p.People, ap)
	}
	return p, nil
}

// ---------- Goals ----------

type apiGoalLink struct {
	Value    string `json:"value"` // "a12" an account, "i3" a hand-added item
	Label    string `json:"label"`
	Currency string `json:"currency"`
}

type apiGoalChart struct {
	Labels      []string `json:"labels"`
	Values      []*int64 `json:"values"` // up to today
	Plan        []*int64 `json:"plan"`   // start → target, when dated
	TargetMinor int64    `json:"target_minor"`
}

type apiGoal struct {
	ID            int64        `json:"id"`
	Name          string       `json:"name"`
	TargetMinor   int64        `json:"target_minor"`
	Currency      string       `json:"currency"`
	TargetDate    string       `json:"target_date"`
	StartDate     string       `json:"start_date"`
	Archived      bool         `json:"archived"`
	Links         []string     `json:"links"` // values of goal_links it follows
	CurrentMinor  int64        `json:"current_minor"`
	StartMinor    int64        `json:"start_minor"`
	SavedMinor    int64        `json:"saved_minor"`
	LeftMinor     int64        `json:"left_minor"`
	Percent       int          `json:"percent"`
	Reached       bool         `json:"reached"`
	NoRate        bool         `json:"no_rate"`
	DaysLeft      int          `json:"days_left"`
	PerMonthMinor int64        `json:"per_month_minor"`
	ExpectedMinor int64        `json:"expected_minor"`
	PaceMinor     int64        `json:"pace_minor"`
	ETA           string       `json:"eta"`    // when the pace reaches the target, "" if not
	Status        string       `json:"status"` // reached, on track, behind, "" without a date
	Chart         apiGoalChart `json:"chart"`
}

type apiGoalsPage struct {
	Goals      []apiGoal     `json:"goals"`
	Archived   []apiGoal     `json:"archived"`
	Links      []apiGoalLink `json:"links"` // what a goal can follow
	Currencies []string      `json:"currencies"`
	Today      string        `json:"today"`
}

func toAPIGoal(v goalView) apiGoal {
	g := v.GoalProgress
	a := apiGoal{ID: g.ID, Name: g.Name, TargetMinor: g.TargetMinor, Currency: g.Currency, TargetDate: g.TargetDate,
		StartDate: g.StartDate, Archived: g.Archived, Links: []string{}, CurrentMinor: g.Current, StartMinor: g.Start,
		SavedMinor: g.Saved, LeftMinor: g.Left, Percent: g.Percent, Reached: g.Reached, NoRate: g.NoRate, DaysLeft: g.DaysLeft,
		PerMonthMinor: g.PerMonth, ExpectedMinor: g.Expected, PaceMinor: g.Pace, Status: g.Status(),
		Chart: apiGoalChart{Labels: orEmpty(g.Chart.Labels), Values: minors(g.Chart.Values), Plan: minors(g.Chart.Plan), TargetMinor: toMinor(g.Chart.Target)}}
	if !g.ETA.IsZero() {
		a.ETA = g.ETA.Format(store.DateLayout)
	}
	for _, l := range v.Links {
		a.Links = append(a.Links, l.Value())
	}
	return a
}

func minors(vs []*float64) []*int64 {
	out := []*int64{}
	for _, v := range vs {
		if v == nil {
			out = append(out, nil)
			continue
		}
		m := toMinor(*v)
		out = append(out, &m)
	}
	return out
}

func apiGoalsView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(goalsData)
	p := apiGoalsPage{Goals: []apiGoal{}, Archived: []apiGoal{}, Links: []apiGoalLink{}, Currencies: d.New.Currencies, Today: d.New.Today}
	for _, g := range d.Goals {
		p.Goals = append(p.Goals, toAPIGoal(g))
	}
	for _, g := range d.Archived {
		p.Archived = append(p.Archived, toAPIGoal(g))
	}
	for _, l := range d.New.Links {
		p.Links = append(p.Links, apiGoalLink{l.Value(), l.Label, l.Currency})
	}
	return p, nil
}

// ---------- Monthly report ----------

type apiReportCat struct {
	apiCategoryTotal
	HasPrev bool  `json:"has_prev"`
	Share   int64 `json:"share"` // percent of the month's spending
}

type apiReportDay struct {
	Day         int    `json:"day"`
	AmountMinor int64  `json:"amount_minor"`
	Weekend     bool   `json:"weekend"`
	From        string `json:"from"`
}

type apiReportGoal struct {
	Name         string `json:"name"`
	Currency     string `json:"currency"`
	CurrentMinor int64  `json:"current_minor"`
	TargetMinor  int64  `json:"target_minor"`
	SavedMinor   int64  `json:"saved_minor"`
	Percent      int    `json:"percent"`
	Status       string `json:"status"`
}

type apiPersonOwed struct {
	Person   string `json:"person"`
	GELMinor int64  `json:"gel_minor"`
}

type apiReportPage struct {
	Month          string             `json:"month"` // "2026-09"
	Prev           string             `json:"prev"`  // neighbouring months with a report, "" none
	Next           string             `json:"next"`
	Partial        bool               `json:"partial"` // the month isn't over yet
	Totals         apiTotals          `json:"totals"`
	PrevTotals     apiTotals          `json:"prev_totals"`
	PrevLabel      string             `json:"prev_label"`
	YearAgoMinor   *int64             `json:"year_ago_minor"`
	AvgMinor       int64              `json:"avg_minor"`
	AvgMonths      int                `json:"avg_months"`
	SavedMinor     int64              `json:"saved_minor"`
	SavedPct       int64              `json:"saved_pct"`
	HasIncome      bool               `json:"has_income"`
	Categories     []apiReportCat     `json:"categories"`
	Income         []apiCategoryTotal `json:"income"`
	Merchants      []apiMerchantTotal `json:"merchants"`
	Largest        []apiTx            `json:"largest"`
	Days           []apiReportDay     `json:"days"`
	MaxDayMinor    int64              `json:"max_day_minor"`
	Budgets        []apiBudget        `json:"budgets"`
	BudgetsKept    int                `json:"budgets_kept"`
	Subscriptions  []apiRecurring     `json:"subscriptions"`
	SubsMonthly    int64              `json:"subs_monthly_minor"`
	HasNetWorth    bool               `json:"has_net_worth"`
	NetWorthStart  int64              `json:"net_worth_start_minor"`
	NetWorthEnd    int64              `json:"net_worth_end_minor"`
	Goals          []apiReportGoal    `json:"goals"`
	Owed           []apiPersonOwed    `json:"owed"`
	OwedTotalMinor int64              `json:"owed_total_minor"`
}

func apiReportView(s *Server, _ *http.Request, v any) (any, error) {
	d := v.(reportData)
	p := apiReportPage{Month: d.Key, Prev: d.Prev, Next: d.Next, Partial: d.Partial, Totals: toAPITotals(d.Tot), PrevTotals: toAPITotals(d.PrevTot),
		PrevLabel: d.PrevLabel, AvgMinor: d.Avg, AvgMonths: d.AvgMonths, SavedMinor: d.Saved, SavedPct: d.SavedPct, HasIncome: d.HasIncome,
		Categories: []apiReportCat{}, Income: []apiCategoryTotal{}, Merchants: toAPIMerchants(d.Merchants), Largest: apiTxs(d.Largest),
		Days: []apiReportDay{}, MaxDayMinor: d.MaxDay, Budgets: []apiBudget{}, BudgetsKept: d.BudgetsKept,
		Subscriptions: toAPIRecurrings(d.Subs, s.Now().In(store.Tbilisi)), SubsMonthly: d.SubsMonthly, HasNetWorth: d.HasNW,
		NetWorthStart: d.NWStart, NetWorthEnd: d.NWEnd, Goals: []apiReportGoal{}, Owed: []apiPersonOwed{}, OwedTotalMinor: d.OwedTotal}
	if d.HasYearAgo {
		p.YearAgoMinor = &d.YearAgo
	}
	for _, c := range d.Cats {
		p.Categories = append(p.Categories, apiReportCat{apiCategoryTotal{c.CategoryID, c.Name, iconID(c.Icon), categoryColor(c.Icon),
			c.Amount, c.Prev, c.Count}, c.HasPrev, c.Share})
	}
	for _, c := range d.Income {
		p.Income = append(p.Income, apiCategoryTotal{c.CategoryID, c.Name, iconID(c.Icon), categoryColor(c.Icon), c.Amount, 0, c.Count})
	}
	for _, day := range d.Days {
		p.Days = append(p.Days, apiReportDay{day.Day, day.Amount, day.Weekend, day.From})
	}
	for _, b := range d.Budgets {
		p.Budgets = append(p.Budgets, toAPIBudget(b))
	}
	for _, g := range d.Goals {
		p.Goals = append(p.Goals, apiReportGoal{g.Name, g.Currency, g.Current, g.TargetMinor, g.Saved, g.Percent, g.Status()})
	}
	for _, o := range d.Owed {
		p.Owed = append(p.Owed, apiPersonOwed{o.Person, o.GEL})
	}
	return p, nil
}

// ---------- Import ----------

type apiImportRecord struct {
	ID         int64  `json:"id"`
	Filename   string `json:"filename"`
	Bank       string `json:"bank"`
	ImportedAt string `json:"imported_at"`
	PeriodFrom string `json:"period_from"`
	PeriodTo   string `json:"period_to"`
	Total      int    `json:"total"`
	New        int    `json:"new"`
	Matched    int    `json:"matched"`
	Dupe       int    `json:"dupe"`
	Failed     int    `json:"failed"`
}

type apiPreviewRow struct {
	Date        string `json:"date"`
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
	Description string `json:"description"`
	Payee       string `json:"payee"`
	Category    string `json:"category"`
	Duplicate   bool   `json:"duplicate"` // imported before
	Matches     bool   `json:"matches"`   // confirms a payment captured in real time
}

type apiStatement struct {
	Bank       string   `json:"bank"`
	Filename   string   `json:"filename"`
	PeriodFrom string   `json:"period_from"`
	PeriodTo   string   `json:"period_to"`
	Rows       int      `json:"rows"`
	Errors     int      `json:"errors"` // lines that couldn't be read
	Warnings   []string `json:"warnings"`
}

type apiImportResult struct {
	Bank           string `json:"bank"`
	Total          int    `json:"total"`
	New            int    `json:"new"`
	Matched        int    `json:"matched"`
	Duplicates     int    `json:"duplicates"`
	Failed         int    `json:"failed"`
	Uncategorized  int    `json:"uncategorized"`
	InternalMarked int    `json:"internal_marked"`
	PeriodFrom     string `json:"period_from"`
	PeriodTo       string `json:"period_to"`
}

type apiImportPage struct {
	Recent []apiImportRecord `json:"recent"`
	Error  string            `json:"error"`
	// After an upload: the preview, and the token that confirms it.
	Token     string          `json:"token"`
	Statement *apiStatement   `json:"statement"`
	Preview   []apiPreviewRow `json:"preview"` // the first rows
	Counts    struct {
		New       int `json:"new"`
		Duplicate int `json:"duplicate"`
		Matches   int `json:"matches"`
		Uncat     int `json:"uncategorized"`
	} `json:"counts"`
	// After confirming.
	Result *apiImportResult `json:"result"`
	FXNote string           `json:"fx_note"`
}

func apiImportView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(importData)
	p := apiImportPage{Recent: []apiImportRecord{}, Error: d.Error, Token: d.Token, Preview: []apiPreviewRow{}, FXNote: d.FXNote}
	for _, im := range d.Recent {
		p.Recent = append(p.Recent, apiImportRecord{im.ID, im.Filename, im.Bank, apiTime(im.ImportedAt), im.PeriodFrom.String, im.PeriodTo.String,
			im.Total, im.New, im.Matched, im.Dupe, im.Failed})
	}
	if st := d.St; st != nil {
		p.Statement = &apiStatement{st.Bank, st.Filename, apiDate(st.PeriodFrom), apiDate(st.PeriodTo), len(st.Rows), len(st.Errors), orEmpty(st.Warnings)}
	}
	for _, row := range d.Preview {
		payee := row.Normalized
		if payee == "" {
			payee = row.Counterparty
		}
		p.Preview = append(p.Preview, apiPreviewRow{apiDate(row.Date), row.Amount, row.Currency, row.Description, payee, row.Category,
			row.Duplicate, row.MatchesID != 0})
	}
	p.Counts.New, p.Counts.Duplicate, p.Counts.Matches, p.Counts.Uncat = d.Counts.New, d.Counts.Dupe, d.Counts.Match, d.Counts.Uncat
	if res := d.Result; res != nil {
		p.Result = &apiImportResult{res.Bank, res.Total, res.New, res.Matched, res.Duplicates, res.Failed, res.Uncategorized,
			res.InternalMarked, apiDate(res.PeriodFrom), apiDate(res.PeriodTo)}
	}
	return p, nil
}

// apiDate is a time's day, "" for none.
func apiDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(store.DateLayout)
}

// ---------- Health ----------

type apiSource struct {
	Source  string `json:"source"`
	Name    string `json:"name"`
	Last    string `json:"last"` // newest message, "" if never
	Parsed  int    `json:"parsed"`
	Failed  int    `json:"failed"`
	Pending int    `json:"pending"`
	Ignored int    `json:"ignored"`
}

type apiFailed struct {
	ID         int64  `json:"id"`
	ReceivedAt string `json:"received_at"`
	Source     string `json:"source"`
	Error      string `json:"error"`
	Body       string `json:"body"`
}

type apiCompare struct {
	Source    string `json:"source"`
	Name      string `json:"name"`
	Both      int    `json:"both"`
	TokenOnly int    `json:"token_only"` // MacroDroid only
	AppOnly   int    `json:"app_only"`
}

type apiHealthPage struct {
	IngestOn     bool              `json:"ingest_on"`
	TokenOn      bool              `json:"token_on"`
	BotOn        bool              `json:"bot_on"`
	Sources      []apiSource       `json:"sources"`
	Failed       []apiFailed       `json:"failed"`
	Missing      []apiTx           `json:"missing"`     // waiting for an amount
	OldPending   []apiTx           `json:"old_pending"` // no statement has confirmed them in a week
	LastImports  map[string]string `json:"last_imports"`
	BackupOn     bool              `json:"backup_on"`
	LastBackup   string            `json:"last_backup"`
	BackupLate   bool              `json:"backup_late"`
	Compare      []apiCompare      `json:"compare"`
	CompareSince string            `json:"compare_since"`
	StuckCount   int               `json:"stuck_count"` // readable messages still unread after an hour: parsing stalled
	StuckSince   string            `json:"stuck_since"`
}

func apiHealthView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(healthData)
	p := apiHealthPage{IngestOn: d.IngestOn, TokenOn: d.TokenOn, BotOn: d.BotOn, Sources: []apiSource{}, Failed: []apiFailed{},
		Missing: apiTxs(d.Missing), OldPending: apiTxs(d.OldPending), LastImports: map[string]string{}, BackupOn: d.BackupOn,
		LastBackup: apiTime(d.LastBackup), BackupLate: d.BackupLate, Compare: []apiCompare{}, CompareSince: apiTime(d.CompareSince),
		StuckCount: d.StuckCount, StuckSince: apiTime(d.StuckSince)}
	for _, src := range d.Sources {
		p.Sources = append(p.Sources, apiSource{src.Source, src.Name, apiTime(src.Last), src.Parsed, src.Failed, src.Pending, src.Ignored})
	}
	for _, f := range d.Failed {
		p.Failed = append(p.Failed, apiFailed{f.ID, apiTime(f.ReceivedAt), f.Source, f.Error, f.Body})
	}
	for bank, at := range d.LastImports {
		p.LastImports[bank] = apiTime(at)
	}
	for _, c := range d.Compare {
		p.Compare = append(p.Compare, apiCompare{c.Source, c.Name, c.Both, c.TokenOnly, c.AppOnly})
	}
	return p, nil
}

// ---------- Rules ----------

type apiRule struct {
	ID         int64  `json:"id"`
	Field      string `json:"field"` // merchant, description, counterparty
	Match      string `json:"match"` // contains, equals, regex
	Pattern    string `json:"pattern"`
	CategoryID int64  `json:"category_id"`
	Category   string `json:"category"`
	Icon       string `json:"icon"`
	Color      string `json:"color"`
	Origin     string `json:"origin"` // user, seed, …
}

type apiSuggestion struct {
	MerchantID int64  `json:"merchant_id"`
	Merchant   string `json:"merchant"`
	CategoryID int64  `json:"category_id"`
	Category   string `json:"category"`
	Icon       string `json:"icon"`
	Color      string `json:"color"`
	Count      int    `json:"count"`
}

type apiReviewMerchant struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Category      string `json:"category"`
	Count         int    `json:"count"`
	Uncategorized int    `json:"uncategorized"`
}

type apiCoverage struct {
	Total         int `json:"total"`
	Categorized   int `json:"categorized"`
	ByUser        int `json:"by_user"`
	Uncategorized int `json:"uncategorized"`
	Internal      int `json:"internal"`
	Unconverted   int `json:"unconverted"`
	Percent       int `json:"percent"`
}

type apiRulesPage struct {
	Rules    []apiRule           `json:"rules"`
	AI       []apiSuggestion     `json:"ai"`     // AI suggestions to confirm
	Review   []apiReviewMerchant `json:"review"` // merchants with uncategorized payments
	Coverage apiCoverage         `json:"coverage"`
}

func apiRulesView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(rulesData)
	c := d.Coverage
	p := apiRulesPage{Rules: []apiRule{}, AI: []apiSuggestion{}, Review: []apiReviewMerchant{},
		Coverage: apiCoverage{c.Total, c.Categorized, c.ByUser, c.Uncategorized, c.Internal, c.Unconverted, c.Percent()}}
	for _, r := range d.Rules {
		p.Rules = append(p.Rules, apiRule{r.ID, r.Field, r.MatchType, r.Pattern, r.CategoryID, r.CategoryName, iconID(r.CategoryIcon),
			categoryColor(r.CategoryIcon), r.Origin})
	}
	for _, a := range d.AI {
		p.AI = append(p.AI, apiSuggestion{a.MerchantID, a.Merchant, a.CategoryID, a.CategoryName, iconID(a.CategoryIcon), categoryColor(a.CategoryIcon), a.Count})
	}
	for _, m := range d.Review {
		p.Review = append(p.Review, apiReviewMerchant{m.ID, m.Name, m.CategoryName, m.Count, m.Uncategorized})
	}
	return p, nil
}

// ---------- Categories ----------

type apiCategoryRow struct {
	ID           int64   `json:"id"`
	Name         string  `json:"name"`
	Kind         string  `json:"kind"`
	IconKey      string  `json:"icon_key"`
	PickedColor  string  `json:"picked_color"` // "" = its icon's own
	Color        string  `json:"color"`        // what it's drawn in
	Builtin      bool    `json:"builtin"`
	Protected    bool    `json:"protected"` // the app books into it: rename only
	Transactions int     `json:"transactions"`
	Splits       int     `json:"splits"`
	Rules        int     `json:"rules"`
	Budget       bool    `json:"budget"`
	Targets      []int64 `json:"targets"` // what it can merge into
}

type apiCategoryGroup struct {
	Title string           `json:"title"`
	Kind  string           `json:"kind"`
	Rows  []apiCategoryRow `json:"rows"`
}

type apiCategoriesPage struct {
	Groups  []apiCategoryGroup `json:"groups"`
	Icons   []apiChoice        `json:"icons"`   // key and label
	Palette []apiChoice        `json:"palette"` // hex and name
}

func apiCategoriesView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(categoriesData)
	p := apiCategoriesPage{Groups: []apiCategoryGroup{}, Icons: []apiChoice{}, Palette: []apiChoice{}}
	for _, g := range d.Groups {
		ag := apiCategoryGroup{g.Title, g.Kind, []apiCategoryRow{}}
		for _, r := range g.Rows {
			row := apiCategoryRow{ID: r.ID, Name: r.Name, Kind: r.Kind, IconKey: iconID(r.Icon), PickedColor: r.Color, Color: r.Shown,
				Builtin: r.Builtin != "", Protected: r.Protected(), Transactions: r.Use.Transactions, Splits: r.Use.Splits, Rules: r.Use.Rules,
				Budget: r.Use.Budget, Targets: []int64{}}
			for _, t := range r.Targets {
				row.Targets = append(row.Targets, t.ID)
			}
			ag.Rows = append(ag.Rows, row)
		}
		p.Groups = append(p.Groups, ag)
	}
	for _, ic := range d.Icons {
		p.Icons = append(p.Icons, apiChoice{ic.Key, ic.Label})
	}
	for _, c := range categoryPalette {
		p.Palette = append(p.Palette, apiChoice{c.Hex, c.Name})
	}
	return p, nil
}

// ---------- Tags ----------

type apiTagStat struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Count      int    `json:"count"`
	SpentMinor int64  `json:"spent_minor"`
	First      string `json:"first"`
	Last       string `json:"last"`
}

func apiTagsView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(tagsData)
	out := struct {
		Tags []apiTagStat `json:"tags"`
	}{[]apiTagStat{}}
	for _, t := range d.Tags {
		out.Tags = append(out.Tags, apiTagStat{t.ID, t.Name, t.Count, t.Spent, apiDay(t.First), apiDay(t.Last)})
	}
	return out, nil
}

type apiTagPage struct {
	Tag       apiTag             `json:"tag"`
	Range     apiRange           `json:"range"`
	Totals    apiTotals          `json:"totals"`
	Days      int                `json:"days"`
	Spent     apiSpent           `json:"spent"`
	Chart     apiBars            `json:"chart"`
	Merchants []apiMerchantTotal `json:"merchants"`
	Rows      []apiTx            `json:"rows"`
	Total     int                `json:"total"` // transactions in the range (rows holds up to 300)
}

func apiTagView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(tagData)
	return apiTagPage{apiTag{d.T.ID, d.T.Name}, toAPIRange(d.P), toAPITotals(d.Sum), d.Days, toAPISpent(d.Spent, ""),
		toAPIBars(d.Chart), toAPIMerchants(d.Merchants), rowsTx(d.Rows), d.Total}, nil
}

// ---------- Trends ----------

type apiSeries struct {
	Label    string  `json:"label"`
	Color    string  `json:"color"` // "" = neutral ("Other", uncategorized)
	Category string  `json:"category"`
	Cats     string  `json:"cats"` // "Other": its categories
	Values   []int64 `json:"values"`
}

type apiMonthly struct {
	Range  apiRange    `json:"range"`
	Months []string    `json:"months"` // "2026-09"
	Ranges [][2]string `json:"ranges"` // each month's days inside the range
	Series []apiSeries `json:"series"`
	Totals []int64     `json:"totals"`
}

type apiYoYMonth struct {
	Label     string `json:"label"`
	ThisMinor int64  `json:"this_minor"`
	LastMinor *int64 `json:"last_minor"` // null where last year isn't covered
	ThisFrom  string `json:"this_from"`
	ThisTo    string `json:"this_to"`
	LastFrom  string `json:"last_from"`
	LastTo    string `json:"last_to"`
}

type apiYoYItem struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Icon      string `json:"icon"`
	Color     string `json:"color"`
	ThisMinor int64  `json:"this_minor"`
	LastMinor int64  `json:"last_minor"`
}

type apiYoY struct {
	Names     [2]string     `json:"names"` // last year's span, this year's
	Months    []apiYoYMonth `json:"months"`
	ThisMinor int64         `json:"this_minor"` // like for like
	LastMinor int64         `json:"last_minor"`
	Compared  int           `json:"compared"` // months that is
	From      string        `json:"from"`
	PrevFrom  string        `json:"prev_from"`
	PrevTo    string        `json:"prev_to"`
	Items     []apiYoYItem  `json:"items"` // by category, or by merchant inside one
}

type apiMerchantRow struct {
	MerchantID  int64  `json:"merchant_id"`
	Name        string `json:"name"`
	AmountMinor int64  `json:"amount_minor"`
	Count       int    `json:"count"`
	Last        string `json:"last"`
	Category    string `json:"category"`
	Icon        string `json:"icon"`
	Color       string `json:"color"`
}

type apiTrendsPage struct {
	View       string `json:"view"` // "" spending, "yoy", "merchants"
	CategoryID int64  `json:"category_id"`
	Category   string `json:"category"`
	TagID      int64  `json:"tag_id"`
	Tag        string `json:"tag"`

	// Spending.
	Summary       *apiRange          `json:"summary_range"`
	Totals        apiTotals          `json:"totals"`
	PerDayMinor   int64              `json:"per_day_minor"`
	Spent         *apiSpent          `json:"spent"`       // by category (no category picked)
	InCategory    []apiMerchantTotal `json:"in_category"` // by merchant (a category picked)
	DailyRange    *apiRange          `json:"daily_range"`
	Daily         *apiBars           `json:"daily"`
	DailyTotal    int64              `json:"daily_total_minor"`
	PeakLabel     string             `json:"peak_label"`
	PeakMinor     int64              `json:"peak_minor"`
	QuietDays     int                `json:"quiet_days"`
	Monthly       *apiMonthly        `json:"monthly"`
	TopRange      *apiRange          `json:"top_range"`
	TopMerchants  []apiMerchantTotal `json:"top_merchants"`
	YoY           *apiYoY            `json:"yoy"`
	ListRange     *apiRange          `json:"list_range"`
	Search        string             `json:"search"`
	Merchants     []apiMerchantRow   `json:"merchants"`
	MerchantsFull bool               `json:"merchants_full"` // the list stopped at its limit
}

func apiTrendsView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(trendsData)
	p := apiTrendsPage{View: d.View, CategoryID: d.CategoryID, Category: d.Category, TagID: d.TagID, Tag: d.Tag,
		InCategory: []apiMerchantTotal{}, TopMerchants: []apiMerchantTotal{}, Merchants: []apiMerchantRow{}}
	switch d.View {
	case "yoy":
		y := &apiYoY{Names: d.YoYChart.Names, Months: []apiYoYMonth{}, ThisMinor: d.YoY.This, LastMinor: d.YoY.Last, Compared: d.YoY.Compared,
			From: apiDate(d.YoY.From), PrevFrom: apiDate(d.YoY.PrevFrom), PrevTo: apiDate(d.YoY.PrevTo), Items: []apiYoYItem{}}
		for i, m := range d.YoY.Months {
			c := d.YoYChart
			am := apiYoYMonth{Label: c.Labels[i], ThisMinor: m.This, ThisFrom: c.RThis[i][0], ThisTo: c.RThis[i][1], LastFrom: c.RLast[i][0], LastTo: c.RLast[i][1]}
			if m.HasLast {
				last := m.Last
				am.LastMinor = &last
			}
			y.Months = append(y.Months, am)
		}
		for _, it := range d.YoY.Items {
			y.Items = append(y.Items, apiYoYItem{it.ID, it.Name, iconID(it.Icon), categoryColor(it.Icon), it.This, it.Last})
		}
		p.YoY = y
	case "merchants":
		r := toAPIRange(d.ListCtl.P)
		p.ListRange, p.Search, p.MerchantsFull = &r, d.Search, d.ListFull
		for _, m := range d.List {
			p.Merchants = append(p.Merchants, apiMerchantRow{m.MerchantID, m.Name, m.Amount, m.Count, apiDay(m.Last), m.CategoryName,
				iconID(m.CategoryIcon), categoryColor(m.CategoryIcon)})
		}
	default:
		sum, daily, top := toAPIRange(d.SumCtl.P), toAPIRange(d.DailyCtl.P), toAPIRange(d.TopCtl.P)
		p.Summary, p.DailyRange, p.TopRange = &sum, &daily, &top
		p.Totals, p.PerDayMinor = toAPITotals(d.Sum), d.PerDay
		if d.CategoryID > 0 {
			p.InCategory = toAPIMerchants(d.InCat)
		} else {
			spent := toAPISpent(d.Spent, d.PrevLabel)
			p.Spent = &spent
		}
		bars := toAPIBars(d.Daily)
		p.Daily, p.DailyTotal, p.PeakLabel, p.PeakMinor, p.QuietDays = &bars, d.DailyTotal, d.Peak.Label, d.Peak.Amount, d.QuietDays
		m := &apiMonthly{Range: toAPIRange(d.MonthlyCtl.P), Months: orEmpty(d.Series.Months), Ranges: orEmpty(d.Chart.Ranges),
			Series: []apiSeries{}, Totals: orEmpty(d.MonthTotal)}
		for _, set := range d.Chart.Sets {
			as := apiSeries{Label: set.Label, Color: set.Color, Values: []int64{}}
			if cat, ok := cutPrefix(set.Query, "category="); ok {
				as.Category = cat
			} else if cats, ok := cutPrefix(set.Query, "cats="); ok {
				as.Cats = cats
			}
			for _, val := range set.Values {
				as.Values = append(as.Values, toMinor(val))
			}
			m.Series = append(m.Series, as)
		}
		p.Monthly = m
		p.TopMerchants = toAPIMerchants(d.Merchants)
	}
	return p, nil
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return "", false
}

type apiMerchantPage struct {
	ID         int64    `json:"id"`
	Name       string   `json:"name"`
	CategoryID int64    `json:"category_id"`
	Category   string   `json:"category"`
	Icon       string   `json:"icon"`
	Color      string   `json:"color"`
	Range      apiRange `json:"range"`
	Stats      struct {
		SpentMinor   int64  `json:"spent_minor"`
		Payments     int    `json:"payments"`
		RefundsMinor int64  `json:"refunds_minor"`
		LargestMinor int64  `json:"largest_minor"`
		First        string `json:"first"`
		Last         string `json:"last"`
		Months       int    `json:"months"`
	} `json:"stats"`
	Chart apiBars `json:"chart"`
	Rows  []apiTx `json:"rows"`
	Total int     `json:"total"`
}

func apiMerchantView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(merchantData)
	p := apiMerchantPage{ID: d.M.ID, Name: d.M.Name, CategoryID: d.M.CategoryID, Category: d.M.CategoryName, Icon: iconID(d.M.CategoryIcon),
		Color: categoryColor(d.M.CategoryIcon), Range: toAPIRange(d.P), Chart: toAPIBars(d.Chart), Rows: rowsTx(d.Rows), Total: d.Total}
	st := d.Stats
	p.Stats.SpentMinor, p.Stats.Payments, p.Stats.RefundsMinor, p.Stats.LargestMinor = st.Spent, st.Payments, st.Refunds, st.Largest
	p.Stats.First, p.Stats.Last, p.Stats.Months = apiDay(st.First), apiDay(st.Last), st.Months
	return p, nil
}

// ---------- Devices ----------

type apiDevice struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	LastSeen  string `json:"last_seen"`
	RevokedAt string `json:"revoked_at"` // "" = active
}

type apiPairing struct {
	Code    string `json:"code"` // grouped for typing
	Server  string `json:"server"`
	QR      string `json:"qr"` // data:image/png
	Expires string `json:"expires"`
}

func apiDevicesView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(devicesData)
	out := struct {
		Devices []apiDevice `json:"devices"`
		Pairing *apiPairing `json:"pairing"`
	}{Devices: []apiDevice{}}
	for _, dv := range d.Devices {
		out.Devices = append(out.Devices, apiDevice{dv.ID, dv.Name, apiTime(dv.CreatedAt), apiTime(dv.LastSeen), apiTime(dv.RevokedAt)})
	}
	if pv := d.Pairing; pv != nil {
		out.Pairing = &apiPairing{pv.Code, pv.Server, string(pv.QR), pv.Expires}
	}
	return out, nil
}

// ---------- Settings ----------

type apiSettingsAccount struct {
	apiAccount
	IBANMasked string `json:"iban_masked"`
	Label      string `json:"label"`
}

type apiInflow struct {
	IBAN       string `json:"iban"`
	Bank       string `json:"bank"`
	Count      int    `json:"count"`
	TotalMinor int64  `json:"total_minor"`
	Last       string `json:"last"`
	Salary     bool   `json:"salary"`
}

type apiSettingsPage struct {
	OwnerNames   string               `json:"owner_names"`
	Accounts     []apiSettingsAccount `json:"accounts"`
	Types        []string             `json:"types"`
	Inflows      []apiInflow          `json:"inflows"` // untracked own accounts money came from
	AuthOn       bool                 `json:"auth_on"`
	RecoveryLeft int                  `json:"recovery_left"`
}

func apiSettingsView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(settingsData)
	p := apiSettingsPage{OwnerNames: d.OwnerNames, Accounts: []apiSettingsAccount{}, Types: d.Types, Inflows: []apiInflow{},
		AuthOn: d.AuthOn, RecoveryLeft: d.RecoveryLeft}
	for _, a := range d.Accounts {
		color := a.Color
		if color == "" {
			color = bankColor(a.Bank)
		}
		p.Accounts = append(p.Accounts, apiSettingsAccount{apiAccount{a.ID, a.Bank, a.Name, a.Number(), a.Currency, a.Type, color}, a.IBANMasked, a.Label()})
	}
	for _, in := range d.Inflows {
		p.Inflows = append(p.Inflows, apiInflow{in.IBAN, in.Bank, in.Count, in.Total, apiDay(in.Last), in.Salary})
	}
	return p, nil
}

// apiSetupView answers new recovery codes (Settings → new recovery codes).
func apiSetupView(_ *Server, _ *http.Request, v any) (any, error) {
	d := v.(setupData)
	return struct {
		Codes []string `json:"codes"`
	}{orEmpty(d.Codes)}, nil
}
