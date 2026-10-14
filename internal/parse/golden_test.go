package parse

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tuxa.ge/finance/internal/money"
)

// Golden tests over real (masked) exports in testdata/samples/. Each
// <name>.xlsx is parsed and compared with <name>.golden.json; run
//
//	go test ./internal/parse -run Golden -update
//
// to (re)write the golden files after checking the parse is right.
var update = flag.Bool("update", false, "rewrite golden files")

type goldenRow struct {
	Date         string `json:"date"`
	Account      string `json:"account"`
	Amount       string `json:"amount"`
	Currency     string `json:"currency"`
	Type         string `json:"type"`
	Merchant     string `json:"merchant,omitempty"`
	Counterparty string `json:"counterparty,omitempty"`
	Original     string `json:"original,omitempty"`
	Balance      string `json:"balance,omitempty"`
}

func TestGoldenStatements(t *testing.T) {
	for _, bank := range []string{"tbc", "bog"} {
		files, _ := filepath.Glob(filepath.Join("..", "..", "testdata", "samples", bank, "*.xlsx"))
		if len(files) == 0 {
			t.Logf("no %s samples in testdata/samples/%s (see docs/STATEMENTS.md)", bank, bank)
			continue
		}
		for _, path := range files {
			t.Run(filepath.Base(path), func(t *testing.T) {
				f, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				st, err := ParseXLSX(f, filepath.Base(path), "auto")
				if err != nil {
					t.Fatal(err)
				}
				if !strings.EqualFold(st.Bank, bank) {
					t.Errorf("detected bank %s, sample is in %s/", st.Bank, bank)
				}
				if len(st.Rows) == 0 {
					t.Fatal("no rows parsed")
				}
				for _, e := range st.Errors {
					t.Errorf("unreadable row: %s:%d: %s", e.Sheet, e.Line, e.Err)
				}

				got := make([]goldenRow, len(st.Rows))
				for i, r := range st.Rows {
					g := goldenRow{Date: r.Date.Format("2006-01-02 15:04"), Account: r.AccountIBAN,
						Amount: money.Decimal(r.Amount), Currency: r.Currency, Type: r.Type,
						Merchant: r.Merchant, Counterparty: r.Counterparty}
					if r.OriginalCurrency != "" {
						g.Original = money.Decimal(r.OriginalAmount) + " " + r.OriginalCurrency
					}
					if r.Balance != nil {
						g.Balance = money.Decimal(*r.Balance)
					}
					got[i] = g
				}
				goldenPath := strings.TrimSuffix(path, ".xlsx") + ".golden.json"
				if *update {
					data, _ := json.MarshalIndent(got, "", "  ")
					if err := os.WriteFile(goldenPath, append(data, '\n'), 0o644); err != nil {
						t.Fatal(err)
					}
					return
				}
				data, err := os.ReadFile(goldenPath)
				if os.IsNotExist(err) {
					t.Skipf("no %s yet: check the parse with `go run ./cmd/mask -inspect`, then run with -update", filepath.Base(goldenPath))
				}
				if err != nil {
					t.Fatal(err)
				}
				var want []goldenRow
				if err := json.Unmarshal(data, &want); err != nil {
					t.Fatal(err)
				}
				if len(want) != len(got) {
					t.Fatalf("%d rows, golden has %d", len(got), len(want))
				}
				for i := range want {
					if want[i] != got[i] {
						t.Errorf("row %d:\n got %+v\nwant %+v", i+1, got[i], want[i])
					}
				}
			})
		}
	}
}
