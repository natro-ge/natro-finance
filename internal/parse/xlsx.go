package parse

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// profile holds what differs between banks.
type profile struct {
	bank    string
	source  string
	aliases aliasTable       // extra aliases, tried before the common ones
	exact   map[string]field // normalized header -> field; overrides aliases (fNone ignores a column)
	match   matcher
}

var profiles = map[string]profile{}

func register(p profile) {
	p.match = matcher{exact: p.exact, aliases: mergeAliases(p.aliases)}
	profiles[p.bank] = p
}

// Sheet is the raw cell grid of one worksheet.
type Sheet struct {
	Name string
	Rows [][]string
}

// ReadXLSX loads every sheet of an .xlsx file as raw cell values (numbers
// unformatted, dates as Excel serials).
func ReadXLSX(r io.Reader) ([]Sheet, error) {
	f, err := excelize.OpenReader(r)
	if err != nil {
		return nil, fmt.Errorf("open xlsx: %w", err)
	}
	defer f.Close()
	var out []Sheet
	for _, name := range f.GetSheetList() {
		rows, err := f.GetRows(name, excelize.Options{RawCellValue: true})
		if err != nil {
			return nil, fmt.Errorf("sheet %s: %w", name, err)
		}
		out = append(out, Sheet{Name: name, Rows: rows})
	}
	return out, nil
}

// ParseXLSX parses a TBC or BoG statement export. bankHint may be "", "auto",
// "TBC" or "BOG".
func ParseXLSX(r io.Reader, filename, bankHint string) (*Statement, error) {
	sheets, err := ReadXLSX(r)
	if err != nil {
		return nil, err
	}
	return ParseSheets(sheets, filename, bankHint)
}

