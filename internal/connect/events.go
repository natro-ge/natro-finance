package connect

// Events: what happened, for a reader to pass on (Natro tells the owner). A
// Watcher looks once a minute and writes each thing once to the events table;
// GET /connect/v1/events?since= reads it. Only reading here too: a reader can't
// add, change or acknowledge anything, it keeps its own cursor.

import (
	"context"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/networth"
	"tuxa.ge/finance/internal/store"
)

// Kinds of event, as /events names them (docs/CONNECT.md).
const (
	EventLargePayment = "large_payment" // well above the usual at that merchant
	EventNewMerchant  = "new_merchant"  // paid for the first time
	EventSalary       = "salary"        // it came
	EventSalaryLate   = "salary_late"   // past its usual day with nothing yet
	EventBudget80     = "budget_80"
	EventBudget100    = "budget_100"
	EventDue          = "due"           // a confirmed bill or subscription in the next days
	EventNewRecurring = "new_recurring" // a regular charge found, waiting for his yes
	EventGoalReached  = "goal_reached"
	EventStatementOld = "statement_old" // nothing imported from a bank for a while
	EventWeekly       = "weekly"        // the summaries, as the Telegram bot sends them
	EventMonthly      = "monthly"
)

const (
	recentDays    = 3  // payments and merchants newer than this are news
	dueWithinDays = 2  // bills this close are told
	statementDays = 35 // a bank's statement older than this is told, once a week
	eventsMost    = 200
)

// Event is one thing that happened.
type Event struct {
	ID   int64   `json:"id"`
	At   string  `json:"at"`
	Kind string  `json:"kind"`
	Line string  `json:"line"`
	Text string  `json:"text"` // more, for the summaries; "" otherwise
	IDs  []int64 `json:"transaction_ids"`
}

type eventsOut struct {
	Events []Event `json:"events"`
	Cursor int64   `json:"cursor"` // the newest id: pass it as since next time
}

// events answers what happened after since. Without since there's no backlog:
// just the cursor to start from.
func events(r *request) (any, error) {
	var last int64
	if err := r.db.QueryRowContext(r.ctx, `SELECT COALESCE(MAX(id), 0) FROM events`).Scan(&last); err != nil {
		return nil, err
	}
	out := eventsOut{Events: []Event{}, Cursor: last}
	raw := r.param("since")
	if raw == "" {
		return out, nil
	}
	since, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || since < 0 {
		return nil, badRequest("since", "since is the cursor an earlier answer gave: a whole number.")
	}
	rows, err := r.db.QueryContext(r.ctx, `SELECT id, at, kind, line, text, ids FROM events WHERE id > ? ORDER BY id LIMIT ?`,
		since, eventsMost)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Event
		var ids string
		if err := rows.Scan(&e.ID, &e.At, &e.Kind, &e.Line, &e.Text, &ids); err != nil {
			return nil, err
		}
		e.IDs = []int64{}
		for _, part := range strings.Split(ids, ",") {
			if id, err := strconv.ParseInt(part, 10, 64); err == nil {
				e.IDs = append(e.IDs, id)
			}
		}
		out.Events = append(out.Events, e)
		out.Cursor = e.ID
	}
	return out, rows.Err()
}

// Watcher writes the events. Weekly and Monthly give the summaries' text (the
// Telegram bot's reports, HTML); either may be nil.
type Watcher struct {
	DB      *store.DB
	Now     func() time.Time
	Weekly  func(ctx context.Context) (string, error)
	Monthly func(ctx context.Context, month time.Time) (string, error)
}

