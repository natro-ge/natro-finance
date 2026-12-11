package ledger

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

// The cash wallet (FEATURES 1.13): an account per currency for the cash in
// your pocket. It starts with the first cash count. From then on an ATM
// withdrawal moves money into it (an own transfer, not spending), cash
// expenses come out of it, and each count books the difference to what the
// wallet expected: cash spent without logging it, or cash that came from
// somewhere.

// SettingCashSince holds when the first count started the wallet ("" = off).
const SettingCashSince = "cash_since"

// CashSince says when the wallet started ("" = not yet).
func CashSince(ctx context.Context, q store.Querier) (string, error) {
	return store.Setting(ctx, q, SettingCashSince)
}

// cashAccount returns the cash account for a currency, creating it.
func cashAccount(ctx context.Context, q store.Querier, ccy string) (int64, error) {
	id, created, err := store.EnsureAccount(ctx, q, "CASH", "", ccy)
	if err != nil || !created {
		return id, err
	}
	name := "Cash"
	if ccy != "GEL" {
		name += " " + ccy
	}
	_, err = q.ExecContext(ctx, `UPDATE accounts SET name = ?, type = 'cash' WHERE id = ?`, name, id)
	return id, err
}

// storedGEL converts an amount at the newest stored NBG rate on or before
// date (or the earliest after it); not valid when there's none yet, which
// fx.FillMissing fills in later.
func storedGEL(ctx context.Context, q store.Querier, ccy, date string, minor int64) (sql.NullInt64, sql.NullFloat64, error) {
	if ccy == "GEL" {
		return sql.NullInt64{Int64: minor, Valid: true}, sql.NullFloat64{Float64: 1, Valid: true}, nil
	}
	var rate float64
	err := q.QueryRowContext(ctx, `SELECT rate_to_gel FROM fx_rates WHERE currency = ?
		ORDER BY date > ?, CASE WHEN date > ? THEN date END, date DESC LIMIT 1`, ccy, date, date).Scan(&rate)
	if errors.Is(err, sql.ErrNoRows) {
		return sql.NullInt64{}, sql.NullFloat64{}, nil
	} else if err != nil {
		return sql.NullInt64{}, sql.NullFloat64{}, err
	}
	return sql.NullInt64{Int64: fx.ToGEL(minor, rate), Valid: true}, sql.NullFloat64{Float64: rate, Valid: true}, nil
}

// cardGEL is storedGEL for a payment from a bank account: a foreign payment
// from a BoG GEL card converts at BoG's own stored rate, which is what the
// card is charged (the statement later books the exact amount).
func cardGEL(ctx context.Context, q store.Querier, accID int64, ccy, date string, minor int64) (sql.NullInt64, sql.NullFloat64, error) {
	bog, err := fx.ChargedAtBOG(ctx, q, accID, ccy)
	if err != nil {
		return sql.NullInt64{}, sql.NullFloat64{}, err
	}
	if bog {
		rate, ok, err := fx.BOGRate(ctx, q, ccy, date, minor)
		if err != nil {
			return sql.NullInt64{}, sql.NullFloat64{}, err
		}
		if ok {
			return sql.NullInt64{Int64: fx.ToGEL(minor, rate), Valid: true}, sql.NullFloat64{Float64: rate, Valid: true}, nil
		}
	}
	return storedGEL(ctx, q, ccy, date, minor)
}

// insertCash books t on the cash account of its currency.
func insertCash(ctx context.Context, q store.Querier, t *store.Transaction) error {
	acc, err := cashAccount(ctx, q, t.Currency)
	if err != nil {
		return err
	}
	t.AccountID = acc
	if !t.AmountGELMinor.Valid {
		if t.AmountGELMinor, t.FXRate, err = storedGEL(ctx, q, t.Currency, t.OccurredAt[:10], t.AmountMinor); err != nil {
			return err
		}
	}
	if t.MerchantRaw != "" && !t.MerchantID.Valid {
		m, err := store.EnsureMerchant(ctx, q, categorize.Normalize(t.MerchantRaw))
		if err != nil {
			return err
		}
		t.MerchantID = sql.NullInt64{Int64: m.ID, Valid: true}
	}
	return store.InsertTransaction(ctx, q, t)
}

