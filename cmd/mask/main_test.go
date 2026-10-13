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

// The account holder's name in a header block (not in any counterparty
// column) and an IBAN used as a sheet name must both be masked.
func TestMaskOwnerInSummaryAndSheetName(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "real.xlsx")
	out := filepath.Join(dir, "masked.xlsx")

	f := excelize.NewFile()
	f.SetSheetName("Sheet1", "Summary")
	f.SetSheetRow("Summary", "A1", &[]any{"ამონაწერი ანგარიშიდან:", "Account Statement:"})
	f.SetSheetRow("Summary", "A3", &[]any{"ანგარიშის დასახელება ქართულად:", "Account Name in Georgian:", "ბექა ნიმუშაძე"})
	f.SetSheetRow("Summary", "A4", &[]any{"ანგარიშის დასახელება ინგლისურად:", "Account Name in English:", "BEKA NIMUSHADZE"})
	f.SetSheetRow("Summary", "A5", &[]any{"ანგარიშის ნომერი:", "Account No:", "GE00TB0000000000000121"})
	data := "GE00TB0000000000000121-GEL"
	f.NewSheet(data)
	f.SetSheetRow(data, "A1", &[]any{"თარიღი", "დანიშნულება", "გასული თანხა", "შემოსული თანხა"})
	f.SetSheetRow(data, "A2", &[]any{"12.09.2026", "კონვერტაცია, BEKA NIMUSHADZE", "8", ""})
	if err := f.SaveAs(in); err != nil {
		t.Fatal(err)
	}

	if err := maskXLSX(in, out, mask.NewNames()); err != nil {
		t.Fatal(err)
	}
	g, _ := os.Open(out)
	sheets, err := parse.ReadXLSX(g)
	g.Close()
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, sh := range sheets {
		text.WriteString(sh.Name + "\n")
		for _, row := range sh.Rows {
			text.WriteString(strings.Join(row, " | ") + "\n")
		}
	}
	for _, leak := range []string{"NIMUSHADZE", "ნიმუშაძე", "7333445061100121"} {
		if strings.Contains(text.String(), leak) {
			t.Errorf("leaked %q:\n%s", leak, text.String())
		}
	}
	if !strings.Contains(text.String(), "GE••TB••••0121-GEL") || !strings.Contains(text.String(), "ME") {
		t.Errorf("expected masked sheet name and ME:\n%s", text.String())
	}
}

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
