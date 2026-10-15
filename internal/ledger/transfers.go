package ledger

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// Own-transfer windows (PLAN.md section 7.5).
const (
	transferDays = 2
	fxPairDays   = 1
)

// DetectTransfers finds own transfers in [from, to] (plus a margin) and marks
// them internal. It returns how many transactions were newly marked.
func DetectTransfers(ctx context.Context, db *store.DB, from, to time.Time) (int, error) {
	var n int
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		if n, err = detectTransfers(ctx, tx, eng, from, to); err != nil {
			return err
		}
		_, err = applySalaryAccounts(ctx, tx, eng)
		return err
	})
	return n, err
}

type ownAccount struct {
	id   int64
	iban string
}

func detectTransfers(ctx context.Context, q store.Querier, eng *categorize.Engine, from, to time.Time) (int, error) {
	accounts, err := store.Accounts(ctx, q)
	if err != nil {
		return 0, err
	}
	ibanOf := map[int64]string{}
	ownIBAN := map[string]bool{}
	for _, a := range accounts {
		ibanOf[a.ID] = a.IBANMasked
		if a.IBANMasked != "" {
			ownIBAN[a.IBANMasked] = true
		}
	}
	owners, err := store.OwnerNames(ctx, q)
	if err != nil {
		return 0, err
	}
	isOwner := func(name string) bool {
		name = textutil.Fold(name)
		for _, o := range owners {
			if name != "" && (name == o || categorize.ContainsWord(name, o)) {
				return true
			}
		}
		return false
	}

	lo := store.FormatTime(from.AddDate(0, 0, -transferDays))
	hi := store.FormatTime(to.AddDate(0, 0, transferDays+1))
	// Candidates: not yet paired, and not something the user ruled on.
	cands, err := store.QueryTransactions(ctx, q, `occurred_at >= ? AND occurred_at < ?
		AND transfer_pair_id IS NULL AND internal_origin = 'auto'
		AND status IN `+store.CountedStatusSQL+`
		AND type IN ('transfer_in', 'transfer_out', 'fx_exchange', 'other')
		ORDER BY occurred_at, id`, lo, hi)
	if err != nil {
		return 0, err
	}
	// Money arriving from a salary account is income, even though that account is in the owner's name.
	salary, err := store.SalaryAccounts(ctx, q)
	if err != nil {
		return 0, err
	}
	kept := cands[:0]
	for _, c := range cands {
		if !(c.AmountMinor > 0 && salary[c.CounterpartyAccount]) {
			kept = append(kept, c)
		}
	}
	cands = kept

	marked := 0
	mark := func(t *store.Transaction, pair int64) error {
		wasInternal := t.IsInternalTransfer
		t.IsInternalTransfer = true
		catID := sql.NullInt64{Int64: eng.CategoryID(store.CatInternal), Valid: eng.CategoryID(store.CatInternal) != 0}
		origin := "transfer"
		if t.CategoryOrigin == "user" {
			catID, origin = t.CategoryID, "user"
		}
		var pairID sql.NullInt64
		if pair != 0 {
			pairID = sql.NullInt64{Int64: pair, Valid: true}
		}
		_, err := q.ExecContext(ctx, `UPDATE transactions SET is_internal_transfer = 1, transfer_pair_id = ?,
			category_id = ?, category_origin = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')
			WHERE id = ?`, pairID, catID, origin, t.ID)
		if err == nil && !wasInternal {
			marked++
		}
		return err
	}

	used := map[int64]bool{}
	byTime := func(t store.Transaction) time.Time {
		at, _ := store.ParseTime(t.OccurredAt)
		return at
	}

	// 1. Currency exchanges between own sub-accounts are always internal; pair the legs when possible.
	var fxOut, fxIn []*store.Transaction
	for i := range cands {
		c := &cands[i]
		if c.Type != store.TypeFX {
			continue
		}
		if c.AmountMinor < 0 {
			fxOut = append(fxOut, c)
		} else {
			fxIn = append(fxIn, c)
		}
	}
	for _, o := range fxOut {
		var best *store.Transaction
		bestGap := time.Duration(math.MaxInt64)
		for _, in := range fxIn {
			if used[in.ID] || in.Currency == o.Currency {
				continue
			}
			gap := absDur(byTime(*in).Sub(byTime(*o)))
			if gap <= fxPairDays*24*time.Hour && gap < bestGap && fxPlausible(*o, *in) {
				best, bestGap = in, gap
			}
		}
		if best != nil {
			used[o.ID], used[best.ID] = true, true
			if err := mark(o, best.ID); err != nil {
				return marked, err
			}
			if err := mark(best, o.ID); err != nil {
				return marked, err
			}
		}
	}
	for _, c := range append(fxOut, fxIn...) {
		if !used[c.ID] && !c.IsInternalTransfer {
			if err := mark(c, 0); err != nil {
				return marked, err
			}
		}
	}

	// 2. Transfers between own accounts: an outflow matched by an inflow of the
	//    same amount on another own account within ±2 days.
	var outs, ins []*store.Transaction
	for i := range cands {
		c := &cands[i]
		if c.Type == store.TypeFX || used[c.ID] {
			continue
		}
		if c.AmountMinor < 0 {
			outs = append(outs, c)
		} else {
			ins = append(ins, c)
		}
	}
	type pair struct {
		out, in *store.Transaction
		score   int
		gap     time.Duration
	}
	var pairs []pair
	for _, o := range outs {
		for _, in := range ins {
			if in.AccountID == o.AccountID {
				continue
			}
			if !sameValue(*o, *in) {
				continue
			}
			gap := absDur(byTime(*in).Sub(byTime(*o)))
			if gap > transferDays*24*time.Hour {
				continue
			}
			score, ok := transferScore(*o, *in, ibanOf, isOwner)
			if !ok {
				continue
			}
			pairs = append(pairs, pair{o, in, score, gap})
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].score != pairs[j].score {
			return pairs[i].score > pairs[j].score
		}
		return pairs[i].gap < pairs[j].gap
	})
	for _, p := range pairs {
		if used[p.out.ID] || used[p.in.ID] {
			continue
		}
		used[p.out.ID], used[p.in.ID] = true, true
		if err := mark(p.out, p.in.ID); err != nil {
			return marked, err
		}
		if err := mark(p.in, p.out.ID); err != nil {
			return marked, err
		}
	}

	// 3. One side only (the other account isn't imported yet, or isn't tracked):
	//    the counterparty is one of our own IBANs, or the owner by name.
	for _, c := range append(outs, ins...) {
		if used[c.ID] || c.IsInternalTransfer {
			continue
		}
		if c.Type != store.TypeTransferIn && c.Type != store.TypeTransferOut {
			continue
		}
		if (c.CounterpartyAccount != "" && ownIBAN[c.CounterpartyAccount] && c.CounterpartyAccount != ibanOf[c.AccountID]) ||
			isOwner(c.Counterparty) {
			if err := mark(c, 0); err != nil {
				return marked, err
			}
		}
	}
	// 4. ATM cash goes into the cash wallet, once it's on.
	return marked, syncCashLegs(ctx, q, eng)
}

