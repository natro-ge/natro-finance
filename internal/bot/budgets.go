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
