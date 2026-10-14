// Package bot is the Telegram bot (PLAN.md section 8): a message for every
// captured payment with category buttons, summaries and quick cash entry,
// scheduled reports and capture alerts. It answers only the owner.
package bot

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/ledger"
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
	ForceText bool // ask for a typed reply (note, amount)
}

// Core holds the bot's logic, independent of Telegram.
type Core struct {
	DB     *store.DB
	Detail string // "full" (amount + merchant) or "minimal" (amount + category)
	Now    func() time.Time

	mu   sync.Mutex
	undo func(ctx context.Context) (string, error)
}

func (c *Core) now() time.Time {
	if c.Now != nil {
		return c.Now().In(store.Tbilisi)
	}
	return time.Now().In(store.Tbilisi)
}

// typeLabel names the transaction types that aren't plain card payments.
var typeLabel = map[string]string{
	store.TypeATM: "ATM", store.TypeTransferIn: "Transfer in", store.TypeTransferOut: "Transfer out",
	store.TypeFX: "Exchange", store.TypeFee: "Fee", store.TypeInterest: "Interest", store.TypeRefund: "Refund",
	store.TypeSalary: "Salary",
}

func esc(s string) string { return html.EscapeString(s) }

// errText reports an error to the owner.
func errText(err error) string { return "<b>Error:</b> " + esc(err.Error()) }

func shortAccount(v store.TxView) string {
	if v.CardLast4 != "" {
		return v.Bank + " •" + v.CardLast4
	}
	return v.AccountLabel
}

// TxMessage renders a captured transaction with its buttons.
func (c *Core) TxMessage(ctx context.Context, txID int64) (Reply, error) {
	v, err := store.GetTxView(ctx, c.DB, txID)
	if err != nil {
		return Reply{}, err
	}
	who := v.MerchantName
	if who == "" {
		who = v.Counterparty
	}
	amount := money.FormatSigned(v.AmountMinor) + " " + money.Symbol(v.Currency)
	if v.Status == store.StatusMissing && v.AmountMinor == 0 {
		amount = "amount?"
	}
	// <b>−12.50 ₾</b> · NIKORA
	// <i>Groceries</i> · TBC •1234
	var b strings.Builder
	isGap := v.Status == store.StatusMissing && v.AmountMinor != 0 && v.Sources&store.SourceGap != 0
	switch {
	case v.Status == store.StatusDeclined:
		b.WriteString("<b>Declined</b>\n")
	case isGap:
		b.WriteString("<b>Balance gap</b>\n")
	}
	b.WriteString("<b>" + esc(amount) + "</b>")
	if c.Detail != "minimal" && who != "" {
		b.WriteString(" · " + esc(who))
	}
	var cat string
	switch {
	case v.IsInternalTransfer:
		cat = "Own transfer, not counted"
	case v.CategoryName == "":
		cat = "Uncategorized"
	case v.CategoryOrigin == "ai":
		cat = esc(v.CategoryName) + "? (suggested)"
	default:
		cat = esc(v.CategoryName)
	}
	b.WriteString("\n<i>" + cat + "</i>")
	if t := typeLabel[v.Type]; t != "" {
		b.WriteString(" · " + t)
	}
	b.WriteString(" · " + esc(shortAccount(v)))
	if v.Note != "" {
		b.WriteString("\nNote: " + esc(v.Note))
	}
	if isGap {
		b.WriteString("\n" + esc(v.Description))
		if v.CategoryName == "" && v.Note == "" && !v.IsInternalTransfer {
			b.WriteString("\nWhat was it? Choose a category or add a note; Ignore leaves it out of your totals. The statement import replaces it with the real payment.")
		}
	}
	if v.Status == store.StatusMissing && v.AmountMinor == 0 {
		at, _ := store.ParseTime(v.OccurredAt)
		b.WriteString(fmt.Sprintf("\nYou paid at %s. How much? Reply to this message with the amount, e.g. 3.5", at.Format("15:04")))
		return Reply{Text: b.String(), ForceText: true}, nil
	}
	id := strconv.FormatInt(txID, 10)
	if v.CategoryOrigin == "ai" && v.CategoryID.Valid {
		return Reply{Text: b.String(), Keyboard: [][]Button{
			{{"Confirm", "s:" + id + ":" + strconv.FormatInt(v.CategoryID.Int64, 10)}, {"Change", "c:" + id}},
			{{"Add note", "n:" + id}, {"Ignore", "i:" + id}},
		}}, nil
	}
	label := "Change category"
	if v.CategoryName == "" {
		label = "Choose category"
	}
	return Reply{Text: b.String(), Keyboard: [][]Button{{
		{label, "c:" + id}, {"Add note", "n:" + id}, {"Ignore", "i:" + id},
	}}}, nil
}

