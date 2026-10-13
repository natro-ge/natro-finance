package parse

// Synthetic statements used by tests here and in other packages. They mimic
// the general shape of Georgian bank exports; they are NOT real formats.
// Golden tests against real (masked) exports live next to the samples in
// testdata/samples/ once those exist.

// FixtureTBC is a TBC-style sheet: header block, debit/credit columns, footer.
func FixtureTBC() []Sheet {
	return []Sheet{{Name: "Statement", Rows: [][]string{
		{"TBC Bank"},
		{"Account:", "GE29TB7894545082100008GEL"},
		{"Period:", "01.09.2026 - 30.09.2026"},
		{},
		{"Date", "Description", "Additional information", "Paid Out", "Paid In", "Balance", "Partner's name", "Partner's account", "Transaction ID"},
		{"01.09.2026 14:32", "POS - NIKORA 123, TBILISI, GE 34.50 GEL 01.09.2026 14:32 MCC:5411", "Card: ****1234", "34.50", "", "965.50", "", "", "T1"},
		{"02.09.2026", "Payment - Merchant: BOLT.EU/O/2310011520; Amount: 12.00 GEL", "", "12", "", "953.50", "", "", "T2"},
		{"03.09.2026", "POS - NETFLIX.COM LOS GATOS US 15.49 USD", "", "42.10", "", "911.40", "", "", "T3"},
		{"05.09.2026", "ATM withdrawal TBC ATM VAKE", "", "100.00", "", "811.40", "", "", "T4"},
		{"10.09.2026", "Transfer to own account", "", "200.00", "", "611.40", "Nikoloz Example", "GE60BG0000000123456789", "T5"},
		{"25.09.2026", "Salary September", "", "", "3,000.00", "3,611.40", "Employer LLC", "GE11TB0000000000000001", "T6"},
		{"28.09.2026", "Service fee", "", "2.00", "", "3,609.40", "", "", "T7"},
		{"Closing balance", "", "", "", "", "3,609.40"},
	}}}
}

// FixtureBOG is a BoG-style sheet in Georgian with a signed amount column.
func FixtureBOG() []Sheet {
	return []Sheet{{Name: "ამონაწერი", Rows: [][]string{
		{"საქართველოს ბანკი"},
		{"IBAN: GE60BG0000000123456789", "", "ვალუტა: GEL"},
		{},
		{"თარიღი", "ოპერაციის შინაარსი", "თანხა", "ნაშთი"},
		{"11.09.2026", "გადარიცხვა - Nikoloz Example", "200.00", "200.00"},
		{"12.09.2026", "გადახდა - SPAR 45 BATUMI 8.40 GEL", "-8.40", "191.60"},
		{"12.09.2026", "გადახდა - SPAR 45 BATUMI 8.40 GEL", "-8.40", "183.20"},
		{"13.09.2026", "კონვერტაცია GEL-USD", "-100.00", "83.20"},
		{"სულ", "", "91.60"},
	}}}
}
