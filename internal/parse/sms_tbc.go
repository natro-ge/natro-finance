package parse

import (
	"errors"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// TBC SMS (Georgian), as seen in a real export (Apr 2024 – Oct 2026).
// Card payment, current format (since June 2026):
//
//	12.50 GEL
//	(*0847)
//	SPAR
//	ნაშთი: 123.45 GEL
//	14/10/26 14:32
//
// Older: "VISA STUDENT CARD (***0847)" as the card line, date before the
// balance, sometimes no balance, cashback lines after. Also:
//
//	ჩარიცხვა: 25.00 GEL / STUDENT CARD / date / <sender>     money in
//	გადარიცხვა: / 25.00 GEL / STUDENT CARD / date            money out
//	12.50 GEL უარყოფილია. / reason / (*'0847') / merchant / date      declined
//	უკუგატარება: / amount / card / merchant / date / balance  reversal
//	თანხის შეტანა: 50.00 GEL / STUDENT CARD / date            cash deposit
//	მობილურის შევსება: / 5.00 GEL / Account refill (magti) / ID / date
//	სესხის დაფარვა: 50.00 GEL / განვადება / …                installment repayment
func init() { RegisterMessageParser("tbc_sms", parseTBCSMS) }

var errUnrecognized = errors.New("unrecognized message format")

func parseTBCSMS(m Message) (*Event, error) {
	lines := smsLines(m.Body)
	if len(lines) == 0 {
		return nil, ErrNotTransaction
	}
	body := strings.Join(lines, "\n")
	f := textutil.Fold(body)
	amt, ccy, ok := smsAmount(body)
	if !ok {
		amt, ccy, ok = labelledNumber(lines)
	}
	if !ok {
		return nil, ErrNotTransaction // a notice without an amount
	}
	ev := &Event{At: smsWhen(body, m.ReceivedAt), Currency: ccy}
	if c := cardRefRe.FindStringSubmatch(body); c != nil {
		ev.CardLast4 = c[1]
	}
	ev.Balance, ev.BalanceCcy = smsBalance(lines)
	label := firstLabel(lines)

	switch {
	case strings.Contains(f, "უარყოფილია"):
		ev.Declined, ev.Amount, ev.Type = true, -amt, store.TypePurchase
		ev.Merchant = merchantAfterCard(lines)
	case label == "ჩარიცხვა" || label == "თანხის ჩარიცხვა":
		ev.Amount, ev.Type = amt, store.TypeTransferIn
		ev.Counterparty = lineAfterDate(lines)
	case label == "სესხის თანხის ჩარიცხვა":
		ev.Amount, ev.Type, ev.Counterparty = amt, store.TypeTransferIn, "TBC loan"
	case label == "თანხის შეტანა":
		ev.Amount, ev.Type, ev.Counterparty = amt, store.TypeTransferIn, "Cash deposit"
	case label == "გადარიცხვა":
		ev.Amount, ev.Type = -amt, store.TypeTransferOut
		ev.Counterparty = lineAfterDate(lines)
	case label == "უკუგატარება":
		ev.Amount, ev.Type = amt, store.TypeRefund
		ev.Merchant = merchantAfterCard(lines)
	case strings.Contains(f, "სესხის დაფარვა") || strings.Contains(f, "დაიფარა განვადება"):
		ev.Amount, ev.Type, ev.Counterparty = -amt, store.TypeOther, "TBC loan repayment"
		ev.Balance = nil
	case label == "მობილურის შევსება":
		ev.Amount, ev.Type = -amt, store.TypePurchase
		ev.Merchant = lineAfterAmount(lines)
	case ev.CardLast4 != "":
		ev.Amount = -amt
		ev.Merchant = merchantAfterCard(lines)
		ev.Type = detectType("", ev.Merchant, ev.Amount, ev.Merchant != "", "") // "JSC BOG P2P TRANSFER" is a transfer
	default:
		return nil, errUnrecognized
	}
	if ev.Type == store.TypeTransferOut || ev.Type == store.TypeTransferIn {
		if ev.Counterparty == "" {
			ev.Counterparty, ev.Merchant = ev.Merchant, ""
		}
	}
	return ev, nil
}

// firstLabel is the "label" of "label: value" on the first line, folded.
func firstLabel(lines []string) string {
	if m := smsLabelRe.FindStringSubmatch(lines[0]); m != nil {
		return textutil.Fold(strings.TrimSpace(m[1]))
	}
	return ""
}

// labelledNumber reads "label: 12.50" without a currency (an older BoG format) as GEL.
func labelledNumber(lines []string) (int64, string, bool) {
	for _, l := range lines {
		if m := smsLabelRe.FindStringSubmatch(l); m != nil {
			if v, err := money.Parse(m[2]); err == nil && v > 0 && amountOnly(m[2]) {
				return v, "GEL", true
			}
		}
	}
	return 0, "", false
}

func amountOnly(s string) bool {
	s = strings.TrimSpace(s)
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' && r != ',' {
			return false
		}
	}
	return s != ""
}

// merchantAfterCard is the first meaningful line after the card line.
func merchantAfterCard(lines []string) string {
	for i, l := range lines {
		if cardRefRe.MatchString(l) {
			for _, next := range lines[i+1:] {
				if !isMetaLine(next) && !smsLabelRe.MatchString(next) {
					return merchantFromLine(next)
				}
			}
			return ""
		}
	}
	return ""
}

// lineAfterAmount is the first meaningful line after the amount line.
func lineAfterAmount(lines []string) string {
	for i, l := range lines {
		if smsAmountRe.MatchString(l) {
			for _, next := range lines[i+1:] {
				if !isMetaLine(next) && !smsLabelRe.MatchString(next) {
					return merchantFromLine(next)
				}
			}
			return ""
		}
	}
	return ""
}

// lineAfterDate is the free text after the date line: the sender or recipient.
func lineAfterDate(lines []string) string {
	for i, l := range lines {
		if smsDateRe.MatchString(l) && len([]rune(l)) <= 22 {
			if i+1 < len(lines) && !isMetaLine(lines[i+1]) {
				return textutil.CollapseSpaces(lines[i+1])
			}
			return ""
		}
	}
	return ""
}
