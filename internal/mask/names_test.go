package mask

import "testing"

func TestNames(t *testing.T) {
	n := NewNames()
	n.AddOwner("Giorgi Beridze")
	n.AddOwner("გიორგი ბერიძე")

	if got := n.Counterparty("NINO KAPANADZE"); got != "PERSON-1" {
		t.Errorf("person = %q", got)
	}
	if got := n.Counterparty("Nino  Kapanadze"); got != "PERSON-1" {
		t.Errorf("same person, different spacing/case = %q", got)
	}
	if got := n.Counterparty("შპს ნიკორა ტრეიდი"); got != "შპს ნიკორა ტრეიდი" {
		t.Errorf("company kept = %q", got)
	}
	if got := n.Counterparty("Employer LLC"); got != "Employer LLC" {
		t.Errorf("company kept = %q", got)
	}
	if got := n.Counterparty("ბექა ნიმუშაძე"); got != "PERSON-2" {
		t.Errorf("georgian person = %q", got)
	}

	cases := map[string]string{
		"Transfer to Nino Kapanadze for dinner": "Transfer to PERSON-1 for dinner",
		"KAPANADZE NINO":                        "PERSON-1",
		"გადარიცხვა - გიორგი ბერიძე":            "გადარიცხვა - ME",
		"გადარიცხვა - ბექა ნიმუშაძე, ხელფასი": "გადარიცხვა - PERSON-2, ხელფასი",
		"From GIORGI BERIDZE to own account":    "From ME to own account",
		"NINOKAPANADZE is not a separate word":  "NINOKAPANADZE is not a separate word",
		"POS - NIKORA 123 TBILISI":              "POS - NIKORA 123 TBILISI",
	}
	for in, want := range cases {
		if got := n.Replace(in); got != want {
			t.Errorf("Replace(%q) = %q, want %q", in, got, want)
		}
	}
}
