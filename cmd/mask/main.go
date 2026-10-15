// Command mask prepares real bank exports for use as test samples, and shows
// how the parser reads a file.
//
//	go run ./cmd/mask -inspect private/tbc-sept.xlsx
//	mask -inspect -raw bog_push,gwallet -db /var/lib/finance/finance.db   (read-only)
//	go run ./cmd/mask -me "GIORGI BERIDZE,გიორგი ბერიძე" private/tbc-sept.xlsx testdata/samples/tbc/tbc-sept.xlsx
//	go run ./cmd/mask -me "..." private/sms-tbc.txt testdata/samples/sms/tbc.txt
//
// Masking replaces IBANs, card numbers, personal ID numbers, phone numbers and
// emails; turns people's names in counterparty columns (and anywhere else they
// appear) into PERSON-1, PERSON-2…; and your own names into ME. Amounts,
// merchants, dates and wording are kept. Always review the output before
// sharing it.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

func main() {
	inspect := flag.Bool("inspect", false, "print how the parser reads the file (masked), instead of writing a copy")
	smsFile := flag.Bool("sms", false, "with -inspect: the file is an SMS Backup & Restore .xml; print message templates per sender")
	smsParse := flag.Bool("parse", false, "with -inspect -sms: run the SMS parsers and print outcome counts and failed templates")
	smsGaps := flag.Bool("gaps", false, "with -inspect -sms: check that consecutive SMS balances add up (counts only)")
	raw := flag.String("raw", "", "with -inspect: print the templates of these captured sources from -db's raw log, read-only (e.g. bog_push,gwallet)")
	dbPath := flag.String("db", "finance.db", "with -sms: database whose owner and counterparty names are hidden")
	since := flag.String("since", "", "with -sms: only messages from this date (YYYY-MM-DD)")
	minWords := flag.Int("min", 0, "with -sms: show words that appear in at least this many messages (default: 2% of a sender's messages, at least 8)")
	me := flag.String("me", "", "your own names, comma-separated (Latin and Georgian), replaced by ME")
	namesFile := flag.String("names", "", "optional file with more names to hide, one per line")
	bank := flag.String("bank", "auto", "for -inspect: auto, tbc or bog")
	all := flag.Bool("all", false, "for -inspect: print every row, not just the first and last few")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage:\n  mask -inspect FILE.xlsx\n  mask [-me NAMES] [-names FILE] IN OUT\n\nflags:")
		flag.PrintDefaults()
	}
	flag.Parse()

	names := mask.NewNames()
	for _, n := range strings.Split(*me, ",") {
		names.AddOwner(strings.TrimSpace(n))
	}
	if *namesFile != "" {
		if err := loadNames(names, *namesFile); err != nil {
			fail(err)
		}
	}

	switch {
	case *inspect && *raw != "" && flag.NArg() == 0:
		if err := rawInspect(*dbPath, *raw, *minWords); err != nil {
			fail(err)
		}
	case *inspect && *smsFile && *smsGaps && flag.NArg() == 1:
		if err := smsGapStats(flag.Arg(0)); err != nil {
			fail(err)
		}
	case *inspect && *smsFile && *smsParse && flag.NArg() == 1:
		if err := smsParseStats(flag.Arg(0), *dbPath); err != nil {
			fail(err)
		}
	case *inspect && *smsFile && flag.NArg() == 1:
		var from time.Time
		if *since != "" {
			t, err := time.ParseInLocation("2006-01-02", *since, store.Tbilisi)
			if err != nil {
				fail(fmt.Errorf("-since: %w", err))
			}
			from = t
		}
		if err := smsInspect(flag.Arg(0), *dbPath, from, *minWords); err != nil {
			fail(err)
		}
	case *inspect && flag.NArg() == 1:
		if err := inspectFile(flag.Arg(0), *bank, names, *all); err != nil {
			fail(err)
		}
	case !*inspect && flag.NArg() == 2:
		in, out := flag.Arg(0), flag.Arg(1)
		if same(in, out) {
			fail(fmt.Errorf("output must be a different file than the input"))
		}
		var err error
		if strings.EqualFold(filepath.Ext(in), ".xlsx") {
			err = maskXLSX(in, out, names)
		} else {
			err = maskText(in, out, names)
		}
		if err != nil {
			fail(err)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "mask:", err)
	os.Exit(1)
}

func same(a, b string) bool {
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	return strings.EqualFold(aa, bb)
}

func loadNames(n *mask.Names, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" && !strings.HasPrefix(line, "#") {
			n.AddPerson(line)
		}
	}
	return sc.Err()
}

