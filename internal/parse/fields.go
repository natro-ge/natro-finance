package parse

import (
	"regexp"
	"strings"

	"tuxa.ge/finance/internal/textutil"
)

// field is a canonical statement column.
type field int

const (
	fNone field = iota
	fDate
	fPostedDate
	fDescription
	fAdditional
	fAmount
	fDebit
	fCredit
	fCurrency
	fBalance
	fCounterparty
	fCounterpartyAccount
	fRef
	fMerchant
	fType
	fAccount
	fOrigAmount
	fOrigCurrency
	fCard
	fMCC
)

var fieldNames = map[field]string{
	fDate: "date", fPostedDate: "posted date", fDescription: "description", fAdditional: "additional info",
	fAmount: "amount", fDebit: "debit (out)", fCredit: "credit (in)", fCurrency: "currency", fBalance: "balance",
	fCounterparty: "counterparty", fCounterpartyAccount: "counterparty account", fRef: "reference",
	fMerchant: "merchant", fType: "type", fAccount: "account", fOrigAmount: "original amount",
	fOrigCurrency: "original currency", fCard: "card", fMCC: "mcc",
}

func (f field) String() string { return fieldNames[f] }

// commonAliases are header texts (normalized with normHeader) seen in Georgian
// bank exports, in English and Georgian. Bank profiles can add their own.
//
// Bank-specific headers live in the profiles (tbc_xlsx.go, bog_xlsx.go); these
// cover other exports and older formats.
var commonAliases = map[field][]string{
	fDate: {"date", "transaction date", "operation date", "date of operation", "trn date", "თარიღი",
		"ოპერაციის თარიღი", "ტრანზაქციის თარიღი", "გატარების თარიღი"},
	fPostedDate: {"posting date", "booking date", "value date", "processing date", "posted", "ასახვის თარიღი",
		"დამუშავების თარიღი", "ვალუტირების თარიღი"},
	fDescription: {"description", "details", "transaction details", "purpose", "payment purpose", "narrative",
		"operation", "operation details", "დანიშნულება", "აღწერა", "ოპერაციის შინაარსი", "შინაარსი",
		"ოპერაცია", "ოპერაციის დასახელება", "გადარიცხვის დანიშნულება"},
	fAdditional: {"additional information", "additional info", "additional details", "comment", "note",
		"დამატებითი ინფორმაცია", "დამატებითი აღწერა", "კომენტარი"},
	fAmount: {"amount", "transaction amount in account currency", "amount in account currency", "sum", "თანხა",
		"ოპერაციის თანხა ანგარიშის ვალუტაში", "თანხა ანგარიშის ვალუტაში"},
	fDebit: {"debit", "paid out", "money out", "withdrawal", "withdrawals", "outflow", "expense", "expenses",
		"დებეტი", "გასავალი", "გასული თანხა", "ხარჯი", "გასული"},
	fCredit: {"credit", "paid in", "money in", "deposit", "deposits", "inflow", "income", "კრედიტი",
		"შემოსავალი", "შემოსული თანხა", "შემოსული"},
	fCurrency: {"currency", "ccy", "account currency", "ვალუტა", "ანგარიშის ვალუტა"},
	fBalance: {"balance", "running balance", "balance after", "balance after transaction", "available balance",
		"ნაშთი", "ბალანსი", "ნაშთი ოპერაციის შემდეგ", "მიმდინარე ნაშთი"},
	fCounterparty: {"beneficiary", "beneficiary name", "receiver", "receiver name", "recipient", "sender",
		"sender name", "payer", "partner", "partner name", "partner's name", "counterparty", "counterparty name",
		"name", "მიმღები", "მიმღების დასახელება", "მიმღების სახელი", "გამგზავნი", "გამგზავნის დასახელება",
		"პარტნიორი", "პარტნიორის დასახელება", "კონტრაგენტი", "დასახელება"},
	fCounterpartyAccount: {"beneficiary account", "receiver account", "sender account", "partner account",
		"partner's account", "counterparty account", "partner iban", "beneficiary iban", "მიმღების ანგარიში",
		"გამგზავნის ანგარიში", "პარტნიორის ანგარიში", "კონტრაგენტის ანგარიში"},
	fRef: {"transaction id", "transaction number", "reference", "reference number", "ref", "ref no",
		"document number", "document no", "doc no", "operation id", "id", "ტრანზაქციის id", "ტრანზაქციის ნომერი",
		"საბუთის ნომერი", "დოკუმენტის ნომერი", "ოპერაციის ნომერი"},
	fMerchant: {"merchant", "merchant name", "merchant name and location", "მერჩანტი", "ობიექტი",
		"სავაჭრო ობიექტი", "მომსახურების ობიექტი"},
	fType:    {"type", "transaction type", "operation type", "ტიპი", "ოპერაციის ტიპი", "ტრანზაქციის ტიპი"},
	fAccount: {"account", "account number", "iban", "account iban", "ანგარიში", "ანგარიშის ნომერი"},
	fOrigAmount: {"original amount", "amount in original currency", "transaction amount", "operation amount",
		"ორიგინალი თანხა", "ოპერაციის თანხა", "თანხა ოპერაციის ვალუტაში"},
	fOrigCurrency: {"original currency", "transaction currency", "operation currency", "ოპერაციის ვალუტა",
		"ორიგინალი ვალუტა"},
	fCard: {"card", "card number", "card no", "ბარათი", "ბარათის ნომერი"},
	fMCC:  {"mcc", "mcc code"},
}

