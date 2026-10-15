package bot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

// Cash: /add spends from the wallet, /cash counts it, and the Sunday
// question asks for a count.

// cashCurrencies are what an amount may be followed (or led) by.
var cashCurrencies = map[string]string{
	"GEL": "GEL", "LARI": "GEL", "₾": "GEL",
	"USD": "USD", "$": "USD",
	"EUR": "EUR", "€": "EUR",
	"GBP": "GBP", "£": "GBP",
}

// parseCash reads "15", "15 usd", "15$", "$15" or "€ 5" from the start of
// args and returns the amount, its currency and the rest.
func parseCash(args string) (int64, string, string, error) {
	f := strings.Fields(args)
	if len(f) == 0 {
		return 0, "", "", errors.New("start with the amount, e.g. 15")
	}
	ccy := "GEL"
	if c, ok := cashCurrencies[strings.ToUpper(f[0])]; ok && len(f) > 1 { // "$ 15"
		ccy, f = c, f[1:]
	}
	num := f[0]
	for sym, c := range cashCurrencies {
		if len([]rune(sym)) == 1 && (strings.HasPrefix(num, sym) || strings.HasSuffix(num, sym)) {
			ccy, num = c, strings.Trim(num, sym)
			break
		}
	}
	amt, err := money.Parse(num)
	if err != nil || amt < 0 {
		return 0, "", "", errors.New("start with the amount, e.g. 15")
	}
	rest := f[1:]
	if len(rest) > 0 {
		if c, ok := cashCurrencies[strings.ToUpper(rest[0])]; ok {
			ccy, rest = c, rest[1:]
		}
	}
	return amt, ccy, strings.Join(rest, " "), nil
}

// AddCash logs a cash expense: "/add 15 taxi", "/add 20 usd dinner".
func (c *Core) AddCash(ctx context.Context, args string) (string, error) {
	if strings.TrimSpace(args) == "" {
		return "", errors.New("usage: /add 15 taxi")
	}
	amt, ccy, desc, err := parseCash(args)
	if err != nil {
		return "", errors.New("start with the amount, e.g. /add 15 taxi")
	}
	if amt == 0 {
		return "", errors.New("the amount must be more than 0")
	}
	txID, catName, err := ledger.AddCashExpense(ctx, c.DB, ccy, amt, desc, 0, c.now())
	if err != nil {
		return "", err
	}
	c.setUndo(func(ctx context.Context) (string, error) {
		_, err := c.DB.ExecContext(ctx, `DELETE FROM transactions WHERE id = ? AND sources = ?`, txID, store.SourceManual)
		return "Cash expense removed.", err
	})
	out := "Logged <b>" + money.FormatCurrency(-amt, ccy) + "</b> cash"
	if desc != "" {
		out += " · " + esc(desc)
	}
	if catName != "" {
		out += "\n<i>" + esc(catName) + "</i>"
	} else {
		out += "\n<i>Uncategorized</i>: set it on the dashboard"
	}
	if left := c.cashLeft(ctx, ccy); left != "" {
		out += "\n" + left
	}
	return out, nil
}

// cashLeft is "85.00 ₾ left in the wallet" once the wallet has a count.
func (c *Core) cashLeft(ctx context.Context, ccy string) string {
	lines, err := ledger.CashExpected(ctx, c.DB, c.now())
	if err != nil {
		return ""
	}
	for _, l := range lines {
		if l.Currency == ccy {
			return money.FormatCurrency(l.Expected, ccy) + " left in the wallet"
		}
	}
	return ""
}

// Cash shows the wallet (/cash) or records a count (/cash 80, /cash 20 usd).
func (c *Core) Cash(ctx context.Context, args string) (string, error) {
	if strings.TrimSpace(args) == "" {
		return c.cashStatus(ctx)
	}
	amt, ccy, _, err := parseCash(args)
	if err != nil {
		return "", errors.New("send what you counted, e.g. /cash 80 or /cash 20 usd")
	}
	res, err := ledger.CountCash(ctx, c.DB, ccy, amt, c.now())
	if err != nil {
		return "", err
	}
	c.setUndo(func(ctx context.Context) (string, error) {
		return "Cash count undone.", ledger.UndoCashCount(ctx, c.DB, res)
	})
	return esc(res.Describe(amt, ccy)), nil
}

func (c *Core) cashStatus(ctx context.Context) (string, error) {
	since, err := ledger.CashSince(ctx, c.DB)
	if err != nil {
		return "", err
	}
	if since == "" {
		return "The cash wallet isn't on yet. Count the cash you have and send it, e.g. <code>/cash 120</code>, to start it: ATM withdrawals then go into the wallet instead of counting as spending.", nil
	}
	lines, err := ledger.CashExpected(ctx, c.DB, c.now())
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("<b>Cash</b>")
	for _, l := range lines {
		at, _ := store.ParseTime(l.CountedAt)
		fmt.Fprintf(&b, "\n%s <i>(counted %s)</i>", money.FormatCurrency(l.Expected, l.Currency), at.Format("2 Jan"))
	}
	b.WriteString("\n\nAfter counting, send <code>/cash 80</code> (or <code>/cash 20 usd</code>).")
	return b.String(), nil
}

