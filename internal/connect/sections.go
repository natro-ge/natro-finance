package connect

import (
	"fmt"
	"net/http"
	"sort"

	"tuxa.ge/finance/internal/store"
)

// The rest of the app's pages, as data: one section a question. A new section
// needs nothing new of whoever reads this: /about and a wrong name both list them.

// Sections are what /section/{what} can answer.
var Sections = []string{"budgets", "subscriptions", "goals", "owed", "networth", "categories", "tags"}

type aboutOut struct {
	Version   int      `json:"version"`
	Today     string   `json:"today"`
	FirstDay  string   `json:"first_day"` // the ledger's first day, "" when it's empty
	Periods   []string `json:"periods"`   // and a month (2026-07), a year (2026), or from and to
	Sections  []string `json:"sections"`
	Questions []string `json:"questions"`
}

func about(r *request) (any, error) {
	first, err := store.FirstTransaction(r.ctx, r.db)
	if err != nil {
		return nil, err
	}
	out := aboutOut{
		Version: Version, Today: r.today.Format(store.DateLayout), Periods: Presets, Sections: Sections,
		Questions: []string{"position", "habits", "afford", "spending", "transactions", "transactions/{id}", "review", "section/{what}"},
	}
	if !first.IsZero() {
		out.FirstDay = first.Format(store.DateLayout)
	}
	return out, nil
}

func section(r *request) (any, error) {
	switch what := r.http.PathValue("what"); what {
	case "budgets":
		return budgetsSection(r)
	case "subscriptions":
		return subscriptionsSection(r)
	case "goals":
		return goalsSection(r)
	case "owed":
		return owedSection(r)
	case "networth":
		return networthSection(r)
	case "categories":
		return categoriesSection(r)
	case "tags":
		return tagsSection(r)
	default:
		return nil, &failure{http.StatusNotFound, "section", fmt.Sprintf("There's no section %q: these are the sections.", what), Sections}
	}
}

// ---------- Budgets ----------

type budgetLine struct {
	Name      string `json:"name"`
	Limit     Amount `json:"limit_gel"`
	Spent     Amount `json:"spent_gel"`
	Left      Amount `json:"left_gel"`
	Percent   int64  `json:"percent"`
	OnPace    Amount `json:"on_pace_by_today_gel"` // the limit, spread evenly to today
	LastMonth Amount `json:"last_month_gel"`
	Average   Amount `json:"average_gel"`
}

type unbudgeted struct {
	Name    string `json:"name"`
	Spent   Amount `json:"spent_gel"`
	Average Amount `json:"average_gel"`
}

type budgetsOut struct {
	Month      string       `json:"month"`
	DaysLeft   int          `json:"days_left"`
	Limit      Amount       `json:"limit_gel"`
	Spent      Amount       `json:"spent_gel"`
	Lines      []budgetLine `json:"lines"`      // fullest first
	WithoutOne []unbudgeted `json:"unbudgeted"` // what's spent with no budget, biggest first
}

func budgetsSection(r *request) (any, error) {
	m, err := store.Budgets(r.ctx, r.db, r.now)
	if err != nil {
		return nil, err
	}
	limit, spent := m.Totals()
	days := m.Start.AddDate(0, 1, -1).Day()
	out := budgetsOut{Month: m.Start.Format("2006-01"), DaysLeft: m.DaysLeft, Limit: Amount(limit), Spent: Amount(spent), Lines: []budgetLine{}, WithoutOne: []unbudgeted{}}
	for _, l := range m.Budgeted() {
		out.Lines = append(out.Lines, budgetLine{
			Name: clean(l.Name, 60), Limit: Amount(l.Limit), Spent: Amount(l.Spent), Left: Amount(l.Left()), Percent: l.Percent(),
			OnPace: Amount(l.Limit * int64(r.today.Day()) / int64(days)), LastMonth: Amount(l.LastMonth), Average: Amount(l.Average),
		})
	}
	for _, l := range m.Lines {
		if l.Limit == 0 && (l.Spent > 0 || l.Average > 0) {
			out.WithoutOne = append(out.WithoutOne, unbudgeted{clean(l.Name, 60), Amount(l.Spent), Amount(l.Average)})
		}
	}
	sort.SliceStable(out.WithoutOne, func(i, j int) bool { return out.WithoutOne[i].Spent > out.WithoutOne[j].Spent })
	return out, nil
}

// ---------- Subscriptions and bills ----------

type chargeOut struct {
	Name      string `json:"name"`
	Amount    Amount `json:"amount"`
	Currency  string `json:"currency"`
	GEL       Amount `json:"gel"`
	Varies    bool   `json:"amount_varies"`
	Period    string `json:"period"`
	PerMonth  Amount `json:"per_month_gel"`
	Category  string `json:"category"`
	Next      string `json:"next_expected"`
	DaysUntil int    `json:"days_until"` // negative: it's late
	Last      string `json:"last_seen"`
	Charges   int    `json:"charges"`
}

type subscriptionsOut struct {
	Confirmed     []chargeOut `json:"confirmed"`
	Suggested     []chargeOut `json:"suggested"` // look regular, waiting for his yes
	ConfirmedCost Amount      `json:"confirmed_per_month_gel"`
}

