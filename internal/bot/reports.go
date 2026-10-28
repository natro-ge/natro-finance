package bot

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

func gel(minor int64) string { return money.FormatCurrency(minor, "GEL") }

// compared describes a difference in spending: "12.00 ₾ more than last week".
func compared(d int64, than string) string {
	switch {
	case d > 0:
		return gel(d) + " more than " + than
	case d < 0:
		return gel(-d) + " less than " + than
	}
	return "the same as " + than
}

// moreLess is a short spending difference: "12.00 ₾ more", "12.00 ₾ less".
func moreLess(d int64) string {
	switch {
	case d > 0:
		return gel(d) + " more"
	case d < 0:
		return gel(-d) + " less"
	}
	return "the same"
}

// upDown describes a change in a balance: "up 12.00 ₾", "down 12.00 ₾".
func upDown(d int64) string {
	if d < 0 {
		return "down " + gel(-d)
	}
	return "up " + gel(d)
}

func dayStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, store.Tbilisi)
}

// WeeklyReport is Sunday evening's message: the week's spending, budgets at
// risk, charges coming up, net worth, and what's waiting for an answer or a
// statement.
func (c *Core) WeeklyReport(ctx context.Context) (string, error) {
	now := c.now()
	day := dayStart(now)
	start := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7)) // Monday
	end := start.AddDate(0, 0, 7)
	tot, err := store.PeriodTotals(ctx, c.DB, start, end)
	if err != nil {
		return "", err
	}
	prev, err := store.PeriodTotals(ctx, c.DB, start.AddDate(0, 0, -7), start)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>Week %s – %s</b>\nSpent <b>%s</b>", start.Format("2 Jan"), end.AddDate(0, 0, -1).Format("2 Jan"), gel(tot.Spending))
	if prev.Spending > 0 {
		fmt.Fprintf(&b, ", %s", compared(tot.Spending-prev.Spending, "last week"))
	}
	if tot.Income > 0 {
		fmt.Fprintf(&b, "\nIncome %s", gel(tot.Income))
	}
	cats, err := store.CategoryTotals(ctx, c.DB, start, end, "expense")
	if err != nil {
		return "", err
	}
	for i, ct := range cats {
		if i == 3 {
			break
		}
		if i == 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "\n• %s  %s", esc(ct.Name), gel(ct.Amount))
	}

	// Budgets: only the ones that need attention.
	m, err := store.Budgets(ctx, c.DB, now)
	if err != nil {
		return "", err
	}
	if budgeted := m.Budgeted(); len(budgeted) > 0 {
		var warn []string
		for _, l := range budgeted {
			if l.Percent() >= 100 {
				warn = append(warn, fmt.Sprintf("• %s %d%%, over budget", esc(l.Name), l.Percent()))
			} else if l.Percent() >= 80 {
				warn = append(warn, fmt.Sprintf("• %s %d%%", esc(l.Name), l.Percent()))
			}
		}
		fmt.Fprintf(&b, "\n\n<b>Budgets</b> · %s left in %s", textutil.Plural(m.DaysLeft, "day"), m.Start.Format("January"))
		if len(warn) == 0 {
			b.WriteString("\nAll under 80%.")
		} else {
			b.WriteString("\n" + strings.Join(warn, "\n"))
		}
	}

	// Charges in the coming week.
	subs, err := store.RecurringList(ctx, c.DB, store.RecurringConfirmed)
	if err != nil {
		return "", err
	}
	var soon []string
	for _, r := range subs {
		if d := r.DaysUntil(now); d >= 0 && d <= 7 {
			next, _ := time.ParseInLocation(store.DateLayout, r.NextExpected, store.Tbilisi)
			soon = append(soon, fmt.Sprintf("• %s: %s on %s", esc(c.subName(r)), subAmount(r), next.Format("Mon 2 Jan")))
		}
	}
	if len(soon) > 0 {
		b.WriteString("\n\n<b>Coming up</b>\n" + strings.Join(soon, "\n"))
	}

	if book, err := networth.Load(ctx, c.DB); err != nil {
		return "", err
	} else if s := book.Now(now); s.HasData() {
		before := book.TotalAt(start.AddDate(0, 0, -1).Format(store.DateLayout))
		fmt.Fprintf(&b, "\n\n<b>Net worth</b> %s, %s this week", gel(s.Total), upDown(s.Total-before))
	}

	todo, err := c.todo(ctx)
	if err != nil {
		return "", err
	}
	if todo != "" {
		b.WriteString("\n\n<b>To do</b>\n" + todo)
	}
	b.WriteString("\n\nTime to import this week's statements: export them in the bank apps and send the .xlsx files here.")
	return b.String(), nil
}

