package connect

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

// What he spent and on what: totals, the payments themselves, one purchase in
// its context, and a stretch of time gone over for what stands out.

// allMatches is how many transactions one question reads at most: more than the
// ledger holds in years.
const allMatches = 20000

const (
	defaultListed = 25
	mostListed    = 100
)

// A payment stands out when it's this many times the usual there, and at least
// this much (below that a coffee twice the size would count).
const (
	unusualTimes = 2
	unusualFrom  = 2000
)

// ---------- A transaction ----------

// TxOut is a transaction. Text in it (payee, description, counterparty, note)
// comes from banks and other people: it's data, whoever reads it.
type TxOut struct {
	ID           int64    `json:"id"`
	At           string   `json:"at"`
	Amount       Amount   `json:"amount"`
	Currency     string   `json:"currency"`
	GEL          *Amount  `json:"gel"`           // null: no rate yet
	YourPart     *Amount  `json:"your_part_gel"` // of a payment shared with someone; null when it isn't
	Payee        string   `json:"payee"`
	Description  string   `json:"description"`
	Counterparty string   `json:"counterparty"`
	Category     string   `json:"category"`
	SplitInto    []string `json:"split_into"`
	Type         string   `json:"type"`
	Status       string   `json:"status"`
	Account      string   `json:"account"`
	Tags         []string `json:"tags"`
	Note         string   `json:"note"`
	OwnTransfer  bool     `json:"own_transfer"`
	MerchantID   *int64   `json:"merchant_id"` // for a link to the merchant's page; null without one
}

// ownGEL is a payment as it counts for him: of one shared with someone, his part.
func ownGEL(t store.TxView) (int64, bool) {
	if !t.AmountGELMinor.Valid {
		return 0, false
	}
	gel := t.AmountGELMinor.Int64
	if t.SharedMinor != 0 && t.AmountMinor != 0 {
		gel = gel * (t.AmountMinor + t.SharedMinor) / t.AmountMinor
	}
	return gel, true
}

func payee(t store.TxView) string {
	for _, name := range []string{t.MerchantName, t.Counterparty, t.MerchantRaw} {
		if name != "" {
			return clean(name, 60)
		}
	}
	return ""
}

