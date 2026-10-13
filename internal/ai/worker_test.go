package ai

import (
	"context"
	"database/sql"
	"testing"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

type fake struct {
	got   [][]string
	reply func(merchants []string) []Suggestion
}

func (f *fake) Suggest(ctx context.Context, merchants, categories []string) ([]Suggestion, error) {
	f.got = append(f.got, merchants)
	return f.reply(merchants), nil
}

func TestWorker(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sheets := []parse.Sheet{{Name: "S", Rows: [][]string{
		{"GE29TB7894545082100008GEL"},
		{"Date", "Description", "Amount", "Beneficiary"},
		{"01.09.2026", "POS - DEDA ENA BOOKSHOP, 25.00 GEL", "-25.00", ""},
		{"02.09.2026", "POS - QWERTY ZXCV, 5.00 GEL", "-5.00", ""},
		{"03.09.2026", "POS wallet - p/e nino kapanadze, 31.00 GEL", "-31.00", ""},
		{"04.09.2026", "POS - NIKORA 12, 9.00 GEL", "-9.00", ""}, // a seed rule covers it
		{"05.09.2026", "Transfer", "-50.00", "BEKA FRIEND"},
		{"06.09.2026", "POS - BEKA FRIEND, 10.00 GEL", "-10.00", ""}, // named like a counterparty
	}}}
	st, err := parse.ParseSheets(sheets, "x.xlsx", "TBC")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.Import(ctx, db, st); err != nil {
		t.Fatal(err)
	}

	f := &fake{reply: func(m []string) []Suggestion {
		var out []Suggestion
		for _, name := range m {
			switch name {
			case "DEDA ENA BOOKSHOP":
				out = append(out, Suggestion{Merchant: name, Category: "Education", Confidence: 0.8})
			default:
				out = append(out, Suggestion{Merchant: name, Category: Unknown, Confidence: 0.2})
			}
		}
		return out
	}}
	w := NewWorker(db, f)
	var notified []int64
	w.OnSuggested = func(ctx context.Context, ids []int64) { notified = append(notified, ids...) }

	if _, err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 1 || len(f.got[0]) != 2 {
		t.Fatalf("sent %v: want only the two business names (no rule match, no people)", f.got)
	}
	for _, m := range f.got[0] {
		if m != "DEDA ENA BOOKSHOP" && m != "QWERTY ZXCV" {
			t.Errorf("sent %q", m)
		}
	}
	var cat sql.NullString
	var origin string
	db.QueryRow(`SELECT c.name, t.category_origin FROM transactions t LEFT JOIN categories c ON c.id = t.category_id
		WHERE t.merchant_raw LIKE 'DEDA%'`).Scan(&cat, &origin)
	if cat.String != "Education" || origin != "ai" || len(notified) != 1 {
		t.Errorf("suggestion applied = %q %q, notified %v", cat.String, origin, notified)
	}

	// Each merchant is asked about once.
	if _, err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != 1 {
		t.Errorf("asked again: %v", f.got)
	}
	// The suggestion survives re-categorization.
	ledger.Recategorize(ctx, db)
	db.QueryRow(`SELECT t.category_origin FROM transactions t WHERE t.merchant_raw LIKE 'DEDA%'`).Scan(&origin)
	if origin != "ai" {
		t.Errorf("after recategorize origin = %q", origin)
	}
}
