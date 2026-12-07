package networth

import "testing"

// With no rate at all a foreign capture counts as nothing rather than as GEL.
func TestNoRateCountsNothing(t *testing.T) {
	if got := (rateTable{}).inAccount(txPoint{amount: -500, ccy: "XYZ", at: "2026-10-02T10:00:00"}, "GEL"); got != 0 {
		t.Errorf("no rate = %d", got)
	}
}
