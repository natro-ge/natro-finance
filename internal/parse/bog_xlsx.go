package parse

// Bank of Georgia statement export (.xlsx from internet banking), as seen in
// a real export (Oct 2026):
//
//   - sheet "დეტალები" (details): label/value rows with the holder, account
//     number, card, period, and opening/closing balances one line per currency
//   - sheet "ტრანზაქციები": columns თარიღი (posting date), დანიშნულება
//     (description) and one amount column per currency (GEL, USD, EUR, GBP)
//   - descriptions are "<kind> - key: value; key: value", e.g.
//     "გადახდა - თანხა: GEL21.71; ობიექტი: Spar, Kutaisi, …; MCC:5411;
//     თარიღი: 01/07/2026 14:10; ბარათის No: ****2567; …"
//     "ჩარიცხვა - თანხა: GBP95.95; გადმომრიცხავი: <sender>; ანგარიში: <IBAN> GBP; …"
//     "გადარიცხვა - თანხა: GEL20.00; მიმღები: <recipient>; ანგარიში: …"
//     "გადახდა - თანხა GBP6.51; ავტომატური კონვერტაცია, კურსი: 3.442"
func init() {
	register(profile{
		bank:   "BOG",
		source: "bog_xlsx",
		exact: map[string]field{
			"თარიღი":      fDate,
			"დანიშნულება": fDescription,
		},
	})
}
