package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"tuxa.ge/finance/internal/money"
)

// Splits book parts of one transaction to other categories than its own
// ("30 of the supermarket bill was household"). The transaction's category
// keeps what they leave; totals read the parts (the tx_parts view). With a
// payment also shared with people, every part counts only your share of it.

// Split is one part of a transaction booked to another category.
type Split struct {
	ID            int64
	TransactionID int64
	CategoryID    int64
	Minor         int64 // signed like the transaction, in its currency
	CategoryName  string
	CategoryIcon  string
}

// SplitsOf lists a transaction's splits, biggest first.
func SplitsOf(ctx context.Context, q Querier, txID int64) ([]Split, error) {
	rows, err := q.QueryContext(ctx, `SELECT s.id, s.transaction_id, s.category_id, s.amount_minor, c.name, c.icon
		FROM splits s JOIN categories c ON c.id = s.category_id
		WHERE s.transaction_id = ? ORDER BY abs(s.amount_minor) DESC, s.id`, txID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Split
	for rows.Next() {
		var s Split
		if err := rows.Scan(&s.ID, &s.TransactionID, &s.CategoryID, &s.Minor, &s.CategoryName, &s.CategoryIcon); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AddSplit books minor (positive, in the transaction's currency) of
// transaction txID to category catID, out of what its own category keeps.
// A category it's already split into gets the amount added.
func AddSplit(ctx context.Context, db *DB, txID, catID, minor int64) error {
	if minor <= 0 {
		return errors.New("the part needs an amount")
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		t, err := GetTransaction(ctx, tx, txID)
		if err != nil {
			return err
		}
		if t.AmountMinor == 0 {
			return errors.New("there's no amount to split yet")
		}
		if t.IsInternalTransfer {
			return errors.New("transfers between your own accounts aren't counted, so there's nothing to split")
		}
		if _, err := GetCategory(ctx, tx, catID); errors.Is(err, sql.ErrNoRows) {
			return errors.New("pick a category for the part")
		} else if err != nil {
			return err
		}
		if t.CategoryID.Valid && t.CategoryID.Int64 == catID {
			return errors.New("that's the transaction's own category already: pick another")
		}
		left := abs64(t.MainPart())
		if minor > left || (t.MainPart() < 0) != (t.AmountMinor < 0) {
			return fmt.Errorf("that's more than is left (%s)", money.FormatCurrency(left, t.Currency))
		}
		signed := minor
		if t.AmountMinor < 0 {
			signed = -minor
		}
		res, err := tx.ExecContext(ctx, `UPDATE splits SET amount_minor = amount_minor + ?
			WHERE id = (SELECT id FROM splits WHERE transaction_id = ? AND category_id = ? ORDER BY id LIMIT 1)`,
			signed, txID, catID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.ExecContext(ctx, `INSERT INTO splits (transaction_id, category_id, amount_minor) VALUES (?, ?, ?)`,
				txID, catID, signed); err != nil {
				return err
			}
		}
		return SyncSplits(ctx, tx, txID)
	})
}

// RemoveSplit deletes a split (its part goes back to the transaction's own
// category) and returns the transaction.
func RemoveSplit(ctx context.Context, db *DB, id int64) (int64, error) {
	var txID int64
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `DELETE FROM splits WHERE id = ? RETURNING transaction_id`, id).Scan(&txID); err != nil {
			return err
		}
		return SyncSplits(ctx, tx, txID)
	})
	return txID, err
}

// SyncSplits recomputes a transaction's split_minor from its splits.
func SyncSplits(ctx context.Context, q Querier, txID int64) error {
	_, err := q.ExecContext(ctx, `UPDATE transactions SET split_minor =
		(SELECT COALESCE(SUM(amount_minor), 0) FROM splits WHERE transaction_id = ?1) WHERE id = ?1`, txID)
	return err
}
