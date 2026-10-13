package ai

import (
	"context"
	"log"
	"strings"
	"time"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/textutil"
)

const (
	batchSize     = 50
	minConfidence = 0.6
)

type suggester interface {
	Suggest(ctx context.Context, merchants, categories []string) ([]Suggestion, error)
}

// Worker finds merchants with uncategorized transactions that no rule, MCC
// or earlier answer covers, and asks for a suggestion once per merchant.
// Suggestions are applied with origin "ai" and wait for the user's
// confirmation (bot button or Rules page), which turns them into rules.
type Worker struct {
	DB *store.DB
	S  suggester
	// OnSuggested is told which transactions just got an AI category.
	OnSuggested func(ctx context.Context, txIDs []int64)

	wake chan struct{}
}

func NewWorker(db *store.DB, s suggester) *Worker {
	return &Worker{DB: db, S: s, wake: make(chan struct{}, 1)}
}

// Notify asks the worker to run soon (after an import).
func (w *Worker) Notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run works through new merchants every 10 minutes or when notified.
func (w *Worker) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		for {
			n, err := w.RunOnce(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("ai: %v", err)
				}
				break
			}
			if n < batchSize {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-t.C:
		}
	}
}

type candidate struct {
	id   int64
	name string // normalized, what gets sent
	raw  string // as on the statement: keeps markers like "p/e" that normalization drops
}

// RunOnce handles one batch and returns how many merchants it looked at.
func (w *Worker) RunOnce(ctx context.Context) (int, error) {
	rows, err := w.DB.QueryContext(ctx, `SELECT m.id, m.normalized_name,
			COALESCE((SELECT group_concat(DISTINCT t.merchant_raw) FROM transactions t WHERE t.merchant_id = m.id), '')
		FROM merchants m
		WHERE m.category_id IS NULL AND m.ai_suggested_category_id IS NULL AND m.ai_checked_at IS NULL
		  AND EXISTS (SELECT 1 FROM transactions t WHERE t.merchant_id = m.id
		              AND t.category_id IS NULL AND t.is_internal_transfer = 0)
		ORDER BY m.id LIMIT ?`, batchSize)
	if err != nil {
		return 0, err
	}
	var cands []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.name, &c.raw); err != nil {
			rows.Close()
			return 0, err
		}
		cands = append(cands, c)
	}
	rows.Close()
	if len(cands) == 0 {
		return 0, nil
	}

	people, err := w.personFilter(ctx)
	if err != nil {
		return 0, err
	}
	var send []candidate
	for _, c := range cands {
		people.LearnLabelled(c.raw) // sole traders: "p/e <name>"
		if people.Leaks(c.name) || people.Leaks(c.raw) {
			continue // looks like a person's name: never sent
		}
		send = append(send, c)
	}

	now := store.FormatTime(time.Now())
	checked := func(ids []candidate) error {
		for _, c := range ids {
			if _, err := w.DB.ExecContext(ctx, `UPDATE merchants SET ai_checked_at = ? WHERE id = ?`, now, c.id); err != nil {
				return err
			}
		}
		return nil
	}
	if len(send) == 0 {
		return len(cands), checked(cands)
	}

	cats, err := store.Categories(ctx, w.DB)
	if err != nil {
		return 0, err
	}
	var names []string
	catByName := map[string]int64{}
	for _, c := range cats {
		if c.Kind == "expense" && c.Name != store.CatTransfersOut {
			names = append(names, c.Name)
			catByName[c.Name] = c.ID
		}
	}
	merchants := make([]string, len(send))
	byName := map[string]candidate{}
	for i, c := range send {
		merchants[i] = c.name
		byName[textutil.Fold(c.name)] = c
	}

	results, err := w.S.Suggest(ctx, merchants, names)
	if err != nil {
		return 0, err // merchants stay unchecked and are retried next run
	}
	var updated []int64
	for _, r := range results {
		c, ok := byName[textutil.Fold(strings.TrimSpace(r.Merchant))]
		catID := catByName[r.Category]
		if !ok || catID == 0 || r.Confidence < minConfidence {
			continue
		}
		if _, err := w.DB.ExecContext(ctx, `UPDATE merchants SET ai_suggested_category_id = ? WHERE id = ?`, catID, c.id); err != nil {
			return 0, err
		}
		ids, err := store.QueryTransactions(ctx, w.DB, `merchant_id = ? AND category_id IS NULL AND is_internal_transfer = 0`, c.id)
		if err != nil {
			return 0, err
		}
		for _, t := range ids {
			if _, err := w.DB.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = 'ai' WHERE id = ?`, catID, t.ID); err != nil {
				return 0, err
			}
			updated = append(updated, t.ID)
		}
	}
	if err := checked(cands); err != nil {
		return 0, err
	}
	if len(updated) > 0 && w.OnSuggested != nil {
		w.OnSuggested(ctx, updated)
	}
	return len(cands), nil
}

// personFilter knows the owner's names and every transfer counterparty, so
// merchants named after people are never sent to the API.
func (w *Worker) personFilter(ctx context.Context) (*mask.Names, error) {
	n := mask.NewNames()
	owners, err := store.OwnerNames(ctx, w.DB)
	if err != nil {
		return nil, err
	}
	for _, o := range owners {
		n.AddOwner(o)
	}
	rows, err := w.DB.QueryContext(ctx, `SELECT DISTINCT counterparty FROM transactions WHERE counterparty != ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cp string
		if err := rows.Scan(&cp); err != nil {
			return nil, err
		}
		if !mask.IsCompany(cp) {
			n.AddPerson(cp)
		}
	}
	return n, rows.Err()
}
