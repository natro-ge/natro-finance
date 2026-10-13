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

	n.LearnLabelled("ჩარიცხვა - თანხა: GBP95.95; გადმომრიცხავი: ბერიძე ნინო; ანგარიში: GE••BG••••6975 GBP; ბანკი: Bank Of Georgia")
	n.LearnLabelled("Transfer; Beneficiary: John Smith; Purpose: rent")
	n.LearnLabelled("მიმღები: შპს რაღაც კომპანია; ანგარიში: x") // a company: not a person
	if got := n.Replace("გადმომრიცხავი: ბერიძე ნინო; x"); got != "გადმომრიცხავი: PERSON-3; x" {
		t.Errorf("labelled georgian name = %q", got)
	}
	if got := n.Replace("to JOHN SMITH"); got != "to PERSON-4" {
		t.Errorf("labelled english name = %q", got)
	}
	n.LearnLabelled("ჩარიცხვა: 25.00 ლარი\nვისგან: ლაშა ბერიძე\n05.07.2024")
	if got := n.Replace("ვისგან: ლაშა ბერიძე"); got == "ვისგან: ლაშა ბერიძე" {
		t.Errorf("ვისგან label not learned: %q", got)
	}
	n.LearnLabelled("ბერიძე თამარ გირიცხავს თანხას: 10 ლარი")
	if got := n.Replace("ბერიძე თამარ გირიცხავს"); got == "ბერიძე თამარ გირიცხავს" {
		t.Errorf("'is sending you' name not learned: %q", got)
	}
	n.LearnLabelled("POS wallet - p/e ana kapanadze, 31.00 GEL, Sep 19 2026")
	if got := n.Replace("POS wallet - p/e ana kapanadze, 31.00 GEL"); got != "POS wallet - p/e PERSON-7, 31.00 GEL" {
		t.Errorf("sole trader = %q", got)
	}
	if got := n.Replace("შპს რაღაც კომპანია"); got != "შპს რაღაც კომპანია" {
		t.Errorf("company replaced = %q", got)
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
