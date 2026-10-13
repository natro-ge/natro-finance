package parse

// TBC Bank statement export (.xlsx from internet banking / mobile app).
//
// TODO(samples): the column names and description wording below are educated
// guesses. Replace them with what the real export contains once masked
// samples are in testdata/samples/tbc/, and add golden tests.
func init() {
	register(profile{
		bank:   "TBC",
		source: "tbc_xlsx",
		aliases: aliasTable{
			fDescription:         {"დანიშნულება", "description"},
			fAdditional:          {"დამატებითი ინფორმაცია", "additional information"},
			fDebit:               {"გასული თანხა", "paid out"},
			fCredit:              {"შემოსული თანხა", "paid in"},
			fCounterparty:        {"პარტნიორის დასახელება", "partner's name"},
			fCounterpartyAccount: {"პარტნიორის ანგარიში", "partner's account"},
		},
	})
}
