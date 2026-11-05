package connect

import (
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"

	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// Where the owner stands and what's typical for him: what the questions "can I
// afford this?" and "how do I get there?" are judged on. The sums are made here,
// in one place and the same way each time, so whoever reads them only has to
// think about what they mean.

const daysPerMonth = 30.44

// defaultMonths is how many full months "typical" is worked out over.
const defaultMonths = 6

// lateDays is how long past its date a confirmed charge still counts as coming:
// after that it has stopped, whatever its status says.
const lateDays = 45

// AsOf says how fresh the numbers are. Payments arrive in real time from the
// phone and a statement import confirms them, so the newest numbers are
// provisional until then.
type AsOf struct {
	Today            string            `json:"today"`
	LastCapture      string            `json:"last_capture"`   // the newest bank message, "" if none
	LastStatement    map[string]string `json:"last_statement"` // by bank
	Pending          int               `json:"pending"`        // captured, no statement has confirmed them yet
	WaitingForAmount int               `json:"waiting_for_amount"`
}

func (r *request) asOf() (AsOf, error) {
	a := AsOf{Today: r.today.Format(store.DateLayout)}
	sources, err := store.CaptureHealth(r.ctx, r.db, r.now)
	if err != nil {
		return a, err
	}
	for _, s := range sources {
		if s.Source != "unknown" && s.Last > a.LastCapture {
			a.LastCapture = s.Last
		}
	}
	if a.LastStatement, err = store.LastImports(r.ctx, r.db); err != nil {
		return a, err
	}
	if a.Pending, _, err = store.TxSum(r.ctx, r.db, store.TxFilter{Status: store.StatusPending}); err != nil {
		return a, err
	}
	if a.WaitingForAmount, _, err = store.TxSum(r.ctx, r.db, store.TxFilter{Status: store.StatusMissing}); err != nil {
		return a, err
	}
	return a, nil
}

// ---------- What's typical ----------

type monthOut struct {
	Month    string `json:"month"`
	Income   Amount `json:"income_gel"`
	Spending Amount `json:"spending_gel"`
	Net      Amount `json:"net_gel"`
	Payments int    `json:"payments"`
}

// baseline is what his full months look like.
type baseline struct {
	from, to  time.Time  // the months counted: [from, to)
	months    []monthOut // newest first
	income    int64      // medians
	spending  int64
	net       int64
	lowest    int64 // spending
	highest   int64
	recurring int64 // confirmed subscriptions and bills, per month
	everyday  int64 // per day: spending that isn't those
}

func median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	mid := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[mid]
	}
	return (sorted[mid-1] + sorted[mid]) / 2
}

// baselineOver works out n full months before this one, or as many as the ledger
// has. A first month that started late isn't a full one.
func (r *request) baselineOver(n int) (*baseline, error) {
	to := store.MonthStart(r.today)
	from := to.AddDate(0, -n, 0)
	first, err := store.FirstTransaction(r.ctx, r.db)
	if err != nil {
		return nil, err
	}
	if !first.IsZero() {
		start := store.MonthStart(first)
		if first.In(store.Tbilisi).Day() > 3 {
			start = start.AddDate(0, 1, 0)
		}
		if start.After(from) {
			from = start
		}
	}
	b := &baseline{from: from, to: to}
	totals, err := store.MonthlyTotals(r.ctx, r.db, from, to)
	if err != nil {
		return nil, err
	}
	var income, spent, net []int64
	for m := to.AddDate(0, -1, 0); !m.Before(from); m = m.AddDate(0, -1, 0) {
		t := totals[m.Format("2006-01")]
		b.months = append(b.months, monthOut{m.Format("2006-01"), Amount(t.Income), Amount(t.Spending), Amount(t.Net()), t.Payments})
		income, spent, net = append(income, t.Income), append(spent, t.Spending), append(net, t.Net())
	}
	b.income, b.spending, b.net = median(income), median(spent), median(net)
	for i, s := range spent {
		if i == 0 || s < b.lowest {
			b.lowest = s
		}
		if i == 0 || s > b.highest {
			b.highest = s
		}
	}
	confirmed, err := store.RecurringList(r.ctx, r.db, store.RecurringConfirmed)
	if err != nil {
		return nil, err
	}
	for _, c := range confirmed {
		b.recurring += c.MonthlyGEL()
	}
	b.everyday = int64(float64(max(b.spending-b.recurring, 0)) / daysPerMonth)
	return b, nil
}

