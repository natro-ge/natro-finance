package parse

import (
	"errors"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

// Synthetic messages with the layout and wording of real TBC / BoG SMS
// (Apr 2024 – Oct 2026); people, cards and amounts are made up.

var received = time.Date(2026, 10, 14, 9, 30, 0, 0, store.Tbilisi)

type smsCase struct {
	name         string
	source       string
	body         string
	typ          string
	amount       int64
	ccy          string
	merchant     string
	counterparty string
	card         string
	fromCard     string
	iban         string
	balance      int64 // -1: none
	declined     bool
	at           time.Time // zero: don't check
}

func TestSMSParsers(t *testing.T) {
	d := func(y, mo, dd, h, mi int) time.Time {
		return time.Date(y, time.Month(mo), dd, h, mi, 0, 0, store.Tbilisi)
	}
	cases := []smsCase{
		// --- TBC ---
		{name: "tbc card, current", source: "tbc_sms", body: "12.50 GEL\n(*0847)\nSPAR\nნაშთი: 123.45 GEL\n13/10/26 14:32",
			typ: store.TypePurchase, amount: -1250, ccy: "GEL", merchant: "SPAR", card: "0847", balance: 12345, at: d(2026, 10, 13, 14, 32)},
		{name: "tbc card, old", source: "tbc_sms", body: "4.30 GEL\nVISA STUDENT CARD (***0847)\nWolt\n14/10/2024 09:15\nნაშთი: 50.00 GEL\n",
			typ: store.TypePurchase, amount: -430, ccy: "GEL", merchant: "Wolt", card: "0847", balance: 5000, at: d(2024, 10, 14, 9, 15)},
		{name: "tbc card, USD", source: "tbc_sms", body: "2.99 USD\n(*0847)\nSpotify P123ABC\nნაშთი: 10.00 GEL\n10/10/26 08:00",
			typ: store.TypePurchase, amount: -299, ccy: "USD", merchant: "Spotify P123ABC", card: "0847", balance: 1000},
		{name: "tbc card, no balance", source: "tbc_sms", body: "1.00 GEL\nVISA STUDENT CARD (***0847)\nTBCTPRUB\n12/05/24 08:10\n",
			typ: store.TypePurchase, amount: -100, ccy: "GEL", merchant: "TBCTPRUB", card: "0847", balance: -1},
		{name: "tbc card-to-card", source: "tbc_sms", body: "24.00 GEL\n(*0847)\nJSC BOG P2P TRANSFER\nნაშთი: 7.91 GEL\n19/09/26 12:00",
			typ: store.TypeTransferOut, amount: -2400, ccy: "GEL", counterparty: "JSC BOG P2P TRANSFER", card: "0847", balance: 791},
		{name: "tbc money in", source: "tbc_sms", body: "ჩარიცხვა: 25.00 GEL\nSTUDENT CARD\n21/07/26\nNINO FRIEND",
			typ: store.TypeTransferIn, amount: 2500, ccy: "GEL", counterparty: "NINO FRIEND", balance: -1, at: d(2026, 7, 21, 12, 0)},
		{name: "tbc money out", source: "tbc_sms", body: "გადარიცხვა:\n60.00 GEL\nSTUDENT CARD\n28/08/26\n",
			typ: store.TypeTransferOut, amount: -6000, ccy: "GEL", balance: -1},
		{name: "tbc declined", source: "tbc_sms", body: "2.99 USD უარყოფილია.\nანგარიშზე არასაკმარისი ნაშთი.\n(*'0847')\nSpotify P123\n15/07/26\n",
			typ: store.TypePurchase, amount: -299, ccy: "USD", merchant: "Spotify P123", card: "0847", declined: true, balance: -1},
		{name: "tbc reversal", source: "tbc_sms", body: "უკუგატარება:\n7.90 GEL\nVISA STUDENT CARD (***0847)\nBOLTTAXI\n18/09/26 12:01\nნაშთი: 20.00 GEL",
			typ: store.TypeRefund, amount: 790, ccy: "GEL", merchant: "BOLTTAXI", card: "0847", balance: 2000},
		{name: "tbc mobile top-up", source: "tbc_sms", body: "მობილურის შევსება:\n5.00 GEL\nAccount refill (magti)\nID: 5••••\nშექმნის თარიღი: 10/04/24 10:00",
			typ: store.TypePurchase, amount: -500, ccy: "GEL", merchant: "Account refill (magti)", balance: -1},
		{name: "tbc installment", source: "tbc_sms", body: "სესხის დაფარვა: 50.00 GEL\nგანვადება\nანგარიშიდან: STUDENT CARD\nსესხის ნაშთი: 450.00 GEL\n02/10/24",
			typ: store.TypeOther, amount: -5000, ccy: "GEL", counterparty: "TBC loan repayment", balance: -1},
		{name: "tbc cash deposit", source: "tbc_sms", body: "თანხის შეტანა: 100.00 GEL\nSTUDENT CARD\n09/07/26",
			typ: store.TypeTransferIn, amount: 10000, ccy: "GEL", counterparty: "Cash deposit", balance: -1},

		// --- BoG ---
		{name: "bog payment, English", source: "bog_sms", body: "Payment: GEL 1.00\n***2567\nRustavi, BUS: N 22\n13.10.2026",
			typ: store.TypePurchase, amount: -100, ccy: "GEL", merchant: "Rustavi, BUS: N 22", card: "2567", balance: -1, at: d(2026, 10, 13, 12, 0)},
		{name: "bog purchase, English", source: "bog_sms", body: "Purchase: GEL 4.50\nCard: ***2567\nSHAURMA HOUSE > Tbilisi GE\n14.10.2026",
			typ: store.TypePurchase, amount: -450, ccy: "GEL", merchant: "SHAURMA HOUSE", card: "2567", balance: -1, at: received},
		{name: "bog in from a card", source: "bog_sms", body: "ჩარიცხვა: GEL 50.00\nCard: ***0847-დან\nGE12BG***1234 GEL-ზე\n30.09.2026",
			typ: store.TypeTransferIn, amount: 5000, ccy: "GEL", fromCard: "0847", iban: "GE••BG••••1234", balance: -1},
		{name: "bog in to the card", source: "bog_sms", body: "ჩარიცხვა: GEL 5.00\nCard: ***2567\nSOME SHOP REFUND\n13.06.2026",
			typ: store.TypeTransferIn, amount: 500, ccy: "GEL", counterparty: "SOME SHOP REFUND", card: "2567", balance: -1},
		{name: "bog declined", source: "bog_sms", body: "გადახდა ვერ შესრულდა: GEL 3.00\nმიზეზი: არასაკმარისი თანხა\nნაშთი: GEL 1.20\nCard: ***2567\nWolt",
			typ: store.TypePurchase, amount: -300, ccy: "GEL", merchant: "Wolt", card: "2567", balance: 120, declined: true},
		{name: "bog old purchase", source: "bog_sms", body: "გადახდა: 12.50 ლარი\nბარათი: ****2567\nSPAR > Tbilisi GE\nშენ დაგერიცხება: 0.12 PLUS\nხელმისაწვდომი PLUS ქულა: 123\n100 PLUS = 1 ლარი\n01.07.2024\n",
			typ: store.TypePurchase, amount: -1250, ccy: "GEL", merchant: "SPAR", card: "2567", balance: -1},
		{name: "bog old USD", source: "bog_sms", body: "გადახდა: 2.99 აშშ დოლარი\nბარათი: ****2567\nSpotify > Stockholm SE\nხელმისაწვდომი PLUS ქულა: 5\n100 PLUS = 1 ლარი\n10.04.2024",
			typ: store.TypePurchase, amount: -299, ccy: "USD", merchant: "Spotify", card: "2567", balance: -1},
		{name: "bog old money in", source: "bog_sms", body: "ჩარიცხვა: 25.00 ლარი\nანგარიში: უნივერსალური ანგარიში\nვისგან: NINO FRIEND\n05.07.2024",
			typ: store.TypeTransferIn, amount: 2500, ccy: "GEL", counterparty: "NINO FRIEND", balance: -1},
		{name: "bog sCool in", source: "bog_sms", body: "გიორგი, შენს sCool Card-ზე ჩაირიცხა თანხა\nჩარიცხული თანხა: 50.00 ლარი\nვისგან: NINO FRIEND\nთარიღი: 07.04.2024",
			typ: store.TypeTransferIn, amount: 5000, ccy: "GEL", counterparty: "NINO FRIEND", balance: -1},
		{name: "bog sCool out", source: "bog_sms", body: "გიორგი, შენი sCool Card-იდან ჩამოიჭრა თანხა\nჩამოჭრილი თანხა: 10.00 ლარი\nთარიღი: 07.04.2024",
			typ: store.TypeTransferOut, amount: -1000, ccy: "GEL", balance: -1},
		{name: "bog account out", source: "bog_sms", body: "ანგარიშიდან გასავალი: 25.00 ლარი\nანგარიში: უნივერსალური ანგარიში\n30.04.2024",
			typ: store.TypeTransferOut, amount: -2500, ccy: "GEL", balance: -1},
		{name: "bog card P2P out", source: "bog_sms", body: "თანხის გადარიცხვა: 22.00 ლარი\nბარათი: ****2567\nTBC_P2P > Tbilisi GE\nხელმისაწვდომი PLUS ქულა: 5\n100 PLUS = 1 ლარი\n08.09.2024",
			typ: store.TypeTransferOut, amount: -2200, ccy: "GEL", counterparty: "Card P2P transfer", card: "2567", balance: -1},
		{name: "bog bill payment", source: "bog_sms", body: "გადახდა: 5.00 ლარი\nანგარიში: უნივერსალური ანგარიში\nშპს \"მაგთიკომი\"\nშენ დაგერიცხება: 0.05 PLUS\nხელმისაწვდომი PLUS ქულა: 10\n24.04.2024",
			typ: store.TypePurchase, amount: -500, ccy: "GEL", merchant: "მაგთიკომი", balance: -1},
		{name: "bog amount without currency", source: "bog_sms", body: "თანხის ჩარიცხვა: 15.00\nბარათიდან: ****2567\nანგარიშზე: GE12BG***1234 GEL\n27.06.2024",
			typ: store.TypeTransferIn, amount: 1500, ccy: "GEL", iban: "GE••BG••••1234", card: "2567", balance: -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, err := ParseMessage(Message{Source: c.source, Body: c.body, ReceivedAt: received})
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if ev.Type != c.typ || ev.Amount != c.amount || ev.Currency != c.ccy || ev.Merchant != c.merchant ||
				ev.Counterparty != c.counterparty || ev.CardLast4 != c.card || ev.CounterpartyCard != c.fromCard ||
				ev.AccountIBAN != c.iban || ev.Declined != c.declined {
				t.Errorf("got  type=%s amount=%d %s merchant=%q cp=%q card=%q from=%q iban=%q declined=%v",
					ev.Type, ev.Amount, ev.Currency, ev.Merchant, ev.Counterparty, ev.CardLast4, ev.CounterpartyCard, ev.AccountIBAN, ev.Declined)
				t.Errorf("want type=%s amount=%d %s merchant=%q cp=%q card=%q from=%q iban=%q declined=%v",
					c.typ, c.amount, c.ccy, c.merchant, c.counterparty, c.card, c.fromCard, c.iban, c.declined)
			}
			switch {
			case c.balance == -1 && ev.Balance != nil:
				t.Errorf("balance = %d, want none", *ev.Balance)
			case c.balance >= 0 && (ev.Balance == nil || *ev.Balance != c.balance):
				t.Errorf("balance = %v, want %d", ev.Balance, c.balance)
			}
			if !c.at.IsZero() && !ev.At.Equal(c.at) {
				t.Errorf("at = %v, want %v", ev.At, c.at)
			}
		})
	}
}

