package connect

// The connector's few writes, for things only a voice can catch ("I paid 20
// lari cash for a taxi"): a cash expense, a payment's category, a note, and
// undoing one of those within 10 minutes. A narrow door, not a write API: no
// deletes, no amounts of bank payments, nothing about accounts, devices or
// logins. It takes its own token (FINANCE_CONNECT_WRITE_TOKEN), so the read
// token can't write, and the write token reads nothing. Each write is kept in
// connect_actions with who made it.

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/money"
	"tuxa.ge/finance/internal/store"
)

// undoMinutes is how long a write can be put back.
const undoMinutes = 10

// actionBy is who the write token belongs to, as connect_actions says.
const actionBy = "Natro"

type actionOut struct {
	Transaction TxOut  `json:"transaction"` // the row as it is now
	Undo        int64  `json:"undo"`        // pass to /actions/undo within undo_until
	UndoUntil   string `json:"undo_until"`
	Said        string `json:"said"` // one line of what was done
}

type undoneOut struct {
	Transaction *TxOut `json:"transaction"` // null when the row is gone (an undone cash expense)
	Said        string `json:"said"`
}

type action func(r *request, body map[string]any) (any, error)

func (s *Server) actions(mux *http.ServeMux) {
	for name, act := range map[string]action{
		"cash":       cashAction,
		"categorize": categorizeAction,
		"note":       noteAction,
		"undo":       undoAction,
	} {
		mux.Handle("POST "+Prefix+"/actions/"+name, s.writer(act))
	}
}

// writer lets in only the write token, reads the JSON body and answers.
func (s *Server) writer(act action) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" || s.WriteToken == "" {
			http.NotFound(w, r)
			return
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(s.WriteToken)) != 1 {
			writeFailure(w, &failure{http.StatusUnauthorized, "token", "That isn't the connector's write token.", nil})
			return
		}
		body := map[string]any{}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
			writeFailure(w, badRequest("body", "The body is a JSON object."))
			return
		}
		s.serve(func(req *request) (any, error) { return act(req, body) })(w, r)
	})
}

func text(body map[string]any, name string) string {
	v, _ := body[name].(string)
	return strings.TrimSpace(v)
}

