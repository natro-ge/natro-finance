package parse

import (
	"regexp"
	"strings"

	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// App notifications. The phone sends title + "\n" + text.
//
// Bank of Georgia's app (ge.bog.mobilebank) writes the same text as BoG's
// Georgian SMS, under a title that repeats the kind (seen Oct–Dec 2026):
//
//	გადახდა / გადახდა: GEL5.00 / ბარათი: ****1234 / MERCHANT > Tbilisi GE / [PLUS lines] / 01.12.2026
//	ჩარიცხვა / ჩარიცხვა: GEL1,076.00 / ანგარიში: უნივერსალური ანგარიში / <from> / 01.12.2026
//	გადარიცხვა / ანგარიშიდან გასავალი: GEL20.00 / ანგარიში: … / 30.11.2026
//	დაბრუნება / დაბრუნება: GEL5.00 / ბარათი: ****1234 / MERCHANT / date
//
// Google Wallet (com.google.android.apps.walletnfcrel): the merchant as the
// title, then
//
//	GEL 5.00 with Student Card          (the space may be a no-break space)
//	€5.00 with Student Card
//	-GEL 5.00 was refunded to Student Card
//	DECLINED – GEL 5.00 with VISA CLASSIC ••1234
//
// TBC's app (com.icomvision.bsc.tbc): no notification has been captured yet.
// It's read as a TBC SMS, which it's expected to match; one that doesn't
// fails, which raises the "format changed?" alert so a parser can be made.
func init() {
	RegisterMessageParser("bog_push", parseBOGPush)
	RegisterMessageParser("gwallet", parseGWallet)
	RegisterMessageParser("tbc_push", parseTBCSMS)
}

func parseBOGPush(m Message) (*Event, error) {
	lines := smsLines(m.Body)
	// A title that doesn't name the kind ("გადარიცხვა" over "ანგარიშიდან
	// გასავალი: …", "თანხის …" over a greeting and "ჩამოჭრილი თანხა: …")
	// would hide it: the first labelled line that names it goes first.
	if len(lines) > 1 && !bogHeadKnown(lines[0]) {
		for i, l := range lines[1:] {
			if smsLabelRe.MatchString(l) && bogHeadKnown(strings.SplitN(l, ":", 2)[0]) {
				// The bare title goes: it would be read as the merchant.
				rest := append([]string{l}, lines[1:i+1]...)
				lines = append(rest, lines[i+2:]...)
				break
			}
		}
	}
	m.Body = strings.Join(lines, "\n")
	return parseBOGSMS(m)
}

func bogHeadKnown(line string) bool {
	f := textutil.Fold(line)
	for _, k := range bogKinds {
		for _, w := range k.words {
			if strings.Contains(f, w) {
				return true
			}
		}
	}
	return false
}

var gwalletRe = regexp.MustCompile(`^(?i:(DECLINED)\s*[–—-]\s*)?(-)?\s*(GEL|USD|EUR|GBP|€|\$|£|₾)\s*(` + amountPat + `|\d+)\s+(with|was refunded to)\s+(.+?)(?:\s*[•·*]+\s*(\d{4}))?\s*$`)

var walletCurrency = map[string]string{"€": "EUR", "$": "USD", "£": "GBP", "₾": "GEL"}

func parseGWallet(m Message) (*Event, error) {
	lines := smsLines(strings.ReplaceAll(m.Body, " ", " "))
	if len(lines) < 2 {
		return nil, ErrNotTransaction
	}
	var mm []string
	for _, l := range lines[1:] {
		if mm = gwalletRe.FindStringSubmatch(l); mm != nil {
			break
		}
	}
	if mm == nil {
		return nil, ErrNotTransaction
	}
	amt, err := money.Parse(mm[4])
	if err != nil {
		return nil, err
	}
	ccy := strings.ToUpper(mm[3])
	if c, ok := walletCurrency[mm[3]]; ok {
		ccy = c
	}
	ev := &Event{Currency: ccy, Merchant: merchantFromLine(lines[0]), CardLast4: mm[7],
		CardName: strings.TrimSpace(mm[6]), Type: store.TypePurchase, Amount: -amt}
	switch {
	case mm[1] != "":
		ev.Declined = true
	case strings.EqualFold(mm[5], "was refunded to"):
		ev.Type, ev.Amount = store.TypeRefund, amt
	}
	if ev.Type == store.TypePurchase {
		ev.Type = detectType("", ev.Merchant, ev.Amount, ev.Merchant != "", "")
	}
	return ev, nil
}