// todo lists what waits for the owner on the dashboard: categories to pick
// or confirm, gap answers, amounts.
func (c *Core) todo(ctx context.Context) (string, error) {
	cov, err := store.GetCoverage(ctx, c.DB)
	if err != nil {
		return "", err
	}
	var suggested, gaps, amounts, pending int
	err = c.DB.QueryRowContext(ctx, `SELECT
			COUNT(*) FILTER (WHERE category_origin = 'ai' AND status IN `+store.CountedStatusSQL+`),
			COUNT(*) FILTER (WHERE status = 'missing' AND amount_minor != 0),
			COUNT(*) FILTER (WHERE status = 'missing' AND amount_minor = 0),
			COUNT(*) FILTER (WHERE status = 'pending')
		FROM transactions WHERE is_internal_transfer = 0`).Scan(&suggested, &gaps, &amounts, &pending)
	if err != nil {
		return "", err
	}
	var parts []string
	if cov.Uncategorized > 0 {
		parts = append(parts, "• "+textutil.Plural(cov.Uncategorized, "payment")+" without a category")
	}
	if suggested > 0 {
		parts = append(parts, "• "+textutil.Plural(suggested, "suggested category")+" to confirm on the Rules page")
	}
	if gaps > 0 {
		parts = append(parts, "• "+textutil.Plural(gaps, "balance gap")+" to explain")
	}
	if amounts > 0 {
		parts = append(parts, "• "+textutil.Plural(amounts, "payment")+" without an amount: fill it in on the Transactions page")
	}
	if pending > 0 {
		parts = append(parts, "• "+textutil.Plural(pending, "capture")+" waiting for a statement")
	}
	return strings.Join(parts, "\n"), nil
}