// CategoryPicker lists categories for a transaction (expense or income ones).
func (c *Core) CategoryPicker(ctx context.Context, txID int64) (Reply, error) {
	t, err := store.GetTransaction(ctx, c.DB, txID)
	if err != nil {
		return Reply{}, err
	}
	cats, err := store.Categories(ctx, c.DB)
	if err != nil {
		return Reply{}, err
	}
	want := "expense"
	if t.AmountMinor > 0 {
		want = "income"
	}
	id := strconv.FormatInt(txID, 10)
	var rows [][]Button
	var row []Button
	for _, cat := range cats {
		if cat.Kind != want {
			continue
		}
		row = append(row, Button{cat.Name, "s:" + id + ":" + strconv.FormatInt(cat.ID, 10)})
		if len(row) == 2 {
			rows, row = append(rows, row), nil
		}
	}
	if row != nil {
		rows = append(rows, row)
	}
	rows = append(rows, []Button{{"Back", "b:" + id}})
	msg, err := c.TxMessage(ctx, txID)
	if err != nil {
		return Reply{}, err
	}
	msg.Text += "\n\nPick a category (it also becomes a rule for this merchant):"
	msg.Keyboard = rows
	return msg, nil
}

// SetCategory applies the user's choice and learns a rule from it.
func (c *Core) SetCategory(ctx context.Context, txID, catID int64) (Reply, string, error) {
	before, err := store.GetTransaction(ctx, c.DB, txID)
	if err != nil {
		return Reply{}, "", err
	}
	others, err := ledger.SetUserCategory(ctx, c.DB, txID, catID, true)
	if err != nil {
		return Reply{}, "", err
	}
	c.setUndo(func(ctx context.Context) (string, error) {
		return "Category change undone (the rule stays: delete it on the Rules page if needed).",
			store.SetCategory(ctx, c.DB, txID, before.CategoryID, before.CategoryOrigin)
	})
	note := "Saved."
	if others > 0 {
		note = fmt.Sprintf("Saved, and %d other transactions updated by the new rule.", others)
	}
	msg, err := c.TxMessage(ctx, txID)
	return msg, note, err
}

// Ignore excludes a transaction from totals (treated as an own transfer).
func (c *Core) Ignore(ctx context.Context, txID int64) (Reply, error) {
	if err := ledger.SetInternal(ctx, c.DB, txID, true); err != nil {
		return Reply{}, err
	}
	c.setUndo(func(ctx context.Context) (string, error) {
		return "Ignore undone.", ledger.SetInternal(ctx, c.DB, txID, false)
	})
	return c.TxMessage(ctx, txID)
}

