// Package networth works out account balances and net worth over time
// (PLAN.md 7.8). Banks state a balance now and then: a statement's closing
// balance, or the balance in an SMS. Those are anchors; the balance at any
// other moment is the nearest earlier anchor plus the transactions since it,
// or, before the first anchor, the first anchor minus the transactions
// in between.
package networth

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
	"time"

	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/store"
)

type anchor struct {
	at        string
	balance   int64
	source    string // "statement", "tbc_sms", …
	holdsFrom string // statement: captures after this may be holds it hasn't booked
}

type txPoint struct {
	at     string // statement rows: when booked, which is the order a statement's balance follows
	amount int64  // in the account's currency (see Load)
	stmt   bool   // booked by a statement
	manual bool   // a balance correction you made: never a hold the bank hasn't booked
	// A capture in another currency than the account's ("4,337 HUF" paid
	// from a GEL card) until Load converts it.
	ccy string
	gel sql.NullInt64
}

// account holds what's needed to compute one account's balance at any time.
type account struct {
	store.Account
	anchors []anchor  // by time
	txs     []txPoint // by time
}

// owedShare is money someone owes you for part of a payment (store.Share),
// owed from the payment until it was paid back.
type owedShare struct {
	from, to string // stored times; to "" while open
	gel      int64
}

// holdWindow matches the reconciliation rule: a capture more than 10 days
// before a statement's end that it didn't book was a reversed hold
// (ledger.flagStalePending), so later ones may still be waiting to be booked.
const holdWindow = 10 * 24 * time.Hour

// in says whether t is part of the balance a states. A statement's closing
// balance is the booked balance: its own rows, up to the end of its last day.
// An SMS states the available balance after every capture up to it.
func (a anchor) in(t txPoint) bool {
	if a.source == "statement" {
		return t.stmt && t.at <= a.at
	}
	return t.at <= a.at
}

// after says whether t changes the balance after a stated it. After a
// statement balance that's every row booked later, and every real-time
// capture no statement has booked, including recent card holds from before
// it: the result is the available balance.
func (a anchor) after(t txPoint) bool {
	if a.source == "statement" {
		if t.stmt || t.manual {
			return t.at > a.at
		}
		return t.at > a.holdsFrom
	}
	return t.at > a.at
}

// balanceBefore is the balance just before cutoff (a stored timestamp).
func (a *account) balanceBefore(cutoff string) (bal int64, an anchor, ok bool) {
	i := sort.Search(len(a.anchors), func(i int) bool { return a.anchors[i].at >= cutoff })
	switch {
	case i == 0 && a.Bank == "CASH":
		return 0, anchor{}, false // the wallet starts with its first count
	case i > 0:
		an = a.anchors[i-1]
		bal = an.balance
		for _, t := range a.txs {
			if t.at < cutoff && an.after(t) {
				bal += t.amount
			}
		}
	case i < len(a.anchors):
		an = a.anchors[i]
		bal = an.balance
		for _, t := range a.txs {
			if t.at >= cutoff && an.in(t) {
				bal -= t.amount
			}
		}
	default:
		return 0, anchor{}, false
	}
	return bal, an, true
}

// Balance is an account's current balance in its own currency; false when
// no bank or count ever stated one.
func (b *Book) Balance(accID int64) (int64, bool) {
	for _, a := range b.accounts {
		if a.ID == accID {
			bal, _, ok := a.balanceBefore("9999")
			return bal, ok
		}
	}
	return 0, false
}

// Book is everything loaded once to answer balance questions.
type Book struct {
	accounts []*account
	items    []store.ManualItem
	owed     []owedShare
	rates    rateTable
	first    string // earliest transaction, stored format
}