// counterpartyCols finds the columns recognized as counterparty names.
func counterpartyCols(rows [][]string) (int, []int) {
	hdr, fields := parse.Layout(rows)
	var cols []int
	for c, f := range fields {
		if f == "counterparty" {
			cols = append(cols, c)
		}
	}
	return hdr, cols
}

// maskSheets returns masked copies of every sheet. People in counterparty
// columns are registered first so their names are also caught in descriptions.
func maskSheets(sheets []parse.Sheet, names *mask.Names) ([]parse.Sheet, map[string]bool) {
	// The account holder named in the header block is the owner, everywhere.
	for _, o := range parse.OwnerNames(sheets) {
		names.AddOwner(o)
	}
	kept := map[string]bool{}
	type cpCols struct {
		hdr  int
		cols map[int]bool
	}
	layout := make([]cpCols, len(sheets))
	for i, sh := range sheets {
		hdr, cols := counterpartyCols(sh.Rows)
		layout[i] = cpCols{hdr, map[int]bool{}}
		for _, c := range cols {
			layout[i].cols[c] = true
			for r := hdr + 1; r < len(sh.Rows); r++ {
				if c < len(sh.Rows[r]) {
					if v := strings.TrimSpace(sh.Rows[r][c]); v != "" && mask.IsCompany(v) {
						kept[v] = true
					} else if v != "" {
						names.Counterparty(v)
					}
				}
			}
		}
	}
	// People named inside descriptions ("გადმომრიცხავი: …", "Beneficiary: …").
	for _, sh := range sheets {
		for _, row := range sh.Rows {
			for _, v := range row {
				names.LearnLabelled(v)
			}
		}
	}
	out := make([]parse.Sheet, len(sheets))
	for i, sh := range sheets {
		rows := make([][]string, len(sh.Rows))
		for r, row := range sh.Rows {
			rows[r] = make([]string, len(row))
			for c, v := range row {
				if strings.TrimSpace(v) == "" {
					rows[r][c] = v
					continue
				}
				if r > layout[i].hdr && layout[i].cols[c] {
					v = names.Counterparty(v)
				} else {
					v = names.Replace(v)
				}
				rows[r][c] = mask.Cell(v)
			}
		}
		// Sheet names can carry the IBAN ("GE97TB…0121-GEL").
		out[i] = parse.Sheet{Name: mask.Text(names.Replace(sh.Name)), Rows: rows}
	}
	return out, kept
}

func maskXLSX(in, out string, names *mask.Names) error {
	f, err := excelize.OpenFile(in)
	if err != nil {
		return err
	}
	defer f.Close()
	var sheets []parse.Sheet
	for _, name := range f.GetSheetList() {
		rows, err := f.GetRows(name, excelize.Options{RawCellValue: true})
		if err != nil {
			return err
		}
		sheets = append(sheets, parse.Sheet{Name: name, Rows: rows})
	}
	masked, kept := maskSheets(sheets, names)
	var all strings.Builder
	for _, sh := range masked {
		all.WriteString(sh.Name + "\n")
		for _, row := range sh.Rows {
			all.WriteString(strings.Join(row, "\t") + "\n")
		}
	}
	if names.Leaks(all.String()) || mask.HasRawIBAN(all.String()) {
		return fmt.Errorf("refusing to save: the masked copy still contains a name or IBAN from the file. Report this so the masking can be fixed")
	}

	changed := 0
	for i, sh := range sheets {
		for r, row := range sh.Rows {
			for c, v := range row {
				if nv := masked[i].Rows[r][c]; nv != v {
					cell, _ := excelize.CoordinatesToCellName(c+1, r+1)
					if err := f.SetCellStr(sh.Name, cell, nv); err != nil {
						return err
					}
					changed++
				}
			}
		}
	}
	for i, sh := range sheets {
		if nn := masked[i].Name; nn != sh.Name {
			if err := f.SetSheetName(sh.Name, nn); err != nil {
				return err
			}
		}
	}
	// Document properties can carry the bank user's name.
	f.SetDocProps(&excelize.DocProperties{Creator: "masked", LastModifiedBy: "masked"})

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := f.SaveAs(out); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d cells masked, %d name occurrences replaced\n", out, changed, names.Replaced)
	if len(kept) > 0 {
		fmt.Println("\nkept as businesses (check none of these is a person):")
		for _, k := range sortedKeys(kept) {
			fmt.Println("  ", k)
		}
	}
	fmt.Println("\nNow open the output in Excel and skim the description columns for any name, phone or address that slipped through.")
	return nil
}

