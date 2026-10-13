package parse

import (
	"regexp"
	"strings"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// typeKeywords are checked in order; the first match wins, so "transfer fee"
// is a fee and "salary transfer" is salary.
//
// TODO(samples): tune against real statement wording.
var typeKeywords = []struct {
	typ   string
	words []string
}{
	{store.TypeFee, []string{"FEE", "COMMISSION", "SERVICE CHARGE", "საკომისიო", "მომსახურების საფასური", "მომსახურების საკომისიო"}},
	{store.TypeInterest, []string{"INTEREST", "პროცენტი", "პროცენტის", "სარგებელი", "სარგებლის"}},
	{store.TypeFX, []string{"CONVERSION", "CURRENCY EXCHANGE", "EXCHANGE", "FX", "კონვერტაცია", "კონვერტაციის", "ვალუტის გაცვლა", "გაცვლა"}},
	{store.TypeRefund, []string{"REFUND", "REVERSAL", "RETURN", "CHARGEBACK", "დაბრუნება", "თანხის დაბრუნება", "რეფანდი"}},
	{store.TypeATM, []string{"ATM", "CASH WITHDRAWAL", "CASH OUT", "ბანკომატი", "ბანკომატიდან", "ნაღდი ფულის გატანა", "განაღდება"}},
	{store.TypeSalary, []string{"SALARY", "PAYROLL", "ხელფასი", "ხელფასის", "ხელფასი/"}},
	{"transfer", []string{"TRANSFER", "P2P", "SWIFT", "გადარიცხვა", "გადმორიცხვა", "პირადი გადარიცხვა", "ანგარიშზე შევსება", "შევსება"}},
	{store.TypePurchase, []string{"POS", "PURCHASE", "PAYMENT", "E-COMMERCE", "ECOMMERCE", "CARD PAYMENT", "გადახდა", "შესყიდვა", "ბარათით გადახდა"}},
}

// detectType classifies a row from its type column and description.
func detectType(typeCell, description string, amount int64, hasMerchant bool) string {
	text := textutil.Fold(typeCell + " | " + description)
	for _, k := range typeKeywords {
		for _, w := range k.words {
			if categorize.ContainsWord(text, w) {
				switch k.typ {
				case "transfer":
					if amount >= 0 {
						return store.TypeTransferIn
					}
					return store.TypeTransferOut
				case store.TypeRefund, store.TypeSalary:
					if amount < 0 { // a refund/salary going out is something else
						continue
					}
				case store.TypeATM:
					if amount > 0 { // cash deposit at an ATM
						return store.TypeTransferIn
					}
				}
				return k.typ
			}
		}
	}
	switch {
	case amount < 0 && hasMerchant:
		return store.TypePurchase
	case amount > 0:
		return store.TypeTransferIn
	}
	return store.TypeOther
}

// amountPat matches "34.50", "1,234.50" or "1 234,50".
const amountPat = `\d{1,3}(?:[, ]\d{3})+[.,]\d{2}|\d+[.,]\d{2}`

var (
	// Labelled merchant: "Merchant: NIKORA 123, Tbilisi, GE;" or "ობიექტი: ..."
	merchantLabelRe = regexp.MustCompile(`(?i)(?:merchant(?: name)?|მერჩანტი|ობიექტი|სავაჭრო ობიექტი)\s*[:\-]\s*([^;|\n]+)`)
	// Prefixes that introduce a card payment.
	purchasePrefixRe = regexp.MustCompile(`(?i)^\s*(?:pos(?:\s+purchase)?|purchase|payment|card payment|e-?commerce|გადახდა|შესყიდვა|ბარათით გადახდა|ონლაინ გადახდა)\s*[-:–]?\s*`)
	amountCcyRe      = regexp.MustCompile(`(?i)\b(?:(GEL|USD|EUR|GBP|TRY|RUB|AMD|AZN|CHF|AED)\s?(` + amountPat + `)|(` + amountPat + `)\s?(GEL|USD|EUR|GBP|TRY|RUB|AMD|AZN|CHF|AED))\b`)
	dateTimeRe       = regexp.MustCompile(`\b\d{1,4}[./-]\d{1,2}[./-]\d{2,4}(?:[ T]\d{1,2}:\d{2}(?::\d{2})?)?\b|\b\d{1,2}:\d{2}(?::\d{2})?\b`)
	mccRe            = regexp.MustCompile(`(?i)\bMCC\s*[:\-]?\s*(\d{4})\b`)
	cardMaskRe       = regexp.MustCompile(`(?i)(?:card(?: no)?\s*[:\-]?\s*)?(?:[*xX•]{2,}|\.\.\.?)\s?\d{4}\b`)
	labelNoiseRe     = regexp.MustCompile(`(?i)\b(?:amount|date|card no|card|თანხა|თარიღი|ბარათი)\s*[:\-]\s*`)
)

// extracted holds what generic description parsing found.
type extracted struct {
	merchant     string
	origAmount   int64
	origCurrency string
	mcc          string
}

// extractFromDescription pulls a merchant name, an original-currency amount
// and an MCC out of card-payment description text.
func extractFromDescription(desc, accountCurrency string) extracted {
	var ex extracted
	if m := mccRe.FindStringSubmatch(desc); m != nil {
		ex.mcc = m[1]
	}
	for _, m := range amountCcyRe.FindAllStringSubmatch(desc, -1) {
		ccy, amt := strings.ToUpper(m[1]), m[2]
		if ccy == "" {
			ccy, amt = strings.ToUpper(m[4]), m[3]
		}
		if ccy != accountCurrency && ex.origCurrency == "" {
			if v, err := money.Parse(amt); err == nil {
				ex.origAmount, ex.origCurrency = v, ccy
			}
		}
	}

	if m := merchantLabelRe.FindStringSubmatch(desc); m != nil {
		ex.merchant = cleanMerchant(m[1])
		return ex
	}
	if !purchasePrefixRe.MatchString(desc) {
		return ex
	}
	s := purchasePrefixRe.ReplaceAllString(desc, "")
	s = amountCcyRe.ReplaceAllString(s, " ")
	s = dateTimeRe.ReplaceAllString(s, " ")
	s = mccRe.ReplaceAllString(s, " ")
	s = cardMaskRe.ReplaceAllString(s, " ")
	s = labelNoiseRe.ReplaceAllString(s, " ")
	ex.merchant = cleanMerchant(s)
	return ex
}

// cleanMerchant trims separators and keeps the first meaningful segment.
func cleanMerchant(s string) string {
	s = strings.ReplaceAll(s, "|", ";")
	parts := strings.Split(s, ";")
	s = parts[0]
	s = textutil.CollapseSpaces(strings.Trim(s, " ,;:-–|"))
	if len([]rune(s)) > 60 {
		if i := strings.Index(s, ","); i > 0 {
			s = s[:i]
		}
	}
	return s
}
