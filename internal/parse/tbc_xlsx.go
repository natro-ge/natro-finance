package parse

// TBC Bank statement export (.xlsx from internet banking), as seen in a real
// export (Oct 2026):
//
//   - sheet "Summary": bilingual label/value rows (account number, holder,
//     currency, period, starting/closing balance)
//   - one data sheet per account and currency, named "<IBAN>-<CCY>"
//   - row 1 Georgian headers, row 2 the same in English
//   - "თარიღი" is the posting date, "საბუთის თარიღი" (document date) the
//     transaction date
//   - card payments: "POS - MERCHANT, 12.00 GEL, Sep 1 2026 12:00AM, <TBC
//     category>, MCC: 5814, VISA, ••••0847"; "POS wallet - …" for Apple/Google Pay
//   - card rows carry the card-settlement account in the partner columns
func init() {
	register(profile{
		bank:   "TBC",
		source: "tbc_xlsx",
		exact: map[string]field{
			"საბუთის თარიღი": fDate,
			"document date": fDate,
			"თარიღი":        fPostedDate,
			"date":          fPostedDate,
			"დანიშნულება":   fDescription,
			"description":   fDescription,
			"დამატებითი ინფორმაცია": fNone, // "partner name, SWIFT, IBAN" — repeats the partner columns
			"additional information": fNone,
			"დამატებითი დანიშნულება": fAdditional,
			"additional description": fAdditional,
			"გასული თანხა":           fDebit,
			"paid out":               fDebit,
			"შემოსული თანხა":         fCredit,
			"paid in": fCredit,
			"ნაშთი":   fBalance,
			"balance": fBalance,
			"ტრანზაქციის ტიპი": fType,
			"type": fType,
			"პარტნიორის ანგარიში": fCounterpartyAccount,
			"partner's account": fCounterpartyAccount,
			"პარტნიორი":         fCounterparty,
			"partner":           fCounterparty,
			"ტრანზაქციის id":    fRef,
			"transaction id":    fRef,
			"საბუთის №":         fNone,
			"document number":   fNone,
			"ხარჯის ტიპი":       fNone, // charge details
			"charge details":    fNone,
			"გადასახადის გადამხდელის დასახელება": fNone, // taxpayer name
			"taxpayer name": fNone,
		},
	})
}
