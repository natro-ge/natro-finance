package parse

import (
	"bytes"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"

	"tuxa.ge/finance/internal/store"
)

func TestParseTBCFixture(t *testing.T) {
	st, err := ParseSheets(FixtureTBC(), "tbc.xlsx", "auto")
	if err != nil {
		t.Fatal(err)
	}
	if st.Bank != "TBC" || st.Source != "tbc_xlsx" {
		t.Fatalf("bank = %s/%s", st.Bank, st.Source)
	}
	if len(st.Errors) != 0 {
		t.Fatalf("errors: %+v", st.Errors)
	}
	if len(st.Rows) != 7 {
		t.Fatalf("rows = %d, want 7", len(st.Rows))
	}
	if len(st.Sheets) != 1 || st.Sheets[0].HeaderRow != 5 {
		t.Fatalf("sheets = %+v", st.Sheets)
	}

	r := st.Rows[0]
	if r.AccountIBAN != "GE••TB••••0008" || r.Currency != "GEL" {
		t.Errorf("account = %q %q", r.AccountIBAN, r.Currency)
	}
	if r.Amount != -3450 || r.Type != store.TypePurchase || r.Merchant != "NIKORA 123, TBILISI, GE" {
		t.Errorf("row 1 = %d %s %q", r.Amount, r.Type, r.Merchant)
	}
	if r.CardLast4 != "1234" || r.MCC != "5411" {
		t.Errorf("card/mcc = %q %q", r.CardLast4, r.MCC)
	}
	if want := time.Date(2026, 9, 1, 14, 32, 0, 0, store.Tbilisi); !r.Date.Equal(want) {
		t.Errorf("date = %v", r.Date)
	}
	if r.Balance == nil || *r.Balance != 96550 {
		t.Errorf("balance = %v", r.Balance)
	}

	if m := st.Rows[1].Merchant; m != "BOLT.EU/O/2310011520" {
		t.Errorf("labelled merchant = %q", m)
	}
	if r := st.Rows[2]; r.OriginalAmount != 1549 || r.OriginalCurrency != "USD" || r.Amount != -4210 {
		t.Errorf("foreign purchase = %d %s %d", r.OriginalAmount, r.OriginalCurrency, r.Amount)
	}
	wantTypes := []string{store.TypePurchase, store.TypePurchase, store.TypePurchase, store.TypeATM,
		store.TypeTransferOut, store.TypeSalary, store.TypeFee}
	for i, w := range wantTypes {
		if st.Rows[i].Type != w {
			t.Errorf("row %d type = %s, want %s", i+1, st.Rows[i].Type, w)
		}
	}
	if r := st.Rows[4]; r.CounterpartyAccount != "GE••BG••••6789" || r.Counterparty != "Giorgi Example" || r.Merchant != "" {
		t.Errorf("transfer = %q %q %q", r.CounterpartyAccount, r.Counterparty, r.Merchant)
	}
	if st.Rows[5].Amount != 300000 {
		t.Errorf("salary amount = %d", st.Rows[5].Amount)
	}
	if len(st.Closing) != 1 || st.Closing[0].Minor != 360940 {
		t.Errorf("closing = %+v", st.Closing)
	}
	if st.PeriodFrom.Day() != 1 || st.PeriodTo.Day() != 28 {
		t.Errorf("period = %v..%v", st.PeriodFrom, st.PeriodTo)
	}
}

func TestParseBOGFixture(t *testing.T) {
	st, err := ParseSheets(FixtureBOG(), "bog.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if st.Bank != "BOG" {
		t.Fatalf("bank = %s", st.Bank)
	}
	if len(st.Rows) != 4 {
		t.Fatalf("rows = %d", len(st.Rows))
	}
	if r := st.Rows[0]; r.Type != store.TypeTransferIn || r.Amount != 20000 || r.AccountIBAN != "GE••BG••••6789" || r.Currency != "GEL" {
		t.Errorf("row 1 = %+v", r)
	}
	if r := st.Rows[1]; r.Type != store.TypePurchase || r.Merchant != "SPAR 45 BATUMI" {
		t.Errorf("row 2 = %s %q", r.Type, r.Merchant)
	}
	if r := st.Rows[3]; r.Type != store.TypeFX {
		t.Errorf("row 4 type = %s", r.Type)
	}
}

