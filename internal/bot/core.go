// Package bot is the Telegram bot (PLAN.md section 8): summaries and quick
// cash entry on command, weekly and monthly reports, and the few alerts that
// need an answer or mean something broke. Captured payments themselves send
// nothing. It answers only the owner.
package bot

import (
	"context"
	"fmt"
	"html"
	"sort"
	"strings"
	"sync"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// Button is an inline keyboard button (kept free of the Telegram library so
// the core is testable).
type Button struct {
	Text string
	Data string
}

// Reply is a message to send or an edit to make.
type Reply struct {
	Text      string // Telegram HTML
	Keyboard  [][]Button
	ForceText bool // ask for a typed reply (a cash count)
}

// Core holds the bot's logic, independent of Telegram.
type Core struct {
	DB     *store.DB
	Detail string // "full" (amount + merchant) or "minimal" (amount + category)
	Now    func() time.Time
	// PublicURL is the dashboard's address, for links ("" = no links).
	PublicURL string

	mu   sync.Mutex
	undo func(ctx context.Context) (string, error)
}

func (c *Core) now() time.Time {
	if c.Now != nil {
		return c.Now().In(store.Tbilisi)
	}
	return time.Now().In(store.Tbilisi)
}

func esc(s string) string { return html.EscapeString(s) }

// errText reports an error to the owner.
func errText(err error) string { return "<b>Error:</b> " + esc(err.Error()) }

func (c *Core) setUndo(f func(ctx context.Context) (string, error)) {
	c.mu.Lock()
	c.undo = f
	c.mu.Unlock()
}

// Undo reverts the last change made through the bot.
func (c *Core) Undo(ctx context.Context) (string, error) {
	c.mu.Lock()
	f := c.undo
	c.undo = nil
	c.mu.Unlock()
	if f == nil {
		return "Nothing to undo.", nil
	}
	return f(ctx)
}

// Summary describes spending over [from, to).
func (c *Core) Summary(ctx context.Context, title string, from, to time.Time, compareFrom, compareTo time.Time, categoryFilter string) (string, error) {
	tot, err := store.PeriodTotals(ctx, c.DB, from, to)
	if err != nil {
		return "", err
	}
	cats, err := store.CategoryTotals(ctx, c.DB, from, to, "expense")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>\n", esc(title))
	if categoryFilter != "" {
		f := textutil.Fold(categoryFilter)
		for _, ct := range cats {
			if strings.Contains(textutil.Fold(ct.Name), f) {
				fmt.Fprintf(&b, "%s: <b>%s</b> (%s)\n", esc(ct.Name), money.FormatCurrency(ct.Amount, "GEL"), textutil.Plural(ct.Count, "payment"))
				return b.String(), nil
			}
		}
		fmt.Fprintf(&b, "Nothing spent on “%s”.", esc(categoryFilter))
		return b.String(), nil
	}
	fmt.Fprintf(&b, "Spent <b>%s</b>", money.FormatCurrency(tot.Spending, "GEL"))
	if !compareFrom.IsZero() {
		prev, err := store.PeriodTotals(ctx, c.DB, compareFrom, compareTo)
		if err != nil {
			return "", err
		}
		if prev.Spending > 0 {
			fmt.Fprintf(&b, "\n%s", compared(tot.Spending-prev.Spending, "last time"))
		}
	}
	if tot.Income > 0 {
		fmt.Fprintf(&b, "\nIncome %s", money.FormatCurrency(tot.Income, "GEL"))
	}
	sort.SliceStable(cats, func(i, j int) bool { return cats[i].Amount > cats[j].Amount })
	if len(cats) > 0 {
		b.WriteString("\n")
	}
	for i, ct := range cats {
		if i == 5 {
			break
		}
		fmt.Fprintf(&b, "\n• %s  %s", esc(ct.Name), money.FormatCurrency(ct.Amount, "GEL"))
	}
	if tot.Count == 0 {
		b.WriteString("\nNo transactions yet.")
	}
	return b.String(), nil
}

// Period summaries for the commands.
func (c *Core) Today(ctx context.Context) (string, error) {
	now := c.now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
	return c.Summary(ctx, "Today", day, day.AddDate(0, 0, 1), day.AddDate(0, 0, -7), day.AddDate(0, 0, -6), "")
}

func (c *Core) Week(ctx context.Context) (string, error) {
	now := c.now()
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
	start := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7)) // Monday
	elapsed := now.Sub(start)
	return c.Summary(ctx, "This week", start, start.AddDate(0, 0, 7), start.AddDate(0, 0, -7), start.AddDate(0, 0, -7).Add(elapsed), "")
}

func (c *Core) Month(ctx context.Context, category string) (string, error) {
	now := c.now()
	start := store.MonthStart(now)
	prev := start.AddDate(0, -1, 0)
	return c.Summary(ctx, now.Format("January"), start, start.AddDate(0, 1, 0), prev, prev.Add(now.Sub(start)), category)
}

// Balances lists each account's balance and net worth in GEL (/balance).
func (c *Core) Balances(ctx context.Context) (string, error) {
	book, err := networth.Load(ctx, c.DB)
	if err != nil {
		return "", err
	}
	now := c.now()
	s := book.Now(now)
	if !s.HasData() {
		return "No balances yet: they come from statements, TBC SMS, and what you add on the dashboard's Net worth page.", nil
	}
	var b strings.Builder
	b.WriteString("<b>Balances</b>\n")
	for _, a := range s.Accounts {
		at, _ := store.ParseTime(a.AnchorAt)
		fmt.Fprintf(&b, "\n%s  <b>%s</b>", esc(a.Label()), money.FormatCurrency(a.Balance, a.Currency))
		if a.Currency != "GEL" && a.HasRate {
			fmt.Fprintf(&b, " ≈ %s", money.FormatCurrency(a.GEL, "GEL"))
		}
		note := at.Format("02 Jan") + " " + a.SourceLabel()
		if a.After > 0 {
			note += fmt.Sprintf(" + %d since", a.After)
		}
		fmt.Fprintf(&b, " <i>(%s)</i>", note)
	}
	for _, it := range s.Items {
		v := money.FormatCurrency(it.Value, it.Currency)
		if it.Kind == "debt" {
			v = "−" + v
		}
		fmt.Fprintf(&b, "\n%s  <b>%s</b>", esc(it.Name), v)
	}
	fmt.Fprintf(&b, "\n\n<b>Net worth %s</b>", money.FormatCurrency(s.Total, "GEL"))
	prev := book.TotalAt(store.MonthStart(now).AddDate(0, 0, -1).Format(store.DateLayout))
	if d := s.Total - prev; d != 0 {
		fmt.Fprintf(&b, "\n%s this month", upDown(d))
	}
	if len(s.NoRate) > 0 {
		fmt.Fprintf(&b, "\n<i>No exchange rate yet for %s: counted as 0.</i>", strings.Join(s.NoRate, ", "))
	}
	return b.String(), nil
}

// Help lists the commands.
const Help = `<b>Commands</b>
/today, /week, /month [category] — spending
/balance — balances and net worth
/budget — this month's budgets
/subs — subscriptions and bills
/report — last month's report
/add 15 taxi — log a cash expense (/add 20 usd dinner)
/cash — the cash wallet; after counting, /cash 80
/owed — who owes you what
/goals — savings goals
/undo — revert the last change
Send a statement (.xlsx) to import it.`
