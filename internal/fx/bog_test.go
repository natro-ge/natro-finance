package fx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tuxa.ge/finance/internal/store"
)

// A foreign payment from a BoG GEL card converts at BoG's sell rate (a
// refund at its buy rate); other banks', and what BoG doesn't quote, at NBG's.
func TestFillMissingBOG(t *testing.T) {
	nbg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"date":"x","currencies":[{"code":"USD","quantity":1,"rate":2.6},{"code":"HUF","quantity":100,"rate":0.75}]}]`))
	}))
	defer nbg.Close()
	bog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/USD") {
			w.Write([]byte(`{"Buy":2.55,"Sell":2.65}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer bog.Close()
	NBGURL, BOGURL = nbg.URL+"/", bog.URL+"/"

	ctx := context.Background()
	db, err := store.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	bogGEL, _, _ := store.EnsureAccount(ctx, db, "BOG", "GE••BG••••0001", "GEL")
	tbcGEL, _, _ := store.EnsureAccount(ctx, db, "TBC", "GE••TB••••0001", "GEL")
	today := time.Now().In(store.Tbilisi).Format(store.DateLayout)
	add := func(acc int64, amt int64, ccy string) {
		tx := store.Transaction{AccountID: acc, OccurredAt: today + "T12:00:00", AmountMinor: amt, Currency: ccy,
			Type: store.TypePurchase, Status: store.StatusPending}
		if err := store.InsertTransaction(ctx, db, &tx); err != nil {
			t.Fatal(err)
		}
	}
	add(bogGEL, -1000, "USD")  // 10 USD paid: 26.50 at BoG's sell
	add(bogGEL, 1001, "USD")   // 10.01 USD refunded: 25.53 at its buy
	add(tbcGEL, -1002, "USD")  // TBC: NBG, 26.05
	add(bogGEL, -10000, "HUF") // BoG doesn't quote it here: NBG, 0.75
	if n, err := New(db).FillMissing(ctx); err != nil || n != 4 {
		t.Fatalf("converted %d: %v", n, err)
	}
	want := map[int64]int64{-1000: -2650, 1001: 2553, -1002: -2605, -10000: -75}
	for amt, w := range want {
		var gel int64
		db.QueryRow(`SELECT amount_gel_minor FROM transactions WHERE amount_minor = ?`, amt).Scan(&gel)
		if gel != w {
			t.Errorf("%d: gel = %d, want %d", amt, gel, w)
		}
	}
	// Yesterday's stored rate stands in until today's is fetched.
	if r, ok, _ := BOGRate(ctx, db, "USD", time.Now().AddDate(0, 0, 2).Format(store.DateLayout), -1); !ok || r != 2.65 {
		t.Errorf("rate 2 days on = %v %v", r, ok)
	}
	if _, ok, _ := BOGRate(ctx, db, "USD", time.Now().AddDate(0, 0, 5).Format(store.DateLayout), -1); ok {
		t.Error("a rate 5 days old still counts")
	}
}