const cashAccountsSQL = `(SELECT id FROM accounts WHERE bank = 'CASH')`

// deleteTx removes a transaction the wallet booked, unpairing what points at it.
func deleteTx(ctx context.Context, q store.Querier, id int64) error {
	if _, err := q.ExecContext(ctx, `UPDATE transactions SET transfer_pair_id = NULL WHERE transfer_pair_id = ?`, id); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM transactions WHERE id = ?`, id)
	return err
}

// syncCashLegs keeps the wallet in step with ATM withdrawals made since it
// started: each one gets a matching amount of cash in the wallet (in the
// currency the ATM paid out) and both sides become an own transfer. Cash for
// a withdrawal that's gone, reversed, or that you marked as spending is
// taken out again.
func syncCashLegs(ctx context.Context, q store.Querier, eng *categorize.Engine) error {
	since, err := CashSince(ctx, q)
	if err != nil || since == "" {
		return err
	}
	legs, err := store.QueryTransactions(ctx, q, `account_id IN `+cashAccountsSQL+`
		AND (sources & ?) != 0 AND type = 'transfer_in' AND transfer_pair_id IS NOT NULL`, store.SourceCash)
	if err != nil {
		return err
	}
	legOf := map[int64]store.Transaction{}
	for _, l := range legs {
		legOf[l.TransferPairID.Int64] = l
	}
	atms, err := store.QueryTransactions(ctx, q, `type = 'atm_withdrawal' AND amount_minor < 0
		AND account_id NOT IN `+cashAccountsSQL+` AND occurred_at >= ?`, since)
	if err != nil {
		return err
	}
	internalCat := sql.NullInt64{Int64: eng.CategoryID(store.CatInternal), Valid: eng.CategoryID(store.CatInternal) != 0}
	for _, atm := range atms {
		leg, has := legOf[atm.ID]
		delete(legOf, atm.ID)
		counted := atm.Status == store.StatusPending || atm.Status == store.StatusConfirmed || atm.Status == store.StatusMissing
		spending := atm.InternalOrigin == "user" && !atm.IsInternalTransfer
		if !counted || spending {
			if has {
				if err := deleteTx(ctx, q, leg.ID); err != nil {
					return err
				}
			}
			continue
		}
		ccy, amount := atm.Currency, -atm.AmountMinor
		if atm.OriginalCurrency.Valid && atm.OriginalAmountMinor.Int64 > 0 && atm.OriginalCurrency.String != atm.Currency {
			ccy, amount = atm.OriginalCurrency.String, atm.OriginalAmountMinor.Int64
		}
		if has && leg.Currency == ccy {
			if leg.AmountMinor != amount || leg.OccurredAt != atm.OccurredAt {
				gel, rate, err := storedGEL(ctx, q, ccy, atm.OccurredAt[:10], amount)
				if err != nil {
					return err
				}
				if _, err := q.ExecContext(ctx, `UPDATE transactions SET amount_minor = ?, amount_gel_minor = ?, fx_rate = ?,
					occurred_at = ? WHERE id = ?`, amount, gel, rate, atm.OccurredAt, leg.ID); err != nil {
					return err
				}
			}
		} else {
			if has { // the ATM turned out to pay another currency
				if err := deleteTx(ctx, q, leg.ID); err != nil {
					return err
				}
			}
			leg = store.Transaction{OccurredAt: atm.OccurredAt, AmountMinor: amount, Currency: ccy, Type: store.TypeTransferIn,
				Description: "ATM withdrawal", Status: store.StatusConfirmed, IsInternalTransfer: true,
				TransferPairID: sql.NullInt64{Int64: atm.ID, Valid: true}, Sources: store.SourceCash,
				CategoryID: internalCat, CategoryOrigin: "transfer"}
			if err := insertCash(ctx, q, &leg); err != nil {
				return err
			}
		}
		if atm.IsInternalTransfer && atm.TransferPairID.Valid && atm.TransferPairID.Int64 == leg.ID {
			continue
		}
		cat, origin := internalCat, "transfer"
		if atm.CategoryOrigin == "user" {
			cat, origin = atm.CategoryID, "user"
		}
		if _, err := q.ExecContext(ctx, `UPDATE transactions SET is_internal_transfer = 1, transfer_pair_id = ?,
			category_id = ?, category_origin = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime')
			WHERE id = ?`, leg.ID, cat, origin, atm.ID); err != nil {
			return err
		}
	}
	// Cash for withdrawals no longer in the wallet's time (or deleted).
	for atmID, leg := range legOf {
		if err := deleteTx(ctx, q, leg.ID); err != nil {
			return err
		}
		atm, err := store.GetTransaction(ctx, q, atmID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		atm.IsInternalTransfer, atm.TransferPairID = false, sql.NullInt64{}
		if atm.CategoryOrigin != "user" {
			atm.CategoryOrigin = "none"
		}
		if err := applyCategory(ctx, q, eng, &atm); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `UPDATE transactions SET is_internal_transfer = 0, transfer_pair_id = NULL,
			category_id = ?, category_origin = ? WHERE id = ?`, atm.CategoryID, atm.CategoryOrigin, atm.ID); err != nil {
			return err
		}
	}
	return nil
}

// CashLine is what the wallet expects to hold in one currency.
type CashLine struct {
	AccountID int64
	Currency  string
	Expected  int64
	CountedAt string // the last count
}

// expectedCash is the balance of a cash account just after at: its last
// count before then plus everything since. ok is false before its first count.
func expectedCash(ctx context.Context, q store.Querier, acc int64, at string) (bal int64, countedAt string, ok bool, err error) {
	err = q.QueryRowContext(ctx, `SELECT at, balance_minor FROM balance_snapshots WHERE account_id = ? AND at <= ?
		ORDER BY at DESC LIMIT 1`, acc, at).Scan(&countedAt, &bal)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	} else if err != nil {
		return 0, "", false, err
	}
	var since int64
	err = q.QueryRowContext(ctx, `SELECT COALESCE(SUM(amount_minor), 0) FROM transactions
		WHERE account_id = ? AND status IN `+store.CountedStatusSQL+` AND occurred_at > ? AND occurred_at <= ?`,
		acc, countedAt, at).Scan(&since)
	return bal + since, countedAt, err == nil, err
}

// CashExpected lists what the wallet should hold now, per counted currency
// (GEL first).
func CashExpected(ctx context.Context, q store.Querier, now time.Time) ([]CashLine, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, currency FROM accounts WHERE bank = 'CASH'
		ORDER BY currency != 'GEL', currency`)
	if err != nil {
		return nil, err
	}
	type acc struct {
		id  int64
		ccy string
	}
	var accs []acc
	for rows.Next() {
		var a acc
		if err := rows.Scan(&a.id, &a.ccy); err != nil {
			rows.Close()
			return nil, err
		}
		accs = append(accs, a)
	}
	rows.Close()
	at := store.FormatTime(now)
	var out []CashLine
	for _, a := range accs {
		bal, countedAt, ok, err := expectedCash(ctx, q, a.id, at)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, CashLine{AccountID: a.id, Currency: a.ccy, Expected: bal, CountedAt: countedAt})
		}
	}
	return out, nil
}

