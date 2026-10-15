package ledger

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// Paying back shares: money that comes back from a person is booked as a
// repayment (neither income nor spending) and closes their shares.

// repaymentWindow is how long after a shared payment its repayment is looked for.
const repaymentWindow = 120 * 24 * time.Hour

// SettleShares marks shares as paid back by transaction repaymentID, which
// becomes a repayment.
func SettleShares(ctx context.Context, db *store.DB, shareIDs []int64, repaymentID int64) error {
	if len(shareIDs) == 0 {
		return errors.New("pick the shares this pays back")
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		t, err := store.GetTransaction(ctx, tx, repaymentID)
		if err != nil {
			return err
		}
		if t.AmountMinor <= 0 {
			return errors.New("a repayment is money coming in")
		}
		for _, id := range shareIDs {
			if err := store.SetShareStatus(ctx, tx, id, store.SharePaid, sql.NullInt64{Int64: repaymentID, Valid: true}, t.OccurredAt); err != nil {
				return err
			}
		}
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		catID := eng.CategoryID(store.CatRepayments)
		if catID == 0 {
			return nil // the category was renamed away by hand: leave the transaction as it is
		}
		_, err = tx.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = 'user',
			updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, catID, repaymentID)
		return err
	})
}

// SettleInCash marks shares as paid back in cash at at. With the cash wallet
// on, the cash goes into it (one repayment per currency).
func SettleInCash(ctx context.Context, db *store.DB, shareIDs []int64, at time.Time) error {
	if len(shareIDs) == 0 {
		return errors.New("pick the shares that were paid back")
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		since, err := store.Setting(ctx, tx, SettingCashSince)
		if err != nil {
			return err
		}
		stamp := store.FormatTime(at)
		perCcy := map[string][]store.Share{}
		var order []string
		for _, id := range shareIDs {
			s, err := store.GetShare(ctx, tx, id)
			if err != nil {
				return err
			}
			if s.Status != store.ShareOpen {
				continue
			}
			if since == "" || stamp < since {
				if err := store.SetShareStatus(ctx, tx, id, store.SharePaid, sql.NullInt64{}, stamp); err != nil {
					return err
				}
				continue
			}
			if perCcy[s.Currency] == nil {
				order = append(order, s.Currency)
			}
			perCcy[s.Currency] = append(perCcy[s.Currency], s)
		}
		if len(order) == 0 {
			return nil
		}
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		for _, ccy := range order {
			var sum int64
			var names []string
			for _, s := range perCcy[ccy] {
				sum += s.Minor
				if !containsFold(names, s.Person) {
					names = append(names, s.Person)
				}
			}
			cat := eng.CategoryID(store.CatRepayments)
			t := store.Transaction{OccurredAt: stamp, AmountMinor: sum, Currency: ccy, Type: store.TypeTransferIn,
				Description: "Paid back in cash", Counterparty: strings.Join(names, ", "), Status: store.StatusConfirmed,
				Sources: store.SourceCash, CategoryID: sql.NullInt64{Int64: cat, Valid: cat != 0}, CategoryOrigin: "user"}
			if err := insertCash(ctx, tx, &t); err != nil {
				return err
			}
			for _, s := range perCcy[ccy] {
				if err := store.SetShareStatus(ctx, tx, s.ID, store.SharePaid, sql.NullInt64{Int64: t.ID, Valid: true}, stamp); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// ForgiveShare drops a share: the whole payment is your spending again.
func ForgiveShare(ctx context.Context, db *store.DB, id int64, at time.Time) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if err := detachRepayment(ctx, tx, id); err != nil {
			return err
		}
		return store.SetShareStatus(ctx, tx, id, store.ShareForgiven, sql.NullInt64{}, store.FormatTime(at))
	})
}

// ReopenShare undoes paying back or forgiving a share.
func ReopenShare(ctx context.Context, db *store.DB, id int64) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if err := detachRepayment(ctx, tx, id); err != nil {
			return err
		}
		return store.SetShareStatus(ctx, tx, id, store.ShareOpen, sql.NullInt64{}, "")
	})
}

// RemoveShare deletes a share given by mistake, undoing its repayment.
func RemoveShare(ctx context.Context, db *store.DB, id int64) (int64, error) {
	if err := db.InTx(ctx, func(tx *sql.Tx) error { return detachRepayment(ctx, tx, id) }); err != nil {
		return 0, err
	}
	return store.DeleteShare(ctx, db, id)
}