// Run looks once a minute until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := w.Check(ctx); err != nil && ctx.Err() == nil {
			log.Printf("connect: events: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// add writes an event unless one with its key is there; it says whether it was new.
func (w *Watcher) add(ctx context.Context, now time.Time, kind, key, line, text string, ids ...int64) error {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	_, err := w.DB.ExecContext(ctx, `INSERT OR IGNORE INTO events (at, kind, key, line, text, ids) VALUES (?, ?, ?, ?, ?, ?)`,
		store.FormatTime(now), kind, kind+"|"+key, line, text, strings.Join(parts, ","))
	return err
}

func gelText(a int64) string { return money.FormatCurrency(a, "GEL") }

// Check writes whatever is new now.
func (w *Watcher) Check(ctx context.Context) error {
	now := w.Now().In(store.Tbilisi)
	r := &request{ctx: ctx, db: w.DB, http: &http.Request{URL: &url.URL{}}, now: now,
		today: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)}
	recent := r.today.AddDate(0, 0, -recentDays).Format(store.DateLayout)

	// Payments far above the usual, and merchants new, from this month's review.
	got, err := review(r)
	if err != nil {
		return err
	}
	rv := got.(reviewOut)
	for _, t := range rv.Unusual {
		if t.At < recent {
			continue
		}
		amount := t.Amount
		if t.GEL != nil {
			amount = *t.GEL
		}
		line := fmt.Sprintf("A large payment: %s at %s, %s.", gelText(abs(int64(amount))), t.Payee, t.Why)
		if err := w.add(ctx, now, EventLargePayment, strconv.FormatInt(t.ID, 10), line, "", t.ID); err != nil {
			return err
		}
	}
	for _, m := range rv.NewMerchants {
		line := fmt.Sprintf("A new place: %s, %s so far.", m.Name, gelText(int64(m.Spent)))
		if err := w.add(ctx, now, EventNewMerchant, m.Name, line, ""); err != nil {
			return err
		}
	}
	for _, c := range rv.NewSubscription {
		line := fmt.Sprintf("A new regular charge: %s, %s %s.", c.Name, gelText(int64(c.Amount)), c.Period)
		if err := w.add(ctx, now, EventNewRecurring, c.Name, line, ""); err != nil {
			return err
		}
	}

	// Salary: in, or late.
	pay, err := r.salary()
	if err != nil {
		return err
	}
	if pay != nil && pay.ThisMonth && pay.Last >= recent {
		line := fmt.Sprintf("Your salary came: %s.", gelText(int64(pay.LastAmount)))
		if err := w.add(ctx, now, EventSalary, pay.Last, line, ""); err != nil {
			return err
		}
	}
	if pay != nil && pay.Late {
		line := fmt.Sprintf("Your salary hasn't come yet: it usually does by the %d.", pay.UsualDay)
		if err := w.add(ctx, now, EventSalaryLate, pay.NextExpected, line, ""); err != nil {
			return err
		}
	}

	// Budgets at 80% and 100%, once a month each.
	budgets, err := store.Budgets(ctx, w.DB, now)
	if err != nil {
		return err
	}
	month := now.Format("2006-01")
	for _, l := range budgets.Budgeted() {
		name := clean(l.Name, 60)
		switch pct := l.Percent(); {
		case pct >= 100:
			line := fmt.Sprintf("%s is over its budget: %s of %s.", name, gelText(l.Spent), gelText(l.Limit))
			err = w.add(ctx, now, EventBudget100, name+"|"+month, line, "")
		case pct >= 80:
			line := fmt.Sprintf("%s is at %d%% of its budget: %s of %s.", name, pct, gelText(l.Spent), gelText(l.Limit))
			err = w.add(ctx, now, EventBudget80, name+"|"+month, line, "")
		}
		if err != nil {
			return err
		}
	}

	// Bills and subscriptions due in the next days.
	due, _, err := r.dueBy(r.today.AddDate(0, 0, dueWithinDays))
	if err != nil {
		return err
	}
	for _, d := range due {
		if d.Late {
			continue
		}
		when := "on " + d.Date
		if d.Date == r.today.Format(store.DateLayout) {
			when = "today"
		}
		line := fmt.Sprintf("%s is due %s: %s.", d.Name, when, gelText(int64(d.Amount)))
		if err := w.add(ctx, now, EventDue, d.Name+"|"+d.Date, line, ""); err != nil {
			return err
		}
	}

	// Goals that reached their target.
	goals, err := store.Goals(ctx, w.DB, false)
	if err != nil {
		return err
	}
	if len(goals) > 0 {
		book, err := networth.Load(ctx, w.DB)
		if err != nil {
			return err
		}
		for _, g := range goals {
			if p := book.Goal(g, now); p.Reached {
				line := fmt.Sprintf("Goal reached: %s, %s saved.", clean(g.Name, 60), money.FormatCurrency(p.Current, p.Currency))
				if err := w.add(ctx, now, EventGoalReached, strconv.FormatInt(g.ID, 10), line, ""); err != nil {
					return err
				}
			}
		}
	}

	// A bank's statement not imported for a while: once a week while it lasts.
	imports, err := store.LastImports(ctx, w.DB)
	if err != nil {
		return err
	}
	y, wk := now.ISOWeek()
	for bank, at := range imports {
		t, err := store.ParseTime(at)
		if err != nil || now.Sub(t) < statementDays*24*time.Hour {
			continue
		}
		line := fmt.Sprintf("The last %s statement was imported %d days ago.", bank, int(now.Sub(t).Hours()/24))
		if err := w.add(ctx, now, EventStatementOld, fmt.Sprintf("%s|%d-W%02d", bank, y, wk), line, ""); err != nil {
			return err
		}
	}

	// The summaries, when the bot sends them: Sunday 20:00 and the 1st at 09:00.
	if w.Weekly != nil && now.Weekday() == time.Sunday && now.Hour() >= 20 {
		if err := w.summary(ctx, now, EventWeekly, fmt.Sprintf("%d-W%02d", y, wk), "This week's money summary.", func() (string, error) {
			return w.Weekly(ctx)
		}); err != nil {
			return err
		}
	}
	if w.Monthly != nil && now.Day() == 1 && now.Hour() >= 9 {
		prev := store.MonthStart(now).AddDate(0, -1, 0)
		if err := w.summary(ctx, now, EventMonthly, prev.Format("2006-01"), prev.Format("January")+"'s money summary.", func() (string, error) {
			return w.Monthly(ctx, prev)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (w *Watcher) summary(ctx context.Context, now time.Time, kind, key, line string, text func() (string, error)) error {
	var seen int
	if err := w.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE key = ?`, kind+"|"+key).Scan(&seen); err != nil || seen > 0 {
		return err
	}
	body, err := text()
	if err != nil {
		return err
	}
	return w.add(ctx, now, kind, key, line, plain(body))
}

var tags = regexp.MustCompile(`<[^>]+>`)

// plain is the bot's HTML as text.
func plain(s string) string { return strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(s, ""))) }