func TestBankHintMismatchWarns(t *testing.T) {
	st, err := ParseSheets(FixtureBOG(), "bog.xlsx", "TBC")
	if err != nil {
		t.Fatal(err)
	}
	if st.Bank != "TBC" || len(st.Warnings) == 0 {
		t.Errorf("bank=%s warnings=%v", st.Bank, st.Warnings)
	}
}

func TestUnknownBank(t *testing.T) {
	sheets := []Sheet{{Name: "S", Rows: [][]string{
		{"Date", "Description", "Amount"},
		{"01.09.2026", "something", "-1.00"},
	}}}
	if _, err := ParseSheets(sheets, "x.xlsx", ""); err != ErrUnknownBank {
		t.Errorf("err = %v", err)
	}
	st, err := ParseSheets(sheets, "x.xlsx", "BOG")
	if err != nil || len(st.Rows) != 1 {
		t.Errorf("with hint: %v %+v", err, st)
	}
}

// TestReadXLSX round-trips a real .xlsx file with a date-typed cell.
func TestReadXLSX(t *testing.T) {
	f := excelize.NewFile()
	sh := "Sheet1"
	f.SetCellValue(sh, "A1", "Bank of Georgia")
	f.SetCellValue(sh, "A2", "GE60BG0000000123456789")
	f.SetSheetRow(sh, "A4", &[]any{"Date", "Description", "Amount", "Currency"})
	f.SetCellValue(sh, "A5", time.Date(2026, 9, 12, 10, 15, 0, 0, time.UTC))
	f.SetCellValue(sh, "B5", "Payment - WOLT.COM")
	f.SetCellValue(sh, "C5", -23.9)
	f.SetCellValue(sh, "D5", "GEL")
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	st, err := ParseXLSX(&buf, "bog.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Rows) != 1 {
		t.Fatalf("rows = %d errors=%v", len(st.Rows), st.Errors)
	}
	r := st.Rows[0]
	if r.Amount != -2390 || r.Merchant != "WOLT.COM" {
		t.Errorf("row = %d %q", r.Amount, r.Merchant)
	}
	if want := time.Date(2026, 9, 12, 10, 15, 0, 0, store.Tbilisi); !r.Date.Equal(want) {
		t.Errorf("date = %v, want %v", r.Date, want)
	}
}

func TestFindIBAN(t *testing.T) {
	cases := []struct{ in, iban, ccy string }{
		{"Account: GE29TB7894545082100008GEL", "GE••TB••••0008", "GEL"},
		{"Account: GE••TB••••0008 USD", "GE••TB••••0008", "USD"},
		{"GE29 TB78 9454 5082 1000 08", "GE••TB••••0008", ""},
		{"GE60BG0000000123456789 GELATO", "GE••BG••••6789", ""},
		{"no iban", "", ""},
	}
	for _, c := range cases {
		iban, ccy := findIBAN(c.in)
		if iban != c.iban || ccy != c.ccy {
			t.Errorf("findIBAN(%q) = %q %q, want %q %q", c.in, iban, ccy, c.iban, c.ccy)
		}
	}
}

func TestParseDate(t *testing.T) {
	ok := map[string]time.Time{
		"01.09.2026":          time.Date(2026, 9, 1, 0, 0, 0, 0, store.Tbilisi),
		"1.9.2026":            time.Date(2026, 9, 1, 0, 0, 0, 0, store.Tbilisi),
		"2026-09-01 14:32:05": time.Date(2026, 9, 1, 14, 32, 5, 0, store.Tbilisi),
		"01/09/2026 14:32":    time.Date(2026, 9, 1, 14, 32, 0, 0, store.Tbilisi),
		"46266":               time.Date(2026, 9, 1, 0, 0, 0, 0, store.Tbilisi),
		"46266.5":             time.Date(2026, 9, 1, 12, 0, 0, 0, store.Tbilisi),
	}
	for in, want := range ok {
		got, err := parseDate(in)
		if err != nil || !got.Equal(want) {
			t.Errorf("parseDate(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "Total", "12.5", "3000"} {
		if _, err := parseDate(bad); err == nil {
			t.Errorf("parseDate(%q): expected error", bad)
		}
	}
}
