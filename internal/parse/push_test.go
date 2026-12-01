package parse

import (
	"errors"
	"testing"

	"tuxa.ge/finance/internal/store"
)

// Synthetic notifications with the layout of real BoG app and Google Wallet
// ones (Oct–Dec 2026); merchants, cards and amounts are made up.
func TestPushParsers(t *testing.T) {
	cases := []struct {
		name, source, body          string
		typ                         string
		amount                      int64
		ccy, merchant, card, cardNm string
		declined                    bool
	}{
		{"bog payment", "bog_push", "გადახდა\nგადახდა: GEL5.00\nბარათი: ****2567\nWOLT GEORGIA>Tbilisi GE\n01.12.2026",
			store.TypePurchase, -500, "GEL", "WOLT GEORGIA", "2567", "", false},
		{"bog payment with PLUS points", "bog_push", "გადახდა\nგადახდა: GEL12.40\nბარათი: ****2567\nSPAR\nდაგერიცხა: 0.12 PLUS\nხელმისაწვდომი PLUS ქულები: 1,234.56\n100 PLUS = 1 ლარი\n30.11.2026",
			store.TypePurchase, -1240, "GEL", "SPAR", "2567", "", false},
		{"bog payment, foreign currency", "bog_push", "გადახდა\nგადახდა: TRY1,250.00\nბარათი: ****2567\nSHOP 12>Istanbul TR\n20.11.2026",
			store.TypePurchase, -125000, "TRY", "SHOP 12", "2567", "", false},
		{"bog money in", "bog_push", "ჩარიცხვა\nჩარიცხვა: GEL1,076.00\nანგარიში: უნივერსალური ანგარიში\nEMPLOYER LLC\n01.12.2026",
			store.TypeTransferIn, 107600, "GEL", "", "", "", false},
		{"bog transfer out, title without the kind", "bog_push", "გადარიცხვა\nანგარიშიდან გასავალი: GEL20.00\nანგარიში: უნივერსალური ანგარიში\n30.11.2026",
			store.TypeTransferOut, -2000, "GEL", "", "", "", false},
		{"bog refund", "bog_push", "დაბრუნება\nდაბრუნება: GEL6.99\nბარათი: ****2567\nSTORE\n18.11.2026",
			store.TypeRefund, 699, "GEL", "STORE", "2567", "", false},
		{"wallet payment", "gwallet", "Coffee Lab\nGEL 4.50 with Student Card",
			store.TypePurchase, -450, "GEL", "Coffee Lab", "", "Student Card", false},
		{"wallet payment, no-break space", "gwallet", "Coffee Lab\nGEL 4.50 with Student Card",
			store.TypePurchase, -450, "GEL", "Coffee Lab", "", "Student Card", false},
		{"wallet euro", "gwallet", "Museum\n€12.00 with Student Card",
			store.TypePurchase, -1200, "EUR", "Museum", "", "Student Card", false},
		{"wallet refund", "gwallet", "Store\n-GEL 6.99 was refunded to Student Card",
			store.TypeRefund, 699, "GEL", "Store", "", "Student Card", false},
		{"wallet declined", "gwallet", "Kiosk\nDECLINED – GEL 3.00 with VISA CLASSIC ••2567",
			store.TypePurchase, -300, "GEL", "Kiosk", "2567", "VISA CLASSIC", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, err := ParseMessage(Message{Source: c.source, Body: c.body, ReceivedAt: received})
			if err != nil {
				t.Fatal(err)
			}
			if ev.Type != c.typ || ev.Amount != c.amount || ev.Currency != c.ccy || ev.Merchant != c.merchant ||
				ev.CardLast4 != c.card || ev.CardName != c.cardNm || ev.Declined != c.declined {
				t.Errorf("got %+v", ev)
			}
		})
	}
	for _, body := range []string{
		"სპეციალური შეთავაზება\nისარგებლე სამომხმარებლო სესხით 3,000 ლარამდე, ეფექტური: 20.5%",
		"🏆 Black Friday\nშენთვის სპეციალური პირობები 🧡",
	} {
		if _, err := ParseMessage(Message{Source: "bog_push", Body: body, ReceivedAt: received}); !errors.Is(err, ErrNotTransaction) {
			t.Errorf("marketing %q: %v", body, err)
		}
	}
}