type typicalOut struct {
	MonthsCounted   int    `json:"months_counted"`
	Income          Amount `json:"income_gel"` // medians of those months
	Spending        Amount `json:"spending_gel"`
	Net             Amount `json:"net_gel"`
	LowestSpending  Amount `json:"lowest_spending_gel"`
	HighestSpending Amount `json:"highest_spending_gel"`
	SavingRatePct   int64  `json:"saving_rate_pct"` // net against income
	RecurringMonth  Amount `json:"recurring_per_month_gel"`
	EverydayPerDay  Amount `json:"everyday_per_day_gel"` // spending that isn't subscriptions and bills
}

func (b *baseline) typical() typicalOut {
	out := typicalOut{
		MonthsCounted: len(b.months), Income: Amount(b.income), Spending: Amount(b.spending), Net: Amount(b.net),
		LowestSpending: Amount(b.lowest), HighestSpending: Amount(b.highest),
		RecurringMonth: Amount(b.recurring), EverydayPerDay: Amount(b.everyday),
	}
	if b.income > 0 {
		out.SavingRatePct = b.net * 100 / b.income
	}
	return out
}

// ---------- His salary ----------

// SalaryOut is what the ledger shows of his pay; null when it shows none.
type SalaryOut struct {
	Typical      Amount `json:"typical_gel"` // a month's, as a median
	UsualDay     int    `json:"usual_day"`
	Last         string `json:"last"`
	LastAmount   Amount `json:"last_gel"`
	ThisMonth    bool   `json:"received_this_month"`
	NextExpected string `json:"next_expected"`
	DaysUntil    int    `json:"days_until"`
	Late         bool   `json:"late"` // it should have come by now
	MonthsSeen   int    `json:"months_seen"`
}

func dayIn(year int, month time.Month, day int) time.Time {
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, store.Tbilisi).Day()
	return time.Date(year, month, min(day, last), 0, 0, 0, 0, store.Tbilisi)
}

func (r *request) salary() (*SalaryOut, error) {
	rows, err := store.QueryTransactions(r.ctx, r.db, `type = ? AND status IN `+store.CountedStatusSQL+`
		AND is_internal_transfer = 0 ORDER BY occurred_at DESC LIMIT 36`, store.TypeSalary)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	const months = 6
	totals := map[string]int64{}
	biggest := map[string]store.Transaction{}
	var order []string
	for _, t := range rows {
		m := t.OccurredAt[:7]
		if _, seen := totals[m]; !seen {
			if len(order) == months {
				break
			}
			order = append(order, m)
		}
		totals[m] += t.AmountGELMinor.Int64
		if t.AmountGELMinor.Int64 > biggest[m].AmountGELMinor.Int64 {
			biggest[m] = t
		}
	}
	var amounts, days []int64
	for _, m := range order {
		amounts = append(amounts, totals[m])
		if at, err := store.ParseTime(biggest[m].OccurredAt); err == nil {
			days = append(days, int64(at.Day()))
		}
	}
	s := &SalaryOut{
		Typical: Amount(median(amounts)), UsualDay: int(median(days)), Last: rows[0].OccurredAt[:10],
		LastAmount: Amount(rows[0].AmountGELMinor.Int64), MonthsSeen: len(order),
		ThisMonth: order[0] == r.today.Format("2006-01"),
	}
	expected := dayIn(r.today.Year(), r.today.Month(), s.UsualDay)
	switch {
	case s.ThisMonth || r.today.Sub(expected).Hours()/24 > 7:
		expected = dayIn(r.today.Year(), r.today.Month()+1, s.UsualDay)
	case !expected.After(r.today):
		s.Late = true
	}
	s.NextExpected = expected.Format(store.DateLayout)
	s.DaysUntil = max(int(expected.Sub(r.today).Hours()/24+0.5), 0)
	return s, nil
}

// ---------- What's coming ----------