func TestSMSNotTransactions(t *testing.T) {
	cases := map[string]string{
		"tbc 3DS code":     "Code: 123456\nკოდით შეგიძლიათ, დაადასტუროთ თქვენი ბარათით 0847, 12.50 GEL გადახდა SPAR",
		"tbc overdraft":    "02/10/2026 მდგომარეობით ანგარიშზე GE••TB••••0121 დაფიქსირდა გადახარჯვა - 3.09 GEL. გთხოვთ დაფაროთ თანხა",
		"tbc notice":       "გამარჯობა, გაცნობებთ, რომ სს თიბისი ბანკში გასაახლებელია თქვენი პირადი მონაცემები https://app.tbcbank.ge/x",
		"bog 3DS code":     "48213\nდარწმუნდი, რომ კოდი შეგყავს აქ:\nMcDonald's #12345678\nGEL 5.00 (***2567)",
		"bog 3DS confirm":  "48213\nდარწმუნდი, რომ გადახდას ახორციელებ აქ:\nბარათი: ****2567\nMcDonald's #12345678\n5.00 GEL\n19.06.2025",
		"bog marketing":    "გიორგი, გაიგე რა მაქსიმალური თანხაა შენთვის ხელმისაწვდომი: https://go.bog.app/x ეფექტური ლარში 20%-დან # OFF 91234.",
		"bog old declined": "გიორგი, გადახდა ვერ მოხერხდა შენს ანგარიშზე არასაკმარისი თანხის გამო. ხელმისაწვდომია: 1.23 ლარი. ბარათი: ****2567, Spotify > Stockholm SE",
	}
	for name, body := range cases {
		source := "tbc_sms"
		if name[:3] == "bog" {
			source = "bog_sms"
		}
		if _, err := ParseMessage(Message{Source: source, Body: body, ReceivedAt: received}); !errors.Is(err, ErrNotTransaction) {
			t.Errorf("%s: err = %v, want ErrNotTransaction", name, err)
		}
	}
}