// ParseSheets is ParseXLSX for already-loaded cells.
func ParseSheets(sheets []Sheet, filename, bankHint string) (*Statement, error) {
	st := &Statement{Filename: filename}

	bank := strings.ToUpper(strings.TrimSpace(bankHint))
	if bank == "AUTO" {
		bank = ""
	}
	detected := detectBank(sheets)
	switch {
	case bank == "" && detected == "":
		return nil, ErrUnknownBank
	case bank == "":
		bank = detected
	case detected != "" && detected != bank:
		st.Warnings = append(st.Warnings, fmt.Sprintf("file looks like a %s statement, but it was imported as %s", detected, bank))
	}
	p, ok := profiles[bank]
	if !ok {
		return nil, fmt.Errorf("unknown bank %q", bank)
	}
	st.Bank, st.Source = p.bank, p.source
	st.OwnerNames = OwnerNames(sheets)

	// Summary sheets (no transaction table) describe the whole workbook:
	// BoG's "დეტალები" has the account number and per-currency balances.
	book := sheetMeta{closingByCcy: map[string]int64{}}
	for _, sh := range sheets {
		if hdr, _, _ := findHeader(sh.Rows, p.match); hdr < 0 {
			book.merge(scanMeta(sh.Rows))
		}
	}

	defaultedCurrency := false
	rowClosings := map[string]bool{}
	for _, sh := range sheets {
		hdr, cols, colCcy := findHeader(sh.Rows, p.match)
		if hdr < 0 {
			continue
		}
		info := SheetInfo{Name: mask.Text(sh.Name), HeaderRow: hdr + 1, Columns: map[string]string{}}
		for i, f := range cols {
			if i < len(sh.Rows[hdr]) {
				h := strings.TrimSpace(sh.Rows[hdr][i])
				switch {
				case f != fNone:
					info.Columns[h] = f.String()
				case colCcy[i] != "":
					info.Columns[h] = "amount in " + colCcy[i]
				}
			}
		}
		meta := scanMeta(sh.Rows[:hdr])
		nameIBAN, nameCcy := findIBAN(sh.Name) // TBC names data sheets "GE97TB…0121-GEL"
		iban := firstNonEmpty(meta.iban, nameIBAN, book.iban)
		sheetCcy := firstNonEmpty(meta.currency, ccyOrEmpty(nameCcy), book.currency)
		info.IBAN, info.Currency = iban, sheetCcy

		col := map[field]int{}
		var ccyCols []int
		for i, f := range cols {
			if _, dup := col[f]; f != fNone && !dup {
				col[f] = i
			}
			if f == fNone && colCcy[i] != "" {
				ccyCols = append(ccyCols, i)
			}
		}
		has := func(f field) bool { _, ok := col[f]; return ok }
		if !has(fAmount) && !has(fDebit) && !has(fCredit) && len(ccyCols) == 0 && has(fOrigAmount) {
			col[fAmount] = col[fOrigAmount] // only "transaction amount" present
			delete(col, fOrigAmount)
		}
		headers := sh.Rows[hdr]
		colCurrency := func(f field) string {
			if c, ok := col[f]; ok {
				return colCcy[c]
			}
			return ""
		}

		var sheetRows []Row
		for i := hdr + 1; i < len(sh.Rows); i++ {
			cells := sh.Rows[i]
			get := func(f field) string {
				c, ok := col[f]
				if !ok || c >= len(cells) {
					return ""
				}
				return strings.TrimSpace(cells[c])
			}
			if isBlank(cells) || isHeaderRow(cells, p.match) {
				continue // TBC repeats the header in English under the Georgian one
			}
			if isFooter(cells) {
				if b, ok := footerBalance(cells); ok {
					meta.closing, meta.hasClosing = b, true
				}
				continue
			}
			date, err := parseDate(get(fDate))
			if err != nil && isBalanceLabel(get(fDate)) {
				// BoG: after each day's rows, "ნაშთი" and the balance in every
				// currency column at the end of that (posting) day.
				if n := len(sheetRows); n > 0 && len(ccyCols) > 0 {
					day := firstDate(sheetRows[n-1].PostedDate, sheetRows[n-1].Date)
					for _, c := range ccyCols {
						if c >= len(cells) || strings.TrimSpace(cells[c]) == "" {
							continue
						}
						if v, err := money.Parse(cells[c]); err == nil {
							st.Balances = append(st.Balances, Balance{AccountIBAN: iban, Currency: colCcy[c], At: day, Minor: v})
						}
					}
				}
				continue
			}
			if err != nil {
				if nonEmpty(cells) >= 3 {
					st.Errors = append(st.Errors, RowError{sh.Name, i + 1, "date: " + err.Error(), maskedCells(headers, cells)})
				}
				continue
			}
			row := Row{Sheet: info.Name, Line: i + 1, Date: date, Raw: maskedCells(headers, cells)}
			if pd := get(fPostedDate); pd != "" {
				if t, err := parseDate(pd); err == nil {
					row.PostedDate = t
				}
			}

			// Amount: one signed column, debit/credit columns, or one column per currency (BoG).
			var amount int64
			if has(fAmount) || has(fDebit) || has(fCredit) {
				amount, err = rowAmount(get(fAmount), get(fDebit), get(fCredit))
			} else {
				amount, row.Currency, err = currencyColumnAmount(cells, ccyCols, colCcy)
			}
			if err != nil {
				st.Errors = append(st.Errors, RowError{sh.Name, i + 1, err.Error(), row.Raw})
				continue
			}
			if isDebitMarker(get(fType)) && amount > 0 {
				amount = -amount
			}
			if amount == 0 {
				continue
			}
			row.Amount = amount

			row.AccountIBAN = iban
			if acc := get(fAccount); acc != "" {
				accIBAN, accCcy := findIBAN(acc)
				if accIBAN == "" {
					accIBAN = mask.IBAN(acc)
				}
				row.AccountIBAN = accIBAN
				if row.Currency == "" && isCurrency(accCcy) {
					row.Currency = accCcy
				}
			}
			if c := strings.ToUpper(get(fCurrency)); isCurrency(c) {
				row.Currency = c
			}
			if row.Currency == "" {
				row.Currency = firstNonEmpty(colCurrency(fAmount), colCurrency(fDebit), colCurrency(fCredit), sheetCcy)
			}
			if row.Currency == "" {
				row.Currency = "GEL"
				defaultedCurrency = true
			}

			desc := textutil.CollapseSpaces(get(fDescription))
			if add := textutil.CollapseSpaces(get(fAdditional)); add != "" && add != desc {
				if desc != "" {
					desc += " | "
				}
				desc += add
			}
			row.Description = mask.Text(desc)

			found := extractFromDescription(row.Description, row.Currency)
			row.Merchant = firstNonEmpty(mask.Text(get(fMerchant)), found.merchant)
			row.MCC = firstNonEmpty(get(fMCC), found.mcc)
			row.Counterparty = textutil.CollapseSpaces(mask.Text(get(fCounterparty)))
			if ca := get(fCounterpartyAccount); ca != "" {
				row.CounterpartyAccount = mask.IBAN(ca)
			}
			if row.MCC != "" {
				// A card operation: the counterparty columns hold the bank's card
				// settlement account, not the other party.
				row.Counterparty, row.CounterpartyAccount = "", ""
			}
			row.Counterparty = firstNonEmpty(row.Counterparty, found.counterparty)
			row.CounterpartyAccount = firstNonEmpty(row.CounterpartyAccount, found.counterpartyAccount)
			row.Ref = get(fRef)
			row.CardLast4 = firstNonEmpty(mask.CardLast4(get(fCard)), mask.CardLast4(desc))

			// The card-terminal time in the description beats the posting date.
			if !found.when.IsZero() {
				if row.PostedDate.IsZero() && !sameDay(found.when, row.Date) {
					row.PostedDate = row.Date
				}
				row.Date = found.when
			}

			if oa := get(fOrigAmount); oa != "" {
				if v, err := money.Parse(oa); err == nil {
					oc := strings.ToUpper(get(fOrigCurrency))
					if isCurrency(oc) && oc != row.Currency {
						row.OriginalAmount, row.OriginalCurrency = abs(v), oc
					}
				}
			}
			if row.OriginalCurrency == "" && found.origCurrency != "" {
				row.OriginalAmount, row.OriginalCurrency = found.origAmount, found.origCurrency
			}

			if b := get(fBalance); b != "" {
				if v, err := money.Parse(b); err == nil {
					row.Balance = &v
				}
			}
			finishRow(&row, get(fType))
			sheetRows = append(sheetRows, row)
		}
		info.Rows = len(sheetRows)
		st.Sheets = append(st.Sheets, info)
		st.Rows = append(st.Rows, sheetRows...)
		for _, b := range closingBalances(sheetRows, meta) {
			rowClosings[b.AccountIBAN+"|"+b.Currency] = true
			st.Closing = append(st.Closing, b)
		}
	}
	if len(st.Sheets) == 0 {
		return nil, ErrNoHeader
	}
	if defaultedCurrency {
		st.Warnings = append(st.Warnings, "no currency column or header found for some rows; assumed GEL")
	}
	for _, r := range st.Rows {
		if r.AccountIBAN == "" {
			st.Warnings = append(st.Warnings, "account number not found in the file; rows are booked to an unnamed account")
			break
		}
	}
	for i, r := range st.Rows {
		if i == 0 || r.Date.Before(st.PeriodFrom) {
			st.PeriodFrom = r.Date
		}
		if i == 0 || r.Date.After(st.PeriodTo) {
			st.PeriodTo = r.Date
		}
	}
	// Per-currency closing balances from a summary sheet (BoG), unless the rows had a balance column.
	if book.iban != "" {
		at := book.periodTo
		if at.IsZero() {
			at = st.PeriodTo
		}
		for _, ccy := range sortedKeys(book.closingByCcy) {
			if !rowClosings[book.iban+"|"+ccy] {
				st.Closing = append(st.Closing, Balance{AccountIBAN: book.iban, Currency: ccy, At: at, Minor: book.closingByCcy[ccy]})
			}
		}
	}
	return st, nil
}