type dueOut struct {
	Name   string `json:"name"`
	Date   string `json:"date"`
	Amount Amount `json:"gel"`
	Late   bool   `json:"late"`
	Varies bool   `json:"amount_varies"`
}

// nextAfter is the charge after one on date.
func nextAfter(date time.Time, period string) time.Time {
	switch period {
	case "weekly":
		return date.AddDate(0, 0, 7)
	case "quarterly":
		return date.AddDate(0, 3, 0)
	case "yearly":
		return date.AddDate(1, 0, 0)
	}
	return date.AddDate(0, 1, 0)
}

// dueBy lists the confirmed charges coming up to and including until, and their sum.
func (r *request) dueBy(until time.Time) ([]dueOut, int64, error) {
	confirmed, err := store.RecurringList(r.ctx, r.db, store.RecurringConfirmed)
	if err != nil {
		return nil, 0, err
	}
	due := []dueOut{}
	var total int64
	for _, c := range confirmed {
		date, err := time.ParseInLocation(store.DateLayout, c.NextExpected, store.Tbilisi)
		if err != nil || r.today.Sub(date).Hours()/24 > lateDays {
			continue
		}
		for !date.After(until) {
			due = append(due, dueOut{clean(c.Name, 60), date.Format(store.DateLayout), Amount(c.AmountGEL), date.Before(r.today), c.AmountVaries})
			total += c.AmountGEL
			date = nextAfter(date, c.Period)
		}
	}
	sort.SliceStable(due, func(i, j int) bool { return due[i].Date < due[j].Date })
	return due, total, nil
}

// untilOut is the stretch to his next pay: what's expected to go out, and what's
// left free after it.
type untilOut struct {
	Until     string   `json:"until"`
	Basis     string   `json:"basis"` // "next salary", or "end of this month" when the ledger shows no salary
	Days      int      `json:"days"`
	Bills     []dueOut `json:"bills"`
	BillsGEL  Amount   `json:"bills_gel"`
	Everyday  Amount   `json:"everyday_gel"` // the typical day's spending, times the days
	Expected  Amount   `json:"expected_spending_gel"`
	FreeAfter Amount   `json:"free_after_gel"` // spendable, less what's expected
}

// ---------- Where he stands ----------

type accountOut struct {
	Name     string `json:"name"`
	Bank     string `json:"bank"`
	Currency string `json:"currency"`
	Type     string `json:"type"`
	Balance  Amount `json:"balance"`
	GEL      Amount `json:"balance_gel"`
	HasRate  bool   `json:"has_rate"`
	CountsAs string `json:"counts_as"` // "spendable" or "set_aside"
	Goal     string `json:"goal"`      // the savings goal it's linked to, if any
	Source   string `json:"source"`    // where the balance comes from: statement, SMS, cash count
	StatedAt string `json:"stated_at"` // when that source last stated it
	Since    int    `json:"captures_since"`
}

type itemOut struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Currency string `json:"currency"`
	Value    Amount `json:"value"`
	GEL      Amount `json:"value_gel"`
	Date     string `json:"date"`
}

// standing is where he stands now, worked out once for each question.
type standing struct {
	book      *networth.Book
	summary   networth.Summary
	goals     []networth.GoalProgress
	accounts  []accountOut
	items     []itemOut
	spendable int64
	setAside  int64
	otherIn   int64 // hand-added assets
	debts     int64 // hand-added debts, positive
}