func txOut(t store.TxView) TxOut {
	out := TxOut{
		ID: t.ID, At: t.OccurredAt, Amount: Amount(t.AmountMinor), Currency: t.Currency, Payee: payee(t),
		Description: clean(t.Description, 120), Counterparty: clean(t.Counterparty, 60), Category: clean(t.CategoryName, 60),
		SplitInto: []string{}, Type: t.Type, Status: t.Status, Account: clean(t.AccountLabel, 60), Tags: []string{},
		Note: clean(t.Note, 200), OwnTransfer: t.IsInternalTransfer,
	}
	if t.AmountGELMinor.Valid {
		gel := Amount(t.AmountGELMinor.Int64)
		out.GEL = &gel
	}
	if own, ok := ownGEL(t); ok && t.SharedMinor != 0 {
		part := Amount(own)
		out.YourPart = &part
	}
	if t.MerchantID.Valid {
		id := t.MerchantID.Int64
		out.MerchantID = &id
	}
	for _, name := range t.SplitCats {
		out.SplitInto = append(out.SplitInto, clean(name, 60))
	}
	for _, tag := range t.Tags {
		out.Tags = append(out.Tags, clean(tag.Name, 60))
	}
	return out
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// biggestFirst sorts payments by what they count as for him.
func biggestFirst(txs []store.TxView) {
	sort.SliceStable(txs, func(i, j int) bool {
		a, _ := ownGEL(txs[i])
		b, _ := ownGEL(txs[j])
		return abs(a) > abs(b)
	})
}

func toTxOuts(txs []store.TxView, most int) []TxOut {
	out := []TxOut{}
	for i, t := range txs {
		if i == most {
			break
		}
		out = append(out, txOut(t))
	}
	return out
}

// ---------- Filters ----------

type filter struct {
	Category string `json:"category"`
	Tag      string `json:"tag"`
	Merchant string `json:"merchant"`
}

type scoped struct {
	filter
	categoryID, tagID int64
}

func (r *request) scoped() (scoped, error) {
	s := scoped{filter: filter{r.param("category"), r.param("tag"), r.param("merchant")}}
	var err error
	if s.categoryID, err = r.category(s.Category); err != nil {
		return s, err
	}
	s.tagID, err = r.tag(s.Tag)
	return s, err
}

// ---------- Spending ----------

type categorySpend struct {
	Name     string `json:"name"`
	Spent    Amount `json:"spent_gel"`
	Payments int    `json:"payments"`
	Percent  int64  `json:"percent"`
}

type merchantSpend struct {
	Name     string `json:"name"`
	Spent    Amount `json:"spent_gel"`
	Payments int    `json:"payments"`
	Category string `json:"category"`
	Last     string `json:"last"`
}

type monthSpend struct {
	Month    string `json:"month"`
	Spending Amount `json:"spending_gel"`
	Income   Amount `json:"income_gel"`
}

type spendingOut struct {
	Period      Period          `json:"period"`
	Filter      filter          `json:"filter"`
	Spent       Amount          `json:"spent_gel"`
	Income      Amount          `json:"income_gel"`
	Net         Amount          `json:"net_gel"`
	Payments    int             `json:"payments"`
	PerMonth    Amount          `json:"per_month_gel"`
	Unconverted int             `json:"unconverted"` // foreign payments with no lari amount yet, not in the totals
	ByCategory  []categorySpend `json:"by_category"`
	ByMonth     []monthSpend    `json:"by_month"`
	Merchants   []merchantSpend `json:"merchants"`
	Biggest     []TxOut         `json:"biggest"`
}

func merchantSpends(rows []store.MerchantRow) []merchantSpend {
	out := []merchantSpend{}
	for _, m := range rows {
		out = append(out, merchantSpend{clean(m.Name, 60), Amount(m.Amount), m.Count, clean(m.CategoryName, 60), dateOf(m.Last)})
	}
	return out
}

func spending(r *request) (any, error) {
	p, err := r.span("this-month")
	if err != nil {
		return nil, err
	}
	f, err := r.scoped()
	if err != nil {
		return nil, err
	}
	sc := store.Scope{CategoryID: f.categoryID, TagID: f.tagID}
	out := spendingOut{Period: p.out(), Filter: f.filter, ByCategory: []categorySpend{}, ByMonth: []monthSpend{}, Biggest: []TxOut{}}

	matches, err := store.MerchantList(r.ctx, r.db, p.from, p.to, sc, f.Merchant, 15)
	if err != nil {
		return nil, err
	}
	out.Merchants = merchantSpends(matches)
	if f.Merchant != "" {
		switch len(matches) {
		case 0:
			return out, nil // nothing there in that time: the answer is the zeros
		case 1:
			sc.MerchantID = matches[0].MerchantID
		default:
			// A name several merchants share: their sum, each of them listed.
			for _, m := range matches {
				out.Spent += Amount(m.Amount)
				out.Payments += m.Count
			}
			out.PerMonth = perMonth(out.Spent, p)
			return out, nil
		}
	}

	t, err := store.PeriodTotalsIn(r.ctx, r.db, p.from, p.to, sc)
	if err != nil {
		return nil, err
	}
	out.Spent, out.Income, out.Net, out.Payments, out.Unconverted = Amount(t.Spending), Amount(t.Income), Amount(t.Net()), t.Payments, t.Unconverted
	out.PerMonth = perMonth(out.Spent, p)

	categories, err := store.CategoryTotalsIn(r.ctx, r.db, p.from, p.to, "expense", sc)
	if err != nil {
		return nil, err
	}
	for i, c := range categories {
		if i == 20 {
			break
		}
		var pct int64
		if t.Spending > 0 {
			pct = c.Amount * 100 / t.Spending
		}
		out.ByCategory = append(out.ByCategory, categorySpend{clean(c.Name, 60), Amount(c.Amount), c.Count, pct})
	}
	if p.days() > 31 {
		series, err := store.MonthlyRange(r.ctx, r.db, p.from, p.to, sc)
		if err != nil {
			return nil, err
		}
		for i, month := range series.Months {
			var spent int64
			for _, c := range series.Series {
				spent += c.Values[i]
			}
			out.ByMonth = append(out.ByMonth, monthSpend{month, Amount(spent), Amount(series.Income[i])})
		}
	}
	all, _, err := store.ListTransactions(r.ctx, r.db, store.TxFilter{
		From: p.from.Format(store.DateLayout), To: p.toDay(), CategoryID: sc.CategoryID, TagID: sc.TagID, MerchantID: sc.MerchantID,
		Kind: "spending", Limit: allMatches,
	})
	if err != nil {
		return nil, err
	}
	biggestFirst(all)
	out.Biggest = toTxOuts(all, 5)
	return out, nil
}

func perMonth(spent Amount, p span) Amount {
	days := p.days()
	if days <= 0 {
		return 0
	}
	return Amount(float64(spent) * daysPerMonth / float64(days))
}

// ---------- The payments themselves ----------

type transactionsOut struct {
	Period Period  `json:"period"`
	Count  int     `json:"count"`     // that match, more than listed if there are many
	Total  Amount  `json:"total_gel"` // their signed sum
	Listed []TxOut `json:"listed"`
}

func transactions(r *request) (any, error) {
	p, err := r.span("30d")
	if err != nil {
		return nil, err
	}
	f, err := r.scoped()
	if err != nil {
		return nil, err
	}
	limit := defaultListed
	if v := r.param("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, badRequest("limit", "limit is a number above 0.")
		}
		limit = min(n, mostListed)
	}
	query := r.param("query")
	if query == "" {
		query = f.Merchant
	}
	kind := r.param("kind")
	if kind != "" && kind != "spending" && kind != "income" {
		return nil, badRequest("kind", "kind is spending or income.", store.Kinds...)
	}
	amount := func(name string) (int64, bool, error) {
		v := r.param(name)
		if v == "" {
			return 0, false, nil
		}
		minor, err := money.Parse(v)
		if err != nil {
			return 0, false, badRequest(name, fmt.Sprintf("%s %q isn't an amount.", name, v))
		}
		return minor, true, nil
	}
	lowest, hasLowest, err := amount("min")
	if err != nil {
		return nil, err
	}
	highest, hasHighest, err := amount("max")
	if err != nil {
		return nil, err
	}
	txFilter := store.TxFilter{
		Query: query, From: p.from.Format(store.DateLayout), To: p.toDay(), CategoryID: f.categoryID, TagID: f.tagID, Kind: kind,
		Status: r.param("status"), Limit: allMatches,
	}
	all, _, err := store.ListTransactions(r.ctx, r.db, txFilter)
	if err != nil {
		return nil, err
	}
	matching := all[:0]
	var total int64
	for _, t := range all {
		own, _ := ownGEL(t)
		if (hasLowest && abs(own) < lowest) || (hasHighest && abs(own) > highest) {
			continue
		}
		matching = append(matching, t)
		total += own
	}
	if !hasLowest && !hasHighest {
		// Without amounts to weigh it's the charts' sum: a category's parts of split payments.
		if _, total, err = store.TxSum(r.ctx, r.db, txFilter); err != nil {
			return nil, err
		}
	}
	switch sorted := r.param("sort"); sorted {
	case "", "newest":
	case "largest":
		biggestFirst(matching)
	default:
		return nil, badRequest("sort", "sort is newest or largest.", "newest", "largest")
	}
	return transactionsOut{p.out(), len(matching), Amount(total), toTxOuts(matching, limit)}, nil
}

