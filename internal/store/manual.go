package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// ManualItem is something valued by hand for net worth (PLAN.md 7.8): an
// account the app doesn't import, a loan, savings elsewhere.
type ManualItem struct {
	ID       int64
	Name     string
	Kind     string // "asset" or "debt"
	Currency string
	Values   []ManualValue // oldest first
}

type ManualValue struct {
	Date  string // YYYY-MM-DD
	Minor int64  // positive, also for debts
}

// Latest is the newest value, if any.
func (m ManualItem) Latest() (ManualValue, bool) {
	if len(m.Values) == 0 {
		return ManualValue{}, false
	}
	return m.Values[len(m.Values)-1], true
}

// ValueOn is the newest value dated on or before date.
func (m ManualItem) ValueOn(date string) (ManualValue, bool) {
	var out ManualValue
	ok := false
	for _, v := range m.Values {
		if v.Date > date {
			break
		}
		out, ok = v, true
	}
	return out, ok
}

// Sign is +1 for assets and −1 for debts.
func (m ManualItem) Sign() int64 {
	if m.Kind == "debt" {
		return -1
	}
	return 1
}

func ManualItems(ctx context.Context, q Querier) ([]ManualItem, error) {
	rows, err := q.QueryContext(ctx, `SELECT i.id, i.name, i.kind, i.currency, v.date, v.value_minor
		FROM manual_items i LEFT JOIN manual_values v ON v.item_id = i.id
		ORDER BY i.kind, i.name, i.id, v.date`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ManualItem
	for rows.Next() {
		var m ManualItem
		var date sql.NullString
		var value sql.NullInt64
		if err := rows.Scan(&m.ID, &m.Name, &m.Kind, &m.Currency, &date, &value); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].ID != m.ID {
			out = append(out, m)
		}
		if date.Valid {
			last := &out[len(out)-1]
			last.Values = append(last.Values, ManualValue{date.String, value.Int64})
		}
	}
	return out, rows.Err()
}

// AddManualItem creates an item with its first value.
func AddManualItem(ctx context.Context, db *DB, name, kind, currency, date string, value int64) (int64, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("give it a name")
	}
	if kind != "asset" && kind != "debt" {
		return 0, errors.New("kind must be asset or debt")
	}
	var id int64
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO manual_items (name, kind, currency) VALUES (?, ?, ?)`,
			name, kind, strings.ToUpper(currency))
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return SetManualValue(ctx, tx, id, date, value)
	})
	return id, err
}

// SetManualValue records an item's value as of date (replacing one on the same date).
func SetManualValue(ctx context.Context, q Querier, itemID int64, date string, value int64) error {
	if value < 0 {
		return errors.New("enter a positive amount (debts are subtracted automatically)")
	}
	_, err := q.ExecContext(ctx, `INSERT INTO manual_values (item_id, date, value_minor) VALUES (?, ?, ?)
		ON CONFLICT (item_id, date) DO UPDATE SET value_minor = excluded.value_minor`, itemID, date, value)
	return err
}

func DeleteManualItem(ctx context.Context, db *DB, id int64) error {
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM manual_values WHERE item_id = ?`, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM manual_items WHERE id = ?`, id)
		return err
	})
}