func (r *request) standing() (*standing, error) {
	book, err := networth.Load(r.ctx, r.db)
	if err != nil {
		return nil, err
	}
	s := &standing{book: book, summary: book.Now(r.now), accounts: []accountOut{}, items: []itemOut{}}
	goals, err := store.Goals(r.ctx, r.db, false)
	if err != nil {
		return nil, err
	}
	for _, g := range goals {
		s.goals = append(s.goals, book.Goal(g, r.now))
	}
	for _, a := range s.summary.Accounts {
		out := accountOut{
			Name: a.Label(), Bank: a.Bank, Currency: a.Currency, Type: a.Type, Balance: Amount(a.Balance), GEL: Amount(a.GEL),
			HasRate: a.HasRate, CountsAs: "spendable", Source: a.SourceLabel(), StatedAt: a.AnchorAt, Since: a.After,
		}
		for _, g := range goals {
			if g.Linked(a.ID, false) {
				out.Goal = clean(g.Name, 60)
				break
			}
		}
		if out.Goal != "" || a.Type == "savings" || a.Type == "deposit" {
			out.CountsAs = "set_aside"
			s.setAside += a.GEL
		} else {
			s.spendable += a.GEL
		}
		s.accounts = append(s.accounts, out)
	}
	for _, it := range s.summary.Items {
		s.items = append(s.items, itemOut{clean(it.Name, 60), it.Kind, it.Currency, Amount(it.Value), Amount(it.GEL), it.Date})
		if it.GEL >= 0 {
			s.otherIn += it.GEL
		} else {
			s.debts -= it.GEL
		}
	}
	return s, nil
}

// until works out the stretch to his next pay.
func (r *request) until(s *standing, b *baseline, pay *SalaryOut) (untilOut, error) {
	end := store.MonthStart(r.today).AddDate(0, 1, -1)
	out := untilOut{Basis: "end of this month"}
	if pay != nil {
		out.Basis = "next salary"
		next, err := time.ParseInLocation(store.DateLayout, pay.NextExpected, store.Tbilisi)
		if err != nil {
			return out, err
		}
		end = next
	}
	bills, billsTotal, err := r.dueBy(end)
	if err != nil {
		return out, err
	}
	days := max(int(end.Sub(r.today).Hours()/24+0.5), 0)
	everyday := b.everyday * int64(days)
	out.Until, out.Days, out.Bills, out.BillsGEL = end.Format(store.DateLayout), days, bills, Amount(billsTotal)
	out.Everyday, out.Expected = Amount(everyday), Amount(billsTotal+everyday)
	out.FreeAfter = Amount(s.spendable - billsTotal - everyday)
	return out, nil
}

// monthSoFar is this month against the same day of the last, and a typical month.
type monthSoFar struct {
	Month         string `json:"month"`
	Day           int    `json:"day"`
	DaysInMonth   int    `json:"days_in_month"`
	Spent         Amount `json:"spent_gel"`
	Income        Amount `json:"income_gel"`
	LastMonthSame Amount `json:"last_month_same_day_gel"`
	TypicalMonth  Amount `json:"typical_month_gel"`
	Payments      int    `json:"payments"`
}

func (r *request) soFar(b *baseline) (monthSoFar, error) {
	start, end := store.MonthStart(r.today), r.today.AddDate(0, 0, 1)
	this, err := store.PeriodTotals(r.ctx, r.db, start, end)
	if err != nil {
		return monthSoFar{}, err
	}
	lastStart := start.AddDate(0, -1, 0)
	lastEnd := lastStart.AddDate(0, 0, r.today.Day())
	if lastEnd.After(start) {
		lastEnd = start
	}
	last, err := store.PeriodTotals(r.ctx, r.db, lastStart, lastEnd)
	if err != nil {
		return monthSoFar{}, err
	}
	return monthSoFar{
		Month: start.Format("2006-01"), Day: r.today.Day(), DaysInMonth: start.AddDate(0, 1, -1).Day(),
		Spent: Amount(this.Spending), Income: Amount(this.Income), LastMonthSame: Amount(last.Spending),
		TypicalMonth: Amount(b.spending), Payments: this.Payments,
	}, nil
}

type budgetBrief struct {
	Name    string `json:"name"`
	Limit   Amount `json:"limit_gel"`
	Spent   Amount `json:"spent_gel"`
	Percent int64  `json:"percent"`
}

type positionOut struct {
	AsOf          AsOf          `json:"as_of"`
	Spendable     Amount        `json:"spendable_gel"`
	SetAside      Amount        `json:"set_aside_gel"`
	OtherAssets   Amount        `json:"other_assets_gel"`
	Debts         Amount        `json:"debts_gel"`
	OwedToYou     Amount        `json:"owed_to_you_gel"`
	NetWorth      Amount        `json:"net_worth_gel"`
	ChangeInMonth Amount        `json:"net_worth_change_this_month_gel"`
	NoRate        []string      `json:"no_rate"` // currencies counted as 0, with no rate yet
	Accounts      []accountOut  `json:"accounts"`
	Items         []itemOut     `json:"items"`
	Salary        *SalaryOut    `json:"salary"`
	UntilPay      untilOut      `json:"until_pay"`
	ThisMonth     monthSoFar    `json:"this_month"`
	Typical       typicalOut    `json:"typical"`
	BudgetsNear   []budgetBrief `json:"budgets_near_or_over"` // at 80% or more
}

