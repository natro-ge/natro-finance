package categorize

import (
	"context"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"NIKORA 123 TBILISI GE":             "NIKORA",
		"nikora 123, Tbilisi, GE":           "NIKORA",
		"SPAR #45 BATUMI GEO":               "SPAR",
		"BOLT.EU/O/2310011520":              "BOLT.EU",
		"WOLT.COM":                          "WOLT.COM",
		"LTD Agrohub Tbilisi":               "AGROHUB",
		"შპს ნიკორა":                        "ნიკორა",
		"ᲜᲘᲙᲝᲠᲐ 12":                         "ნიკორა",
		"Netflix.com Los Gatos US":          "NETFLIX.COM",
		"GOOGLE *YouTube Premium g.co/hel":  "GOOGLE YOUTUBE PREMIUM G.CO HEL",
		"APPLE.COM/BILL CORK IE":            "APPLE.COM BILL CORK",
		"Tbilisi":                           "TBILISI",
		"12345":                             "12345",
		"ORI NABIJI 17 TBILISI":             "ORI NABIJI",
		"TBILISI ENERGY":                    "TBILISI ENERGY",
		"PAYPAL *STEAM GAMES 4029357733 LU": "PAYPAL STEAM GAMES",
		"SPOTIFY P3968D44E":                 "SPOTIFY",
		"Spotify P38B2D, Stockholm":         "SPOTIFY",
		"SPOTIFY AB":                        "SPOTIFY",
		"HETZNER ONLINE GMBH":               "HETZNER ONLINE",
		"GPC24 VAKE":                        "GPC VAKE",
		"2GIS":                              "GIS",
		"B2B MARKET":                        "B2B MARKET",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContainsWord(t *testing.T) {
	cases := []struct {
		h, n string
		want bool
	}{
		{"SPAR MARKET", "SPAR", true},
		{"SPARK", "SPAR", false},
		{"EUROSPAR", "SPAR", false},
		{"BOLT.EU", "BOLT", true},
		{"PAYPAL NETFLIX", "NETFLIX", true},
		{"ORI NABIJI", "ORI NABIJI", true},
		{"ნიკორა 12", "ნიკორა", true},
		{"SPARSPAR SPAR", "SPAR", true},
	}
	for _, c := range cases {
		if got := ContainsWord(c.h, c.n); got != c.want {
			t.Errorf("ContainsWord(%q, %q) = %v", c.h, c.n, got)
		}
	}
}

func TestEngine(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	eng, err := Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	cat := func(name string) int64 {
		id := eng.CategoryID(name)
		if id == 0 {
			t.Fatalf("no category %q", name)
		}
		return id
	}

	cases := []struct {
		in   Input
		want string
	}{
		{Input{Merchant: "NIKORA", Type: store.TypePurchase}, "Groceries"},
		{Input{Merchant: "BOLT.EU", Type: store.TypePurchase}, "Taxi"},
		{Input{Merchant: "PAYPAL NETFLIX", Type: store.TypePurchase}, "Subscriptions"},
		{Input{Merchant: "ნიკორა", Type: store.TypePurchase}, "Groceries"},
		{Input{Merchant: "TBC ATM VAKE", Type: store.TypeATM}, "Cash withdrawals"},
		{Input{Description: "Salary October", Type: store.TypeSalary, Amount: 100}, "Income: Salary"},
		{Input{Description: "from friend", Type: store.TypeTransferIn, Amount: 100}, "Income: Other"},
		{Input{Description: "Card payment WOLT.COM", Type: store.TypePurchase}, "Food delivery"}, // no merchant: falls back to description
		{Input{Merchant: "UNKNOWN SHOP", Type: store.TypePurchase}, ""},
	}
	for _, c := range cases {
		res := eng.Categorize(c.in)
		var want int64
		if c.want != "" {
			want = cat(c.want)
		}
		if res.CategoryID != want {
			t.Errorf("Categorize(%+v) = %d (%s), want %s", c.in, res.CategoryID, res.Origin, c.want)
		}
	}

	// A user rule beats seed rules and type defaults.
	if _, err := store.UpsertRule(ctx, db, store.Rule{Field: "merchant", MatchType: "equals", Pattern: "NIKORA",
		CategoryID: cat("Restaurants & Cafés"), Origin: "user"}); err != nil {
		t.Fatal(err)
	}
	eng, err = Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if res := eng.Categorize(Input{Merchant: "NIKORA", Type: store.TypePurchase}); res.CategoryID != cat("Restaurants & Cafés") {
		t.Errorf("user rule not applied: %+v", res)
	}
	// Merchant cache applies when no rule matches.
	if res := eng.Categorize(Input{Merchant: "UNKNOWN SHOP", MerchantCategoryID: cat("Gifts")}); res.CategoryID != cat("Gifts") || res.Origin != "merchant" {
		t.Errorf("merchant cache not applied: %+v", res)
	}
}

// Built-in categories are found by the name they were seeded with, so the
// type defaults and the MCC fallback survive a rename.
func TestRenamedBuiltinCategories(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cash, _ := store.CategoryIDByName(ctx, db, store.CatCash)
	groceries, _ := store.CategoryIDByName(ctx, db, "Groceries")
	if err := store.UpdateCategory(ctx, db, cash, "Cash", "banknote"); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateCategory(ctx, db, groceries, "Food shopping", "cart"); err != nil {
		t.Fatal(err)
	}
	eng, err := Load(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if got := eng.Categorize(Input{Type: store.TypeATM, Amount: -5000}); got.CategoryID != cash {
		t.Errorf("ATM after rename: %+v", got)
	}
	if got := eng.Categorize(Input{Merchant: "SOME SHOP", Type: store.TypePurchase, MCC: "5411", Amount: -100}); got.CategoryID != groceries {
		t.Errorf("MCC after rename: %+v", got)
	}
}