func maskText(in, out string, names *mask.Names) error {
	data, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	lines := strings.Split(string(data), "\n")
	for i, l := range lines {
		lines[i] = mask.Text(names.Replace(l))
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s (%d lines, %d name occurrences replaced). Review it before sharing.\n", out, len(lines), names.Replaced)
	return nil
}

func inspectFile(path, bank string, names *mask.Names, all bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	sheets, err := parse.ReadXLSX(f)
	f.Close()
	if err != nil {
		return err
	}
	masked, _ := maskSheets(sheets, names)

	// Everything goes to a buffer first and is checked for leaks before printing.
	var buf bytes.Buffer
	if err := writeInspection(&buf, masked, filepath.Base(path), bank, all); err != nil {
		return err
	}
	if names.Leaks(buf.String()) || mask.HasRawIBAN(buf.String()) {
		return fmt.Errorf("refusing to print: the masked output still contains a name or IBAN from the file. Report this so the masking can be fixed")
	}
	_, err = os.Stdout.Write(buf.Bytes())
	return err
}

func writeInspection(w io.Writer, masked []parse.Sheet, filename, bank string, all bool) error {
	path := filename
	fmt.Fprintf(w, "# %s (all values below are masked)\n", filepath.Base(path))
	for _, sh := range masked {
		hdr, fields := parse.Layout(sh.Rows)
		fmt.Fprintf(w, "\n## sheet %q: %d rows\n", sh.Name, len(sh.Rows))
		switch {
		case hdr < 0 && len(sh.Rows) <= 30:
			fmt.Fprintln(w, "no transaction table (looks like a summary sheet):")
			printRows(w, sh.Rows, 0, len(sh.Rows))
			continue
		case hdr < 0:
			fmt.Fprintln(w, "no header row recognized; treating row 1 as the header")
			hdr = 0
		default:
			fmt.Fprintf(w, "header on row %d\n", hdr+1)
			if hdr > 0 {
				fmt.Fprintln(w, "\nabove the header:")
				printRows(w, sh.Rows, 0, hdr)
			}
		}
		fmt.Fprintln(w, "\ncolumns:")
		for c, h := range sh.Rows[hdr] {
			f := fields[c]
			if f == "" {
				f = "(not recognized)"
			}
			fmt.Fprintf(w, "  %-3s %-40q → %s\n", colName(c), strings.TrimSpace(h), f)
		}
		if all {
			fmt.Fprintln(w, "\nall data rows (raw, masked):")
			printRows(w, sh.Rows, hdr+1, len(sh.Rows))
			continue
		}
		printPatterns(w, sh.Rows[hdr], sh.Rows[hdr+1:], fields)
	}

	st, err := parse.ParseSheets(masked, filepath.Base(path), bank)
	fmt.Fprintln(w, "\n## parser result")
	if err != nil {
		fmt.Fprintln(w, "error:", err)
		return nil
	}
	fmt.Fprintf(w, "bank %s, %d rows parsed, %d unreadable, period %s – %s\n", st.Bank, len(st.Rows), len(st.Errors),
		st.PeriodFrom.Format("2006-01-02"), st.PeriodTo.Format("2006-01-02"))
	for _, warn := range st.Warnings {
		fmt.Fprintln(w, "warning:", warn)
	}
	for i, e := range st.Errors {
		if i == 5 {
			fmt.Fprintf(w, "… and %d more unreadable rows\n", len(st.Errors)-5)
			break
		}
		fmt.Fprintf(w, "unreadable: sheet %s row %d: %s\n", e.Sheet, e.Line, e.Err)
	}
	fmt.Fprintln(w)
	for i, r := range st.Rows {
		if i == 15 && !all {
			break
		}
		orig := ""
		if r.OriginalCurrency != "" {
			orig = " (" + money.Decimal(r.OriginalAmount) + " " + r.OriginalCurrency + ")"
		}
		fmt.Fprintf(w, "%s  %12s %s%s  %-12s merchant=%q counterparty=%q\n", r.Date.Format("2006-01-02 15:04"),
			money.Decimal(r.Amount), r.Currency, orig, r.Type, r.Merchant, r.Counterparty)
	}
	return nil
}

func printRows(w io.Writer, rows [][]string, from, to int) {
	for r := from; r < to; r++ {
		var cells []string
		for c, v := range rows[r] {
			if v = strings.TrimSpace(v); v != "" {
				cells = append(cells, fmt.Sprintf("%s=%q", colName(c), v))
			}
		}
		fmt.Fprintf(w, "  row %d: %s\n", r+1, strings.Join(cells, "  "))
	}
}

func colName(c int) string {
	name, _ := excelize.ColumnNumberToName(c + 1)
	return name
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