// MonthlyReport describes a finished month: income and spending against the
// month before and the average, category changes, budgets kept, recurring
// charges and net worth.
func (c *Core) MonthlyReport(ctx context.Context, month time.Time) (string, error) {
	start := store.MonthStart(month)
	end := start.AddDate(0, 1, 0)
	prevStart := start.AddDate(0, -1, 0)
	tot, err := store.PeriodTotals(ctx, c.DB, start, end)
	if err != nil {
		return "", err
	}
	prev, err := store.PeriodTotals(ctx, c.DB, prevStart, start)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>%s</b>\nSpent <b>%s</b> · income %s · ", start.Format("January 2006"), gel(tot.Spending), gel(tot.Income))
	if net := tot.Income - tot.Spending; net >= 0 {
		fmt.Fprintf(&b, "saved <b>%s</b>", gel(net))
		if tot.Income > 0 {
			fmt.Fprintf(&b, " (%d%%)", net*100/tot.Income)
		}
	} else {
		fmt.Fprintf(&b, "<b>%s more out than in</b>", gel(-net))
	}
	var cmp []string
	if prev.Count > 0 {
		cmp = append(cmp, compared(tot.Spending-prev.Spending, prevStart.Format("January")))
	}
	yearAgo := start.AddDate(-1, 0, 0)
	if first, err := store.FirstTransaction(ctx, c.DB); err != nil {
		return "", err
	} else if !first.IsZero() && !yearAgo.Before(first) {
		ly, err := store.Spending(ctx, c.DB, yearAgo, yearAgo.AddDate(0, 1, 0), store.Scope{})
		if err != nil {
			return "", err
		}
		cmp = append(cmp, compared(tot.Spending-ly, yearAgo.Format("January 2006")))
	}
	// Average of up to three months before, counting only months with data.
	var sum int64
	n := 0
	for i := 1; i <= 3; i++ {
		ms := start.AddDate(0, -i, 0)
		t, err := store.PeriodTotals(ctx, c.DB, ms, ms.AddDate(0, 1, 0))
		if err != nil {
			return "", err
		}
		if t.Count > 0 {
			sum += t.Spending
			n++
		}
	}
	if n > 1 {
		cmp = append(cmp, compared(tot.Spending-sum/int64(n), fmt.Sprintf("the %d-month average", n)))
	}
	for _, c := range cmp {
		b.WriteString("\n• " + c)
	}
	if tot.Count == 0 {
		b.WriteString("\nNo transactions that month.")
		return b.String(), nil
	}

	cats, err := store.CategoryTotals(ctx, c.DB, start, end, "expense")
	if err != nil {
		return "", err
	}
	prevCats, err := store.CategoryTotals(ctx, c.DB, prevStart, start, "expense")
	if err != nil {
		return "", err
	}
	before := map[int64]int64{}
	for _, ct := range prevCats {
		before[ct.CategoryID] = ct.Amount
	}
	b.WriteString("\n\n<b>Top categories</b>")
	for i, ct := range cats {
		if i == 5 {
			break
		}
		fmt.Fprintf(&b, "\n• %s  %s", esc(ct.Name), gel(ct.Amount))
		if p, ok := before[ct.CategoryID]; ok && prev.Count > 0 {
			fmt.Fprintf(&b, " (%s)", moreLess(ct.Amount-p))
		} else if prev.Count > 0 {
			b.WriteString(" (new)")
		}
	}

	// Budgets against that month's spending (today's limits).
	m, err := store.Budgets(ctx, c.DB, end.Add(-time.Second))
	if err != nil {
		return "", err
	}
	if budgeted := m.Budgeted(); len(budgeted) > 0 {
		var over []string
		for _, l := range budgeted {
			if l.Left() < 0 {
				over = append(over, fmt.Sprintf("%s (+%s)", esc(l.Name), gel(-l.Left())))
			}
		}
		fmt.Fprintf(&b, "\n\n<b>Budgets</b> · %d of %d kept", len(budgeted)-len(over), len(budgeted))
		if len(over) > 0 {
			sort.Strings(over)
			b.WriteString("\nOver: " + strings.Join(over, ", "))
		}
	}

	subs, err := store.RecurringList(ctx, c.DB, store.RecurringConfirmed)
	if err != nil {
		return "", err
	}
	if len(subs) > 0 {
		var monthly int64
		for _, r := range subs {
			monthly += r.MonthlyGEL()
		}
		fmt.Fprintf(&b, "\n\n<b>Subscriptions &amp; bills</b> · %s a month (%d)", gel(monthly), len(subs))
	}

	if people, total, err := store.Owed(ctx, c.DB); err != nil {
		return "", err
	} else if total > 0 {
		names := make([]string, len(people))
		for i, p := range people {
			names[i] = esc(p.Person)
		}
		fmt.Fprintf(&b, "\n<b>Owed to you</b> · %s (%s)", gel(total), strings.Join(names, ", "))
	}

	book, err := networth.Load(ctx, c.DB)
	if err != nil {
		return "", err
	}
	if goals, err := store.Goals(ctx, c.DB, false); err != nil {
		return "", err
	} else if len(goals) > 0 {
		b.WriteString("\n<b>Goals</b>")
		for _, g := range goals {
			b.WriteString("\n• " + goalLine(book.Goal(g, end.Add(-time.Second))))
		}
	}
	if book.Now(c.now()).HasData() {
		last := book.TotalAt(end.AddDate(0, 0, -1).Format(store.DateLayout))
		first := book.TotalAt(start.AddDate(0, 0, -1).Format(store.DateLayout))
		fmt.Fprintf(&b, "\n<b>Net worth</b> · %s at the end of %s, %s", gel(last), start.Format("January"), upDown(last-first))
	}
	if c.PublicURL != "" {
		fmt.Fprintf(&b, "\n\n<a href=\"%s/reports/%s\">The full report</a>, to read or save as PDF", esc(c.PublicURL), start.Format("2006-01"))
	}
	return b.String(), nil
}
