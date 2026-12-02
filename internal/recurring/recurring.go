// Package recurring finds subscriptions and bills (PLAN.md 7.7): payments to
// the same payee, for about the same amount, at a regular interval. Each one
// found is a candidate until the owner confirms or dismisses it; confirmed
// ones get a "next expected" date and a reminder before it.
package recurring

import (
	"context"
	"database/sql"
	"slices"
	"sort"
	"strconv"
	"time"

	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// period is a billing rhythm. Gaps between charges must fall in [min, max]
// days, or a multiple of it when one charge may be skipped (a failed card
// payment retried next month).
type period struct {
	name       string
	min, max   int
	minCharges int
	skips      int
	next       func(time.Time) time.Time
}

var periods = []period{
	{"weekly", 6, 8, 3, 0, func(t time.Time) time.Time { return t.AddDate(0, 0, 7) }},
	{"monthly", 25, 35, 2, 1, func(t time.Time) time.Time { return t.AddDate(0, 1, 0) }},
	{"quarterly", 86, 96, 2, 0, func(t time.Time) time.Time { return t.AddDate(0, 3, 0) }},
	{"yearly", 358, 372, 2, 0, func(t time.Time) time.Time { return t.AddDate(1, 0, 0) }},
}

func (p period) fits(days int) bool {
	for k := 1; k <= p.skips+1; k++ {
		if days >= k*p.min && days <= k*p.max {
			return true
		}
	}
	return false
}

// lookback covers two yearly charges.
const lookback = 2*366 + 30

// Amount tolerance: ±10% around the median, ±2% when there are only two
// charges (a fixed-price plan; two similar bills a month apart are common).
const (
	tolerance     = 0.10
	tolerancePair = 0.02
)

type charge struct {
	date     time.Time
	amount   int64 // positive, in the charge's own currency
	gel      int64 // positive; 0 if not converted yet
	category sql.NullInt64
	bill     bool // in a category of bills (phone, utilities, rent, …)
}

type group struct {
	key, name, currency string
	merchantID          sql.NullInt64
	charges             []charge
}

// billCategories are paid in parts at times (several phone top-ups a month),
// so a monthly bill there may have more charges per month.
var billCategories = map[string]bool{"Mobile & Internet": true, "Utilities": true, "Rent": true, "Subscriptions": true, "Education": true}

// Found is a recurring charge detected in the ledger.
type Found struct {
	Key        string
	Name       string
	MerchantID sql.NullInt64
	CategoryID sql.NullInt64
	Currency   string
	Amount     int64 // median charge
	AmountGEL  int64
	Period     string
	Charges    int
	First      time.Time
	Last       time.Time
	Next       time.Time
	Varies     bool  // a monthly bill whose amount changes
	Low, High  int64 // lowest and highest price of the plan's charges, old prices included
}

// Find returns the recurring charges in the ledger as of now.
func Find(ctx context.Context, q store.Querier, now time.Time) ([]Found, error) {
	groups, err := loadGroups(ctx, q, now)
	if err != nil {
		return nil, err
	}
	var out []Found
	for _, g := range groups {
		var fs []Found
		for _, cl := range clusters(g.charges) {
			if f, ok := detect(g, cl, now); ok {
				fs = append(fs, f)
			}
		}
		fs = dropOldPrices(fs)
		if len(fs) == 0 {
			if f, ok := detectMonthlyBill(g, now); ok {
				fs = append(fs, f)
			}
		}
		out = append(out, fs...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key+out[i].Currency < out[j].Key+out[j].Currency })
	return out, nil
}

// dropOldPrices keeps only the newest of one payee's charges in the same
// rhythm that follow each other without overlapping: that's a price change,
// not two plans. The newest keeps the old prices in its range.
func dropOldPrices(fs []Found) []Found {
	var out []Found
	for i, f := range fs {
		superseded := false
		for j, g := range fs {
			if i != j && g.Period == f.Period && g.First.After(f.Last) {
				superseded = true
				break
			}
		}
		if superseded {
			continue
		}
		for j, g := range fs {
			if i != j && g.Period == f.Period && f.First.After(g.Last) {
				f.Low, f.High = min(f.Low, g.Low), max(f.High, g.High)
			}
		}
		out = append(out, f)
	}
	return out
}

func loadGroups(ctx context.Context, q store.Querier, now time.Time) ([]*group, error) {
	rows, err := q.QueryContext(ctx, `SELECT t.occurred_at, t.amount_minor, t.currency, t.original_amount_minor,
			t.original_currency, t.amount_gel_minor, t.merchant_id, COALESCE(m.normalized_name, ''), t.counterparty,
			t.counterparty_account, t.category_id, COALESCE(c.name, '')
		FROM transactions t
		LEFT JOIN merchants m ON m.id = t.merchant_id
		LEFT JOIN categories c ON c.id = t.category_id
		WHERE t.status IN ('pending', 'confirmed') AND t.is_internal_transfer = 0 AND t.amount_minor < 0
		  AND t.type NOT IN ('atm_withdrawal', 'fx_exchange', 'fee')
		  AND (c.kind IS NULL OR c.kind = 'expense')
		  AND t.occurred_at >= ?
		ORDER BY t.occurred_at, t.id`, store.FormatTime(now.AddDate(0, 0, -lookback)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byKey := map[string]*group{}
	var order []*group
	for rows.Next() {
		var at, ccy, merchant, counterparty, counterpartyAcc, category string
		var amount int64
		var origAmount, gel, merchantID, categoryID sql.NullInt64
		var origCcy sql.NullString
		if err := rows.Scan(&at, &amount, &ccy, &origAmount, &origCcy, &gel, &merchantID, &merchant, &counterparty,
			&counterpartyAcc, &categoryID, &category); err != nil {
			return nil, err
		}
		var key, name string
		switch {
		case merchantID.Valid && merchant != "":
			key, name = "m:"+strconv.FormatInt(merchantID.Int64, 10), merchant
		case counterpartyAcc != "":
			key, name = "c:"+counterpartyAcc, counterparty
			if name == "" {
				name = counterpartyAcc
			}
		case counterparty != "":
			key, name = "c:"+textutil.Fold(counterparty), counterparty
		default:
			continue
		}
		c := charge{amount: -amount, category: categoryID, bill: billCategories[category]}
		if origCcy.Valid && origCcy.String != "" { // a foreign charge: its own price is what repeats
			ccy, c.amount = origCcy.String, origAmount.Int64
		}
		if gel.Valid {
			c.gel = -gel.Int64
		}
		t, err := store.ParseTime(at)
		if err != nil {
			continue
		}
		c.date = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, store.Tbilisi)
		gk := key + "|" + ccy
		g := byKey[gk]
		if g == nil {
			g = &group{key: key, name: name, currency: ccy}
			if merchantID.Valid && key[0] == 'm' {
				g.merchantID = merchantID
			}
			byKey[gk] = g
			order = append(order, g)
		}
		g.charges = append(g.charges, c)
	}
	return order, rows.Err()
}

// clusters splits a payee's charges into groups of similar amounts (one
// merchant can bill several plans), each in date order.
func clusters(cs []charge) [][]charge {
	sorted := append([]charge(nil), cs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].amount < sorted[j].amount })
	var out [][]charge
	for i := 0; i < len(sorted); {
		j := i + 1
		for j < len(sorted) && float64(sorted[j].amount) <= float64(sorted[i].amount)*(1+2*tolerance) {
			j++
		}
		cl := append([]charge(nil), sorted[i:j]...)
		sort.SliceStable(cl, func(a, b int) bool { return cl[a].date.Before(cl[b].date) })
		out = append(out, cl)
		i = j
	}
	return out
}

