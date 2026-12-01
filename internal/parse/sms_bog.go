package parse

import (
	"regexp"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// Bank of Georgia SMS (sender "4444"), as seen in a real export (Apr 2024 –
// Oct 2026). English since Oct 2026:
//
//	Payment: GEL 1.00 / ***2567 / Rustavi, BUS: N 22 / 13.10.2026
//	Purchase: GEL 4.50 / Card: ***2567 / MERCHANT > Tbilisi GE / 13.10.2026
//
// Georgian (still used for some types):
//
//	ჩარიცხვა: GEL 50.00 / Card: ***0847-დან / GE12BG***1234 GEL-ზე / date   in, from a card
//	ჩარიცხვა: GEL 5.00 / Card: ***2567 / <from> / date                        in
//	გადახდა ვერ შესრულდა: GEL 3.00 / მიზეზი: … / ნაშთი: GEL 1.20 / Card / merchant   declined
//
// and the 2024–25 formats ("გადახდა: 12.50 ლარი / ბარათი: ****2567 /
// MERCHANT > City CC / PLUS lines / date", "ჩარიცხვა: … / ვისგან: <name>", …).
func init() { RegisterMessageParser("bog_sms", parseBOGSMS) }

var (
	bogFromCardRe = regexp.MustCompile(`\*{2,4}\s?(\d{4})\s*-?\s*დან`)
	// The bank already hides most of the IBAN: "GE12BG***1234".
	bogToIBANRe = regexp.MustCompile(`(?i)GE[\d•*]{2}\s*(BG)[\d•*\s]*?(\d{4})\b`)
)

type bogKind struct {
	typ   string
	sign  int64
	words []string
}

// Checked in order on the folded first line (and for declines, the whole text).
var bogKinds = []bogKind{
	{store.TypeRefund, 1, []string{"დაბრუნება", "REFUND", "REVERSAL", "RETURN"}},
	{store.TypeATM, -1, []string{"განაღდება", "WITHDRAWAL", "CASH"}},
	{store.TypeTransferOut, -1, []string{"თანხის გადარიცხვა", "ანგარიშიდან გასავალი", "ჩამოიჭრა", "ჩამოჭრილი", "TRANSFER", "OUTGOING", "DEBIT"}},
	{store.TypeTransferIn, 1, []string{"თანხის ჩარიცხვა", "ჩარიცხვა", "ჩაირიცხა", "ჩარიცხული", "INCOMING", "DEPOSIT", "RECEIVED", "CREDIT"}},
	{store.TypePurchase, -1, []string{"გადახდა", "PAYMENT", "PURCHASE"}},
}

func parseBOGSMS(m Message) (*Event, error) {
	lines := smsLines(m.Body)
	if len(lines) == 0 {
		return nil, ErrNotTransaction
	}
	body := strings.Join(lines, "\n")
	f := textutil.Fold(body)

	// The account the money went to, as the bank prints it ("GE12BG***1234 GEL-ზე").
	// Taken out first so "1234 GEL" isn't read as an amount.
	withoutIBAN, accountIBAN := body, ""
	if m := bogToIBANRe.FindStringSubmatch(body); m != nil {
		accountIBAN = "GE••BG••••" + m[2]
		withoutIBAN = strings.Replace(body, m[0], " ", 1)
	}
	amt, ccy, ok := smsAmount(withoutIBAN)
	if !ok {
		amt, ccy, ok = foreignAmount(lines)
	}
	if !ok {
		amt, ccy, ok = labelledNumber(lines)
	}
	if !ok {
		return nil, ErrNotTransaction
	}
	ev := &Event{At: smsWhen(body, m.ReceivedAt), Currency: ccy, AccountIBAN: accountIBAN}
	ev.Balance, ev.BalanceCcy = smsBalance(lines)
	// Cards: "***0847-დან" is where money came from; the other is the account's own card.
	from := bogFromCardRe.FindStringSubmatch(withoutIBAN)
	for _, c := range cardRefRe.FindAllStringSubmatch(withoutIBAN, -1) {
		if from == nil || c[1] != from[1] {
			ev.CardLast4 = c[1]
			break
		}
	}

	// The old decline text only states the available balance, not the attempted amount.
	if strings.Contains(f, "ვერ მოხერხდა") && strings.Contains(f, "ხელმისაწვდომია") {
		return nil, ErrNotTransaction
	}
	// Declined payments.
	if strings.Contains(f, "ვერ შესრულდა") || strings.Contains(f, "DECLINED") || strings.Contains(f, "INSUFFICIENT") {
		ev.Declined, ev.Amount, ev.Type = true, -amt, store.TypePurchase
		ev.Merchant = bogMerchant(lines)
		if ev.Merchant == "" {
			// "…, ბარათი: ****2567, Spotify > Stockholm SE" on one line
			if i := strings.LastIndex(body, ","); i > 0 {
				ev.Merchant = merchantFromLine(body[i+1:])
			}
		}
		return ev, nil
	}

	head := textutil.Fold(lines[0])
	for _, k := range bogKinds {
		for _, w := range k.words {
			if strings.Contains(head, w) {
				ev.Type, ev.Amount = k.typ, k.sign*amt
				break
			}
		}
		if ev.Type != "" {
			break
		}
	}
	if ev.Type == "" {
		if ev.CardLast4 == "" {
			return nil, ErrNotTransaction
		}
		return nil, errUnrecognized
	}

	switch ev.Type {
	case store.TypeTransferIn, store.TypeTransferOut:
		switch {
		case from != nil:
			ev.CounterpartyCard = from[1]
		case labelValue2(lines, "ვისგან") != "":
			ev.Counterparty = labelValue2(lines, "ვისგან")
		default:
			ev.Counterparty = bogMerchant(lines)
		}
		if strings.Contains(textutil.Fold(ev.Counterparty), "P2P") {
			ev.Counterparty = "Card P2P transfer"
		}
	default:
		ev.Merchant = bogMerchant(lines)
		if ev.Type == store.TypePurchase {
			ev.Type = detectType("", ev.Merchant, ev.Amount, ev.Merchant != "", "")
		}
	}
	return ev, nil
}

// A labelled amount in a currency smsAmount doesn't know: "გადახდა: TRY1,234.56".
var foreignAmountRe = regexp.MustCompile(`^[^:]{1,40}:\s*([A-Z]{3})\s?(` + amountPat + `)\s*$`)

func foreignAmount(lines []string) (int64, string, bool) {
	for _, l := range lines {
		if m := foreignAmountRe.FindStringSubmatch(l); m != nil {
			if v, err := money.Parse(m[2]); err == nil && v > 0 {
				return v, m[1], true
			}
		}
	}
	return 0, "", false
}

// bogMerchant is the first line after the amount that isn't a label, card,
// date, IBAN or loyalty line.
func bogMerchant(lines []string) string {
	for _, l := range lines[1:] {
		if isMetaLine(l) || bogToIBANRe.MatchString(l) {
			continue
		}
		if m := smsLabelRe.FindStringSubmatch(l); m != nil {
			label := textutil.Fold(strings.TrimSpace(m[1]))
			// "Rustavi, BUS: N 22" is a merchant line with a colon, not a label.
			if !strings.Contains(label, ",") {
				continue
			}
		}
		if strings.HasPrefix(l, "შპს") || strings.HasPrefix(l, "სს") {
			if q := quotedCompanyRe.FindStringSubmatch(l); q != nil {
				return q[1]
			}
		}
		return merchantFromLine(l)
	}
	return ""
}

// labelValue2 returns the value after "label:" on any line ("" if none).
func labelValue2(lines []string, label string) string {
	for _, l := range lines {
		if m := smsLabelRe.FindStringSubmatch(l); m != nil && textutil.Fold(strings.TrimSpace(m[1])) == label {
			return textutil.CollapseSpaces(m[2])
		}
	}
	return ""
}
