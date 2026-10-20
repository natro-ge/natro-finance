package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
)

// Tags cut across categories ("Batumi trip", "Wedding"): a transaction can
// carry any number. A tag exists while something carries it.

// Tag is a tag's identity.
type Tag struct {
	ID   int64
	Name string
}

func sortTags(tags []Tag) {
	sort.Slice(tags, func(i, j int) bool { return strings.ToLower(tags[i].Name) < strings.ToLower(tags[j].Name) })
}

// maxTagLen is the longest tag name, in characters.
const maxTagLen = 40

// CleanTag tidies a typed tag name: no leading "#", single spaces.
func CleanTag(name string) string {
	return strings.Join(strings.Fields(strings.TrimLeft(strings.TrimSpace(name), "#")), " ")
}

// SplitTagList reads tags typed as a comma-separated list, cleaned and
// without repeats.
func SplitTagList(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(s, ",") {
		if name := CleanTag(p); name != "" && !seen[strings.ToLower(name)] {
			seen[strings.ToLower(name)] = true
			out = append(out, name)
		}
	}
	return out
}

func checkTag(name string) error {
	if name == "" {
		return errors.New("a tag needs a name")
	}
	if len([]rune(name)) > maxTagLen {
		return errors.New("that tag is too long")
	}
	return nil
}

// CheckTags says what's wrong with tag names, if anything.
func CheckTags(names []string) error {
	for _, n := range names {
		if err := checkTag(CleanTag(n)); err != nil {
			return err
		}
	}
	return nil
}

// ensureTag returns the id of tag name, creating it if needed.
func ensureTag(ctx context.Context, q Querier, name string) (int64, error) {
	name = CleanTag(name)
	if err := checkTag(name); err != nil {
		return 0, err
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO tags (name) VALUES (?) ON CONFLICT (name) DO NOTHING`, name); err != nil {
		return 0, err
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ?`, name).Scan(&id)
	return id, err
}

// pruneTags deletes tags nothing carries any more.
func pruneTags(ctx context.Context, q Querier) error {
	_, err := q.ExecContext(ctx, `DELETE FROM tags WHERE id NOT IN (SELECT tag_id FROM transaction_tags)`)
	return err
}

// GetTag loads one tag.
func GetTag(ctx context.Context, q Querier, id int64) (Tag, error) {
	t := Tag{ID: id}
	err := q.QueryRowContext(ctx, `SELECT name FROM tags WHERE id = ?`, id).Scan(&t.Name)
	return t, err
}

// TagsOf lists a transaction's tags by name.
func TagsOf(ctx context.Context, q Querier, txID int64) ([]Tag, error) {
	rows, err := q.QueryContext(ctx, `SELECT g.id, g.name FROM transaction_tags tt JOIN tags g ON g.id = tt.tag_id
		WHERE tt.transaction_id = ? ORDER BY g.name`, txID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetTags gives a transaction exactly these tags (names), creating new ones.
func SetTags(ctx context.Context, db *DB, txID int64, names []string) error {
	if err := CheckTags(names); err != nil {
		return err
	}
	return db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM transaction_tags WHERE transaction_id = ?`, txID); err != nil {
			return err
		}
		for _, n := range names {
			id, err := ensureTag(ctx, tx, n)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO transaction_tags (transaction_id, tag_id) VALUES (?, ?)`, txID, id); err != nil {
				return err
			}
		}
		return pruneTags(ctx, tx)
	})
}

// TagMany adds tag name to transactions ids and returns how many didn't have it.
func TagMany(ctx context.Context, db *DB, ids []int64, name string) (int, error) {
	n := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		tagID, err := ensureTag(ctx, tx, name)
		if err != nil {
			return err
		}
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO transaction_tags (transaction_id, tag_id)
				SELECT id, ? FROM transactions WHERE id = ?`, tagID, id)
			if err != nil {
				return err
			}
			k, _ := res.RowsAffected()
			n += int(k)
		}
		return pruneTags(ctx, tx)
	})
	return n, err
}

// UntagMany takes tag name off transactions ids and returns how many had it.
func UntagMany(ctx context.Context, db *DB, ids []int64, name string) (int, error) {
	n := 0
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		for _, id := range ids {
			res, err := tx.ExecContext(ctx, `DELETE FROM transaction_tags WHERE transaction_id = ?
				AND tag_id = (SELECT id FROM tags WHERE name = ?)`, id, CleanTag(name))
			if err != nil {
				return err
			}
			k, _ := res.RowsAffected()
			n += int(k)
		}
		return pruneTags(ctx, tx)
	})
	return n, err
}

// RenameTag renames tag id. A name another tag already has merges the two;
// it returns the tag that remains.
func RenameTag(ctx context.Context, db *DB, id int64, name string) (int64, error) {
	name = CleanTag(name)
	if err := checkTag(name); err != nil {
		return 0, err
	}
	keep := id
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		if _, err := GetTag(ctx, tx, id); err != nil {
			return err
		}
		var other int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ? AND id != ?`, name, id).Scan(&other)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `UPDATE tags SET name = ? WHERE id = ?`, name, id)
			return err
		case err != nil:
			return err
		}
		keep = other
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO transaction_tags (transaction_id, tag_id)
			SELECT transaction_id, ? FROM transaction_tags WHERE tag_id = ?`, other, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
		return err
	})
	return keep, err
}

// DeleteTag takes a tag off every transaction.
func DeleteTag(ctx context.Context, q Querier, id int64) error {
	res, err := q.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// TagStat is a tag with what it carries.
type TagStat struct {
	Tag
	Count       int    // transactions
	Spent       int64  // counted spending, GEL minor
	First, Last string // the earliest and latest transaction
}

// TagStats lists every tag, the most recently used first.
func TagStats(ctx context.Context, q Querier) ([]TagStat, error) {
	rows, err := q.QueryContext(ctx, `SELECT g.id, g.name, COUNT(t.id), COALESCE(MIN(t.occurred_at), ''), COALESCE(MAX(t.occurred_at), ''),
			COALESCE((SELECT -SUM(`+partSQL+`)`+partsFrom+` JOIN transaction_tags x ON x.transaction_id = t.id
				WHERE x.tag_id = g.id AND `+countedSQL+` AND `+expenseSQL+`), 0)
		FROM tags g LEFT JOIN transaction_tags tt ON tt.tag_id = g.id LEFT JOIN transactions t ON t.id = tt.transaction_id
		GROUP BY g.id ORDER BY MAX(t.occurred_at) DESC NULLS LAST, g.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TagStat
	for rows.Next() {
		var s TagStat
		if err := rows.Scan(&s.ID, &s.Name, &s.Count, &s.First, &s.Last, &s.Spent); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// TagNames lists tag names alphabetically (for pickers).
func TagNames(ctx context.Context, q Querier) ([]Tag, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name FROM tags ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// TagSpan is the first and last day of a tag's transactions (zero times
// without any).
func TagSpan(ctx context.Context, q Querier, id int64) (first, last string, err error) {
	err = q.QueryRowContext(ctx, `SELECT COALESCE(MIN(t.occurred_at), ''), COALESCE(MAX(t.occurred_at), '')
		FROM transaction_tags tt JOIN transactions t ON t.id = tt.transaction_id WHERE tt.tag_id = ?`, id).Scan(&first, &last)
	return first, last, err
}
