package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Category editing (FEATURES 11.7, 11.8): rename, icon and colour, removing
// a category or merging it into another.

var (
	// ErrProtected is returned when removing a category the app books into.
	ErrProtected = errors.New("this category is used by the app itself: it can be renamed, not removed")
	// ErrNameTaken is returned when another category already has the name.
	ErrNameTaken = errors.New("another category already has that name: merge them instead")
)

// GetCategory loads one category.
func GetCategory(ctx context.Context, q Querier, id int64) (Category, error) {
	var c Category
	err := q.QueryRowContext(ctx, `SELECT id, name, parent_id, icon, kind, builtin FROM categories WHERE id = ?`, id).
		Scan(&c.ID, &c.Name, &c.ParentID, &c.Icon, &c.Kind, &c.Builtin)
	return c, err
}

// UpdateCategory renames a category and sets its stored icon (see JoinIcon).
func UpdateCategory(ctx context.Context, q Querier, id int64, name, icon string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("a category needs a name")
	}
	var other int64
	err := q.QueryRowContext(ctx, `SELECT id FROM categories WHERE name = ? AND id != ?`, name, id).Scan(&other)
	switch {
	case err == nil:
		return ErrNameTaken
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	res, err := q.ExecContext(ctx, `UPDATE categories SET name = ?, icon = ? WHERE id = ?`, name, icon, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// CategoryUse counts what refers to a category.
type CategoryUse struct {
	Transactions int
	Splits       int // parts of other transactions split into it
	Rules        int
	Budget       bool
}

// CategoryUses counts transactions, rules and budgets per category.
func CategoryUses(ctx context.Context, q Querier) (map[int64]CategoryUse, error) {
	out := map[int64]CategoryUse{}
	rows, err := q.QueryContext(ctx, `SELECT c.id,
			(SELECT COUNT(*) FROM transactions t WHERE t.category_id = c.id),
			(SELECT COUNT(*) FROM splits s WHERE s.category_id = c.id),
			(SELECT COUNT(*) FROM rules r WHERE r.category_id = c.id),
			EXISTS (SELECT 1 FROM budgets b WHERE b.category_id = c.id)
		FROM categories c`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var u CategoryUse
		if err := rows.Scan(&id, &u.Transactions, &u.Splits, &u.Rules, &u.Budget); err != nil {
			return nil, err
		}
		out[id] = u
	}
	return out, rows.Err()
}

// RemoveCategory deletes category id. With into > 0 it's a merge: its
// transactions, rules, merchants, recurring charges and (if into has none)
// budget move to into, which also takes over a built-in identity it doesn't
// have. With into = 0 they become uncategorized and its rules and budget go;
// re-run categorization afterwards so other rules can pick them up. Parts of
// payments split into it move to into, or (into = 0) go back to their
// payment's own category. It returns how many transactions it touched.
func RemoveCategory(ctx context.Context, db *DB, id, into int64) (int, error) {
	var moved int
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		c, err := GetCategory(ctx, tx, id)
		if err != nil {
			return err
		}
		if c.Protected() {
			return ErrProtected
		}
		var target sql.NullInt64
		if into > 0 {
			if into == id {
				return errors.New("pick another category to merge into")
			}
			t, err := GetCategory(ctx, tx, into)
			if errors.Is(err, sql.ErrNoRows) {
				return errors.New("the category to merge into doesn't exist")
			} else if err != nil {
				return err
			}
			if t.Kind != c.Kind {
				return fmt.Errorf("can't merge a %s category into a %s one", c.Kind, t.Kind)
			}
			target = sql.NullInt64{Int64: into, Valid: true}
			if c.Builtin != "" && t.Builtin == "" {
				// Free the identity first: it's unique.
				if _, err := tx.ExecContext(ctx, `UPDATE categories SET builtin = '' WHERE id = ?`, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `UPDATE categories SET builtin = ? WHERE id = ?`, c.Builtin, into); err != nil {
					return err
				}
			}
		}

		var res sql.Result
		if target.Valid {
			res, err = tx.ExecContext(ctx, `UPDATE transactions SET category_id = ?,
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE category_id = ?`, target, id)
		} else {
			res, err = tx.ExecContext(ctx, `UPDATE transactions SET category_id = NULL, category_origin = 'none',
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE category_id = ?`, id)
		}
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		moved = int(n)

		stmts := []string{
			`UPDATE splits SET category_id = ?1 WHERE category_id = ?2 AND ?1 IS NOT NULL`,
			`DELETE FROM splits WHERE category_id = ?2`,
			`UPDATE merchants SET category_id = ?1 WHERE category_id = ?2`,
			`UPDATE merchants SET ai_suggested_category_id = ?1 WHERE ai_suggested_category_id = ?2`,
			`UPDATE recurring SET category_id = ?1 WHERE category_id = ?2`,
			`UPDATE categories SET parent_id = NULL WHERE parent_id = ?2`,
		}
		if target.Valid {
			stmts = append(stmts,
				`UPDATE rules SET category_id = ?1 WHERE category_id = ?2`,
				`UPDATE budgets SET category_id = ?1 WHERE category_id = ?2
					AND NOT EXISTS (SELECT 1 FROM budgets WHERE category_id = ?1)`)
		} else {
			stmts = append(stmts, `DELETE FROM rules WHERE category_id = ?2`)
		}
		stmts = append(stmts, `DELETE FROM budgets WHERE category_id = ?2`, `DELETE FROM categories WHERE id = ?2`)
		for _, s := range stmts {
			if _, err := tx.ExecContext(ctx, s, target, id); err != nil {
				return fmt.Errorf("%s: %w", strings.Fields(s)[1], err)
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE transactions SET split_minor = (SELECT COALESCE(SUM(amount_minor), 0) FROM splits s
			WHERE s.transaction_id = transactions.id) WHERE split_minor != 0`)
		return err
	})
	return moved, err
}
