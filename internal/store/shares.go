package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"tuxa.ge/finance/internal/money"
)

// Shares: part of a payment someone else owes back. Open and paid shares
// aren't your spending (transactions.shared_minor), and open ones are money
// owed to you; a forgiven share counts as your spending again.

// Share statuses.
const (
	ShareOpen     = "open"
	SharePaid     = "paid"
	ShareForgiven = "forgiven"
)

// Share is a share with its payment's details.
type Share struct {
	ID            int64
	TransactionID int64
	Person        string
	Minor         int64 // positive, in the payment's currency
	Status        string
	RepaidBy      sql.NullInt64
	SettledAt     sql.NullString

	Currency     string // the payment's
	OccurredAt   string
	Payee        string
	PaymentMinor int64 // the whole payment (negative)
	GEL          int64 // the share in GEL, if the payment has a GEL amount
	InCash       bool  // paid back in cash
}

var shareSelect = `SELECT s.id, s.transaction_id, s.person, s.amount_minor, s.status, s.repaid_by, s.settled_at,
		t.currency, t.occurred_at, COALESCE(m.normalized_name, NULLIF(t.counterparty, ''), NULLIF(t.merchant_raw, ''), ''),
		t.amount_minor, COALESCE(t.amount_gel_minor * s.amount_minor / t.amount_minor, 0),
		s.status = 'paid' AND (s.repaid_by IS NULL OR EXISTS (SELECT 1 FROM transactions r
			WHERE r.id = s.repaid_by AND r.sources = ` + strconv.Itoa(SourceCash) + `))
	FROM shares s JOIN transactions t ON t.id = s.transaction_id LEFT JOIN merchants m ON m.id = t.merchant_id`

func scanShares(rows *sql.Rows) ([]Share, error) {
	defer rows.Close()
	var out []Share
	for rows.Next() {
		var s Share
		if err := rows.Scan(&s.ID, &s.TransactionID, &s.Person, &s.Minor, &s.Status, &s.RepaidBy, &s.SettledAt,
			&s.Currency, &s.OccurredAt, &s.Payee, &s.PaymentMinor, &s.GEL, &s.InCash); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SharesOf lists the shares of one payment.
func SharesOf(ctx context.Context, q Querier, txID int64) ([]Share, error) {
	rows, err := q.QueryContext(ctx, shareSelect+` WHERE s.transaction_id = ? ORDER BY s.id`, txID)
	if err != nil {
		return nil, err
	}
	return scanShares(rows)
}

// ListShares lists shares with a status ("" = all), newest payment first.
func ListShares(ctx context.Context, q Querier, status string) ([]Share, error) {
	where, args := ``, []any{}
	if status != "" {
		where, args = ` WHERE s.status = ?`, append(args, status)
	}
	rows, err := q.QueryContext(ctx, shareSelect+where+` ORDER BY t.occurred_at DESC, s.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	return scanShares(rows)
}

// GetShare loads one share.
func GetShare(ctx context.Context, q Querier, id int64) (Share, error) {
	rows, err := q.QueryContext(ctx, shareSelect+` WHERE s.id = ?`, id)
	if err != nil {
		return Share{}, err
	}
	out, err := scanShares(rows)
	if err != nil {
		return Share{}, err
	}
	if len(out) == 0 {
		return Share{}, sql.ErrNoRows
	}
	return out[0], nil
}

// SharesRepaidBy lists the shares a transaction paid back.
func SharesRepaidBy(ctx context.Context, q Querier, txID int64) ([]Share, error) {
	rows, err := q.QueryContext(ctx, shareSelect+` WHERE s.repaid_by = ? ORDER BY s.id`, txID)
	if err != nil {
		return nil, err
	}
	return scanShares(rows)
}

// People lists the names shares were given, most used first.
func People(ctx context.Context, q Querier) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT person FROM shares GROUP BY person ORDER BY COUNT(*) DESC, MAX(id) DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddShare records that person owes part of payment txID (in its currency).
func AddShare(ctx context.Context, db *DB, txID int64, person string, minor int64) (int64, error) {
	person = strings.Join(strings.Fields(person), " ")
	if person == "" {
		return 0, errors.New("whose share is it? Give a name")
	}
	if len([]rune(person)) > 40 {
		return 0, errors.New("that name is too long")
	}
	if minor <= 0 {
		return 0, errors.New("the share needs an amount")
	}
	var id int64
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		t, err := GetTransaction(ctx, tx, txID)
		if err != nil {
			return err
		}
		if t.AmountMinor >= 0 {
			return errors.New("only payments can be shared")
		}
		if minor > -t.AmountMinor-t.SharedMinor {
			return fmt.Errorf("that's more than is left of the payment (%s)", money.FormatCurrency(-t.AmountMinor-t.SharedMinor, t.Currency))
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO shares (transaction_id, person, amount_minor) VALUES (?, ?, ?)`, txID, person, minor)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return SyncShared(ctx, tx, txID)
	})
	return id, err
}

// DeleteShare removes a share (it was a mistake) and returns its payment.
func DeleteShare(ctx context.Context, db *DB, id int64) (int64, error) {
	var txID int64
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT transaction_id FROM shares WHERE id = ?`, id).Scan(&txID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM shares WHERE id = ?`, id); err != nil {
			return err
		}
		return SyncShared(ctx, tx, txID)
	})
	return txID, err
}

// SetShareStatus marks a share open, paid (by repaidBy, or in cash when it's
// not valid) or forgiven, as of at.
func SetShareStatus(ctx context.Context, q Querier, id int64, status string, repaidBy sql.NullInt64, at string) error {
	var settled sql.NullString
	if status != ShareOpen {
		settled = sql.NullString{String: at, Valid: true}
	} else {
		repaidBy = sql.NullInt64{}
	}
	var txID int64
	if err := q.QueryRowContext(ctx, `UPDATE shares SET status = ?, repaid_by = ?, settled_at = ? WHERE id = ?
		RETURNING transaction_id`, status, repaidBy, settled, id).Scan(&txID); err != nil {
		return err
	}
	return SyncShared(ctx, q, txID)
}

// SyncShared recomputes a payment's shared_minor from its shares.
func SyncShared(ctx context.Context, q Querier, txID int64) error {
	_, err := q.ExecContext(ctx, `UPDATE transactions SET shared_minor =
		(SELECT COALESCE(SUM(amount_minor), 0) FROM shares WHERE transaction_id = ?1 AND status != 'forgiven')
		WHERE id = ?1`, txID)
	return err
}

// PersonOwed is what one person owes, from their open shares.
type PersonOwed struct {
	Person string
	GEL    int64
	Shares []Share
}

// Owed groups open shares by person, biggest debt first.
func Owed(ctx context.Context, q Querier) ([]PersonOwed, int64, error) {
	open, err := ListShares(ctx, q, ShareOpen)
	if err != nil {
		return nil, 0, err
	}
	var out []PersonOwed
	idx := map[string]int{}
	var total int64
	for _, s := range open {
		key := strings.ToLower(s.Person)
		i, ok := idx[key]
		if !ok {
			i = len(out)
			idx[key] = i
			out = append(out, PersonOwed{Person: s.Person})
		}
		out[i].GEL += s.GEL
		out[i].Shares = append(out[i].Shares, s)
		total += s.GEL
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].GEL > out[j-1].GEL; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, total, nil
}