// detachRepayment unlinks a share from the money that paid it back. A
// repayment that no longer pays anything back is categorized as usual again;
// cash put in the wallet for it is taken out.
func detachRepayment(ctx context.Context, tx *sql.Tx, shareID int64) error {
	s, err := store.GetShare(ctx, tx, shareID)
	if err != nil || !s.RepaidBy.Valid {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE shares SET repaid_by = NULL WHERE id = ?`, shareID); err != nil {
		return err
	}
	others, err := store.SharesRepaidBy(ctx, tx, s.RepaidBy.Int64)
	if err != nil || len(others) > 0 {
		return err
	}
	t, err := store.GetTransaction(ctx, tx, s.RepaidBy.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if t.Sources == store.SourceCash {
		return deleteTx(ctx, tx, t.ID)
	}
	eng, err := categorize.Load(ctx, tx)
	if err != nil {
		return err
	}
	t.CategoryOrigin = "none"
	if err := applyCategory(ctx, tx, eng, &t); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = ?, merchant_id = ? WHERE id = ?`,
		t.CategoryID, t.CategoryOrigin, t.MerchantID, t.ID)
	return err
}

// RepaymentCandidate is money that came in and may pay back someone's shares.
type RepaymentCandidate struct {
	store.TxView
	NameMatch bool
	Covers    []int64 // the shares its amount pays back exactly (none: no exact match)
	score     int
}

// RepaymentCandidates looks for incoming money that could pay back the open
// shares of one person: from someone whose name contains theirs, or of an
// amount equal to one share or all of them. Best matches first.
func RepaymentCandidates(ctx context.Context, q store.Querier, shares []store.Share, limit int) ([]RepaymentCandidate, error) {
	var open []store.Share
	for _, s := range shares {
		if s.Status == store.ShareOpen {
			open = append(open, s)
		}
	}
	if len(open) == 0 {
		return nil, nil
	}
	earliest := open[0].OccurredAt
	totals := map[string]int64{}
	for _, s := range open {
		if s.OccurredAt < earliest {
			earliest = s.OccurredAt
		}
		totals[s.Currency] += s.Minor
	}
	from, err := store.ParseTime(earliest)
	if err != nil {
		return nil, err
	}
	rows, _, err := store.ListTransactions(ctx, q, store.TxFilter{
		From: from.Format(store.DateLayout), To: from.Add(repaymentWindow).Format(store.DateLayout), Internal: "no", Limit: 2000})
	if err != nil {
		return nil, err
	}
	words := nameWords(open[0].Person)
	var out []RepaymentCandidate
	for _, t := range rows {
		if t.AmountMinor <= 0 || (t.Status != store.StatusConfirmed && t.Status != store.StatusPending) ||
			t.Type == store.TypeSalary || t.Type == store.TypeInterest || t.Type == store.TypeFX {
			continue
		}
		used, err := store.SharesRepaidBy(ctx, q, t.ID)
		if err != nil {
			return nil, err
		}
		if len(used) > 0 {
			continue
		}
		c := RepaymentCandidate{TxView: t, NameMatch: nameMatches(words, t.Counterparty+" "+t.Description)}
		if total, ok := totals[t.Currency]; ok && t.AmountMinor == total {
			for _, s := range open {
				if s.Currency == t.Currency {
					c.Covers = append(c.Covers, s.ID)
				}
			}
		} else {
			for _, s := range open {
				if s.Currency == t.Currency && s.Minor == t.AmountMinor {
					c.Covers = []int64{s.ID}
					break
				}
			}
		}
		if c.NameMatch {
			c.score += 2
		}
		if len(c.Covers) > 0 {
			c.score += 2
		}
		if c.score > 0 {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].OccurredAt < out[j].OccurredAt
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// Sure says the candidate both names the person and pays back exact shares.
func (c RepaymentCandidate) Sure() bool { return c.NameMatch && len(c.Covers) > 0 }

// nameWords are the parts of a person's name worth matching (3+ letters).
func nameWords(person string) []string {
	var out []string
	for _, w := range strings.Fields(textutil.Fold(person)) {
		if len([]rune(w)) >= 3 {
			out = append(out, w)
		}
	}
	return out
}

func nameMatches(words []string, text string) bool {
	text = textutil.Fold(text)
	for _, w := range words {
		if categorize.ContainsWord(text, w) {
			return true
		}
	}
	return false
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}
