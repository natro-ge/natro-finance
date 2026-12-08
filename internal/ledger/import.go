package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// ParserVersion is stored on raw_events so rows can be re-parsed after a
// parser fix.
const ParserVersion = 1

// ImportResult summarizes one statement import.
type ImportResult struct {
	ImportID        int64
	Bank            string
	Total           int
	New             int
	Matched         int // real-time pending transactions confirmed by the statement
	Duplicates      int // already imported earlier
	Failed          int // rows that could not be parsed
	Uncategorized   int
	InternalMarked  int
	AccountsCreated int
	StalePending    int
	GapsDropped     int // balance-check placeholders the statement's own rows replace
	Balances        int // end-of-day balances stored
	PeriodFrom      time.Time
	PeriodTo        time.Time
}

// PreviewRow is a statement row annotated with what importing it would do.
type PreviewRow struct {
	parse.Row
	Normalized string
	Category   string
	Duplicate  bool
	MatchesID  int64 // pending transaction it would confirm
}

// importKeys assigns each row a stable dedupe key. Identical rows within one
// file (two 2.50 coffees on the same day) get an occurrence suffix, which is
// the same in any later file covering that day.
func importKeys(rows []parse.Row) []string {
	seen := map[string]int{}
	keys := make([]string, len(rows))
	for i, r := range rows {
		var base string
		if r.Ref != "" {
			base = "r|" + r.Ref + "|" + strconv.FormatInt(r.Amount, 10)
		} else {
			bal := ""
			if r.Balance != nil {
				bal = strconv.FormatInt(*r.Balance, 10)
			}
			base = "h|" + r.Date.Format(store.TimeLayout) + "|" + strconv.FormatInt(r.Amount, 10) + "|" + r.Currency +
				"|" + r.Description + "|" + r.Counterparty + "|" + bal
		}
		scope := r.AccountIBAN + "|" + r.Currency + "|" + base
		n := seen[scope]
		seen[scope] = n + 1
		sum := sha256.Sum256([]byte(base))
		keys[i] = hex.EncodeToString(sum[:10]) + "#" + strconv.Itoa(n)
	}
	return keys
}

func rowToTx(r parse.Row, accountID int64, key string) store.Transaction {
	t := store.Transaction{
		AccountID:           accountID,
		OccurredAt:          store.FormatTime(r.Date),
		AmountMinor:         r.Amount,
		Currency:            r.Currency,
		Type:                r.Type,
		Description:         r.Description,
		MerchantRaw:         r.Merchant,
		Counterparty:        r.Counterparty,
		CounterpartyAccount: r.CounterpartyAccount,
		Status:              store.StatusConfirmed,
		Sources:             store.SourceStatement,
		ImportKey:           sql.NullString{String: key, Valid: true},
		CardLast4:           r.CardLast4,
		MCC:                 r.MCC,
	}
	if !r.PostedDate.IsZero() {
		t.PostedAt = sql.NullString{String: store.FormatTime(r.PostedDate), Valid: true}
	}
	if r.Ref != "" {
		t.StatementRef = sql.NullString{String: r.Ref, Valid: true}
	}
	if r.Balance != nil {
		t.BalanceAfterMinor = sql.NullInt64{Int64: *r.Balance, Valid: true}
	}
	if r.OriginalCurrency != "" {
		t.OriginalAmountMinor = sql.NullInt64{Int64: r.OriginalAmount, Valid: true}
		t.OriginalCurrency = sql.NullString{String: r.OriginalCurrency, Valid: true}
	}
	if r.Currency == "GEL" {
		t.AmountGELMinor = sql.NullInt64{Int64: r.Amount, Valid: true}
		t.FXRate = sql.NullFloat64{Float64: 1, Valid: true}
	}
	return t
}

// lookupAccount finds an existing account without creating one.
func lookupAccount(ctx context.Context, q store.Querier, bank, iban, ccy string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM accounts WHERE bank = ? AND iban_masked = ? AND currency = ?`,
		bank, iban, ccy).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func keyExists(ctx context.Context, q store.Querier, accountID int64, key string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM transactions WHERE account_id = ? AND import_key = ?`,
		accountID, key).Scan(&n)
	return n > 0, err
}