func near(a, med int64, tol float64) bool {
	d := float64(a - med)
	return d <= tol*float64(med) && -d <= tol*float64(med)
}

// detect checks one cluster for a billing rhythm. Charges far from the
// median amount (a one-off purchase from the same shop) are left out first.
func detect(g *group, all []charge, now time.Time) (Found, bool) {
	if len(all) < 2 {
		return Found{}, false
	}
	amounts := make([]int64, len(all))
	for i, c := range all {
		amounts[i] = c.amount
	}
	med := median(amounts)
	var cs []charge
	for _, c := range all {
		if near(c.amount, med, tolerance) {
			cs = append(cs, c)
		}
	}
	if len(cs) < 2 || len(cs) == 2 && !near(cs[0].amount, cs[1].amount, tolerancePair) {
		return Found{}, false
	}
	amounts = amounts[:0]
	var gels []int64
	for _, c := range cs {
		amounts = append(amounts, c.amount)
		if c.gel > 0 {
			gels = append(gels, c.gel)
		}
	}
	med = median(amounts)
	gaps := make([]int, len(cs)-1)
	for i := 1; i < len(cs); i++ {
		gaps[i-1] = int(cs[i].date.Sub(cs[i-1].date).Hours()/24 + 0.5)
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, store.Tbilisi)
	last := cs[len(cs)-1]
	for _, p := range periods {
		if len(cs) < p.minCharges {
			continue
		}
		ok := true
		for _, d := range gaps {
			if !p.fits(d) {
				ok = false
				break
			}
		}
		// Still running: the next charge is at most one period late.
		if !ok || today.Sub(last.date).Hours()/24 > float64(2*p.max) {
			continue
		}
		f := Found{Key: g.key, Name: g.name, MerchantID: g.merchantID, CategoryID: last.category, Currency: g.currency,
			Amount: med, Period: p.name, Charges: len(cs), First: cs[0].date, Last: last.date, Next: p.next(last.date),
			Low: slices.Min(amounts), High: slices.Max(amounts)}
		if g.currency == "GEL" {
			f.AmountGEL = med
		} else if len(gels) > 0 {
			f.AmountGEL = median(gels)
		}
		return f, true
	}
	return Found{}, false
}