func position(r *request) (any, error) {
	asOf, err := r.asOf()
	if err != nil {
		return nil, err
	}
	s, err := r.standing()
	if err != nil {
		return nil, err
	}
	b, err := r.baselineOver(defaultMonths)
	if err != nil {
		return nil, err
	}
	pay, err := r.salary()
	if err != nil {
		return nil, err
	}
	until, err := r.until(s, b, pay)
	if err != nil {
		return nil, err
	}
	soFar, err := r.soFar(b)
	if err != nil {
		return nil, err
	}
	budgets, err := store.Budgets(r.ctx, r.db, r.now)
	if err != nil {
		return nil, err
	}
	near := []budgetBrief{}
	for _, l := range budgets.Budgeted() {
		if l.Percent() >= 80 {
			near = append(near, budgetBrief{clean(l.Name, 60), Amount(l.Limit), Amount(l.Spent), l.Percent()})
		}
	}
	noRate := s.summary.NoRate
	if noRate == nil {
		noRate = []string{}
	}
	monthEnd := store.MonthStart(r.today).AddDate(0, 0, -1).Format(store.DateLayout)
	return positionOut{
		AsOf: asOf, Spendable: Amount(s.spendable), SetAside: Amount(s.setAside), OtherAssets: Amount(s.otherIn),
		Debts: Amount(s.debts), OwedToYou: Amount(s.summary.Owed), NetWorth: Amount(s.summary.Total),
		ChangeInMonth: Amount(s.summary.Total - s.book.TotalAt(monthEnd)), NoRate: noRate,
		Accounts: s.accounts, Items: s.items, Salary: pay, UntilPay: until, ThisMonth: soFar,
		Typical: b.typical(), BudgetsNear: near,
	}, nil
}

// ---------- Habits ----------

type categoryHabit struct {
	Name       string `json:"name"`
	ThisMonth  Amount `json:"this_month_gel"`
	LastMonth  Amount `json:"last_month_gel"`
	Average    Amount `json:"average_gel"` // a month, over the months counted
	MonthsUsed int    `json:"months_used"`
	Budget     Amount `json:"budget_gel"` // 0: none
}

type merchantHabit struct {
	Name     string `json:"name"`
	Spent    Amount `json:"spent_gel"` // over the months counted
	PerMonth Amount `json:"per_month_gel"`
	Payments int    `json:"payments"`
	Last     string `json:"last"`
}

type habitsOut struct {
	AsOf       AsOf            `json:"as_of"`
	Months     []monthOut      `json:"months"` // full months, newest first
	Typical    typicalOut      `json:"typical"`
	ThisMonth  monthSoFar      `json:"this_month"`
	Salary     *SalaryOut      `json:"salary"`
	Categories []categoryHabit `json:"categories"` // biggest first
	Merchants  []merchantHabit `json:"merchants"`  // the biggest
}