// CashCount is what counting the cash in one currency did.
type CashCount struct {
	Started  bool  // this count started the wallet
	First    bool  // the first count in this currency: it just sets the balance
	Expected int64 // what the wallet expected
	Diff     int64 // counted − expected, booked as a transaction (TxID)
	TxID     int64
	At       string // the count's time
	Account  int64
}

// CountCash records how much cash you hold in a currency at at. The first
// count starts the wallet; later ones book the difference to what it expected.
func CountCash(ctx context.Context, db *store.DB, ccy string, counted int64, at time.Time) (CashCount, error) {
	ccy = strings.ToUpper(ccy)
	if counted < 0 {
		return CashCount{}, errors.New("cash can't be negative")
	}
	var res CashCount
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		since, err := CashSince(ctx, tx)
		if err != nil {
			return err
		}
		stamp := store.FormatTime(at)
		res.At = stamp
		if since == "" {
			if err := store.SetSetting(ctx, tx, SettingCashSince, stamp); err != nil {
				return err
			}
			res.Started, res.First = true, true
		}
		if res.Account, err = cashAccount(ctx, tx, ccy); err != nil {
			return err
		}
		expected, _, ok, err := expectedCash(ctx, tx, res.Account, stamp)
		if err != nil {
			return err
		}
		res.First = res.First || !ok
		if ok {
			res.Expected = expected
			res.Diff = counted - expected
		}
		if res.Diff != 0 {
			eng, err := categorize.Load(ctx, tx)
			if err != nil {
				return err
			}
			t := store.Transaction{OccurredAt: store.FormatTime(at.Add(-time.Second)), AmountMinor: res.Diff, Currency: ccy,
				Counterparty: "Cash count", Status: store.StatusConfirmed, Sources: store.SourceCash, CategoryOrigin: "type"}
			if res.Diff < 0 {
				t.Type, t.Description = store.TypePurchase, "Cash spent without logging it, found by counting"
				t.CategoryID = sql.NullInt64{Int64: eng.CategoryID(store.CatCash), Valid: eng.CategoryID(store.CatCash) != 0}
			} else {
				t.Type, t.Description = store.TypeTransferIn, "More cash than expected, found by counting"
				t.CategoryID = sql.NullInt64{Int64: eng.CategoryID(store.CatIncomeOther), Valid: eng.CategoryID(store.CatIncomeOther) != 0}
			}
			if err := insertCash(ctx, tx, &t); err != nil {
				return err
			}
			res.TxID = t.ID
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO balance_snapshots (account_id, at, balance_minor, source)
			VALUES (?, ?, ?, 'count')`, res.Account, stamp, counted); err != nil {
			return err
		}
		if !res.Started {
			return nil
		}
		// Withdrawals from the moment it started go into it.
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		return syncCashLegs(ctx, tx, eng)
	})
	return res, err
}

// UndoCashCount takes a count back: its difference, its balance, and the
// wallet itself if this count started it.
func UndoCashCount(ctx context.Context, db *store.DB, c CashCount) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if c.TxID != 0 {
			if err := deleteTx(ctx, tx, c.TxID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM balance_snapshots WHERE account_id = ? AND at = ? AND source = 'count'`,
			c.Account, c.At); err != nil {
			return err
		}
		if !c.Started {
			return nil
		}
		if err := store.SetSetting(ctx, tx, SettingCashSince, ""); err != nil {
			return err
		}
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		return unwindCashLegs(ctx, tx, eng)
	})
}

