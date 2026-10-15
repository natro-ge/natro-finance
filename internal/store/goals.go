package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Goal is a savings goal: a target amount, maybe by a date, followed by the
// balances of the accounts and hand-added items linked to it.
type Goal struct {
	ID          int64
	Name        string
	TargetMinor int64
	Currency    string
	TargetDate  string // YYYY-MM-DD, "" for none
	StartDate   string // YYYY-MM-DD: progress and pace count from the end of the day before
	Archived    bool
	Accounts    []int64
	Items       []int64
}

// Linked says whether an account (or, with item, a hand-added item) counts toward the goal.
func (g Goal) Linked(id int64, item bool) bool {
	list := g.Accounts
	if item {
		list = g.Items
	}
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

// Goals lists goals, active ones first by target date.
func Goals(ctx context.Context, q Querier, archived bool) ([]Goal, error) {
	where := `WHERE archived = 0`
	if archived {
		where = ``
	}
	rows, err := q.QueryContext(ctx, `SELECT id, name, target_minor, currency, COALESCE(target_date, ''), start_date, archived
		FROM goals `+where+` ORDER BY archived, target_date IS NULL, target_date, id`)
	if err != nil {
		return nil, err
	}
	var out []Goal
	for rows.Next() {
		var g Goal
		if err := rows.Scan(&g.ID, &g.Name, &g.TargetMinor, &g.Currency, &g.TargetDate, &g.StartDate, &g.Archived); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := loadGoalLinks(ctx, q, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func loadGoalLinks(ctx context.Context, q Querier, g *Goal) error {
	rows, err := q.QueryContext(ctx, `SELECT account_id, item_id FROM goal_links WHERE goal_id = ?`, g.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var acc, item sql.NullInt64
		if err := rows.Scan(&acc, &item); err != nil {
			return err
		}
		if acc.Valid {
			g.Accounts = append(g.Accounts, acc.Int64)
		} else {
			g.Items = append(g.Items, item.Int64)
		}
	}
	return rows.Err()
}

// GetGoal loads one goal with its links.
func GetGoal(ctx context.Context, q Querier, id int64) (Goal, error) {
	var g Goal
	err := q.QueryRowContext(ctx, `SELECT id, name, target_minor, currency, COALESCE(target_date, ''), start_date, archived
		FROM goals WHERE id = ?`, id).Scan(&g.ID, &g.Name, &g.TargetMinor, &g.Currency, &g.TargetDate, &g.StartDate, &g.Archived)
	if err != nil {
		return g, err
	}
	return g, loadGoalLinks(ctx, q, &g)
}

// SaveGoal creates a goal (ID 0) or updates one, replacing its links.
func SaveGoal(ctx context.Context, db *DB, g Goal) (int64, error) {
	g.Name = strings.TrimSpace(g.Name)
	switch {
	case g.Name == "":
		return 0, errors.New("a goal needs a name")
	case g.TargetMinor <= 0:
		return 0, errors.New("a goal needs a target amount")
	case len(g.Accounts)+len(g.Items) == 0:
		return 0, errors.New("link at least one account or item: the goal follows their balance")
	}
	if _, err := time.Parse(DateLayout, g.StartDate); err != nil {
		return 0, errors.New("the start date isn't a date")
	}
	var target any
	if g.TargetDate != "" {
		if _, err := time.Parse(DateLayout, g.TargetDate); err != nil {
			return 0, errors.New("the target date isn't a date")
		}
		if g.TargetDate <= g.StartDate {
			return 0, errors.New("the target date must come after the start")
		}
		target = g.TargetDate
	}
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		if g.ID == 0 {
			res, err := tx.ExecContext(ctx, `INSERT INTO goals (name, target_minor, currency, target_date, start_date)
				VALUES (?, ?, ?, ?, ?)`, g.Name, g.TargetMinor, g.Currency, target, g.StartDate)
			if err != nil {
				return err
			}
			if g.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		} else {
			res, err := tx.ExecContext(ctx, `UPDATE goals SET name = ?, target_minor = ?, currency = ?, target_date = ?,
				start_date = ? WHERE id = ?`, g.Name, g.TargetMinor, g.Currency, target, g.StartDate, g.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return sql.ErrNoRows
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM goal_links WHERE goal_id = ?`, g.ID); err != nil {
				return err
			}
		}
		for _, a := range g.Accounts {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO goal_links (goal_id, account_id) VALUES (?, ?)`, g.ID, a); err != nil {
				return err
			}
		}
		for _, it := range g.Items {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO goal_links (goal_id, item_id) VALUES (?, ?)`, g.ID, it); err != nil {
				return err
			}
		}
		return nil
	})
	return g.ID, err
}

// ArchiveGoal moves a goal out of the list (archived) or back.
func ArchiveGoal(ctx context.Context, q Querier, id int64, archived bool) error {
	_, err := q.ExecContext(ctx, `UPDATE goals SET archived = ? WHERE id = ?`, archived, id)
	return err
}

// DeleteGoal removes a goal and its links.
func DeleteGoal(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM goals WHERE id = ?`, id)
	return err
}