func habits(r *request) (any, error) {
	months := defaultMonths
	if v := r.param("months"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 36 {
			return nil, badRequest("months", "months is a number from 1 to 36.")
		}
		months = n
	}
	asOf, err := r.asOf()
	if err != nil {
		return nil, err
	}
	b, err := r.baselineOver(months)
	if err != nil {
		return nil, err
	}
	soFar, err := r.soFar(b)
	if err != nil {
		return nil, err
	}
	pay, err := r.salary()
	if err != nil {
		return nil, err
	}
	budgets, err := store.Budgets(r.ctx, r.db, r.now)
	if err != nil {
		return nil, err
	}
	counted := len(b.months)
	series, err := store.MonthlyRange(r.ctx, r.db, b.from, b.to, store.Scope{})
	if err != nil {
		return nil, err
	}
	history := map[int64]store.CategorySeries{}
	for _, c := range series.Series {
		history[c.CategoryID] = c
	}
	categories := []categoryHabit{}
	for _, l := range budgets.Lines {
		h := history[l.CategoryID]
		if h.Total == 0 && l.Spent == 0 && l.LastMonth == 0 && l.Limit == 0 {
			continue
		}
		used := 0
		for _, v := range h.Values {
			if v > 0 {
				used++
			}
		}
		var average int64
		if counted > 0 {
			average = h.Total / int64(counted)
		}
		categories = append(categories, categoryHabit{clean(l.Name, 60), Amount(l.Spent), Amount(l.LastMonth), Amount(average), used, Amount(l.Limit)})
	}
	sort.SliceStable(categories, func(i, j int) bool { return categories[i].Average > categories[j].Average })
	top, err := store.MerchantList(r.ctx, r.db, b.from, b.to, store.Scope{}, "", 15)
	if err != nil {
		return nil, err
	}
	merchants := []merchantHabit{}
	for _, m := range top {
		var perMonth int64
		if counted > 0 {
			perMonth = m.Amount / int64(counted)
		}
		merchants = append(merchants, merchantHabit{clean(m.Name, 60), Amount(m.Amount), Amount(perMonth), m.Count, dateOf(m.Last)})
	}
	return habitsOut{asOf, b.months, b.typical(), soFar, pay, categories, merchants}, nil
}

func dateOf(stored string) string {
	if len(stored) < 10 {
		return stored
	}
	return stored[:10]
}

// ---------- Can he afford it? ----------

type payNowOut struct {
	SpendableAfter Amount  `json:"spendable_after_gel"`
	FreeAfter      Amount  `json:"free_at_next_pay_after_gel"` // what's left at his next pay, had he bought it today
	MonthsCovered  float64 `json:"months_of_spending_covered_after"`
	ShareOfIncome  int64   `json:"pct_of_typical_month_income"`
}

type saveUpOut struct {
	NetPerMonth      Amount   `json:"typical_net_per_month_gel"`
	GoalsPerMonth    Amount   `json:"goals_need_per_month_gel"` // what his dated savings goals already ask for
	LeftPerMonth     Amount   `json:"net_after_goals_per_month_gel"`
	StillNeeded      Amount   `json:"still_needed_gel"`      // the price, less what's free at his next pay
	MonthsAtNet      *float64 `json:"months_at_typical_net"` // null: he isn't saving at this rate
	EarliestMonth    string   `json:"earliest_month"`        // "" when that's null
	MonthsAfterGoals *float64 `json:"months_after_goals"`    // the same if his goals are kept up
}

type byDateOut struct {
	By             string  `json:"by"`
	Months         float64 `json:"months"`
	NeededPerMonth Amount  `json:"needed_per_month_gel"`
	PctOfNet       *int64  `json:"pct_of_typical_net"` // null: there's no net to be a part of
	Reachable      bool    `json:"reachable_at_typical_net"`
}

type affordOut struct {
	AsOf      AsOf       `json:"as_of"`
	Price     Amount     `json:"price"`
	Currency  string     `json:"currency"`
	PriceGEL  Amount     `json:"price_gel"`
	Spendable Amount     `json:"spendable_gel"`
	SetAside  Amount     `json:"set_aside_gel"`
	Debts     Amount     `json:"debts_gel"`
	Typical   typicalOut `json:"typical"`
	Salary    *SalaryOut `json:"salary"`
	UntilPay  untilOut   `json:"until_pay"`
	PayNow    payNowOut  `json:"pay_now"`
	SaveUp    saveUpOut  `json:"save_up"`
	ByDate    *byDateOut `json:"by_date"` // when a date was asked about
}

// rateToday is the newest stored rate on or before today, else the earliest.
func (r *request) rateToday(currency string) (float64, bool, error) {
	if currency == "GEL" {
		return 1, true, nil
	}
	var rate float64
	err := r.db.QueryRowContext(r.ctx, `SELECT rate_to_gel FROM fx_rates WHERE currency = ?
		ORDER BY date <= ? DESC, CASE WHEN date <= ? THEN date END DESC, date LIMIT 1`,
		currency, r.today.Format(store.DateLayout), r.today.Format(store.DateLayout)).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return rate, rate > 0, nil
}