// currencyColumnAmount reads BoG-style rows, which have one amount column per
// currency and a value in exactly one of them.
func currencyColumnAmount(cells []string, ccyCols []int, colCcy map[int]string) (int64, string, error) {
	for _, c := range ccyCols {
		if c < len(cells) && strings.TrimSpace(cells[c]) != "" {
			v, err := money.Parse(cells[c])
			if err != nil {
				return 0, "", fmt.Errorf("amount: %w", err)
			}
			return v, colCcy[c], nil
		}
	}
	return 0, "", fmt.Errorf("no amount")
}

func ccyOrEmpty(c string) string {
	if isCurrency(c) {
		return c
	}
	return ""
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

// Layout reports which row is the header and what each column was recognized
// as, using the aliases shared by all banks (for the inspect/mask tools).
func Layout(rows [][]string) (int, map[int]string) {
	hdr, cols, colCcy := findHeader(rows, baseMatcher)
	if hdr < 0 {
		return -1, nil
	}
	out := map[int]string{}
	for i, f := range cols {
		switch {
		case f != fNone:
			out[i] = f.String()
		case colCcy[i] != "":
			out[i] = "amount in " + colCcy[i]
		}
	}
	return hdr, out
}

// findHeader returns the index of the header row, the field of each column,
// and per column any currency it names: a bare code ("GEL", BoG's per-currency
// amount columns) or one in parentheses ("Amount (GEL)").
func findHeader(rows [][]string, m matcher) (int, []field, map[int]string) {
	limit := min(len(rows), 60)
	for i := 0; i < limit; i++ {
		cols := make([]field, len(rows[i]))
		ccy := map[int]string{}
		seen := map[field]bool{}
		ccyCols := 0
		for c, cell := range rows[i] {
			h, hc := normHeader(cell)
			f := m.match(h)
			cols[c] = f
			if f != fNone {
				seen[f] = true
			}
			if code := strings.ToUpper(strings.TrimSpace(cell)); f == fNone && isCurrency(code) {
				ccy[c] = code
				ccyCols++
			} else if hc != "" {
				ccy[c] = hc
			}
		}
		if !seen[fDate] && seen[fPostedDate] {
			// Only a posting date: that's the date we have.
			for c, f := range cols {
				if f == fPostedDate {
					cols[c] = fDate
				}
			}
			seen[fDate], seen[fPostedDate] = true, false
		}
		hasAmount := seen[fAmount] || seen[fDebit] || seen[fCredit] || seen[fOrigAmount] || ccyCols > 0
		if seen[fDate] && hasAmount && len(seen)+min(ccyCols, 1) >= 3 {
			return i, cols, ccy
		}
	}
	return -1, nil, nil
}

// isHeaderRow spots a second header line (TBC: English under Georgian).
func isHeaderRow(cells []string, m matcher) bool {
	n := 0
	for _, c := range cells {
		if h, _ := normHeader(c); h != "" && m.matchExact(h) != fNone {
			n++
		}
	}
	return n >= 3
}

type sheetMeta struct {
	iban, currency string
	closing        int64
	hasClosing     bool
	closingByCcy   map[string]int64
	periodTo       time.Time
	ibans          map[string]bool
}

func (m *sheetMeta) merge(o sheetMeta) {
	if m.ibans == nil {
		m.ibans = map[string]bool{}
	}
	for k := range o.ibans {
		m.ibans[k] = true
	}
	// Only trust a workbook-level account number when there is exactly one.
	m.iban = ""
	if len(m.ibans) == 1 {
		for k := range m.ibans {
			m.iban = k
		}
	}
	if m.currency == "" {
		m.currency = o.currency
	}
	for c, v := range o.closingByCcy {
		m.closingByCcy[c] = v
	}
	if !o.periodTo.IsZero() {
		m.periodTo = o.periodTo
	}
}

var (
	// Also accepts masked forms (GE••TB••••0008) from the mask tool or the bank.
	ibanInTextRe  = regexp.MustCompile(`(?i)\bGE[0-9*•]{2}([A-Z]{2})[0-9*xX•]{4,16}\d{4}([A-Z]{3})?\b`)
	ccyLabelRe    = regexp.MustCompile(`(?i)(?:currency|ვალუტა)\s*[:\-]?\s*([A-Z]{3})\b`)
	amountCcyCell = regexp.MustCompile(`^(-?[\d\s.,]+?)\s*([A-Z]{3})?$`)
)

var (
	closingLabels  = map[string]bool{"closing balance": true, "საბოლოო ნაშთი": true, "ნაშთი პერიოდის ბოლოს": true}
	openingLabels  = map[string]bool{"starting balance": true, "opening balance": true, "საწყისი ნაშთი": true}
	periodToLabels = map[string]bool{"filter date to": true, "date to": true, "period to": true, "საბოლოო თარიღი": true, "ბოლო თარიღი": true}
)

// scanMeta reads label/value rows (above a header, or a whole summary sheet):
// the account IBAN, currency, period end and closing balances, including
// BoG's one-line-per-currency form ("საბოლოო ნაშთი: 0GEL", then "93.72GBP").
func scanMeta(rows [][]string) sheetMeta {
	m := sheetMeta{closingByCcy: map[string]int64{}, ibans: map[string]bool{}}
	inClosing := false
	for _, row := range rows {
		labelled := false
		for c, cell := range row {
			cell = strings.TrimSpace(cell)
			if cell == "" {
				continue
			}
			if iban, ccy := findIBAN(cell); iban != "" {
				m.ibans[iban] = true
				if m.iban == "" {
					m.iban = iban
					if m.currency == "" && isCurrency(ccy) {
						m.currency = ccy
					}
				}
			}
			h, _ := normHeader(cell)
			switch {
			case closingLabels[h]:
				labelled, inClosing = true, true
			case openingLabels[h]:
				labelled, inClosing = true, false
			case periodToLabels[h]:
				if t, err := parseDate(labelValue(row, periodToLabels)); err == nil {
					m.periodTo = t
				}
			}
			if m.currency == "" {
				if mm := ccyLabelRe.FindStringSubmatch(cell); mm != nil && isCurrency(strings.ToUpper(mm[1])) {
					m.currency = strings.ToUpper(mm[1])
				} else if (h == "currency" || h == "ვალუტა") && c+1 < len(row) {
					if v := strings.ToUpper(strings.TrimSpace(nextNonEmpty(row, c))); isCurrency(v) {
						m.currency = v
					}
				}
			}
		}
		// A closing-balance value is on the label row or on unlabelled rows right below it.
		if inClosing {
			first := ""
			if len(row) > 0 {
				first = strings.TrimSpace(row[0])
			}
			if !labelled && first != "" {
				inClosing = false
			} else if v := lastNonEmpty(row); v != "" {
				if mm := amountCcyCell.FindStringSubmatch(v); mm != nil {
					if amt, err := money.Parse(mm[1]); err == nil {
						ccy := firstNonEmpty(mm[2], m.currency)
						if ccy != "" {
							m.closingByCcy[ccy] = amt
						}
						m.closing, m.hasClosing = amt, true
					}
				}
			}
		}
		if b, ok := footerBalance(row); ok {
			m.closing, m.hasClosing = b, true
		}
	}
	if len(m.ibans) > 1 {
		m.iban = "" // ambiguous
	}
	return m
}

func lastNonEmpty(cells []string) string {
	for i := len(cells) - 1; i >= 0; i-- {
		if v := strings.TrimSpace(cells[i]); v != "" {
			return v
		}
	}
	return ""
}

var bankMarkers = []struct{ bank, marker string }{
	{"TBC", "TBCBGE22"}, {"TBC", "TBC BANK"}, {"TBC", "TBC"}, {"TBC", "თიბისი"},
	{"BOG", "BAGAGE22"}, {"BOG", "BANK OF GEORGIA"}, {"BOG", "საქართველოს ბანკი"}, {"BOG", "BOG"},
}

// detectBank guesses the bank from IBAN bank codes (TB / BG) in sheet names
// and in the area above each sheet's header, and from bank names there.
func detectBank(sheets []Sheet) string {
	votes := map[string]int{}
	vote := func(text string, weight int) {
		for _, m := range ibanInTextRe.FindAllStringSubmatch(textutil.Fold(text), -1) {
			switch strings.ToUpper(m[1]) {
			case "TB":
				votes["TBC"] += weight
			case "BG":
				votes["BOG"] += weight
			}
		}
	}
	for _, sh := range sheets {
		vote(sh.Name, 3)
		// Only look above the header: data rows mention other banks too.
		limit := min(len(sh.Rows), 25)
		if hdr, _, _ := findHeader(sh.Rows, baseMatcher); hdr >= 0 {
			limit = hdr
		}
		for _, row := range sh.Rows[:limit] {
			for _, cell := range row {
				vote(cell, 3)
				up := textutil.Fold(cell)
				for _, bm := range bankMarkers {
					if categorize.ContainsWord(up, bm.marker) {
						votes[bm.bank]++
						break
					}
				}
			}
		}
	}
	switch {
	case votes["TBC"] > votes["BOG"]:
		return "TBC"
	case votes["BOG"] > votes["TBC"]:
		return "BOG"
	}
	return ""
}

// findIBAN finds a Georgian IBAN in text (also "GE29 TB78 ..." grouped and
// "...0008GEL" suffixed forms) and returns it masked, plus any currency suffix.
func findIBAN(text string) (string, string) {
	for _, t := range []string{text, strings.ReplaceAll(text, " ", "")} {
		m := ibanInTextRe.FindStringSubmatchIndex(t)
		if m == nil {
			continue
		}
		ccy := ""
		if m[4] >= 0 {
			ccy = strings.ToUpper(t[m[4]:m[5]])
		} else if rest := strings.TrimLeft(t[m[1]:], " -_"); len(rest) >= 3 { // "…0008 GEL", "…0008-GEL"
			c := strings.ToUpper(rest[:3])
			if isCurrency(c) && (len(rest) == 3 || !isLetter(rest[3])) {
				ccy = c
			}
		}
		return mask.IBAN(t[m[0]:m[1]]), ccy
	}
	return "", ""
}

func isLetter(b byte) bool { return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') }

func rowAmount(amount, debit, credit string) (int64, error) {
	if amount != "" {
		v, err := money.Parse(amount)
		if err != nil {
			return 0, fmt.Errorf("amount: %w", err)
		}
		return v, nil
	}
	var d, c int64
	var err error
	if debit != "" {
		if d, err = money.Parse(debit); err != nil {
			return 0, fmt.Errorf("debit: %w", err)
		}
	}
	if credit != "" {
		if c, err = money.Parse(credit); err != nil {
			return 0, fmt.Errorf("credit: %w", err)
		}
	}
	if debit == "" && credit == "" {
		return 0, fmt.Errorf("no amount")
	}
	return abs(c) - abs(d), nil
}

func isDebitMarker(s string) bool {
	switch textutil.Fold(strings.TrimSpace(s)) {
	case "D", "DR", "DEBIT", "დებეტი", "-", "OUT":
		return true
	}
	return false
}

var footerWords = []string{"TOTAL", "TOTALS", "TURNOVER", "OPENING BALANCE", "CLOSING BALANCE", "BALANCE AT",
	"სულ", "ჯამი", "ბრუნვა", "საწყისი ნაშთი", "საბოლოო ნაშთი", "ნაშთი პერიოდის ბოლოს"}

// isBalanceLabel recognizes a running-balance line's label in the date
// column (BoG: "ნაშთი").
func isBalanceLabel(s string) bool {
	switch textutil.Fold(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), ":"))) {
	case "ნაშთი", "BALANCE":
		return true
	}
	return false
}