// ---------- One purchase, with what it's judged against ----------

type merchantStats struct {
	Name     string  `json:"name"`
	Payments int     `json:"payments"`
	Spent    Amount  `json:"spent_gel"` // ever
	Average  Amount  `json:"average_gel"`
	Largest  Amount  `json:"largest_gel"`
	PerMonth Amount  `json:"per_month_gel"` // in months with a payment
	First    string  `json:"first"`
	Last     string  `json:"last"`
	Times    float64 `json:"this_one_vs_average"`
}

type categoryContext struct {
	Name         string `json:"name"`
	SpentInMonth Amount `json:"spent_that_month_gel"`
	TypicalMonth Amount `json:"typical_month_gel"` // the 3 months before it
	Budget       Amount `json:"budget_gel"`        // 0: none
	OverBudgetBy Amount `json:"over_budget_by_gel"`
}

type monthContext struct {
	Month         string `json:"month"`
	Income        Amount `json:"income_gel"`
	Spending      Amount `json:"spending_gel"`
	PctOfIncome   int64  `json:"this_one_pct_of_income"`
	PctOfSpending int64  `json:"this_one_pct_of_spending"`
}

type purchaseOut struct {
	AsOf         AsOf             `json:"as_of"`
	Transaction  TxOut            `json:"transaction"`
	Merchant     *merchantStats   `json:"merchant"`
	Category     *categoryContext `json:"category"`
	Month        monthContext     `json:"month"`
	Subscription bool             `json:"is_a_known_subscription"`
	SameDay      []TxOut          `json:"same_day"`
	Recent       []TxOut          `json:"recent_at_same_merchant"`
}

