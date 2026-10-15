package networth

import (
	"math"
	"time"

	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/store"
)

// Savings goals follow the balances linked to them: progress is what they
// hold now, measured against what they held when the goal started.

const daysPerMonth = 30.44

// GoalProgress is where a goal stands.
type GoalProgress struct {
	store.Goal
	Current  int64 // linked balances now, in the goal's currency
	Start    int64 // at the start
	Saved    int64 // Current − Start
	Left     int64 // to the target (0 once reached)
	Percent  int   // of the target, 0–100
	Reached  bool
	NoRate   bool // a linked balance had no exchange rate: counted as 0
	DaysLeft int  // to the target date (negative once past); only with a date
	PerMonth int64
	Expected int64     // where a straight line from the start to the target is today
	Pace     int64     // saved per month since the start (0 for the first two weeks)
	ETA      time.Time // when the pace reaches the target (zero: not growing, or reached)
	Chart    GoalChart
}

// GoalChart is the linked balance over time, with the straight line to the
// target date when there is one.
type GoalChart struct {
	Labels []string   `json:"labels"`
	Values []*float64 `json:"values"` // up to today
	Plan   []*float64 `json:"plan"`   // start → target, when dated
	Target float64    `json:"target"`
	Symbol string     `json:"symbol"`
}

// Status is "reached", "on track", "behind", or "" without a date.
func (p GoalProgress) Status() string {
	switch {
	case p.Reached:
		return "reached"
	case p.TargetDate == "":
		return ""
	case p.Current >= p.Expected:
		return "on track"
	}
	return "behind"
}

// Behind is how far below the straight line the goal is.
func (p GoalProgress) Behind() int64 { return max(p.Expected-p.Current, 0) }

// linked is the goal's balances at cutoff (a stored timestamp), converted
// at the rates of day to the goal's currency. ok is false when a rate was
// missing (that balance counts as 0).
func (b *Book) linked(g store.Goal, cutoff, day string) (int64, bool) {
	var same int64     // already in the goal's currency
	var others float64 // the rest, in GEL
	ok := true
	add := func(minor int64, ccy string) {
		if ccy == g.Currency {
			same += minor
			return
		}
		r, has := b.rates.at(ccy, day)
		ok = ok && has
		others += float64(fx.ToGEL(minor, r))
	}
	for _, a := range b.accounts {
		if g.Linked(a.ID, false) {
			if bal, _, has := a.balanceBefore(cutoff); has {
				add(bal, a.Currency)
			}
		}
	}
	for _, it := range b.items {
		if g.Linked(it.ID, true) {
			if v, has := it.ValueOn(day); has {
				add(it.Sign()*v.Minor, it.Currency)
			}
		}
	}
	if others == 0 {
		return same, ok
	}
	r, has := b.rates.at(g.Currency, day)
	if !has || r == 0 {
		return same, false
	}
	return same + int64(math.Round(others/r)), ok
}

// endOf is the cutoff for the end of day.
func endOf(day time.Time) string { return store.FormatTime(day.AddDate(0, 0, 1)) }

// Goal works out a goal's progress at now.
func (b *Book) Goal(g store.Goal, now time.Time) GoalProgress {
	p := GoalProgress{Goal: g}
	now = now.In(store.Tbilisi)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
	start, err := time.ParseInLocation(store.DateLayout, g.StartDate, store.Tbilisi)
	if err != nil {
		start = today
	}
	before := start.AddDate(0, 0, -1)
	var ok bool
	p.Current, ok = b.linked(g, "9999", today.Format(store.DateLayout))
	p.NoRate = !ok
	p.Start, _ = b.linked(g, endOf(before), before.Format(store.DateLayout))
	p.Saved = p.Current - p.Start
	p.Left = max(g.TargetMinor-p.Current, 0)
	p.Reached = p.Current >= g.TargetMinor
	p.Percent = int(min(max(p.Current*100/g.TargetMinor, 0), 100))

	elapsed := today.Sub(start).Hours() / 24
	if elapsed >= 14 {
		p.Pace = int64(math.Round(float64(p.Saved) * daysPerMonth / elapsed))
	}
	if !p.Reached && p.Pace > 0 {
		p.ETA = today.AddDate(0, 0, int(math.Ceil(float64(p.Left)/float64(p.Pace)*daysPerMonth)))
	}
	var target time.Time
	if g.TargetDate != "" {
		if target, err = time.ParseInLocation(store.DateLayout, g.TargetDate, store.Tbilisi); err == nil {
			p.DaysLeft = int(math.Round(target.Sub(today).Hours() / 24))
			if !p.Reached {
				months := math.Max(float64(p.DaysLeft)/daysPerMonth, 1)
				p.PerMonth = int64(math.Ceil(float64(p.Left) / months))
			}
			total := target.Sub(start).Hours() / 24
			share := math.Min(math.Max(elapsed/total, 0), 1)
			p.Expected = p.Start + int64(math.Round(float64(g.TargetMinor-p.Start)*share))
		}
	}
	p.Chart = b.goalChart(g, p, start, today, target)
	return p
}

// goalChart samples the linked balance from the day before the start to
// today (daily for short spans, weekly or monthly for longer ones), and the
// plan line on to the target date.
func (b *Book) goalChart(g store.Goal, p GoalProgress, start, today, target time.Time) GoalChart {
	c := GoalChart{Target: float64(g.TargetMinor) / 100, Symbol: g.Currency}
	first := start.AddDate(0, 0, -1)
	last := today
	if target.After(last) {
		last = target
	}
	span := last.Sub(first).Hours() / 24
	step := 1
	switch {
	case span > 400:
		step = 30
	case span > 120:
		step = 7
	}
	var days []time.Time
	for d := first; d.Before(last); d = d.AddDate(0, 0, step) {
		days = append(days, d)
	}
	days = append(days, last)
	if !today.Equal(last) && !today.Before(first) {
		// Make sure today is a point.
		for i, d := range days {
			if d.After(today) {
				days = append(days[:i], append([]time.Time{today}, days[i:]...)...)
				break
			}
		}
	}
	total := target.Sub(first).Hours() / 24
	for _, d := range days {
		c.Labels = append(c.Labels, d.Format("2 Jan ’06"))
		if !d.After(today) {
			v, _ := b.linked(g, endOf(d), d.Format(store.DateLayout))
			f := float64(v) / 100
			c.Values = append(c.Values, &f)
		} else {
			c.Values = append(c.Values, nil)
		}
		if !target.IsZero() && total > 0 && p.Start < g.TargetMinor {
			share := math.Min(d.Sub(first).Hours()/24/total, 1)
			f := (float64(p.Start) + float64(g.TargetMinor-p.Start)*share) / 100
			c.Plan = append(c.Plan, &f)
		}
	}
	return c
}
