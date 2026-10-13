package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/parse"
)

func TestMaskXLSXEndToEnd(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "real.xlsx")
	out := filepath.Join(dir, "masked", "sample.xlsx")

	f := excelize.NewFile()
	s := "Sheet1"
	f.SetCellValue(s, "A1", "TBC Bank")
	f.SetCellValue(s, "A2", "Account: GE29TB7894545082100008GEL")
	f.SetCellValue(s, "A3", "Client: Giorgi Beridze, ID 01234567890")
	f.SetSheetRow(s, "A5", &[]any{"Date", "Description", "Amount", "Beneficiary", "Beneficiary account"})
	f.SetCellValue(s, "A6", time.Date(2026, 9, 3, 14, 32, 0, 0, time.UTC))
	f.SetSheetRow(s, "B6", &[]any{"POS - NIKORA 123 card 4169738512345678", -34.5, "", ""})
	f.SetSheetRow(s, "A7", &[]any{"04.09.2026", "Transfer to Nino Kapanadze +995 555 12 34 56", -50, "NINO KAPANADZE", "GE60BG0000000123456789"})
	f.SetSheetRow(s, "A8", &[]any{"05.09.2026", "Salary", 3000, "Employer LLC", "GE11TB0000000000000001"})
	if err := f.SaveAs(in); err != nil {
		t.Fatal(err)
	}

	names := mask.NewNames()
	names.AddOwner("Giorgi Beridze")
	if err := maskXLSX(in, out, names); err != nil {
		t.Fatal(err)
	}

	g, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	sheets, err := parse.ReadXLSX(g)
	g.Close()
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, row := range sheets[0].Rows {
		all = append(all, strings.Join(row, " | "))
	}
	text := strings.Join(all, "\n")
	for _, leak := range []string{"7894545082100008", "0123456789", "Beridze", "Kapanadze", "KAPANADZE", "4169738512345678", "555 12 34 56", "0000000123456789"} {
		if strings.Contains(text, leak) {
			t.Errorf("leaked %q in:\n%s", leak, text)
		}
	}
	for _, keep := range []string{"NIKORA 123", "Employer LLC", "PERSON-1", "ME", "GE••TB••••0008", "-34.5", "Salary"} {
		if !strings.Contains(text, keep) {
			t.Errorf("lost %q in:\n%s", keep, text)
		}
	}

	// The masked file still parses: dates, amounts, the account and its bank.
	st, err := parse.ParseSheets(sheets, "sample.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Bank != "TBC" || len(st.Rows) != 3 || st.Rows[0].AccountIBAN != "GE••TB••••0008" || st.Rows[0].Amount != -3450 {
		t.Errorf("parsed masked sample: bank=%s rows=%d %+v", st.Bank, len(st.Rows), st.Rows)
	}
	if st.Rows[0].Date.Hour() != 14 {
		t.Errorf("date-time serial damaged: %v", st.Rows[0].Date)
	}
	if st.Rows[1].Counterparty != "PERSON-1" || st.Rows[1].CounterpartyAccount != "GE••BG••••6789" {
		t.Errorf("transfer = %q %q", st.Rows[1].Counterparty, st.Rows[1].CounterpartyAccount)
	}
}