func oneDecimal(v float64) float64 { return math.Round(v*10) / 10 }

func afford(r *request) (any, error) {
	price, err := money.Parse(r.param("price"))
	if err != nil || price <= 0 {
		return nil, badRequest("price", "price is what it costs, a number above 0.")
	}
	currency := r.param("currency")
	if currency == "" {
		currency = "GEL"
	}
	rate, ok, err := r.rateToday(currency)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, badRequest("currency", fmt.Sprintf("There's no exchange rate for %q: give the price in lari.", currency))
	}
	priceGEL := fx.ToGEL(price, rate)
	asOf, err := r.asOf()
	if err != nil {
		return nil, err
	}
	s, err := r.standing()
	if err != nil {
		return nil, err
	}
	b, err := r.baselineOver(defaultMonths)
	if err != nil {
		return nil, err
	}
	pay, err := r.salary()
	if err != nil {
		return nil, err
	}
	until, err := r.until(s, b, pay)
	if err != nil {
		return nil, err
	}

	out := affordOut{
		AsOf: asOf, Price: Amount(price), Currency: currency, PriceGEL: Amount(priceGEL), Spendable: Amount(s.spendable),
		SetAside: Amount(s.setAside), Debts: Amount(s.debts), Typical: b.typical(), Salary: pay, UntilPay: until,
	}
	out.PayNow = payNowOut{SpendableAfter: Amount(s.spendable - priceGEL), FreeAfter: Amount(int64(until.FreeAfter) - priceGEL)}
	if b.spending > 0 {
		out.PayNow.MonthsCovered = oneDecimal(float64(s.spendable+s.setAside-priceGEL) / float64(b.spending))
	}
	if b.income > 0 {
		out.PayNow.ShareOfIncome = priceGEL * 100 / b.income
	}

	var goals int64
	for _, g := range s.goals {
		goals += g.PerMonth // in the goal's currency; his are in lari, and it's a guide
	}
	needed := max(priceGEL-max(int64(until.FreeAfter), 0), 0)
	out.SaveUp = saveUpOut{NetPerMonth: Amount(b.net), GoalsPerMonth: Amount(goals), LeftPerMonth: Amount(b.net - goals), StillNeeded: Amount(needed)}
	monthsAt := func(perMonth int64) *float64 {
		if perMonth <= 0 {
			return nil
		}
		v := oneDecimal(float64(needed) / float64(perMonth))
		return &v
	}
	out.SaveUp.MonthsAtNet = monthsAt(b.net)
	out.SaveUp.MonthsAfterGoals = monthsAt(b.net - goals)
	if out.SaveUp.MonthsAtNet != nil {
		out.SaveUp.EarliestMonth = r.today.AddDate(0, int(math.Ceil(*out.SaveUp.MonthsAtNet)), 0).Format("2006-01")
	}

	if by := r.param("by"); by != "" {
		date, err := parseBy(by)
		if err != nil {
			return nil, err
		}
		months := date.Sub(r.today).Hours() / 24 / daysPerMonth
		if months <= 0 {
			return nil, badRequest("by", fmt.Sprintf("%s has passed.", by))
		}
		perMonth := int64(math.Ceil(float64(needed) / months))
		d := &byDateOut{By: date.Format(store.DateLayout), Months: oneDecimal(months), NeededPerMonth: Amount(perMonth), Reachable: b.net > 0 && perMonth <= b.net}
		if b.net > 0 {
			pct := perMonth * 100 / b.net
			d.PctOfNet = &pct
		}
		out.ByDate = d
	}
	return out, nil
}

// parseBy reads a day, or a month, which means its last day.
func parseBy(by string) (time.Time, error) {
	if t, err := time.ParseInLocation(store.DateLayout, by, store.Tbilisi); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation("2006-01", by, store.Tbilisi); err == nil {
		return t.AddDate(0, 1, -1), nil
	}
	return time.Time{}, badRequest("by", fmt.Sprintf("by %q isn't a day (2027-03-31) or a month (2027-03).", by))
}