var parenRe = regexp.MustCompile(`\(([^)]*)\)`)

// normHeader lower-cases Latin, drops punctuation and returns any currency
// code found in parentheses, e.g. "Amount (GEL):" -> ("amount", "GEL").
func normHeader(s string) (string, string) {
	ccy := ""
	if m := parenRe.FindStringSubmatch(s); m != nil {
		if c := strings.ToUpper(strings.TrimSpace(m[1])); isCurrency(c) {
			ccy = c
		}
		s = parenRe.ReplaceAllString(s, " ")
	}
	s = strings.ToLower(textutil.Fold(s)) // Fold keeps Georgian; ToLower is a no-op on Mkhedruli
	s = strings.Map(func(r rune) rune {
		switch r {
		case ':', '*', '.', ',', '/', '\\', '-', '_', '"', '\n', '\r', '\t':
			return ' '
		}
		return r
	}, s)
	return textutil.CollapseSpaces(s), ccy
}

type aliasTable map[field][]string

func mergeAliases(extra aliasTable) aliasTable {
	out := aliasTable{}
	for f, a := range commonAliases {
		out[f] = append(out[f], a...)
	}
	for f, a := range extra {
		out[f] = append(a, out[f]...) // bank-specific first
	}
	return out
}

// matchHeader maps one header cell to a field. Exact alias matches win; otherwise
// the longest alias contained in the header as whole words.
func (t aliasTable) matchHeader(h string) field {
	if h == "" {
		return fNone
	}
	best, bestLen := fNone, 0
	for f := fDate; f <= fMCC; f++ {
		for _, a := range t[f] {
			if h == a {
				return f
			}
			if len(a) > bestLen && containsWords(h, a) {
				best, bestLen = f, len(a)
			}
		}
	}
	return best
}

// matcher maps header cells to fields: a bank's exact overrides first (which
// may map a header to fNone to ignore it), then the alias table.
type matcher struct {
	exact   map[string]field
	aliases aliasTable
}

func (m matcher) match(h string) field {
	if f, ok := m.exact[h]; ok {
		return f
	}
	return m.aliases.matchHeader(h)
}

// matchExact only accepts headers equal to an alias (no partial matches), for
// telling a repeated header row from data.
func (m matcher) matchExact(h string) field {
	if f, ok := m.exact[h]; ok {
		return f
	}
	for f := fDate; f <= fMCC; f++ {
		for _, a := range m.aliases[f] {
			if h == a {
				return f
			}
		}
	}
	return fNone
}

var baseMatcher = matcher{aliases: mergeAliases(nil)}

func containsWords(h, a string) bool {
	return h == a || strings.HasPrefix(h, a+" ") || strings.HasSuffix(h, " "+a) || strings.Contains(h, " "+a+" ")
}

var currencies = map[string]bool{
	"GEL": true, "USD": true, "EUR": true, "GBP": true, "TRY": true, "RUB": true, "AMD": true, "AZN": true,
	"UAH": true, "CHF": true, "AED": true, "CNY": true, "JPY": true, "PLN": true, "CZK": true, "SEK": true,
	"NOK": true, "DKK": true, "CAD": true, "AUD": true, "ILS": true, "KZT": true, "BYN": true, "HUF": true,
}

func isCurrency(s string) bool { return currencies[s] }