func purchase(r *request) (any, error) {
	id, err := strconv.ParseInt(r.http.PathValue("id"), 10, 64)
	if err != nil {
		return nil, badRequest("id", "A transaction's id is a number.")
	}
	t, err := store.GetTxView(r.ctx, r.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &failure{http.StatusNotFound, "not_found", fmt.Sprintf("There's no transaction %d.", id), nil}
	}
	if err != nil {
		return nil, err
	}
	asOf, err := r.asOf()
	if err != nil {
		return nil, err
	}
	at, err := store.ParseTime(t.OccurredAt)
	if err != nil {
		return nil, err
	}
	own, _ := ownGEL(t)
	own = abs(own)
	out := purchaseOut{AsOf: asOf, Transaction: txOut(t), SameDay: []TxOut{}, Recent: []TxOut{}}

	if t.MerchantID.Valid {
		id := t.MerchantID.Int64
		info, err := store.GetMerchant(r.ctx, r.db, id)
		if err != nil {
			return nil, err
		}
		stats, err := store.GetMerchantStats(r.ctx, r.db, id, time.Time{}, r.today.AddDate(0, 0, 1))
		if err != nil {
			return nil, err
		}
		out.Merchant = &merchantStats{
			Name: clean(info.Name, 60), Payments: stats.Payments, Spent: Amount(stats.Spent), Average: Amount(stats.Average()),
			Largest: Amount(stats.Largest), PerMonth: Amount(stats.PerMonth()), First: dateOf(stats.First), Last: dateOf(stats.Last),
		}
		if average := stats.Average(); average > 0 {
			out.Merchant.Times = oneDecimal(float64(own) / float64(average))
		}
		recent, _, err := store.ListTransactions(r.ctx, r.db, store.TxFilter{MerchantID: id, Limit: 6})
		if err != nil {
			return nil, err
		}
		for _, other := range recent {
			if other.ID != t.ID && len(out.Recent) < 5 {
				out.Recent = append(out.Recent, txOut(other))
			}
		}
		subs, err := store.RecurringList(r.ctx, r.db, "")
		if err != nil {
			return nil, err
		}
		charge, ccy := store.ChargeOf(t.Transaction)
		for _, s := range subs {
			// The plan's own charge, not anything else bought from the same merchant.
			if s.MerchantID.Valid && s.MerchantID.Int64 == id && s.Status != store.RecurringDismissed && s.Covers(charge, ccy) {
				out.Subscription = true
			}
		}
	}

	if t.CategoryID.Valid {
		budgets, err := store.Budgets(r.ctx, r.db, at)
		if err != nil {
			return nil, err
		}
		for _, l := range budgets.Lines {
			if l.CategoryID == t.CategoryID.Int64 {
				out.Category = &categoryContext{Name: clean(l.Name, 60), SpentInMonth: Amount(l.Spent), TypicalMonth: Amount(l.Average), Budget: Amount(l.Limit)}
				if l.Limit > 0 && l.Spent > l.Limit {
					out.Category.OverBudgetBy = Amount(l.Spent - l.Limit)
				}
			}
		}
	}

	start := store.MonthStart(at)
	month, err := store.PeriodTotals(r.ctx, r.db, start, start.AddDate(0, 1, 0))
	if err != nil {
		return nil, err
	}
	out.Month = monthContext{Month: start.Format("2006-01"), Income: Amount(month.Income), Spending: Amount(month.Spending)}
	if month.Income > 0 {
		out.Month.PctOfIncome = own * 100 / month.Income
	}
	if month.Spending > 0 {
		out.Month.PctOfSpending = own * 100 / month.Spending
	}

	day := at.Format(store.DateLayout)
	sameDay, _, err := store.ListTransactions(r.ctx, r.db, store.TxFilter{From: day, To: day, Kind: "spending", Limit: 12})
	if err != nil {
		return nil, err
	}
	for _, other := range sameDay {
		if other.ID != t.ID {
			out.SameDay = append(out.SameDay, txOut(other))
		}
	}
	return out, nil
}