// Load reads accounts, balance anchors, transactions, manual items and the
// stored exchange rates.
func Load(ctx context.Context, q store.Querier) (*Book, error) {
	accs, err := store.Accounts(ctx, q)
	if err != nil {
		return nil, err
	}
	b := &Book{}
	byID := map[int64]*account{}
	for _, a := range accs {
		acc := &account{Account: a}
		b.accounts = append(b.accounts, acc)
		byID[a.ID] = acc
	}
	rows, err := q.QueryContext(ctx, `SELECT account_id, at, balance_minor, source FROM balance_snapshots
		ORDER BY account_id, at, source = 'statement'`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var an anchor
		if err := rows.Scan(&id, &an.at, &an.balance, &an.source); err != nil {
			rows.Close()
			return nil, err
		}
		if at, err := store.ParseTime(an.at); err == nil {
			an.holdsFrom = store.FormatTime(at.Add(-holdWindow))
		}
		if acc := byID[id]; acc != nil {
			acc.anchors = append(acc.anchors, an)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = q.QueryContext(ctx, `SELECT account_id,
			CASE WHEN (sources & ?) != 0 THEN COALESCE(posted_at, occurred_at) ELSE occurred_at END AS at,
			amount_minor, (sources & ?) != 0, (sources & ?) != 0, currency, amount_gel_minor
		FROM transactions
		WHERE status IN ('pending', 'confirmed', 'missing') AND amount_minor != 0
		ORDER BY account_id, at, id`, store.SourceStatement, store.SourceStatement, store.SourceManual)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var t txPoint
		if err := rows.Scan(&id, &t.at, &t.amount, &t.stmt, &t.manual, &t.ccy, &t.gel); err != nil {
			rows.Close()
			return nil, err
		}
		if acc := byID[id]; acc != nil {
			acc.txs = append(acc.txs, t)
		}
		if b.first == "" || t.at < b.first {
			b.first = t.at
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if b.items, err = store.ManualItems(ctx, q); err != nil {
		return nil, err
	}
	shares, err := store.ListShares(ctx, q, "")
	if err != nil {
		return nil, err
	}
	for _, sh := range shares {
		switch sh.Status {
		case store.ShareOpen:
			b.owed = append(b.owed, owedShare{from: sh.OccurredAt, gel: sh.GEL})
		case store.SharePaid:
			b.owed = append(b.owed, owedShare{from: sh.OccurredAt, to: sh.SettledAt.String, gel: sh.GEL})
		}
	}
	if b.rates, err = loadRates(ctx, q); err != nil {
		return nil, err
	}
	for _, acc := range b.accounts {
		for i := range acc.txs {
			acc.txs[i].amount = b.rates.inAccount(acc.txs[i], acc.Currency)
		}
	}
	return b, nil
}

// inAccount is t's amount in the account's currency. A capture in another
// currency counts at its GEL value (or the NBG rate of its day), converted
// to the account's currency; with no rate to convert by, it counts as 0
// rather than as 4,337 of the wrong unit.
func (rt rateTable) inAccount(t txPoint, accCcy string) int64 {
	if t.ccy == "" || t.ccy == accCcy {
		return t.amount
	}
	day := t.at
	if len(day) > 10 {
		day = day[:10]
	}
	gel := t.gel.Int64
	if !t.gel.Valid {
		r, ok := rt.at(t.ccy, day)
		if !ok {
			return 0
		}
		gel = fx.ToGEL(t.amount, r)
	}
	r, ok := rt.at(accCcy, day)
	if !ok || r == 0 {
		return 0
	}
	return int64(math.Round(float64(gel) / r))
}

// AccountBalance is one account's current balance.
type AccountBalance struct {
	store.Account
	Balance  int64 // account currency
	GEL      int64
	HasRate  bool
	AnchorAt string // when the bank last stated a balance
	Source   string // where that came from: "statement", "tbc_sms"…
	After    int    // captures added since, not yet in a statement
}

// SourceLabel says where the balance came from.
func (a AccountBalance) SourceLabel() string {
	switch {
	case a.Source == "statement":
		return "statement"
	case strings.HasSuffix(a.Source, "_sms"):
		return "SMS"
	case a.Source == "count":
		return "cash count"
	}
	return a.Source
}

// ItemValue is a manual item's current value.
type ItemValue struct {
	store.ManualItem
	Value   int64 // positive, item currency
	Date    string
	GEL     int64 // signed: debts negative
	HasRate bool
}

// Summary is net worth right now.
type Summary struct {
	Accounts []AccountBalance // with a known balance
	Unknown  []store.Account  // never stated a balance (e.g. cash)
	Items    []ItemValue
	Owed     int64 // GEL people owe you (open shares of payments)
	Assets   int64 // GEL
	Debts    int64 // GEL, positive
	Total    int64 // GEL
	NoRate   []string
}

// HasData says whether there's anything to show.
func (s Summary) HasData() bool { return len(s.Accounts)+len(s.Items) > 0 || s.Owed != 0 }

// Now returns current balances and net worth, converted with the newest
// stored NBG rate for each currency.
func (b *Book) Now(now time.Time) Summary {
	var s Summary
	today := now.In(store.Tbilisi).Format(store.DateLayout)
	noRate := map[string]bool{}
	for _, a := range b.accounts {
		bal, an, ok := a.balanceBefore("9999")
		if !ok {
			if a.Bank != "CASH" {
				s.Unknown = append(s.Unknown, a.Account)
			}
			continue
		}
		ab := AccountBalance{Account: a.Account, Balance: bal, AnchorAt: an.at, Source: an.source}
		for _, t := range a.txs {
			if an.after(t) {
				ab.After++
			}
		}
		rate, ok := b.rates.at(a.Currency, today)
		ab.GEL, ab.HasRate = fx.ToGEL(bal, rate), ok
		if !ok {
			noRate[a.Currency] = true
		}
		s.Accounts = append(s.Accounts, ab)
		s.add(ab.GEL)
	}
	for _, it := range b.items {
		v, ok := it.Latest()
		if !ok {
			continue
		}
		iv := ItemValue{ManualItem: it, Value: v.Minor, Date: v.Date}
		rate, ok := b.rates.at(it.Currency, today)
		iv.GEL, iv.HasRate = it.Sign()*fx.ToGEL(v.Minor, rate), ok
		if !ok {
			noRate[it.Currency] = true
		}
		s.Items = append(s.Items, iv)
		s.add(iv.GEL)
	}
	s.Owed = b.owedAt("9999")
	s.add(s.Owed)
	for c := range noRate {
		s.NoRate = append(s.NoRate, c)
	}
	sort.Strings(s.NoRate)
	return s
}

func (s *Summary) add(gel int64) {
	if gel >= 0 {
		s.Assets += gel
	} else {
		s.Debts -= gel
	}
	s.Total += gel
}

// Point is net worth at the end of a day.
type Point struct {
	Date  string // YYYY-MM-DD
	Total int64  // GEL
}

// TotalAt is net worth in GEL at the end of day (YYYY-MM-DD).
func (b *Book) TotalAt(day string) int64 {
	d, err := time.ParseInLocation(store.DateLayout, day, store.Tbilisi)
	if err != nil {
		return 0
	}
	cutoff := store.FormatTime(d.AddDate(0, 0, 1))
	var total int64
	for _, a := range b.accounts {
		if bal, _, ok := a.balanceBefore(cutoff); ok {
			rate, _ := b.rates.at(a.Currency, day)
			total += fx.ToGEL(bal, rate)
		}
	}
	for _, it := range b.items {
		if v, ok := it.ValueOn(day); ok {
			rate, _ := b.rates.at(it.Currency, day)
			total += it.Sign() * fx.ToGEL(v.Minor, rate)
		}
	}
	return total + b.owedAt(cutoff)
}

// owedAt is what people owed you just before cutoff (a stored timestamp).
func (b *Book) owedAt(cutoff string) int64 {
	var total int64
	for _, o := range b.owed {
		if o.from < cutoff && (o.to == "" || o.to >= cutoff) {
			total += o.gel
		}
	}
	return total
}

// First is the date of the earliest transaction ("" if none).
func (b *Book) First() string {
	if len(b.first) < 10 {
		return ""
	}
	return b.first[:10]
}

// Series is daily net worth from from to to (inclusive), never starting
// before the first transaction.
func (b *Book) Series(from, to time.Time) []Point {
	if first := b.First(); first != "" {
		if f, err := time.ParseInLocation(store.DateLayout, first, store.Tbilisi); err == nil && f.After(from) {
			from = f
		}
	}
	var out []Point
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		day := d.Format(store.DateLayout)
		out = append(out, Point{day, b.TotalAt(day)})
	}
	return out
}

// rateTable holds stored NBG rates per currency, oldest first.
type rateTable map[string][]datedRate

type datedRate struct {
	date string
	rate float64
}

func loadRates(ctx context.Context, q store.Querier) (rateTable, error) {
	rows, err := q.QueryContext(ctx, `SELECT currency, date, rate_to_gel FROM fx_rates ORDER BY currency, date`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	t := rateTable{}
	for rows.Next() {
		var c string
		var r datedRate
		if err := rows.Scan(&c, &r.date, &r.rate); err != nil {
			return nil, err
		}
		t[c] = append(t[c], r)
	}
	return t, rows.Err()
}

// at is the rate on date, or the nearest earlier one, or the earliest
// later one. GEL is always 1.
func (t rateTable) at(ccy, date string) (float64, bool) {
	if ccy == "GEL" {
		return 1, true
	}
	rs := t[ccy]
	if len(rs) == 0 {
		return 0, false
	}
	i := sort.Search(len(rs), func(i int) bool { return rs[i].date > date })
	if i == 0 {
		return rs[0].rate, true
	}
	return rs[i-1].rate, true
}
