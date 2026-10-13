// Command mask prepares real bank exports for use as test samples, and shows
// how the parser reads a file.
//
//	go run ./cmd/mask -inspect private/tbc-sept.xlsx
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
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/xuri/excelize/v2"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/parse"
)

func main() {
	inspect := flag.Bool("inspect", false, "print how the parser reads the file (masked), instead of writing a copy")
	me := flag.String("me", "", "your own names, comma-separated (Latin and Georgian), replaced by ME")
	namesFile := flag.String("names", "", "optional file with more names to hide, one per line")
	bank := flag.String("bank", "auto", "for -inspect: auto, tbc or bog")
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
	case *inspect && flag.NArg() == 1:
		if err := inspectFile(flag.Arg(0), *bank, names); err != nil {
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
		out[i] = parse.Sheet{Name: sh.Name, Rows: rows}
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

func inspectFile(path, bank string, names *mask.Names) error {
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

	fmt.Printf("# %s (all values below are masked)\n", filepath.Base(path))
	for _, sh := range masked {
		hdr, fields := parse.Layout(sh.Rows)
		fmt.Printf("\n## sheet %q: %d rows\n", sh.Name, len(sh.Rows))
		if hdr < 0 {
			fmt.Println("no header row recognized; first rows:")
			printRows(sh.Rows, 0, min(15, len(sh.Rows)))
			continue
		}
		fmt.Printf("header on row %d\n", hdr+1)
		if hdr > 0 {
			fmt.Println("\nabove the header:")
			printRows(sh.Rows, 0, hdr)
		}
		fmt.Println("\ncolumns:")
		for c, h := range sh.Rows[hdr] {
			f := fields[c]
			if f == "" {
				f = "(not recognized)"
			}
			fmt.Printf("  %-3s %-40q → %s\n", colName(c), strings.TrimSpace(h), f)
		}
		fmt.Println("\nfirst data rows:")
		printRows(sh.Rows, hdr+1, min(hdr+9, len(sh.Rows)))
		if len(sh.Rows) > hdr+9 {
			fmt.Println("\nlast rows:")
			printRows(sh.Rows, max(hdr+9, len(sh.Rows)-4), len(sh.Rows))
		}
	}

	st, err := parse.ParseSheets(masked, filepath.Base(path), bank)
	fmt.Println("\n## parser result")
	if err != nil {
		fmt.Println("error:", err)
		return nil
	}
	fmt.Printf("bank %s, %d rows parsed, %d unreadable, period %s – %s\n", st.Bank, len(st.Rows), len(st.Errors),
		st.PeriodFrom.Format("2006-01-02"), st.PeriodTo.Format("2006-01-02"))
	for _, w := range st.Warnings {
		fmt.Println("warning:", w)
	}
	for i, e := range st.Errors {
		if i == 5 {
			fmt.Printf("… and %d more unreadable rows\n", len(st.Errors)-5)
			break
		}
		fmt.Printf("unreadable: sheet %s row %d: %s\n", e.Sheet, e.Line, e.Err)
	}
	fmt.Println()
	for i, r := range st.Rows {
		if i == 15 {
			break
		}
		orig := ""
		if r.OriginalCurrency != "" {
			orig = " (" + money.Decimal(r.OriginalAmount) + " " + r.OriginalCurrency + ")"
		}
		fmt.Printf("%s  %12s %s%s  %-12s merchant=%q counterparty=%q\n", r.Date.Format("2006-01-02 15:04"),
			money.Decimal(r.Amount), r.Currency, orig, r.Type, r.Merchant, r.Counterparty)
	}
	return nil
}

func printRows(rows [][]string, from, to int) {
	for r := from; r < to; r++ {
		var cells []string
		for c, v := range rows[r] {
			if v = strings.TrimSpace(v); v != "" {
				cells = append(cells, fmt.Sprintf("%s=%q", colName(c), v))
			}
		}
		fmt.Printf("  row %d: %s\n", r+1, strings.Join(cells, "  "))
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