// SetNote stores a note typed in reply to a transaction message.
func (c *Core) SetNote(ctx context.Context, txID int64, note string) (Reply, error) {
	t, err := store.GetTransaction(ctx, c.DB, txID)
	if err != nil {
		return Reply{}, err
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 200 {
		note = string([]rune(note)[:200])
	}
	if _, err := c.DB.ExecContext(ctx, `UPDATE transactions SET note = ? WHERE id = ?`, note, txID); err != nil {
		return Reply{}, err
	}
	old := t.Note
	c.setUndo(func(ctx context.Context) (string, error) {
		_, err := c.DB.ExecContext(ctx, `UPDATE transactions SET note = ? WHERE id = ?`, old, txID)
		return "Note undone.", err
	})
	return c.TxMessage(ctx, txID)
}

// SetAmount fills in the amount of a placeholder (Google Wallet without amount).
func (c *Core) SetAmount(ctx context.Context, txID int64, text string) (Reply, error) {
	amt, err := money.Parse(text)
	if err != nil || amt <= 0 {
		return Reply{}, errors.New("send just the amount, e.g. 3.5")
	}
	t, err := store.GetTransaction(ctx, c.DB, txID)
	if err != nil {
		return Reply{}, err
	}
	var gel any
	if t.Currency == "GEL" {
		gel = -amt
	}
	if _, err := c.DB.ExecContext(ctx, `UPDATE transactions SET amount_minor = ?, amount_gel_minor = ?, status = 'pending',
		sources = sources | ? WHERE id = ?`, -amt, gel, store.SourceManual, txID); err != nil {
		return Reply{}, err
	}
	return c.TxMessage(ctx, txID)
}

// AddCash logs a cash expense: "/add 15 taxi" or "/add 4.5 coffee with Nino".
func (c *Core) AddCash(ctx context.Context, args string) (string, error) {
	f := strings.Fields(args)
	if len(f) == 0 {
		return "", errors.New("usage: /add 15 taxi")
	}
	amt, err := money.Parse(f[0])
	if err != nil || amt <= 0 {
		return "", errors.New("start with the amount, e.g. /add 15 taxi")
	}
	desc := strings.TrimSpace(strings.Join(f[1:], " "))
	var txID int64
	var catName string
	err = c.DB.InTx(ctx, func(tx *sql.Tx) error {
		accID, created, err := store.EnsureAccount(ctx, tx, "CASH", "", "GEL")
		if err != nil {
			return err
		}
		if created {
			if _, err := tx.ExecContext(ctx, `UPDATE accounts SET name = 'Cash', type = 'cash' WHERE id = ?`, accID); err != nil {
				return err
			}
		}
		catID, name, err := guessCategory(ctx, tx, desc)
		if err != nil {
			return err
		}
		catName = name
		t := store.Transaction{
			AccountID: accID, OccurredAt: store.FormatTime(c.now()), AmountMinor: -amt, Currency: "GEL",
			AmountGELMinor: sql.NullInt64{Int64: -amt, Valid: true}, FXRate: sql.NullFloat64{Float64: 1, Valid: true},
			Type: store.TypePurchase, MerchantRaw: desc, Description: desc, Status: store.StatusConfirmed,
			Sources: store.SourceManual, CategoryID: sql.NullInt64{Int64: catID, Valid: catID != 0},
			CategoryOrigin: map[bool]string{true: "user", false: "none"}[catID != 0],
		}
		if desc != "" {
			m, err := store.EnsureMerchant(ctx, tx, categorize.Normalize(desc))
			if err != nil {
				return err
			}
			t.MerchantID = sql.NullInt64{Int64: m.ID, Valid: true}
		}
		if err := store.InsertTransaction(ctx, tx, &t); err != nil {
			return err
		}
		txID = t.ID
		return nil
	})
	if err != nil {
		return "", err
	}
	c.setUndo(func(ctx context.Context) (string, error) {
		_, err := c.DB.ExecContext(ctx, `DELETE FROM transactions WHERE id = ? AND sources = ?`, txID, store.SourceManual)
		return "Cash expense removed.", err
	})
	out := "Logged <b>" + money.FormatCurrency(-amt, "GEL") + "</b> cash"
	if desc != "" {
		out += " · " + esc(desc)
	}
	if catName != "" {
		out += "\n<i>" + esc(catName) + "</i>"
	} else {
		out += "\n<i>Uncategorized</i>: set it on the dashboard"
	}
	return out, nil
}

// guessCategory matches "/add" words to a category name ("taxi" → Taxi), then to rules.
func guessCategory(ctx context.Context, q store.Querier, desc string) (int64, string, error) {
	if desc == "" {
		return 0, "", nil
	}
	cats, err := store.Categories(ctx, q)
	if err != nil {
		return 0, "", err
	}
	words := strings.Fields(textutil.Fold(desc))
	for _, cat := range cats {
		if cat.Kind != "expense" {
			continue
		}
		name := textutil.Fold(cat.Name)
		for _, w := range words {
			if len([]rune(w)) >= 3 && categorize.ContainsWord(name, w) {
				return cat.ID, cat.Name, nil
			}
		}
	}
	eng, err := categorize.Load(ctx, q)
	if err != nil {
		return 0, "", err
	}
	res := eng.Categorize(categorize.Input{Merchant: categorize.Normalize(desc), Description: desc, Type: store.TypePurchase})
	for _, cat := range cats {
		if cat.ID == res.CategoryID {
			return cat.ID, cat.Name, nil
		}
	}
	return 0, "", nil
}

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
/add 15 taxi — log a cash expense
/undo — revert the last change
Send a statement (.xlsx) to import it.`