// unwindCashLegs takes every withdrawal back out of the wallet (it was
// switched off): they count as spending again.
func unwindCashLegs(ctx context.Context, q store.Querier, eng *categorize.Engine) error {
	legs, err := store.QueryTransactions(ctx, q, `account_id IN `+cashAccountsSQL+`
		AND (sources & ?) != 0 AND type = 'transfer_in' AND transfer_pair_id IS NOT NULL`, store.SourceCash)
	if err != nil {
		return err
	}
	for _, leg := range legs {
		if err := deleteTx(ctx, q, leg.ID); err != nil {
			return err
		}
		atm, err := store.GetTransaction(ctx, q, leg.TransferPairID.Int64)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		} else if err != nil {
			return err
		}
		atm.IsInternalTransfer, atm.TransferPairID = false, sql.NullInt64{}
		if atm.CategoryOrigin != "user" {
			atm.CategoryOrigin = "none"
		}
		if err := applyCategory(ctx, q, eng, &atm); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `UPDATE transactions SET is_internal_transfer = 0, transfer_pair_id = NULL,
			category_id = ?, category_origin = ? WHERE id = ?`, atm.CategoryID, atm.CategoryOrigin, atm.ID); err != nil {
			return err
		}
	}
	return nil
}

// AddCashExpense logs cash spent (amount > 0) in a currency. catID 0 lets
// the description pick the category ("taxi" → Taxi), as /add does. It
// returns the transaction and its category's name ("" = uncategorized).
func AddCashExpense(ctx context.Context, db *store.DB, ccy string, amount int64, desc string, catID int64, at time.Time) (int64, string, error) {
	if amount <= 0 {
		return 0, "", errors.New("the amount must be more than 0")
	}
	ccy = strings.ToUpper(ccy)
	desc = strings.TrimSpace(desc)
	var id int64
	var catName string
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		var err error
		if catID == 0 {
			if catID, catName, err = GuessCashCategory(ctx, tx, desc); err != nil {
				return err
			}
		} else {
			c, err := store.GetCategory(ctx, tx, catID)
			if err != nil {
				return err
			}
			catName = c.Name
		}
		t := store.Transaction{OccurredAt: store.FormatTime(at), AmountMinor: -amount, Currency: ccy,
			Type: store.TypePurchase, MerchantRaw: desc, Description: desc, Status: store.StatusConfirmed,
			Sources: store.SourceManual, CategoryID: sql.NullInt64{Int64: catID, Valid: catID != 0},
			CategoryOrigin: map[bool]string{true: "user", false: "none"}[catID != 0]}
		if err := insertCash(ctx, tx, &t); err != nil {
			return err
		}
		id = t.ID
		return nil
	})
	return id, catName, err
}

