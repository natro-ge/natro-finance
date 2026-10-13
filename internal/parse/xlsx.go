package parse

import (
	"fmt"
	"io"
	"regexp"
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
	aliases aliasTable
	// extract optionally overrides generic description parsing.
	extract func(desc, accountCurrency string) extracted
}

var profiles = map[string]profile{}

func register(p profile) {
	p.aliases = mergeAliases(p.aliases)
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

	defaultedCurrency := false
	for _, sh := range sheets {
		hdr, cols, colCcy := findHeader(sh.Rows, p.aliases)
		if hdr < 0 {
			continue
		}
		info := SheetInfo{Name: sh.Name, HeaderRow: hdr + 1, Columns: map[string]string{}}
		for i, f := range cols {
			if f != fNone && i < len(sh.Rows[hdr]) {
				info.Columns[strings.TrimSpace(sh.Rows[hdr][i])] = f.String()
			}
		}
		meta := scanMeta(sh.Rows[:hdr])
		info.IBAN, info.Currency = meta.iban, meta.currency

		col := map[field]int{}
		for i, f := range cols {
			if _, dup := col[f]; f != fNone && !dup {
				col[f] = i
			}
		}
		has := func(f field) bool { _, ok := col[f]; return ok }
		if !has(fAmount) && !has(fDebit) && !has(fCredit) && has(fOrigAmount) {
			col[fAmount] = col[fOrigAmount] // only "transaction amount" present
			delete(col, fOrigAmount)
		}
		headers := sh.Rows[hdr]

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
			if isBlank(cells) {
				continue
			}
			if isFooter(cells) {
				if b, ok := footerBalance(cells); ok {
					meta.closing, meta.hasClosing = b, true
				}
				continue
			}
			date, err := parseDate(get(fDate))
			if err != nil {
				if nonEmpty(cells) >= 3 {
					st.Errors = append(st.Errors, RowError{sh.Name, i + 1, "date: " + err.Error()})
				}
				continue
			}
			row := Row{Sheet: sh.Name, Line: i + 1, Date: date, Raw: map[string]string{}}
			for c, v := range cells {
				if v = strings.TrimSpace(v); v != "" {
					h := fmt.Sprintf("col%d", c+1)
					if c < len(headers) && strings.TrimSpace(headers[c]) != "" {
						h = strings.TrimSpace(headers[c])
					}
					row.Raw[h] = mask.Cell(v)
				}
			}
			if pd := get(fPostedDate); pd != "" {
				if t, err := parseDate(pd); err == nil {
					row.PostedDate = t
				}
			}

			amount, err := rowAmount(get(fAmount), get(fDebit), get(fCredit))
			if err != nil {
				st.Errors = append(st.Errors, RowError{sh.Name, i + 1, err.Error()})
				continue
			}
			if isDebitMarker(get(fType)) && amount > 0 {
				amount = -amount
			}
			if amount == 0 {
				continue
			}
			row.Amount = amount

			row.AccountIBAN = meta.iban
			if acc := get(fAccount); acc != "" {
				iban, ccy := findIBAN(acc)
				if iban == "" {
					iban = mask.IBAN(acc)
				}
				row.AccountIBAN = iban
				if isCurrency(ccy) {
					row.Currency = ccy
				}
			}
			if c := strings.ToUpper(get(fCurrency)); isCurrency(c) {
				row.Currency = c
			}
			if row.Currency == "" {
				row.Currency = firstNonEmpty(colCcy[fAmount], colCcy[fDebit], colCcy[fCredit], meta.currency)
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

			ex := extractFromDescription
			if p.extract != nil {
				ex = p.extract
			}
			found := ex(row.Description, row.Currency)
			row.Merchant = firstNonEmpty(mask.Text(get(fMerchant)), found.merchant)
			row.MCC = firstNonEmpty(get(fMCC), found.mcc)
			row.Counterparty = textutil.CollapseSpaces(mask.Text(get(fCounterparty)))
			if ca := get(fCounterpartyAccount); ca != "" {
				row.CounterpartyAccount = mask.IBAN(ca)
			}
			row.Ref = get(fRef)
			row.CardLast4 = firstNonEmpty(mask.CardLast4(get(fCard)), mask.CardLast4(desc))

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
			row.Type = detectType(get(fType), row.Description+" | "+row.Merchant, row.Amount, row.Merchant != "")
			if row.Type == store.TypeTransferIn || row.Type == store.TypeTransferOut || row.Type == store.TypeSalary {
				row.Merchant = "" // a transfer has a counterparty, not a merchant
			}
			sheetRows = append(sheetRows, row)
		}
		info.Rows = len(sheetRows)
		st.Sheets = append(st.Sheets, info)
		st.Rows = append(st.Rows, sheetRows...)
		st.Closing = append(st.Closing, closingBalances(sheetRows, meta)...)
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
	return st, nil
}

// Layout reports which row is the header and what each column was recognized
// as, using the aliases shared by all banks (for the inspect/mask tools).
func Layout(rows [][]string) (int, map[int]string) {
	hdr, cols, _ := findHeader(rows, mergeAliases(nil))
	if hdr < 0 {
		return -1, nil
	}
	out := map[int]string{}
	for i, f := range cols {
		if f != fNone {
			out[i] = f.String()
		}
	}
	return hdr, out
}

// findHeader returns the index of the header row, the field of each column
// and currencies found in header parentheses ("Amount (GEL)").
func findHeader(rows [][]string, aliases aliasTable) (int, []field, map[field]string) {
	limit := min(len(rows), 60)
	for i := 0; i < limit; i++ {
		cols := make([]field, len(rows[i]))
		ccy := map[field]string{}
		seen := map[field]bool{}
		for c, cell := range rows[i] {
			h, hc := normHeader(cell)
			f := aliases.matchHeader(h)
			cols[c] = f
			if f != fNone {
				seen[f] = true
				if hc != "" {
					ccy[f] = hc
				}
			}
		}
		hasAmount := seen[fAmount] || seen[fDebit] || seen[fCredit] || seen[fOrigAmount]
		if seen[fDate] && hasAmount && len(seen) >= 3 {
			return i, cols, ccy
		}
	}
	return -1, nil, nil
}

type sheetMeta struct {
	iban, currency string
	closing        int64
	hasClosing     bool
}

var (
	// Also accepts masked forms (GE••TB••••0008) from the mask tool or the bank.
	ibanInTextRe = regexp.MustCompile(`(?i)\bGE[0-9*•]{2}([A-Z]{2})[0-9*xX•]{4,16}\d{4}([A-Z]{3})?\b`)
	ccyLabelRe   = regexp.MustCompile(`(?i)(?:currency|ვალუტა)\s*[:\-]?\s*([A-Z]{3})\b`)
)

// scanMeta looks above the header row for the account IBAN, currency and
// opening/closing balances.
func scanMeta(rows [][]string) sheetMeta {
	var m sheetMeta
	for _, row := range rows {
		for c, cell := range row {
			cell = strings.TrimSpace(cell)
			if cell == "" {
				continue
			}
			if m.iban == "" {
				if iban, ccy := findIBAN(cell); iban != "" {
					m.iban = iban
					if m.currency == "" && isCurrency(ccy) {
						m.currency = ccy
					}
				}
			}
			if m.currency == "" {
				if mm := ccyLabelRe.FindStringSubmatch(cell); mm != nil && isCurrency(strings.ToUpper(mm[1])) {
					m.currency = strings.ToUpper(mm[1])
				} else if h, _ := normHeader(cell); (h == "currency" || h == "ვალუტა") && c+1 < len(row) {
					if v := strings.ToUpper(strings.TrimSpace(nextNonEmpty(row, c))); isCurrency(v) {
						m.currency = v
					}
				}
			}
		}
		if b, ok := footerBalance(row); ok {
			m.closing, m.hasClosing = b, true
		}
	}
	return m
}

var bankMarkers = []struct{ bank, marker string }{
	{"TBC", "TBCBGE22"}, {"TBC", "TBC BANK"}, {"TBC", "TBC"}, {"TBC", "თიბისი"},
	{"BOG", "BAGAGE22"}, {"BOG", "BANK OF GEORGIA"}, {"BOG", "საქართველოს ბანკი"}, {"BOG", "BOG"},
}

// detectBank guesses the bank from IBAN bank codes (TB / BG) and bank names
// in the area above each sheet's header.
func detectBank(sheets []Sheet) string {
	votes := map[string]int{}
	base := mergeAliases(nil)
	for _, sh := range sheets {
		// Only look above the header: data rows mention other banks too.
		limit := min(len(sh.Rows), 25)
		if hdr, _, _ := findHeader(sh.Rows, base); hdr >= 0 {
			limit = hdr
		}
		for _, row := range sh.Rows[:limit] {
			for _, cell := range row {
				up := textutil.Fold(cell)
				for _, m := range ibanInTextRe.FindAllStringSubmatch(up, -1) {
					switch strings.ToUpper(m[1]) {
					case "TB":
						votes["TBC"] += 3
					case "BG":
						votes["BOG"] += 3
					}
				}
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
		} else if rest := strings.TrimLeft(t[m[1]:], " "); len(rest) >= 3 { // "…0008 GEL"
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
	if len(out) == 0 && meta.hasClosing && len(rows) > 0 {
		end := rows[0].Date
		for _, r := range rows {
			if r.Date.After(end) {
				end = r.Date
			}
		}
		out = append(out, Balance{AccountIBAN: meta.iban, Currency: rows[0].Currency, At: end, Minor: meta.closing})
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

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
