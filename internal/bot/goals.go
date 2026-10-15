package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// goalLine describes a goal in one line: "Trip 51% · 4,109.40 of 8,000.00 ₾".
func goalLine(p networth.GoalProgress) string {
	line := fmt.Sprintf("<b>%s</b> %d%% · %s of %s", esc(p.Name), p.Percent,
		money.Format(p.Current), money.FormatCurrency(p.TargetMinor, p.Currency))
	switch p.Status() {
	case "reached":
		line += " · reached"
	case "behind":
		line += fmt.Sprintf(" · %s behind", money.FormatCurrency(p.Behind(), p.Currency))
	}
	return line
}

// Goals lists the savings goals (/goals).
func (c *Core) Goals(ctx context.Context) (string, error) {
	goals, err := store.Goals(ctx, c.DB, false)
	if err != nil {
		return "", err
	}
	if len(goals) == 0 {
		return "No goals yet. Add one on the dashboard's Goals page: an amount to reach, followed by the accounts you link to it.", nil
	}
	book, err := networth.Load(ctx, c.DB)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("<b>Goals</b>")
	for _, g := range goals {
		p := book.Goal(g, c.now())
		b.WriteString("\n\n" + goalLine(p))
		if !p.Reached && g.TargetDate != "" && p.PerMonth > 0 {
			fmt.Fprintf(&b, "\n%s a month to reach it by %s", money.FormatCurrency(p.PerMonth, p.Currency), dateOf(g.TargetDate))
		}
		if p.Pace > 0 && !p.Reached {
			fmt.Fprintf(&b, "\nSaving %s a month", money.FormatCurrency(p.Pace, p.Currency))
			if !p.ETA.IsZero() {
				fmt.Fprintf(&b, ": there around %s", p.ETA.Format("January 2006"))
			}
		}
	}
	return b.String(), nil
}

func dateOf(day string) string {
	t, err := store.ParseTime(day)
	if err != nil {
		return day
	}
	return t.Format("2 Jan 2006")
}

// GoalsReached announces goals that reached their target, once each.
func (c *Core) GoalsReached(ctx context.Context) ([]string, error) {
	goals, err := store.Goals(ctx, c.DB, false)
	if err != nil || len(goals) == 0 {
		return nil, err
	}
	book, err := networth.Load(ctx, c.DB)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, g := range goals {
		p := book.Goal(g, c.now())
		if !p.Reached {
			continue
		}
		first, err := once(ctx, c.DB, "goal_reached", strconv.FormatInt(g.ID, 10), c.now())
		if err != nil {
			return nil, err
		}
		if first {
			out = append(out, fmt.Sprintf("<b>Goal reached: %s</b>\n%s saved, the target was %s. Archive it on the Goals page when you're done with it.",
				esc(g.Name), money.FormatCurrency(p.Current, p.Currency), money.FormatCurrency(g.TargetMinor, g.Currency)))
		}
	}
	return out, nil
}