// ---------- A stretch of time gone over ----------

type categoryReview struct {
	Name       string `json:"name"`
	Spent      Amount `json:"spent_gel"`
	Typical    Amount `json:"typical_for_this_long_gel"` // his months' average, for as many days
	Difference Amount `json:"difference_gel"`
	Budget     Amount `json:"budget_for_this_long_gel"` // 0: none
	OverBudget bool   `json:"over_budget"`
}

type standoutOut struct {
	TxOut
	Why string `json:"why"`
}

type newMerchant struct {
	Name     string `json:"name"`
	Spent    Amount `json:"spent_gel"`
	Payments int    `json:"payments"`
	Category string `json:"category"`
}

type newCharge struct {
	Name     string `json:"name"`
	Amount   Amount `json:"gel"`
	Period   string `json:"period"`
	PerMonth Amount `json:"per_month_gel"`
	Charges  int    `json:"charges"`
}

type reviewOut struct {
	AsOf            AsOf             `json:"as_of"`
	Period          Period           `json:"period"`
	Spent           Amount           `json:"spent_gel"`
	Income          Amount           `json:"income_gel"`
	Net             Amount           `json:"net_gel"`
	SavingRatePct   int64            `json:"saving_rate_pct"`
	Payments        int              `json:"payments"`
	TypicalSpent    Amount           `json:"typical_spent_for_this_long_gel"`
	Typical         typicalOut       `json:"typical"`
	Categories      []categoryReview `json:"categories"`
	Biggest         []TxOut          `json:"biggest"`
	Unusual         []standoutOut    `json:"unusual"`       // well above his usual at that merchant
	NewMerchants    []newMerchant    `json:"new_merchants"` // first paid in this stretch
	NewSubscription []newCharge      `json:"new_recurring"` // regular charges first seen in it, or waiting for his yes
}