// sameValue: equal amounts in the same currency, or GEL equivalents within 3%.
func sameValue(out, in store.Transaction) bool {
	if out.Currency == in.Currency {
		return -out.AmountMinor == in.AmountMinor
	}
	if out.AmountGELMinor.Valid && in.AmountGELMinor.Valid {
		a, b := float64(-out.AmountGELMinor.Int64), float64(in.AmountGELMinor.Int64)
		return a > 0 && math.Abs(a-b) <= 0.03*a
	}
	return false
}

// transferScore rates how sure we are that out/in are the two sides of one
// own transfer. ok=false when the details contradict it.
func transferScore(out, in store.Transaction, ibanOf map[int64]string, isOwner func(string) bool) (int, bool) {
	outIBAN, inIBAN := ibanOf[out.AccountID], ibanOf[in.AccountID]
	ownerNamed := isOwner(out.Counterparty) || isOwner(in.Counterparty)
	// A known counterparty account that isn't the other side rules the pair out,
	// unless the other party is the owner by name: card-to-card transfers show
	// a bank transit account instead of the real one.
	if !ownerNamed {
		if out.CounterpartyAccount != "" && inIBAN != "" && out.CounterpartyAccount != inIBAN {
			return 0, false
		}
		if in.CounterpartyAccount != "" && outIBAN != "" && in.CounterpartyAccount != outIBAN {
			return 0, false
		}
	}
	score := 1
	if (out.CounterpartyAccount != "" && out.CounterpartyAccount == inIBAN) ||
		(in.CounterpartyAccount != "" && in.CounterpartyAccount == outIBAN) {
		score = 3
	} else if ownerNamed {
		score = 2
	}
	// Generic "other" rows need real evidence, not just a matching amount.
	if (out.Type == store.TypeOther || in.Type == store.TypeOther) && score < 2 {
		return 0, false
	}
	return score, true
}

// fxPlausible checks the two legs of an exchange roughly agree in GEL (when known).
func fxPlausible(out, in store.Transaction) bool {
	if out.AmountGELMinor.Valid && in.AmountGELMinor.Valid {
		a, b := float64(-out.AmountGELMinor.Int64), float64(in.AmountGELMinor.Int64)
		return a > 0 && math.Abs(a-b) <= 0.05*a
	}
	return true
}

// SetInternal records the user's decision that a transaction is (or isn't) an
// own transfer. Unmarking also unpairs and re-categorizes its partner.
func SetInternal(ctx context.Context, db *store.DB, id int64, internal bool) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		t, err := store.GetTransaction(ctx, tx, id)
		if err != nil {
			return err
		}
		ids := []int64{t.ID}
		if !internal && t.TransferPairID.Valid {
			ids = append(ids, t.TransferPairID.Int64)
		}
		for _, tid := range ids {
			x, err := store.GetTransaction(ctx, tx, tid)
			if err != nil {
				return err
			}
			x.IsInternalTransfer = internal
			if !internal {
				x.TransferPairID = sql.NullInt64{}
				if x.CategoryOrigin == "transfer" {
					x.CategoryOrigin = "none"
				}
			} else if x.CategoryOrigin != "user" {
				x.CategoryOrigin = "none"
			}
			if err := applyCategory(ctx, tx, eng, &x); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE transactions SET is_internal_transfer = ?, internal_origin = 'user',
				transfer_pair_id = ?, category_id = ?, category_origin = ?, merchant_id = ?,
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
				x.IsInternalTransfer, x.TransferPairID, x.CategoryID, x.CategoryOrigin, x.MerchantID, x.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