// Preview reports what Import would do, without writing anything.
func Preview(ctx context.Context, db *store.DB, st *parse.Statement) ([]PreviewRow, error) {
	eng, err := categorize.Load(ctx, db)
	if err != nil {
		return nil, err
	}
	cats, err := store.Categories(ctx, db)
	if err != nil {
		return nil, err
	}
	catName := map[int64]string{}
	for _, c := range cats {
		catName[c.ID] = c.Name
	}
	keys := importKeys(st.Rows)
	out := make([]PreviewRow, len(st.Rows))
	for i, r := range st.Rows {
		pr := PreviewRow{Row: r}
		if r.Merchant != "" {
			pr.Normalized = categorize.Normalize(r.Merchant)
		}
		accID, err := lookupAccount(ctx, db, st.Bank, r.AccountIBAN, r.Currency)
		if err != nil {
			return nil, err
		}
		if accID != 0 {
			if pr.Duplicate, err = keyExists(ctx, db, accID, keys[i]); err != nil {
				return nil, err
			}
			if !pr.Duplicate {
				t := rowToTx(r, accID, keys[i])
				if pr.MatchesID, err = findPendingMatch(ctx, db, &t, nil); err != nil {
					return nil, err
				}
			}
		}
		res := eng.Categorize(categorize.Input{Merchant: pr.Normalized, Description: r.Description,
			Counterparty: r.Counterparty, Type: r.Type, Amount: r.Amount, MCC: r.MCC})
		pr.Category = catName[res.CategoryID]
		out[i] = pr
	}
	return out, nil
}

type rawBody struct {
	File  string            `json:"file"`
	Sheet string            `json:"sheet"`
	Line  int               `json:"line"`
	Cells map[string]string `json:"cells"`
}

// closingTime is when a closing balance applies: the end of the statement's
// last day. Rows carry the card time, but the balance follows booking, so a
// payment made late on one day and booked the next is in it.
func closingTime(last, periodTo time.Time) string {
	if periodTo.After(last) {
		last = periodTo
	}
	return last.In(store.Tbilisi).Format(store.DateLayout) + "T23:59:59"
}

