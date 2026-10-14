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
		t.Fatalf("errors: %+v", st.Errors) // the English header row must be skipped, not reported
	}
	if len(st.Rows) != 9 {
		t.Fatalf("rows = %d, want 9", len(st.Rows))
	}
	if len(st.Sheets) != 1 || st.Sheets[0].HeaderRow != 1 || st.Sheets[0].Name != "GE••TB••••0008-GEL" {
		t.Fatalf("sheets = %+v", st.Sheets)
	}
	if len(st.OwnerNames) != 2 {
		t.Errorf("owner names = %q", st.OwnerNames)
	}

	r := st.Rows[0]
	if r.AccountIBAN != "GE••TB••••0008" || r.Currency != "GEL" {
		t.Errorf("account from sheet name = %q %q", r.AccountIBAN, r.Currency)
	}
	if r.Amount != -3450 || r.Type != store.TypePurchase || r.Merchant != "NIKORA 123" {
		t.Errorf("row 1 = %d %s %q", r.Amount, r.Type, r.Merchant)
	}
	if r.CardLast4 != "1234" || r.MCC != "5411" {
		t.Errorf("card/mcc = %q %q", r.CardLast4, r.MCC)
	}
	if want := time.Date(2026, 9, 1, 14, 32, 0, 0, store.Tbilisi); !r.Date.Equal(want) {
		t.Errorf("date = %v, want the card time from the description", r.Date)
	}
	if want := time.Date(2026, 9, 2, 0, 0, 0, 0, store.Tbilisi); !r.PostedDate.Equal(want) {
		t.Errorf("posted = %v", r.PostedDate)
	}
	if r.Counterparty != "" || r.CounterpartyAccount != "" {
		t.Errorf("card row kept the settlement account as counterparty: %q %q", r.Counterparty, r.CounterpartyAccount)
	}
	if r.Balance == nil || *r.Balance != 96550 {
		t.Errorf("balance = %v", r.Balance)
	}

	if r := st.Rows[1]; r.Merchant != "BoltTaxi" || r.Date.Day() != 2 {
		t.Errorf("wallet payment = %q %v", r.Merchant, r.Date)
	}
	if r := st.Rows[2]; r.OriginalAmount != 1549 || r.OriginalCurrency != "USD" || r.Amount != -4210 || r.Date.Day() != 3 {
		t.Errorf("foreign purchase = %d %s %d %v", r.OriginalAmount, r.OriginalCurrency, r.Amount, r.Date)
	}
	wantTypes := []string{store.TypePurchase, store.TypePurchase, store.TypePurchase, store.TypeATM,
		store.TypeTransferOut, store.TypeSalary, store.TypeFee, store.TypeTransferIn, store.TypeFX}
	for i, w := range wantTypes {
		if st.Rows[i].Type != w {
			t.Errorf("row %d type = %s, want %s", i+1, st.Rows[i].Type, w)
		}
	}
	if r := st.Rows[4]; r.Counterparty != "JSC BOG P2P TRANSFER" || r.Merchant != "" || r.CounterpartyAccount != "" {
		t.Errorf("card P2P transfer = %q %q %q", r.Counterparty, r.Merchant, r.CounterpartyAccount)
	}
	if r := st.Rows[7]; r.Counterparty != "NINO FRIEND" || r.CounterpartyAccount != "GE••TB••••9999" || r.Ref != "T8" {
		t.Errorf("incoming transfer = %+v", r)
	}
	if len(st.Closing) != 1 || st.Closing[0].Minor != 360940 {
		t.Errorf("closing = %+v", st.Closing)
	}
	if st.PeriodFrom.Day() != 1 || st.PeriodTo.Day() != 30 {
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
	if len(st.Errors) != 0 || len(st.Rows) != 11 {
		t.Fatalf("rows = %d errors = %+v", len(st.Rows), st.Errors)
	}
	for _, r := range st.Rows {
		if r.AccountIBAN != "GE••BG••••6789" {
			t.Fatalf("account from the details sheet = %q", r.AccountIBAN)
		}
	}
	if len(st.OwnerNames) != 1 {
		t.Errorf("owner names = %q", st.OwnerNames)
	}

	in := st.Rows[0]
	if in.Type != store.TypeTransferIn || in.Amount != 20000 || in.Currency != "GEL" ||
		in.Counterparty != "გიორგი ექსამპლე" || in.CounterpartyAccount != "GE••TB••••0008" {
		t.Errorf("incoming transfer = %+v", in)
	}
	spar := st.Rows[1]
	if spar.Type != store.TypePurchase || spar.Merchant != "Spar" || spar.MCC != "5411" || spar.CardLast4 != "2567" {
		t.Errorf("card payment = %s %q %q %q", spar.Type, spar.Merchant, spar.MCC, spar.CardLast4)
	}
	if want := time.Date(2026, 9, 11, 19, 5, 0, 0, store.Tbilisi); !spar.Date.Equal(want) || spar.PostedDate.Day() != 12 {
		t.Errorf("card time = %v posted %v", spar.Date, spar.PostedDate)
	}
	if r := st.Rows[3]; r.Type != store.TypeFX || r.Currency != "GBP" || r.Amount != -651 {
		t.Errorf("auto-conversion out = %s %s %d", r.Type, r.Currency, r.Amount)
	}
	if r := st.Rows[4]; r.Type != store.TypeFX || r.Currency != "GEL" || r.Amount != 2242 {
		t.Errorf("auto-conversion in = %s %s %d", r.Type, r.Currency, r.Amount)
	}
	if r := st.Rows[5]; r.Merchant != "რუსთავის ავტობუსი" || r.Date.Hour() != 13 || r.Type != store.TypePurchase {
		t.Errorf("bus fare = %q %v %s", r.Merchant, r.Date, r.Type)
	}
	if r := st.Rows[6]; r.Type != store.TypeTransferOut || r.Counterparty != "ნინო მეგობარი" || r.CounterpartyAccount != "GE••BG••••8498" {
		t.Errorf("outgoing transfer = %+v", r)
	}
	if r := st.Rows[7]; r.Type != store.TypeATM || r.Merchant != "" {
		t.Errorf("ATM = %s %q", r.Type, r.Merchant)
	}
	if r := st.Rows[8]; r.Type != store.TypeRefund || r.Currency != "USD" || r.Amount != 4752 {
		t.Errorf("refund = %s %s %d", r.Type, r.Currency, r.Amount)
	}
	if r := st.Rows[9]; r.Merchant != "მაგთიკომი" || r.Type != store.TypePurchase {
		t.Errorf("app payment = %q %s", r.Merchant, r.Type)
	}
	if r := st.Rows[10]; r.OriginalCurrency != "USD" || r.OriginalAmount != 121 || r.Merchant != "GOOGLE *TikTok Videos" {
		t.Errorf("foreign card payment = %q %s %d", r.Merchant, r.OriginalCurrency, r.OriginalAmount)
	}

	closing := map[string]int64{}
	for _, b := range st.Closing {
		closing[b.Currency] = b.Minor
		if b.AccountIBAN != "GE••BG••••6789" || b.At.Day() != 30 {
			t.Errorf("closing balance %+v", b)
		}
	}
	if closing["GEL"] != 9160 || closing["GBP"] != 349 || closing["USD"] != 4752 {
		t.Errorf("closing = %v", closing)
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

func TestConvertedCardPayment(t *testing.T) {
	// BoG books a card payment it converted as two rows with the same text:
	// the payment, and its conversion fee.
	desc := "გადახდა - თანხა: GEL10.29; ობიექტი: GOOGLE *YouTube, United States of America; MCC:5815; თარიღი: 10/09/2026 00:00; " +
		"ბარათის No: ****2567; გადახდის ოპერაციის თანხა და ვალუტა: 10.29 GEL; საბარათე სქემის კონვერტაციის კურსი (USD-GEL): 2.6713; " +
		"ბანკის კონვერტაციის კურსი (USD-GEL): 2.7213"
	pay := Reread(desc, "GEL", -1029)
	if pay.Type != store.TypePurchase || pay.Merchant != "GOOGLE *YouTube" || pay.MCC != "5815" || pay.CardLast4 != "2567" {
		t.Errorf("payment = %+v", pay)
	}
	fee := Reread(desc, "GEL", -15)
	if fee.Type != store.TypeFee || fee.Merchant != "" {
		t.Errorf("fee = %+v", fee)
	}
	// A real automatic conversion stays an exchange.
	if r := Reread("გადახდა - თანხა GBP3.03; ავტომატური კონვერტაცია, კურსი: 3.451", "GBP", -303); r.Type != store.TypeFX {
		t.Errorf("conversion = %+v", r)
	}
}

func TestBalanceLines(t *testing.T) {
	sheets := FixtureBOG()
	tx := sheets[1].Rows
	// BoG writes the balance in every currency after each day's rows.
	var rows [][]string
	for i, r := range tx {
		rows = append(rows, r)
		if i > 0 && r[0] == "12/09/2026" && tx[i+1][0] != "12/09/2026" {
			rows = append(rows, []string{"ნაშთი", "", "", "183.20", "0.0", "0.0", "10.0"})
		}
	}
	sheets[1].Rows = rows
	st, err := ParseSheets(sheets, "bog.xlsx", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Errors) != 0 {
		t.Fatalf("errors: %+v", st.Errors)
	}
	got := map[string]int64{}
	for _, b := range st.Balances {
		if b.At.Format("2006-01-02") != "2026-09-12" || b.AccountIBAN == "" {
			t.Errorf("balance %+v", b)
		}
		got[b.Currency] = b.Minor
	}
	if len(got) != 4 || got["GEL"] != 18320 || got["GBP"] != 1000 || got["USD"] != 0 {
		t.Errorf("balances = %v", got)
	}
}