func subscriptionsSection(r *request) (any, error) {
	all, err := store.RecurringList(r.ctx, r.db, "")
	if err != nil {
		return nil, err
	}
	out := subscriptionsOut{Confirmed: []chargeOut{}, Suggested: []chargeOut{}}
	for _, c := range all {
		line := chargeOut{
			Name: clean(c.Name, 60), Amount: Amount(c.Amount), Currency: c.Currency, GEL: Amount(c.AmountGEL), Varies: c.AmountVaries,
			Period: c.Period, PerMonth: Amount(c.MonthlyGEL()), Category: clean(c.CategoryName, 60), Next: c.NextExpected,
			DaysUntil: c.DaysUntil(r.now), Last: c.LastSeen, Charges: c.Charges,
		}
		switch c.Status {
		case store.RecurringConfirmed:
			out.Confirmed = append(out.Confirmed, line)
			out.ConfirmedCost += Amount(c.MonthlyGEL())
		case store.RecurringCandidate:
			out.Suggested = append(out.Suggested, line)
		}
	}
	return out, nil
}

// ---------- Savings goals ----------

type goalOut struct {
	Name     string `json:"name"`
	Target   Amount `json:"target"`
	Currency string `json:"currency"`
	By       string `json:"target_date"`
	Current  Amount `json:"current"`
	Saved    Amount `json:"saved_since_start"`
	Left     Amount `json:"left"`
	Percent  int    `json:"percent"`
	Status   string `json:"status"` // reached, on track, behind; "" without a date
	PerMonth Amount `json:"needed_per_month"`
	Pace     Amount `json:"pace_per_month"`
	ETA      string `json:"reached_at_this_pace"` // "": not growing, or reached
}

type goalsOut struct {
	Goals []goalOut `json:"goals"`
}

func goalsSection(r *request) (any, error) {
	s, err := r.standing()
	if err != nil {
		return nil, err
	}
	out := goalsOut{Goals: []goalOut{}}
	for _, p := range s.goals {
		g := goalOut{
			Name: clean(p.Name, 60), Target: Amount(p.TargetMinor), Currency: p.Currency, By: p.TargetDate, Current: Amount(p.Current),
			Saved: Amount(p.Saved), Left: Amount(p.Left), Percent: p.Percent, Status: p.Status(), PerMonth: Amount(p.PerMonth), Pace: Amount(p.Pace),
		}
		if !p.ETA.IsZero() {
			g.ETA = p.ETA.Format(store.DateLayout)
		}
		out.Goals = append(out.Goals, g)
	}
	return out, nil
}

// ---------- Who owes him ----------

type owedShare struct {
	Payee string `json:"payee"`
	Date  string `json:"date"`
	GEL   Amount `json:"gel"`
}

type owedPerson struct {
	Person string      `json:"person"`
	GEL    Amount      `json:"gel"`
	Shares []owedShare `json:"shares"`
}

type owedOut struct {
	Total  Amount       `json:"total_gel"`
	People []owedPerson `json:"people"`
}

func owedSection(r *request) (any, error) {
	people, total, err := store.Owed(r.ctx, r.db)
	if err != nil {
		return nil, err
	}
	out := owedOut{Total: Amount(total), People: []owedPerson{}}
	for _, p := range people {
		person := owedPerson{clean(p.Person, 60), Amount(p.GEL), []owedShare{}}
		for _, s := range p.Shares {
			person.Shares = append(person.Shares, owedShare{clean(s.Payee, 60), dateOf(s.OccurredAt), Amount(s.GEL)})
		}
		out.People = append(out.People, person)
	}
	return out, nil
}

// ---------- Net worth over time ----------

type monthEnd struct {
	Date  string `json:"date"`
	Total Amount `json:"total_gel"`
}

type networthOut struct {
	Now       Amount     `json:"now_gel"`
	MonthEnds []monthEnd `json:"month_ends"` // newest first, a year's
}

func networthSection(r *request) (any, error) {
	s, err := r.standing()
	if err != nil {
		return nil, err
	}
	out := networthOut{Now: Amount(s.summary.Total), MonthEnds: []monthEnd{}}
	first := s.book.First()
	month := store.MonthStart(r.today)
	for i := 0; i < 13; i++ {
		day := month.AddDate(0, -i, -1).Format(store.DateLayout)
		if first == "" || day < first {
			break
		}
		out.MonthEnds = append(out.MonthEnds, monthEnd{day, Amount(s.book.TotalAt(day))})
	}
	return out, nil
}

// ---------- Names ----------

type categoryName struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type categoriesOut struct {
	Categories []categoryName `json:"categories"`
}

func categoriesSection(r *request) (any, error) {
	cats, err := store.Categories(r.ctx, r.db)
	if err != nil {
		return nil, err
	}
	out := categoriesOut{Categories: []categoryName{}}
	for _, c := range cats {
		out.Categories = append(out.Categories, categoryName{clean(c.Name, 60), c.Kind})
	}
	return out, nil
}

type tagsOut struct {
	Tags []string `json:"tags"`
}

func tagsSection(r *request) (any, error) {
	tags, err := store.TagNames(r.ctx, r.db)
	if err != nil {
		return nil, err
	}
	out := tagsOut{Tags: []string{}}
	for _, t := range tags {
		out.Tags = append(out.Tags, clean(t.Name, 60))
	}
	return out, nil
}