// CashQuestion is Sunday's question: how much cash do you have? A reply
// is a count. Without a wallet it's asked once, as an invitation; ok is
// false when there's nothing to ask.
func (c *Core) CashQuestion(ctx context.Context) (Reply, bool, error) {
	since, err := ledger.CashSince(ctx, c.DB)
	if err != nil {
		return Reply{}, false, err
	}
	if since == "" {
		first, err := once(ctx, c.DB, "cash_invite", "1", c.now())
		if err != nil || !first {
			return Reply{}, false, err
		}
		return Reply{ForceText: true, Text: "<b>Cash wallet</b>\nHow much cash do you have? Reply with the amount (e.g. 120) to start tracking it: ATM withdrawals then go into the wallet instead of counting as spending, and each Sunday's count books what you spent without logging it."}, true, nil
	}
	lines, err := ledger.CashExpected(ctx, c.DB, c.now())
	if err != nil {
		return Reply{}, false, err
	}
	var parts []string
	for _, l := range lines {
		parts = append(parts, money.FormatCurrency(l.Expected, l.Currency))
	}
	text := "<b>Cash count</b>\n"
	if len(parts) > 0 {
		text += "The wallet expects " + strings.Join(parts, " and ") + ". "
	}
	text += "How much cash do you have? Reply with the amount (e.g. 80, or 20 usd)."
	return Reply{Text: text, ForceText: true}, true, nil
}

// Owed lists who owes you what (/owed).
func (c *Core) Owed(ctx context.Context) (string, error) {
	people, total, err := store.Owed(ctx, c.DB)
	if err != nil {
		return "", err
	}
	if len(people) == 0 {
		return "Nobody owes you anything. To split a payment, open it on the dashboard and add the other person's part.", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>Owed to you: %s</b>", gel(total))
	for _, p := range people {
		fmt.Fprintf(&b, "\n\n<b>%s</b> %s", esc(p.Person), gel(p.GEL))
		for _, s := range p.Shares {
			at, _ := store.ParseTime(s.OccurredAt)
			fmt.Fprintf(&b, "\n• %s, %s: %s", esc(firstNonEmpty(s.Payee, "payment")), at.Format("2 Jan"), money.FormatCurrency(s.Minor, s.Currency))
		}
	}
	return b.String(), nil
}

// RepaymentQuestions finds money that surely pays back someone's shares
// (their name and the exact amount) and hasn't been asked about.
func (c *Core) RepaymentQuestions(ctx context.Context) ([]Reply, error) {
	people, _, err := store.Owed(ctx, c.DB)
	if err != nil {
		return nil, err
	}
	var out []Reply
	for _, p := range people {
		cands, err := ledger.RepaymentCandidates(ctx, c.DB, p.Shares, 3)
		if err != nil {
			return nil, err
		}
		for _, cand := range cands {
			if !cand.Sure() {
				continue
			}
			ids := make([]string, len(cand.Covers))
			for i, id := range cand.Covers {
				ids[i] = strconv.FormatInt(id, 10)
			}
			data := "py:" + strconv.FormatInt(cand.ID, 10) + ":" + strings.Join(ids, ",")
			if len(data) > 64 { // Telegram's limit for button data
				continue
			}
			first, err := once(ctx, c.DB, "repay_ask", strconv.FormatInt(cand.ID, 10), c.now())
			if err != nil {
				return nil, err
			}
			if !first {
				continue
			}
			at, _ := store.ParseTime(cand.OccurredAt)
			text := fmt.Sprintf("<b>Paid back?</b>\n%s from %s on %s. Is this %s paying back %s?",
				money.FormatCurrency(cand.AmountMinor, cand.Currency), esc(firstNonEmpty(cand.Counterparty, "someone")),
				at.Format("2 Jan"), esc(p.Person), esc(shareList(p.Shares, cand.Covers)))
			out = append(out, Reply{Text: text, Keyboard: [][]Button{{{"Yes, paid back", data}, {"No", "pn:" + strconv.FormatInt(cand.ID, 10)}}}})
			break
		}
	}
	return out, nil
}

func shareList(shares []store.Share, ids []int64) string {
	var parts []string
	for _, s := range shares {
		for _, id := range ids {
			if s.ID == id {
				parts = append(parts, firstNonEmpty(s.Payee, "a payment")+" ("+money.FormatCurrency(s.Minor, s.Currency)+")")
			}
		}
	}
	switch len(parts) {
	case 0:
		return "a payment"
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

// ConfirmRepayment answers "Paid back?" with yes.
func (c *Core) ConfirmRepayment(ctx context.Context, txID int64, ids string) (Reply, error) {
	var shareIDs []int64
	for _, v := range strings.Split(ids, ",") {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			shareIDs = append(shareIDs, id)
		}
	}
	if err := ledger.SettleShares(ctx, c.DB, shareIDs, txID); err != nil {
		return Reply{}, err
	}
	t, err := store.GetTransaction(ctx, c.DB, txID)
	if err != nil {
		return Reply{}, err
	}
	return Reply{Text: "<b>Paid back</b>\n" + money.FormatCurrency(t.AmountMinor, t.Currency) + " booked as a repayment, not income."}, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
