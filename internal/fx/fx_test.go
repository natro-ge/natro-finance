package fx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"tuxa.ge/finance/internal/store"
)

func TestFillMissing(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Write([]byte(`[{"date":"2026-10-01T00:00:00.000Z","currencies":[
			{"code":"USD","quantity":1,"rate":2.6047},
			{"code":"JPY","quantity":100,"rate":1.75}]}]`))
	}))
	defer srv.Close()
	NBGURL = srv.URL + "/"

	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acc, _, _ := store.EnsureAccount(ctx, db, "TBC", "GE••TB••••0001", "USD")
	for _, amt := range []int64{-1549, -1000} {
		tx := store.Transaction{AccountID: acc, OccurredAt: "2026-10-01T12:00:00", AmountMinor: amt, Currency: "USD",
			Type: store.TypePurchase, Status: store.StatusConfirmed}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
	}

	c := New(db)
	n, err := c.FillMissing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || calls.Load() != 1 {
		t.Fatalf("converted %d with %d calls", n, calls.Load())
	}
	var gel int64
	db.QueryRow(`SELECT amount_gel_minor FROM transactions WHERE amount_minor = -1549`).Scan(&gel)
	if gel != -4035 { // 15.49 × 2.6047 = 40.347
		t.Errorf("gel = %d", gel)
	}
	if r, _ := c.Rate(ctx, "2026-10-01", "JPY"); r != 0.0175 {
		t.Errorf("JPY per unit = %v", r)
	}
}