// Monthly bills with a changing amount: one or two charges in each of at
// least three consecutive calendar months, the last of them this month or
// the one before, with most monthly totals within ±50% of their median.
const (
	billMonths                 = 3
	billPerMonth               = 2
	billPerMonthInBillCategory = 6
	billTolerance              = 0.5
)

func detectMonthlyBill(g *group, now time.Time) (Found, bool) {
	if len(g.charges) < billMonths {
		return Found{}, false
	}
	byMonth := map[time.Time][]charge{}
	for _, c := range g.charges {
		m := store.MonthStart(c.date)
		byMonth[m] = append(byMonth[m], c)
	}
	last := store.MonthStart(g.charges[len(g.charges)-1].date)
	if last.Before(store.MonthStart(now).AddDate(0, -1, 0)) {
		return Found{}, false // stopped
	}
	var run []charge
	var totals, gels []int64
	months := 0
	for m := last; ; m = m.AddDate(0, -1, 0) {
		cs := byMonth[m]
		max := billPerMonth
		if len(cs) > 0 && cs[len(cs)-1].bill {
			max = billPerMonthInBillCategory
		}
		if len(cs) == 0 || len(cs) > max {
			break
		}
		var total, gel int64
		for _, c := range cs {
			total += c.amount
			gel += c.gel
		}
		run = append(append([]charge(nil), cs...), run...)
		totals = append(totals, total)
		if gel > 0 {
			gels = append(gels, gel)
		}
		months++
	}
	if months < billMonths {
		return Found{}, false
	}
	// An odd month (a winter heating bill) is fine; most must be alike.
	med := median(totals)
	alike, varies := 0, false
	for _, t := range totals {
		if near(t, med, billTolerance) {
			alike++
		}
		// Same price every month, just on irregular days (late after declined attempts).
		varies = varies || !near(t, med, tolerance)
	}
	if alike < billMonths || 3*alike < 2*months {
		return Found{}, false
	}
	lastCharge := run[len(run)-1]
	f := Found{Key: g.key, Name: g.name, MerchantID: g.merchantID, CategoryID: lastCharge.category, Currency: g.currency,
		Amount: med, Period: "monthly", Charges: len(run), First: run[0].date, Last: lastCharge.date,
		Next: lastCharge.date.AddDate(0, 1, 0), Varies: varies}
	if g.currency == "GEL" {
		f.AmountGEL = med
	} else if len(gels) > 0 {
		f.AmountGEL = median(gels)
	}
	return f, true
}