// Import writes a parsed statement into the ledger in one database transaction.
func Import(ctx context.Context, db *store.DB, st *parse.Statement) (ImportResult, error) {
	res := ImportResult{Bank: st.Bank, Total: len(st.Rows) + len(st.Errors), Failed: len(st.Errors),
		PeriodFrom: st.PeriodFrom, PeriodTo: st.PeriodTo}
	keys := importKeys(st.Rows)
	now := store.FormatTime(time.Now())

	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		// The account holder named on the statement is the owner: transfers
		// to and from that name are own transfers.
		if _, err := store.AddOwnerNames(ctx, tx, st.OwnerNames); err != nil {
			return err
		}
		touched := map[int64]bool{}
		claimed := map[int64]bool{} // pending transactions already matched in this file
		for i, r := range st.Rows {
			accID, created, err := store.EnsureAccount(ctx, tx, st.Bank, r.AccountIBAN, r.Currency)
			if err != nil {
				return err
			}
			if created {
				res.AccountsCreated++
			}
			touched[accID] = true
			if err := learnCards(ctx, tx, accID, r.CardLast4); err != nil {
				return err
			}
			dup, err := keyExists(ctx, tx, accID, keys[i])
			if err != nil {
				return err
			}
			if dup {
				res.Duplicates++
				continue
			}

			t := rowToTx(r, accID, keys[i])
			matchID, err := findPendingMatch(ctx, tx, &t, claimed)
			if err != nil {
				return err
			}
			if matchID != 0 {
				claimed[matchID] = true
				if err := confirmPending(ctx, tx, matchID, &t); err != nil {
					return err
				}
				if err := categorizeConfirmed(ctx, tx, eng, matchID); err != nil {
					return err
				}
				t.ID = matchID
				res.Matched++
			} else {
				if err := applyCategory(ctx, tx, eng, &t); err != nil {
					return err
				}
				if err := store.InsertTransaction(ctx, tx, &t); err != nil {
					return fmt.Errorf("row %s:%d: %w", r.Sheet, r.Line, err)
				}
				res.New++
				if !t.CategoryID.Valid {
					res.Uncategorized++
				}
			}

			body, _ := json.Marshal(rawBody{File: st.Filename, Sheet: r.Sheet, Line: r.Line, Cells: r.Raw})
			if _, err := tx.ExecContext(ctx, `INSERT INTO raw_events (client_event_id, received_at, source,
				sender_or_package, body, parse_status, parser_version, transaction_id)
				VALUES (?, ?, ?, ?, ?, 'parsed', ?, ?) ON CONFLICT (client_event_id) DO NOTHING`,
				fmt.Sprintf("stmt:%d:%s", accID, keys[i]), now, st.Source, st.Filename, string(body),
				ParserVersion, t.ID); err != nil {
				return err
			}
		}

		// Rows no parser could read are kept (masked), with the reason, so a
		// parser fix can be checked against them.
		for _, e := range st.Errors {
			cells, _ := json.Marshal(e.Raw)
			sum := sha256.Sum256(append([]byte(e.Sheet+"|"), cells...))
			body, _ := json.Marshal(rawBody{File: st.Filename, Sheet: e.Sheet, Line: e.Line, Cells: e.Raw})
			if _, err := tx.ExecContext(ctx, `INSERT INTO raw_events (client_event_id, received_at, source,
				sender_or_package, body, parse_status, parser_version, error) VALUES (?, ?, ?, ?, ?, 'failed', ?, ?)
				ON CONFLICT (client_event_id) DO UPDATE SET error = excluded.error, received_at = excluded.received_at`,
				"stmt-failed:"+st.Bank+":"+hex.EncodeToString(sum[:10]), now, st.Source, st.Filename, string(body),
				ParserVersion, e.Err); err != nil {
				return err
			}
		}

		// End-of-day balances inside the statement: an account in a currency
		// the statement never used isn't created for a zero balance.
		for _, b := range st.Balances {
			accID, err := lookupAccount(ctx, tx, st.Bank, b.AccountIBAN, b.Currency)
			if err != nil {
				return err
			}
			if accID == 0 && b.Minor != 0 {
				if accID, _, err = store.EnsureAccount(ctx, tx, st.Bank, b.AccountIBAN, b.Currency); err != nil {
					return err
				}
			}
			if accID == 0 {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO balance_snapshots (account_id, at, balance_minor, source)
				VALUES (?, ?, ?, 'statement')`, accID, b.At.In(store.Tbilisi).Format(store.DateLayout)+"T23:59:59", b.Minor); err != nil {
				return err
			}
			res.Balances++
		}

		for _, b := range st.Closing {
			accID, _, err := store.EnsureAccount(ctx, tx, st.Bank, b.AccountIBAN, b.Currency)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO balance_snapshots (account_id, at, balance_minor, source)
				VALUES (?, ?, ?, 'statement')`, accID, closingTime(b.At, st.PeriodTo), b.Minor); err != nil {
				return err
			}
		}

		for accID := range touched {
			n, err := flagStalePending(ctx, tx, accID, st.PeriodFrom, st.PeriodTo)
			if err != nil {
				return err
			}
			res.StalePending += n
			if n, err = dropCoveredGaps(ctx, tx, accID, st.PeriodFrom, st.PeriodTo); err != nil {
				return err
			}
			res.GapsDropped += n
		}
		// Captures no row confirmed (a payment seen by SMS, push and Google
		// Wallet, a USD payment captured on the GEL account) but that a row
		// describes become that row.
		if _, err := foldLateCaptures(ctx, tx, eng); err != nil {
			return err
		}

		if !st.PeriodFrom.IsZero() {
			n, err := detectTransfers(ctx, tx, eng, st.PeriodFrom, st.PeriodTo)
			if err != nil {
				return err
			}
			res.InternalMarked = n
		}
		if _, err := applySalaryAccounts(ctx, tx, eng); err != nil {
			return err
		}

		var from, to any
		if !st.PeriodFrom.IsZero() {
			from, to = st.PeriodFrom.Format(store.DateLayout), st.PeriodTo.Format(store.DateLayout)
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO imports (filename, bank, period_from, period_to, rows_total, rows_new,
			rows_matched, rows_dupe, rows_failed) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			st.Filename, st.Bank, from, to, res.Total, res.New, res.Matched, res.Duplicates, res.Failed)
		if err != nil {
			return err
		}
		res.ImportID, err = r.LastInsertId()
		return err
	})
	return res, err
}