func review(r *request) (any, error) {
	p, err := r.span("this-month")
	if err != nil {
		return nil, err
	}
	asOf, err := r.asOf()
	if err != nil {
		return nil, err
	}
	b, err := r.baselineOver(defaultMonths)
	if err != nil {
		return nil, err
	}
	totals, err := store.PeriodTotals(r.ctx, r.db, p.from, p.to)
	if err != nil {
		return nil, err
	}
	scale := float64(p.days()) / daysPerMonth
	out := reviewOut{
		AsOf: asOf, Period: p.out(), Spent: Amount(totals.Spending), Income: Amount(totals.Income), Net: Amount(totals.Net()),
		Payments: totals.Payments, TypicalSpent: Amount(float64(b.spending) * scale), Typical: b.typical(),
		Categories: []categoryReview{}, Unusual: []standoutOut{}, NewMerchants: []newMerchant{}, NewSubscription: []newCharge{},
	}
	if totals.Income > 0 {
		out.SavingRatePct = totals.Net() * 100 / totals.Income
	}

	// Categories against his months before this one, and their budgets.
	series, err := store.MonthlyRange(r.ctx, r.db, b.from, b.to, store.Scope{})
	if err != nil {
		return nil, err
	}
	usual := map[int64]int64{}
	for _, c := range series.Series {
		if counted := int64(len(b.months)); counted > 0 {
			usual[c.CategoryID] = c.Total / counted
		}
	}
	budgets, err := store.Budgets(r.ctx, r.db, r.now)
	if err != nil {
		return nil, err
	}
	limits := map[int64]int64{}
	for _, l := range budgets.Lines {
		limits[l.CategoryID] = l.Limit
	}
	categories, err := store.CategoryTotals(r.ctx, r.db, p.from, p.to, "expense")
	if err != nil {
		return nil, err
	}
	for _, c := range categories {
		typical := int64(float64(usual[c.CategoryID]) * scale)
		budget := int64(float64(limits[c.CategoryID]) * min(scale, 1))
		out.Categories = append(out.Categories, categoryReview{
			Name: clean(c.Name, 60), Spent: Amount(c.Amount), Typical: Amount(typical), Difference: Amount(c.Amount - typical),
			Budget: Amount(budget), OverBudget: budget > 0 && c.Amount > budget,
		})
	}

	// The payments: the biggest, and those far above his usual at that merchant.
	all, _, err := store.ListTransactions(r.ctx, r.db, store.TxFilter{
		From: p.from.Format(store.DateLayout), To: p.toDay(), Kind: "spending", Limit: allMatches,
	})
	if err != nil {
		return nil, err
	}
	biggestFirst(all)
	out.Biggest = toTxOuts(all, 10)
	before := map[int64]store.MerchantStats{}
	statsBefore := func(id int64) (store.MerchantStats, error) {
		if s, ok := before[id]; ok {
			return s, nil
		}
		s, err := store.GetMerchantStats(r.ctx, r.db, id, time.Time{}, p.from)
		before[id] = s
		return s, err
	}
	for i, t := range all {
		if i == 40 || len(out.Unusual) == 10 {
			break
		}
		if !t.MerchantID.Valid {
			continue
		}
		s, err := statsBefore(t.MerchantID.Int64)
		if err != nil {
			return nil, err
		}
		own, _ := ownGEL(t)
		own = abs(own)
		if average := s.Average(); s.Payments >= 3 && own >= unusualFrom && own >= unusualTimes*average {
			why := fmt.Sprintf("%.1f times your usual %s there", float64(own)/float64(average), money.Decimal(average))
			out.Unusual = append(out.Unusual, standoutOut{txOut(t), why})
		}
	}

	// Merchants he hadn't paid before, biggest first.
	top, err := store.MerchantList(r.ctx, r.db, p.from, p.to, store.Scope{}, "", 40)
	if err != nil {
		return nil, err
	}
	for _, m := range top {
		s, err := statsBefore(m.MerchantID)
		if err != nil {
			return nil, err
		}
		if s.Payments == 0 && len(out.NewMerchants) < 10 {
			out.NewMerchants = append(out.NewMerchants, newMerchant{clean(m.Name, 60), Amount(m.Amount), m.Count, clean(m.CategoryName, 60)})
		}
	}

	recurring, err := store.RecurringList(r.ctx, r.db, "")
	if err != nil {
		return nil, err
	}
	for _, c := range recurring {
		first, err := time.ParseInLocation(store.DateLayout, c.FirstSeen, store.Tbilisi)
		if c.Status == store.RecurringDismissed || err != nil {
			continue
		}
		if c.Status == store.RecurringCandidate || !first.Before(p.from) {
			out.NewSubscription = append(out.NewSubscription, newCharge{clean(c.Name, 60), Amount(c.AmountGEL), c.Period, Amount(c.MonthlyGEL()), c.Charges})
		}
	}
	return out, nil
}
