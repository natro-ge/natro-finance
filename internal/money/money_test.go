package money

import "testing"

func TestParse(t *testing.T) {
	cases := map[string]int64{
		"34.50":        3450,
		"-34.5":        -3450,
		"34.499999999": 3450,
		"1,234.56":     123456,
		"1 234,56":     123456,
		"1.234,56":     123456,
		"12,50":        1250,
		"1,234":        123400,
		"(12.00)":      -1200,
		"34.50-":       -3450,
		"GEL 34.50":    3450,
		"−7.10":        -710,
		"1.2E1":        1200,
		"0":            0,
	}
	for in, want := range cases {
		got, err := Parse(in)
		if err != nil {
			t.Errorf("Parse(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("Parse(%q) = %d, want %d", in, got, want)
		}
	}
	for _, bad := range []string{"", "abc", "--"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q): expected error", bad)
		}
	}
}

func TestFormat(t *testing.T) {
	cases := map[int64]string{
		0:          "0.00",
		5:          "0.05",
		3450:       "34.50",
		-3450:      "−34.50",
		123456789:  "1,234,567.89",
		-100000000: "−1,000,000.00",
	}
	for in, want := range cases {
		if got := Format(in); got != want {
			t.Errorf("Format(%d) = %q, want %q", in, got, want)
		}
	}
	if got := FormatCurrency(-3450, "GEL"); got != "−34.50 ₾" {
		t.Errorf("FormatCurrency = %q", got)
	}
	if got := Decimal(-3450); got != "-34.50" {
		t.Errorf("Decimal = %q", got)
	}
}