func number(body map[string]any, name string) int64 {
	switch v := body[name].(type) {
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	return 0
}

// row is a payment as the reads show it.
func (r *request) row(id int64) (TxOut, error) {
	t, err := store.GetTxView(r.ctx, r.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return TxOut{}, &failure{http.StatusNotFound, "not_found", fmt.Sprintf("There's no transaction %d.", id), nil}
	}
	if err != nil {
		return TxOut{}, err
	}
	return txOut(t), nil
}

// done keeps the write and answers with the row and its undo.
func (r *request) done(name string, txID int64, before any, said string) (any, error) {
	was, err := json.Marshal(before)
	if err != nil {
		return nil, err
	}
	res, err := r.db.ExecContext(r.ctx, `INSERT INTO connect_actions (at, by_who, action, tx_id, before) VALUES (?, ?, ?, ?, ?)`,
		store.FormatTime(r.now), actionBy, name, txID, string(was))
	if err != nil {
		return nil, err
	}
	undo, _ := res.LastInsertId()
	row, err := r.row(txID)
	if err != nil {
		return nil, err
	}
	until := r.now.Add(undoMinutes * time.Minute).Format(store.TimeLayout)
	return actionOut{Transaction: row, Undo: undo, UndoUntil: until, Said: said}, nil
}

// cashAction: {"amount": "20.00", "currency": "GEL", "what": "taxi", "category": "Taxi"} spends cash from the
// wallet. Category is optional: without it, it's guessed from what (as the bot's /add does).
func cashAction(r *request, body map[string]any) (any, error) {
	amount, err := money.Parse(text(body, "amount"))
	if err != nil || amount <= 0 {
		return nil, badRequest("amount", "amount is how much was paid, more than 0, as \"20.00\".")
	}
	currency := strings.ToUpper(text(body, "currency"))
	if currency == "" {
		currency = "GEL"
	}
	if currency != "GEL" && currency != "USD" && currency != "EUR" && currency != "GBP" {
		return nil, badRequest("currency", "Cash is kept in GEL, USD, EUR or GBP.", "GEL", "USD", "EUR", "GBP")
	}
	what := clean(text(body, "what"), 80)
	var category int64
	if name := text(body, "category"); name != "" {
		if category, err = store.CategoryIDByName(r.ctx, r.db, name); err != nil {
			return nil, categoryChoices(r, name)
		}
	}
	id, categoryName, err := ledger.AddCashExpense(r.ctx, r.db, currency, amount, what, category, r.now)
	if err != nil {
		return nil, err
	}
	if categoryName == "" {
		categoryName = "no category"
	}
	said := fmt.Sprintf("Added %s cash, %s (%s).", money.FormatCurrency(amount, currency), what, categoryName)
	return r.done("cash", id, nil, said)
}

func categoryChoices(r *request, name string) error {
	cats, err := store.Categories(r.ctx, r.db)
	if err != nil {
		return err
	}
	names := []string{}
	for _, c := range cats {
		names = append(names, c.Name)
	}
	return badRequest("category", fmt.Sprintf("There's no category %q.", clean(name, 60)), names...)
}

type categoryBefore struct {
	Category sql.NullInt64 `json:"category"`
	Origin   string        `json:"origin"`
	Rule     int64         `json:"rule"` // a rule this write made, deleted by undo
}

// categorizeAction: {"transaction_id": 123, "category": "Taxi", "rule": true} sets a payment's category; with rule,
// the merchant's later payments get it too.
func categorizeAction(r *request, body map[string]any) (any, error) {
	id := number(body, "transaction_id")
	t, err := store.GetTransaction(r.ctx, r.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &failure{http.StatusNotFound, "not_found", fmt.Sprintf("There's no transaction %d.", id), nil}
	}
	if err != nil {
		return nil, err
	}
	name := text(body, "category")
	category, err := store.CategoryIDByName(r.ctx, r.db, name)
	if err != nil {
		return nil, categoryChoices(r, name)
	}
	before := categoryBefore{Category: t.CategoryID, Origin: t.CategoryOrigin}
	if err := store.SetCategory(r.ctx, r.db, id, sql.NullInt64{Int64: category, Valid: true}, "user"); err != nil {
		return nil, err
	}
	said := fmt.Sprintf("Set to %s.", clean(name, 60))
	if rule, _ := body["rule"].(bool); rule && t.MerchantID.Valid {
		var merchant string
		var had int
		if err := r.db.QueryRowContext(r.ctx, `SELECT normalized_name FROM merchants WHERE id = ?`, t.MerchantID.Int64).Scan(&merchant); err != nil {
			return nil, err
		}
		if err := r.db.QueryRowContext(r.ctx, `SELECT COUNT(*) FROM rules WHERE field = 'merchant' AND match_type = 'equals' AND pattern = ? AND origin = 'user'`,
			merchant).Scan(&had); err != nil {
			return nil, err
		}
		ruleID, err := store.UpsertRule(r.ctx, r.db, store.Rule{Field: "merchant", MatchType: "equals", Pattern: merchant, CategoryID: category, Origin: "user"})
		if err != nil {
			return nil, err
		}
		if had == 0 {
			before.Rule = ruleID
		}
		said = fmt.Sprintf("Set to %s, and %s's next payments will be too.", clean(name, 60), clean(merchant, 60))
	}
	return r.done("categorize", id, before, said)
}

// noteAction: {"transaction_id": 123, "note": "Nino's birthday"} sets a payment's note ("" clears it).
func noteAction(r *request, body map[string]any) (any, error) {
	id := number(body, "transaction_id")
	t, err := store.GetTransaction(r.ctx, r.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &failure{http.StatusNotFound, "not_found", fmt.Sprintf("There's no transaction %d.", id), nil}
	}
	if err != nil {
		return nil, err
	}
	note := clean(text(body, "note"), 200)
	if _, err := r.db.ExecContext(r.ctx, `UPDATE transactions SET note = ? WHERE id = ?`, note, id); err != nil {
		return nil, err
	}
	return r.done("note", id, map[string]string{"note": t.Note}, "Noted.")
}

// undoAction: {"undo": 7} puts back what that write did, within 10 minutes of it.
func undoAction(r *request, body map[string]any) (any, error) {
	id := number(body, "undo")
	var at, name, before string
	var txID int64
	var undone bool
	err := r.db.QueryRowContext(r.ctx, `SELECT at, action, tx_id, before, undone FROM connect_actions WHERE id = ?`, id).
		Scan(&at, &name, &txID, &before, &undone)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, &failure{http.StatusNotFound, "not_found", "There's nothing with that undo.", nil}
	}
	if err != nil {
		return nil, err
	}
	when, err := store.ParseTime(at)
	if err != nil {
		return nil, err
	}
	if undone {
		return nil, badRequest("undone", "That was undone already.")
	}
	if r.now.Sub(when) > undoMinutes*time.Minute {
		return nil, badRequest("too_late", fmt.Sprintf("It can be undone for %d minutes; change it on the dashboard.", undoMinutes))
	}
	said := ""
	switch name {
	case "cash":
		if _, err := r.db.ExecContext(r.ctx, `DELETE FROM transactions WHERE id = ? AND sources = ?`, txID, store.SourceManual); err != nil {
			return nil, err
		}
		said = "The cash expense is gone."
	case "categorize":
		var was categoryBefore
		if err := json.Unmarshal([]byte(before), &was); err != nil {
			return nil, err
		}
		if err := store.SetCategory(r.ctx, r.db, txID, was.Category, was.Origin); err != nil {
			return nil, err
		}
		if was.Rule != 0 {
			if err := store.DeleteRule(r.ctx, r.db, was.Rule); err != nil {
				return nil, err
			}
		}
		said = "Its category is back as it was."
	case "note":
		var was map[string]string
		if err := json.Unmarshal([]byte(before), &was); err != nil {
			return nil, err
		}
		if _, err := r.db.ExecContext(r.ctx, `UPDATE transactions SET note = ? WHERE id = ?`, was["note"], txID); err != nil {
			return nil, err
		}
		said = "Its note is back as it was."
	}
	if _, err := r.db.ExecContext(r.ctx, `UPDATE connect_actions SET undone = 1 WHERE id = ?`, id); err != nil {
		return nil, err
	}
	out := undoneOut{Said: said}
	if name != "cash" {
		row, err := r.row(txID)
		if err != nil {
			return nil, err
		}
		out.Transaction = &row
	}
	return out, nil
}