// firstDate returns the first non-zero time.
func firstDate(ts ...time.Time) time.Time {
	for _, t := range ts {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// isFooter reports whether a row is a summary line rather than a transaction.
func isFooter(cells []string) bool {
	for _, c := range cells {
		up := textutil.Fold(strings.TrimSpace(c))
		if up == "" {
			continue
		}
		for _, w := range footerWords {
			if up == w || strings.HasPrefix(up, w+" ") || strings.HasPrefix(up, w+":") {
				return true
			}
		}
		return false // only the first non-empty cell decides
	}
	return false
}

// maskedCells maps a row's non-empty cells to their headers, masked.
func maskedCells(headers, cells []string) map[string]string {
	out := map[string]string{}
	for c, v := range cells {
		if v = strings.TrimSpace(v); v != "" {
			h := fmt.Sprintf("col%d", c+1)
			if c < len(headers) && strings.TrimSpace(headers[c]) != "" {
				h = strings.TrimSpace(headers[c])
			}
			out[h] = mask.Cell(v)
		}
	}
	return out
}

// SummarizeErrors groups unreadable rows by reason, most frequent first:
// "546× amount: … (e.g. ტრანზაქციები row 12)".
func SummarizeErrors(errs []RowError, max int) []string {
	type group struct {
		n     int
		first RowError
	}
	byReason := map[string]*group{}
	var order []string
	for _, e := range errs {
		key := digitsRe.ReplaceAllString(e.Err, "#")
		g := byReason[key]
		if g == nil {
			g = &group{first: e}
			byReason[key] = g
			order = append(order, key)
		}
		g.n++
	}
	sort.SliceStable(order, func(i, j int) bool { return byReason[order[i]].n > byReason[order[j]].n })
	var out []string
	for i, k := range order {
		if i == max {
			break
		}
		g := byReason[k]
		out = append(out, fmt.Sprintf("%d× %s (e.g. %s row %d)", g.n, g.first.Err, g.first.Sheet, g.first.Line))
	}
	return out
}

var digitsRe = regexp.MustCompile(`\d+`)

var closingWords = []string{"CLOSING BALANCE", "BALANCE AT THE END", "საბოლოო ნაშთი", "ნაშთი პერიოდის ბოლოს"}

func footerBalance(cells []string) (int64, bool) {
	for i, c := range cells {
		up := textutil.Fold(strings.TrimSpace(c))
		for _, w := range closingWords {
			if strings.HasPrefix(up, w) {
				if v, err := money.Parse(nextNonEmpty(cells, i)); err == nil {
					return v, true
				}
			}
		}
	}
	return 0, false
}

func closingBalances(rows []Row, meta sheetMeta) []Balance {
	type key struct{ iban, ccy string }
	last := map[key]Row{}
	var order []key
	chronological := len(rows) < 2 || !rows[0].Date.After(rows[len(rows)-1].Date)
	for i := range rows {
		r := rows[i]
		if !chronological {
			r = rows[len(rows)-1-i]
		}
		if r.Balance == nil {
			continue
		}
		k := key{r.AccountIBAN, r.Currency}
		if _, ok := last[k]; !ok {
			order = append(order, k)
		}
		last[k] = r
	}
	var out []Balance
	for _, k := range order {
		r := last[k]
		out = append(out, Balance{AccountIBAN: k.iban, Currency: k.ccy, At: r.Date, Minor: *r.Balance})
	}
	if len(out) == 0 && meta.hasClosing && len(rows) > 0 && len(meta.closingByCcy) <= 1 {
		end := rows[0].Date
		for _, r := range rows {
			if r.Date.After(end) {
				end = r.Date
			}
		}
		out = append(out, Balance{AccountIBAN: rows[0].AccountIBAN, Currency: rows[0].Currency, At: end, Minor: meta.closing})
	}
	return out
}

var dateLayouts = []string{
	"02.01.2006 15:04:05", "02.01.2006 15:04", "02.01.2006", "2.1.2006 15:04:05", "2.1.2006 15:04", "2.1.2006",
	"2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04", "2006-01-02",
	"02/01/2006 15:04:05", "02/01/2006 15:04", "02/01/2006", "2006/01/02 15:04:05", "2006/01/02",
	"02-01-2006 15:04:05", "02-01-2006", "02.01.06", "02/01/06",
}

// parseDate accepts Excel serial numbers and the usual dd.mm.yyyy-style text.
func parseDate(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, fmt.Errorf("empty")
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f < 20000 || f > 80000 { // 1954..2119
			return time.Time{}, fmt.Errorf("number %q is not a date", s)
		}
		t, err := excelize.ExcelDateToTime(f, false)
		if err != nil {
			return time.Time{}, err
		}
		t = t.Round(time.Second)
		return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, store.Tbilisi), nil
	}
	for _, l := range dateLayouts {
		if t, err := time.ParseInLocation(l, s, store.Tbilisi); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("unrecognized date %q", s)
}

func isBlank(cells []string) bool { return nonEmpty(cells) == 0 }

func nonEmpty(cells []string) int {
	n := 0
	for _, c := range cells {
		if strings.TrimSpace(c) != "" {
			n++
		}
	}
	return n
}

func nextNonEmpty(cells []string, i int) string {
	for j := i + 1; j < len(cells); j++ {
		if v := strings.TrimSpace(cells[j]); v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func sortedKeys(m map[string]int64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