func median(v []int64) int64 {
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// Result says what Detect changed.
type Result struct {
	New     []int64 // ids of new candidates
	Updated int
	Removed int // candidates that no longer qualify
	// PlansChanged: a confirmed plan's price, range or kind moved, so which
	// charges belong to it may have changed (recategorize).
	PlansChanged bool
}

func byID(list []store.Recurring, id int64) *store.Recurring {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// Detect refreshes the recurring table from the ledger: new charges become
// candidates; known ones get their amount, last and next date updated (the
// owner's decision is kept); candidates that stopped qualifying are removed.
func Detect(ctx context.Context, db *store.DB, now time.Time) (Result, error) {
	var res Result
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		found, err := Find(ctx, tx, now)
		if err != nil {
			return err
		}
		existing, err := store.RecurringList(ctx, tx, "")
		if err != nil {
			return err
		}
		seen := map[int64]bool{}
		for _, f := range found {
			id := match(existing, f, seen)
			low, high := f.Low, f.High
			if e := byID(existing, id); e != nil {
				// Widen, never narrow: old charges leave the lookback but stay the plan's.
				if e.Low > 0 && (low == 0 || e.Low < low) {
					low = e.Low
				}
				high = max(high, e.High)
				if e.Status == store.RecurringConfirmed && (e.Low != low || e.High != high || e.Amount != f.Amount ||
					e.AmountVaries != f.Varies || e.Currency != f.Currency) {
					res.PlansChanged = true
				}
			}
			args := []any{f.Name, f.MerchantID, f.CategoryID, f.Amount, f.AmountGEL, f.Period, f.Charges,
				f.First.Format(store.DateLayout), f.Last.Format(store.DateLayout), f.Next.Format(store.DateLayout), f.Varies, low, high}
			if id != 0 {
				seen[id] = true
				if _, err := tx.ExecContext(ctx, `UPDATE recurring SET name = ?, merchant_id = ?, category_id = ?,
					typical_amount_minor = ?, typical_gel_minor = ?, period = ?, charges = ?, first_seen = ?, last_seen = ?,
					next_expected = ?, amount_varies = ?, amount_low = ?, amount_high = ?,
					updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
					append(args, id)...); err != nil {
					return err
				}
				res.Updated++
				continue
			}
			r, err := tx.ExecContext(ctx, `INSERT INTO recurring (name, merchant_id, category_id, typical_amount_minor,
				typical_gel_minor, period, charges, first_seen, last_seen, next_expected, amount_varies, amount_low, amount_high,
				match_key, currency)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(args, f.Key, f.Currency)...)
			if err != nil {
				return err
			}
			newID, err := r.LastInsertId()
			if err != nil {
				return err
			}
			seen[newID] = true
			res.New = append(res.New, newID)
		}
		for _, e := range existing {
			if e.Status != store.RecurringCandidate || seen[e.ID] {
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM recurring WHERE id = ?`, e.ID); err != nil {
				return err
			}
			res.Removed++
		}
		return nil
	})
	return res, err
}

// match finds the stored row a detection belongs to: same payee and
// currency, with a similar amount, or a confirmed one whose price changed
// (same rhythm, and the new price started after its last charge).
func match(existing []store.Recurring, f Found, taken map[int64]bool) int64 {
	var priceChange int64
	for _, e := range existing {
		if taken[e.ID] || e.MatchKey != f.Key || e.Currency != f.Currency {
			continue
		}
		if (f.Varies || e.AmountVaries) && e.Period == f.Period {
			return e.ID // a bill's amount moves; the payee and rhythm identify it
		}
		if d := float64(e.Amount - f.Amount); d <= tolerance*float64(f.Amount) && -d <= tolerance*float64(f.Amount) {
			return e.ID
		}
		if e.Status == store.RecurringConfirmed && e.Period == f.Period && f.First.Format(store.DateLayout) > e.LastSeen {
			priceChange = e.ID
		}
	}
	return priceChange
}
