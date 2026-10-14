package bot

import (
	"context"
	"fmt"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// textBar draws a 10-step progress bar for a percentage.
func textBar(pct int64) string {
	n := pct / 10
	if n > 10 {
		n = 10
	}
	if n < 0 {
		n = 0
	}
	return strings.Repeat("▓", int(n)) + strings.Repeat("░", int(10-n))
}

// Budget lists this month's budgets, fullest first (/budget).
func (c *Core) Budget(ctx context.Context) (string, error) {
	m, err := store.Budgets(ctx, c.DB, c.now())
	if err != nil {
		return "", err
	}
	lines := m.Budgeted()
	if len(lines) == 0 {
		return "No budgets yet. Set them on the dashboard's Budgets page: it suggests amounts from your average spending.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>Budgets · %s</b> (%s left)", m.Start.Format("January"), textutil.Plural(m.DaysLeft, "day"))
	for _, l := range lines {
		fmt.Fprintf(&b, "\n\n%s <b>%d%%</b>\n<code>%s</code> %s / %s", esc(l.Name), l.Percent(),
			textBar(l.Percent()), money.Format(l.Spent), money.FormatCurrency(l.Limit, "GEL"))
		if l.Left() < 0 {
			fmt.Fprintf(&b, " · over by %s", money.FormatCurrency(-l.Left(), "GEL"))
		}
	}
	limit, spent := m.Totals()
	fmt.Fprintf(&b, "\n\nAll budgets: %s of %s", money.FormatCurrency(spent, "GEL"), money.FormatCurrency(limit, "GEL"))
	return b.String(), nil
}

// BudgetAlerts returns a warning for each budget that crossed one of its
// thresholds (80% and 100% by default) this month and hasn't been warned
// about at that level yet. When several are crossed at once, only the
// highest is mentioned.
func (c *Core) BudgetAlerts(ctx context.Context) ([]string, error) {
	now := c.now()
	m, err := store.Budgets(ctx, c.DB, now)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range m.Budgeted() {
		pct := l.Percent()
		top, fresh := 0, false
		for _, t := range l.AlertAt {
			if pct < int64(t) {
				break
			}
			// The limit is part of the key: changing a budget re-arms its alerts.
			ok, err := once(ctx, c.DB, "budget", fmt.Sprintf("%d|%s|%d|%d", l.CategoryID, m.Start.Format("2006-01"), t, l.Limit), now)
			if err != nil {
				return nil, err
			}
			top, fresh = t, ok
		}
		if top == 0 || !fresh {
			continue
		}
		days := textutil.Plural(m.DaysLeft, "day")
		if top >= 100 {
			out = append(out, fmt.Sprintf("<b>Budget alert</b>\n<b>%s</b> is over budget: %s of %s (%d%%), %s left in %s.",
				esc(l.Name), money.FormatCurrency(l.Spent, "GEL"), money.FormatCurrency(l.Limit, "GEL"), pct, days, m.Start.Format("January")))
			continue
		}
		out = append(out, fmt.Sprintf("<b>Budget alert</b>\n<b>%s</b>: %d%% of the %s budget used, %s left for %s.",
			esc(l.Name), pct, money.FormatCurrency(l.Limit, "GEL"), money.FormatCurrency(l.Left(), "GEL"), days))
	}
	return out, nil
}
