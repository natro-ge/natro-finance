package parse

// Bank of Georgia statement export (.xlsx from bankofgeorgia.ge / mBank).
//
// TODO(samples): the column names and description wording below are educated
// guesses. Replace them with what the real export contains once masked
// samples are in testdata/samples/bog/, and add golden tests.
func init() {
	register(profile{
		bank:   "BOG",
		source: "bog_xlsx",
		aliases: aliasTable{
			fDescription: {"ოპერაციის შინაარსი", "operation details"},
			fAmount:      {"თანხა", "amount"},
			fBalance:     {"ნაშთი", "balance"},
		},
	})
}