// GuessCashCategory matches the words of a cash expense to a spending
// category's name ("taxi" → Taxi), then to the rules.
func GuessCashCategory(ctx context.Context, q store.Querier, desc string) (int64, string, error) {
	if desc == "" {
		return 0, "", nil
	}
	cats, err := store.Categories(ctx, q)
	if err != nil {
		return 0, "", err
	}
	words := strings.Fields(textutil.Fold(desc))
	for _, cat := range cats {
		if cat.Kind != "expense" {
			continue
		}
		name := textutil.Fold(cat.Name)
		for _, w := range words {
			if len([]rune(w)) >= 3 && categorize.ContainsWord(name, w) {
				return cat.ID, cat.Name, nil
			}
		}
	}
	eng, err := categorize.Load(ctx, q)
	if err != nil {
		return 0, "", err
	}
	res := eng.Categorize(categorize.Input{Merchant: categorize.Normalize(desc), Description: desc, Type: store.TypePurchase})
	for _, cat := range cats {
		if cat.ID == res.CategoryID {
			return cat.ID, cat.Name, nil
		}
	}
	return 0, "", nil
}

// Describe says what a count did, in a sentence.
func (c CashCount) Describe(counted int64, ccy string) string {
	amt := money.FormatCurrency(counted, ccy)
	switch {
	case c.Started:
		return "Cash wallet started with " + amt + ". From now on ATM withdrawals go into it, and cash you spend comes out of it."
	case c.First:
		return "Cash in " + ccy + " set to " + amt + "."
	case c.Diff < 0:
		return "Counted " + amt + ", " + money.FormatCurrency(-c.Diff, ccy) + " less than expected: booked as cash spent without logging it."
	case c.Diff > 0:
		return "Counted " + amt + ", " + money.FormatCurrency(c.Diff, ccy) + " more than expected: booked as income."
	}
	return "Counted " + amt + ": exactly what the wallet expected."
}
