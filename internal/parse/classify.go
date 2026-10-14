package parse

import (
	"regexp"
	"strings"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// typeKeywords are checked in order; the first match wins, so "transfer fee"
// is a fee and "salary transfer" is salary. Card operations (with an MCC) are
// classified by MCC instead, see mccType.
var typeKeywords = []struct {
	typ   string
	words []string
}{
	{store.TypeFee, []string{"FEE", "COMMISSION", "SERVICE CHARGE", "საკომისიო", "მომსახურების საფასური", "მომსახურების საკომისიო"}},
	{store.TypeInterest, []string{"INTEREST", "პროცენტი", "პროცენტის", "სარგებელი", "სარგებლის"}},
	{store.TypeFX, []string{"CONVERSION", "CURRENCY EXCHANGE", "EXCHANGE", "FX", "კონვერტაცია", "კონვერტაციის",
		"ვალუტის გაცვლა", "გაცვლა", "გაცვლითი"}},
	{store.TypeRefund, []string{"REFUND", "REVERSAL", "RETURN", "CHARGEBACK", "დაბრუნება", "თანხის დაბრუნება", "რეფანდი"}},
	{store.TypeATM, []string{"ATM", "CASH WITHDRAWAL", "CASH OUT", "ბანკომატი", "ბანკომატიდან", "ნაღდი ფულის გატანა", "განაღდება"}},
	{store.TypeSalary, []string{"SALARY", "PAYROLL", "ხელფასი", "ხელფასის"}},
	{"transfer", []string{"TRANSFER", "P2P", "SWIFT", "გადარიცხვა", "გადმორიცხვა", "ჩარიცხვა", "პირადი გადარიცხვა",
		"ანგარიშზე შევსება", "შევსება", "შემოსავალი"}},
	{store.TypePurchase, []string{"POS", "PURCHASE", "PAYMENT", "E-COMMERCE", "ECOMMERCE", "CARD PAYMENT", "გადახდა",
		"შესყიდვა", "ბარათით გადახდა"}},
}

// mccType classifies a card operation by its merchant category code.
func mccType(mcc string, amount int64) string {
	switch mcc {
	case "6010", "6011": // cash at a bank / ATM
		if amount > 0 {
			return store.TypeTransferIn
		}
		return store.TypeATM
	case "4829", "6012", "6051", "6538", "6540": // money transfers, P2P, card-to-card, top-ups
		if amount > 0 {
			return store.TypeTransferIn
		}
		return store.TypeTransferOut
	}
	if amount > 0 {
		return store.TypeRefund
	}
	return store.TypePurchase
}

// detectType classifies a row from its MCC, type column and description.
func detectType(typeCell, description string, amount int64, hasMerchant bool, mcc string) string {
	text := textutil.Fold(typeCell + " | " + description)
	// A card operation is what its MCC says, even when the bank notes the
	// rate it converted at (BoG: "…; MCC:5815; …; ბანკის კონვერტაციის კურსი
	// (USD-GEL): 2.67").
	if mcc != "" {
		return mccType(mcc, amount)
	}
	// Otherwise currency exchanges are recognizable whatever else the row
	// says (BoG: "გადახდა - თანხა GBP6.51; ავტომატური კონვერტაცია").
	for _, w := range typeKeywords[2].words {
		if categorize.ContainsWord(text, w) {
			return store.TypeFX
		}
	}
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
				case store.TypePurchase:
					if amount > 0 {
						return store.TypeRefund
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

// isConversionFee recognizes the bank's fee for converting a card payment:
// BoG books it as a second row with the payment's description, so its
// amount differs from the payment amount the description states.
func isConversionFee(desc, currency string, amount int64) bool {
	if !conversionRateRe.MatchString(desc) {
		return false
	}
	m := statedAmountRe.FindStringSubmatch(desc)
	if m == nil || !strings.EqualFold(m[1], currency) {
		return false
	}
	stated, err := money.Parse(m[2])
	if err != nil {
		return false
	}
	if amount < 0 {
		amount = -amount
	}
	return stated != amount
}

// finishRow sets a row's type from what was read, then moves the merchant
// where the type says it belongs. Shared by the parser and Reread.
func finishRow(row *Row, typeCell string) {
	row.Type = detectType(typeCell, row.Description+" | "+row.Merchant, row.Amount, row.Merchant != "", row.MCC)
	if row.Type == store.TypePurchase && isConversionFee(row.Description, row.Currency, row.Amount) {
		row.Type, row.Merchant = store.TypeFee, "" // the bank's fee, not a second payment to the merchant
	}
	switch row.Type {
	case store.TypeTransferIn, store.TypeTransferOut, store.TypeSalary:
		// A transfer has a counterparty, not a merchant ("JSC BOG P2P TRANSFER" becomes the counterparty).
		row.Counterparty = firstNonEmpty(row.Counterparty, row.Merchant)
		row.Merchant = ""
	case store.TypeATM, store.TypeFX:
		row.Merchant = ""
	}
}

// Reread classifies a stored statement row again from its (masked)
// description, as the parser now would. It repairs rows an older parser read
// wrongly; statements without a type or merchant column (BoG) lose nothing.
func Reread(description, currency string, amount int64) Row {
	found := extractFromDescription(description, currency)
	row := Row{Description: description, Currency: currency, Amount: amount, Merchant: found.merchant,
		MCC: found.mcc, CardLast4: mask.CardLast4(description)}
	finishRow(&row, "")
	return row
}

// amountPat matches "34.50", "1,234.50" or "1 234,50".
const amountPat = `\d{1,3}(?:[, ]\d{3})+[.,]\d{2}|\d+[.,]\d{2}`

const ccyPat = `GEL|USD|EUR|GBP|TRY|RUB|AMD|AZN|CHF|AED|PLN|CZK|SEK|NOK|DKK|CAD|AUD|ILS|JPY|CNY`

var (
	// Labelled merchant: BoG "ობიექტი: Spar, Kutaisi, …;" or "Merchant: NIKORA 123, Tbilisi, GE;"
	merchantLabelRe = regexp.MustCompile(`(?i)(?:merchant(?: name)?|მერჩანტი|ობიექტი|სავაჭრო ობიექტი)\s*[:\-]\s*([^;|\n]+)`)
	// Prefixes that introduce a card payment (TBC "POS - ", "POS wallet - ").
	purchasePrefixRe = regexp.MustCompile(`(?i)^\s*(?:pos(?:\s+wallet|\s+purchase)?|purchase|payment|card payment|e-?commerce|გადახდა|შესყიდვა|ბარათით გადახდა|ონლაინ გადახდა)\s*[-:–]\s*`)
	amountCcyRe      = regexp.MustCompile(`(?i)\b(?:(` + ccyPat + `)\s?(` + amountPat + `)|(` + amountPat + `)\s?(` + ccyPat + `))\b`)
	dateTimeRe       = regexp.MustCompile(`\b\d{1,4}[./-]\d{1,2}[./-]\d{2,4}(?:[ T]\d{1,2}:\d{2}(?::\d{2})?)?\b|\b\d{1,2}:\d{2}(?::\d{2})?\b`)
	mccRe            = regexp.MustCompile(`(?i)\bMCC\s*[:\-]?\s*(\d{4})\b`)
	cardMaskRe       = regexp.MustCompile(`(?i)(?:card(?: no)?\s*[:\-]?\s*)?(?:[*xX•]{2,}|\.\.\.?)\s?\d{4}\b`)
	labelNoiseRe     = regexp.MustCompile(`(?i)\b(?:amount|date|card no|card|თანხა|თარიღი|ბარათი)\s*[:\-]\s*`)

	// BoG "თარიღი: 01/07/2026 14:10" — when the card was used (column A is the posting date).
	dateLabelRe = regexp.MustCompile(`(?i)(?:თარიღი|date)\s*:\s*(\d{1,2}[./]\d{1,2}[./]\d{4}(?: \d{1,2}:\d{2}(?::\d{2})?)?)`)
	// TBC "…, Sep 28 2026  3:15PM, …"; 12:00AM there means "no time".
	usDateRe = regexp.MustCompile(`\b(Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\s+(\d{1,2})\s+(\d{4})\s+(\d{1,2}):(\d{2})\s*(AM|PM)\b`)
	// People and their accounts inside BoG transfer descriptions.
	counterpartyLabelRe = regexp.MustCompile(`(?i)(?:გადმომრიცხავი|გამგზავნი|მიმღები|ბენეფიციარი|გადამხდელი|sender|receiver|recipient|beneficiary|payer)\s*:\s*([^;|\n]+)`)
	accountLabelRe      = regexp.MustCompile(`(?i)(?:ანგარიში|account)\s*:\s*([^;|\n]+)`)
	atmLabelRe          = regexp.MustCompile(`(?i)(?:ბანკომატი|ATM)\s*:\s*([^;|\n]+)`)
	quotedCompanyRe     = regexp.MustCompile(`(?:შპს|სს|ს\.ს\.|LLC|LTD|JSC)\s*["“„«]([^"”“»]{2,60})["”»]`)
	// BoG card payments in another currency: "…; ბანკის კონვერტაციის კურსი (USD-GEL): 2.67".
	conversionRateRe = regexp.MustCompile(`კონვერტაციის კურსი|(?i)conversion rate`)
	// The payment amount a BoG description starts with: "გადახდა - თანხა: GEL10.29;".
	statedAmountRe = regexp.MustCompile(`(?i)(?:თანხა|amount)\s*:?\s*(` + ccyPat + `)\s?(` + amountPat + `)`)
)

// extracted holds what description parsing found.
type extracted struct {
	merchant            string
	origAmount          int64
	origCurrency        string
	mcc                 string
	when                time.Time // card-terminal date/time, if stated
	counterparty        string
	counterpartyAccount string
}

// extractFromDescription pulls merchant, original amount, MCC, timestamp and
// counterparty out of description text. It understands BoG's labelled
// "key: value; key: value" form and TBC's "POS - MERCHANT, 12.00 GEL, Sep 1 2026 …" form.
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
	if m := dateLabelRe.FindStringSubmatch(desc); m != nil {
		if t, err := parseDate(strings.ReplaceAll(m[1], ".", "/")); err == nil {
			ex.when = t
		}
	} else if m := usDateRe.FindStringSubmatch(desc); m != nil && !(m[4] == "12" && m[5] == "00" && m[6] == "AM") {
		if t, err := time.ParseInLocation("Jan 2 2006 3:04PM", m[1]+" "+m[2]+" "+m[3]+" "+m[4]+":"+m[5]+m[6], store.Tbilisi); err == nil {
			ex.when = t
		}
	}
	if m := counterpartyLabelRe.FindStringSubmatch(desc); m != nil {
		ex.counterparty = textutil.CollapseSpaces(m[1])
	}
	if m := accountLabelRe.FindStringSubmatch(desc); m != nil {
		if iban, _ := findIBAN(m[1]); iban != "" {
			ex.counterpartyAccount = iban
		}
	}

	switch {
	case merchantLabelRe.MatchString(desc):
		ex.merchant = firstSegment(merchantLabelRe.FindStringSubmatch(desc)[1])
	case atmLabelRe.MatchString(desc):
		// an ATM withdrawal: the location isn't a merchant
	case purchasePrefixRe.MatchString(desc):
		s := purchasePrefixRe.ReplaceAllString(desc, "")
		// BoG app payments: "…; გადახდა, 05/08/2026 , შპს "მაგთიკომი", ტელეფონის ნომერი …"
		if m := quotedCompanyRe.FindStringSubmatch(s); m != nil {
			ex.merchant = textutil.CollapseSpaces(m[1])
			break
		}
		if seg := transportSegment(s); seg != "" {
			ex.merchant = seg
			break
		}
		s = firstSegment(s)
		s = amountCcyRe.ReplaceAllString(s, " ")
		s = dateTimeRe.ReplaceAllString(s, " ")
		s = mccRe.ReplaceAllString(s, " ")
		s = cardMaskRe.ReplaceAllString(s, " ")
		s = labelNoiseRe.ReplaceAllString(s, " ")
		ex.merchant = textutil.CollapseSpaces(strings.Trim(s, " ,;:-–|"))
	}
	return ex
}

// transportSegment finds BoG's unlabelled "<operator> - <route/station>"
// segment, e.g. "რუსთავის ავტობუსი - მარშრუტის ნომერი 22" -> "რუსთავის ავტობუსი".
func transportSegment(s string) string {
	for _, seg := range strings.Split(s, ";") {
		seg = strings.TrimSpace(seg)
		if seg == "" || strings.Contains(seg, ":") {
			continue
		}
		if before, _, ok := strings.Cut(seg, " - "); ok && !amountCcyRe.MatchString(before) {
			return textutil.CollapseSpaces(before)
		}
	}
	return ""
}

// firstSegment keeps the merchant name from "NAME, City, address; …".
func firstSegment(s string) string {
	if i := strings.IndexAny(s, ";|"); i >= 0 {
		s = s[:i]
	}
	if i := strings.Index(s, ","); i > 0 {
		s = s[:i]
	}
	return textutil.CollapseSpaces(strings.Trim(s, " ,;:-–|"))
}
