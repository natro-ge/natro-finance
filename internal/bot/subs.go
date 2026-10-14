package bot

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/recurring"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// maxCandidateButtons keeps the /subs keyboard short.
const maxCandidateButtons = 8

// subName is the payee, or its category at the "minimal" detail level.
func (c *Core) subName(r store.Recurring) string {
	if c.Detail == "minimal" {
		if r.CategoryName != "" {
			return r.CategoryIcon + " " + r.CategoryName
		}
		return "Charge #" + strconv.FormatInt(r.ID, 10)
	}
	return r.Name
}

func subAmount(r store.Recurring) string {
	s := money.FormatCurrency(r.Amount, r.Currency)
	if r.AmountVaries {
		s = "about " + s
	}
	if r.Currency != "GEL" && r.AmountGEL > 0 {
		s += " ≈ " + money.FormatCurrency(r.AmountGEL, "GEL")
	}
	return s
}

func inDays(d int) string {
	switch {
	case d == 0:
		return "today"
	case d == 1:
		return "tomorrow"
	case d > 1:
		return "in " + textutil.Plural(d, "day")
	}
	return "due " + textutil.Plural(-d, "day") + " ago"
}

// Subs lists confirmed subscriptions and bills, and the candidates with
// buttons to confirm or dismiss them (/subs).
func (c *Core) Subs(ctx context.Context) (Reply, error) {
	now := c.now()
	if _, err := recurring.Detect(ctx, c.DB, now); err != nil {
		return Reply{}, err
	}
	return c.subsReply(ctx, "")
}

func (c *Core) subsReply(ctx context.Context, intro string) (Reply, error) {
	now := c.now()
	all, err := store.RecurringList(ctx, c.DB, "")
	if err != nil {
		return Reply{}, err
	}
	var confirmed, candidates []store.Recurring
	var monthly int64
	for _, r := range all {
		switch r.Status {
		case store.RecurringConfirmed:
			confirmed = append(confirmed, r)
			monthly += r.MonthlyGEL()
		case store.RecurringCandidate:
			candidates = append(candidates, r)
		}
	}
	var b strings.Builder
	if intro != "" {
		b.WriteString(intro + "\n\n")
	}
	fmt.Fprintf(&b, "<b>Subscriptions &amp; bills</b>")
	if len(confirmed) == 0 {
		b.WriteString("\nNone confirmed yet.")
	} else {
		fmt.Fprintf(&b, " · %s a month", money.FormatCurrency(monthly, "GEL"))
	}
	for _, r := range confirmed {
		next, _ := time.ParseInLocation(store.DateLayout, r.NextExpected, store.Tbilisi)
		fmt.Fprintf(&b, "\n• %s: %s %s · next %s (%s)", esc(c.subName(r)), subAmount(r), r.Period, next.Format("02 Jan"), inDays(r.DaysUntil(now)))
	}
	var kb [][]Button
	if len(candidates) > 0 {
		b.WriteString("\n\n<b>Found in your payments.</b> Subscriptions or regular bills? ✓ confirms one, ✗ dismisses it.")
		for i, r := range candidates {
			if i == maxCandidateButtons {
				fmt.Fprintf(&b, "\n…and %d more on the dashboard's Subscriptions page.", len(candidates)-i)
				break
			}
			first, _ := time.ParseInLocation(store.DateLayout, r.FirstSeen, store.Tbilisi)
			fmt.Fprintf(&b, "\n%d. %s: %s %s, %s since %s", i+1, esc(c.subName(r)), subAmount(r), r.Period,
				textutil.Plural(r.Charges, "charge"), first.Format("02 Jan"))
			id := strconv.FormatInt(r.ID, 10)
			kb = append(kb, []Button{{fmt.Sprintf("✓ %d. %s", i+1, short(c.subName(r), 24)), "rc:" + id}, {"✗", "rd:" + id}})
		}
	}
	return Reply{Text: b.String(), Keyboard: kb}, nil
}

func short(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// SetSubStatus confirms or dismisses a candidate from its button and
// returns the refreshed list.
func (c *Core) SetSubStatus(ctx context.Context, id int64, status string) (Reply, string, error) {
	if err := store.SetRecurringStatus(ctx, c.DB, id, status); err != nil {
		return Reply{}, "", err
	}
	note := "Dismissed."
	if status == store.RecurringConfirmed {
		note = "Confirmed: a reminder comes two days before each charge."
	}
	r, err := c.subsReply(ctx, "")
	return r, note, err
}

// SubReminders returns a reminder for confirmed charges due within two days,
// once per charge.
func (c *Core) SubReminders(ctx context.Context) (string, error) {
	now := c.now()
	confirmed, err := store.RecurringList(ctx, c.DB, store.RecurringConfirmed)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, r := range confirmed {
		d := r.DaysUntil(now)
		if d < 0 || d > 2 {
			continue
		}
		if ok, err := once(ctx, c.DB, "sub_reminder", strconv.FormatInt(r.ID, 10)+"|"+r.NextExpected, now); err != nil {
			return "", err
		} else if !ok {
			continue
		}
		lines = append(lines, fmt.Sprintf("• %s: %s %s", esc(c.subName(r)), subAmount(r), inDays(d)))
	}
	if len(lines) == 0 {
		return "", nil
	}
	return "🔔 <b>Coming up</b>\n" + strings.Join(lines, "\n"), nil
}

// DetectSubs looks for new recurring charges (daily) and describes any new
// candidates with buttons; an empty Reply means nothing new.
func (c *Core) DetectSubs(ctx context.Context) (Reply, error) {
	res, err := recurring.Detect(ctx, c.DB, c.now())
	if err != nil || len(res.New) == 0 {
		return Reply{}, err
	}
	return c.subsReply(ctx, fmt.Sprintf("🔁 Found %s that look like a subscription or bill.",
		textutil.Plural(len(res.New), "new payment pattern")))
}
