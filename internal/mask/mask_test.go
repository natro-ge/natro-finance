package mask

import "testing"

func TestIBAN(t *testing.T) {
	cases := map[string]string{
		"GE29TB7894545082100008":      "GE••TB••••0008",
		"ge29 tb78 9454 5082 1000 08": "GE••TB••••0008",
		"GE60BG0000000123456789":      "GE••BG••••6789",
		"GE29TB7894545082100008GEL":   "GE••TB••••0008",
		"":                            "",
	}
	for in, want := range cases {
		if got := IBAN(in); got != want {
			t.Errorf("IBAN(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestText(t *testing.T) {
	cases := map[string]string{
		"Transfer to GE29TB7894545082100008GEL ok":      "Transfer to GE••TB••••0008 GEL ok",
		"POS NIKORA card 4169 7385 1234 5678 34.50":     "POS NIKORA card ••••5678 34.50",
		"card 4169********5678":                         "card ••••5678",
		"Already ****5678":                              "Already ****5678",
		"ID 01234567890 paid":                           "ID ••••••••••• paid",
		"call +995 555 12 34 56 now":                    "call 5•• •• •• •• now",
		"mail me@example.com":                           "mail •••@•••",
		"NIKORA 123 TBILISI 2026-10-01 14:32 34.50 GEL": "NIKORA 123 TBILISI 2026-10-01 14:32 34.50 GEL",
	}
	for in, want := range cases {
		if got := Text(in); got != want {
			t.Errorf("Text(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestCell(t *testing.T) {
	cases := map[string]string{
		"46266.604166666664":        "46266.604166666664", // date serial with time
		"34.5":                      "34.5",
		"01234567890":               "•••••••7890",
		"4169738512345678":          "••••••••••••5678",
		"GE29TB7894545082100008GEL": "GE••TB••••0008 GEL",
	}
	for in, want := range cases {
		if got := Cell(in); got != want {
			t.Errorf("Cell(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCardLast4(t *testing.T) {
	cases := map[string]string{
		"4169 7385 1234 5678": "5678",
		"****1234":            "1234",
		"MC GOLD ***9876":     "9876",
		"no card here":        "",
	}
	for in, want := range cases {
		if got := CardLast4(in); got != want {
			t.Errorf("CardLast4(%q) = %q, want %q", in, got, want)
		}
	}
}
