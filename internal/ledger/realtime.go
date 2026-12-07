package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/categorize"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
)

// Merge window for the same purchase seen by several sources (PLAN.md 7.2).
const (
	mergeWindow       = 5 * time.Minute
	walletMatchWindow = 3 * time.Minute
)

// SourceBit maps a raw_events source to the transactions.sources bitmask.
func SourceBit(source string) int {
	switch source {
	case "tbc_sms":
		return store.SourceTBCSMS
	case "bog_sms":
		return store.SourceBOGSMS
	case "bog_push":
		return store.SourceBOGPush
	case "tbc_push":
		return store.SourceTBCPush
	case "gwallet":
		return store.SourceGWallet
	case "manual":
		return store.SourceManual
	}
	return 0
}

func sourceBank(source string) string {
	switch {
	case strings.HasPrefix(source, "tbc_"):
		return "TBC"
	case strings.HasPrefix(source, "bog_"):
		return "BOG"
	}
	return ""
}

// ErrUnknownAccount means a message couldn't be tied to an account (e.g. a
// card that no statement has shown yet).
var ErrUnknownAccount = errors.New("can't tell which account this is")

// RealtimeResult says what AddRealtime did.
type RealtimeResult struct {
	TxID    int64
	Created bool // false: merged into an existing transaction
}

// AddRealtime records an event from an SMS / notification: merged into the
// same purchase from another source, or a new pending transaction.
func AddRealtime(ctx context.Context, db *store.DB, ev *parse.Event) (RealtimeResult, error) {
	var res RealtimeResult
	err := db.InTx(ctx, func(tx *sql.Tx) error {
		eng, err := categorize.Load(ctx, tx)
		if err != nil {
			return err
		}
		accID, err := resolveAccount(ctx, tx, ev)
		if err != nil {
			return err
		}
		bit := SourceBit(ev.Source)
		// A foreign-currency payment the sub-account can't cover was paid from
		// GEL — unless this payment is already booked where it was resolved.
		if fund, err := fundingAccount(ctx, tx, accID, ev); err != nil {
			return err
		} else if fund != accID {
			same, err := findSameEvent(ctx, tx, accID, ev, bit)
			if err != nil {
				return err
			}
			if same == 0 {
				if same, err = findOtherChannel(ctx, tx, accID, ev, bit); err != nil {
					return err
				}
			}
			if same == 0 {
				accID = fund
			}
		}
		if err := adoptWalletCapture(ctx, tx, accID, ev, bit); err != nil {
			return err
		}

		id, err := findSameEvent(ctx, tx, accID, ev, bit)
		if err == nil && id == 0 {
			id, err = findOtherChannel(ctx, tx, accID, ev, bit)
		}
		if err != nil {
			return err
		} else if id != 0 {
			res.TxID = id
			_, err := tx.ExecContext(ctx, `UPDATE transactions SET sources = sources | ?,
				merchant_raw = CASE WHEN merchant_raw = '' THEN ? ELSE merchant_raw END,
				card_last4 = CASE WHEN card_last4 = '' THEN ? ELSE card_last4 END,
				updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
				bit, ev.Merchant, ev.CardLast4, id)
			if err != nil {
				return err
			}
			return recordBalance(ctx, tx, accID, ev)
		}
		if ev.Amount != 0 && !ev.Declined {
			if id, err := findPlaceholder(ctx, tx, accID, ev, bit); err != nil {
				return err
			} else if id != 0 {
				res.TxID = id
				var gel any
				if firstNonEmpty(ev.Currency, "GEL") == "GEL" {
					gel = ev.Amount
				}
				_, err := tx.ExecContext(ctx, `UPDATE transactions SET amount_minor = ?, currency = ?, amount_gel_minor = ?,
					status = 'pending', sources = sources | ?, type = ?,
					merchant_raw = CASE WHEN merchant_raw = '' THEN ? ELSE merchant_raw END,
					updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
					ev.Amount, firstNonEmpty(ev.Currency, "GEL"), gel, bit, firstNonEmpty(ev.Type, store.TypePurchase), ev.Merchant, id)
				if err != nil {
					return err
				}
				return recordBalance(ctx, tx, accID, ev)
			}
		}

		t := store.Transaction{
			AccountID:    accID,
			OccurredAt:   store.FormatTime(ev.At),
			AmountMinor:  ev.Amount,
			Currency:     ev.Currency,
			Type:         ev.Type,
			MerchantRaw:  ev.Merchant,
			Counterparty: ev.Counterparty,
			CardLast4:    ev.CardLast4,
			Status:       store.StatusPending,
			Sources:      bit,
		}
		// Money from one of the owner's own cards: name that card's account, so
		// transfer detection pairs it with the other side.
		if ev.CounterpartyCard != "" {
			var iban string
			err := tx.QueryRowContext(ctx, `SELECT a.iban_masked FROM cards c JOIN accounts a ON a.id = c.account_id
				WHERE c.last4 = ? AND a.id != ? LIMIT 1`, ev.CounterpartyCard, accID).Scan(&iban)
			switch {
			case err == nil:
				t.CounterpartyAccount = iban
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
			if t.Counterparty == "" {
				t.Counterparty = "Card ••••" + ev.CounterpartyCard
			}
		}
		switch {
		case ev.Declined:
			t.Status = store.StatusDeclined
		case ev.Amount == 0:
			t.Status = store.StatusMissing // e.g. a Google Wallet tap without an amount
		}
		if t.Type == "" {
			t.Type = store.TypePurchase
		}
		if t.Currency == "" {
			t.Currency = "GEL"
		}
		// Foreign currency at the stored NBG rate of its day (fx.FillMissing
		// fills it in later when there's none yet): totals leave out what has none.
		if t.AmountGELMinor, t.FXRate, err = storedGEL(ctx, tx, t.Currency, store.FormatTime(ev.At)[:10], t.AmountMinor); err != nil {
			return err
		}
		// Its statement may already be in: then it's that statement's row.
		if !ev.Declined {
			if id, err := findStatementRow(ctx, tx, &t, bit, nil); err != nil {
				return err
			} else if id != 0 {
				res.TxID = id
				if err := addCaptureTo(ctx, tx, eng, id, bit, ev.Merchant, ev.CardLast4); err != nil {
					return err
				}
				return recordBalance(ctx, tx, accID, ev)
			}
			// …and if it's already past it and the statement doesn't have
			// it, it's what reconciliation calls not in the statement.
			if t.Status == store.StatusPending {
				if past, err := statementPast(ctx, tx, accID, ev.At); err != nil {
					return err
				} else if past {
					t.Status = store.StatusNotInStatement
				}
			}
		}
		if err := applyCategory(ctx, tx, eng, &t); err != nil {
			return err
		}
		if err := store.InsertTransaction(ctx, tx, &t); err != nil {
			return err
		}
		res.TxID, res.Created = t.ID, true
		if t.Type == store.TypeTransferIn || t.Type == store.TypeTransferOut || t.Type == store.TypeFX {
			if _, err := detectTransfers(ctx, tx, eng, ev.At, ev.At); err != nil {
				return err
			}
		}
		return recordBalance(ctx, tx, accID, ev)
	})
	return res, err
}

// resolveAccount finds the account a message is about: the IBAN it names,
// else the card's account (cards are learned from statements), else the
// bank's only account in that currency.
func resolveAccount(ctx context.Context, q store.Querier, ev *parse.Event) (int64, error) {
	bank := sourceBank(ev.Source)
	if ev.AccountIBAN != "" {
		var id int64
		err := q.QueryRowContext(ctx, `SELECT id FROM accounts WHERE iban_masked = ? AND (? = '' OR bank = ?)
			ORDER BY currency = ? DESC LIMIT 1`, ev.AccountIBAN, bank, bank, ev.Currency).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	if ev.CardLast4 != "" {
		// A multi-currency account has one row per currency: prefer the event's.
		var id int64
		err := q.QueryRowContext(ctx, `SELECT a2.id FROM cards c
			JOIN accounts a ON a.id = c.account_id
			JOIN accounts a2 ON a2.bank = a.bank AND a2.iban_masked = a.iban_masked
			WHERE c.last4 = ? AND (? = '' OR a.bank = ?)
			ORDER BY a2.currency = ? DESC, a2.currency = a.currency DESC LIMIT 1`,
			ev.CardLast4, bank, bank, ev.Currency).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
	}
	if bank != "" {
		rows, err := q.QueryContext(ctx, `SELECT id FROM accounts WHERE bank = ? AND currency = ?`, bank, firstNonEmpty(ev.Currency, "GEL"))
		if err != nil {
			return 0, err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			rows.Scan(&id)
			ids = append(ids, id)
		}
		rows.Close()
		if len(ids) == 1 {
			return ids[0], nil
		}
	}
	if bank == "" && ev.Amount != 0 {
		if id, err := walletAccount(ctx, q, ev); err != nil || id != 0 {
			return id, err
		}
	}
	// No statement has shown this card yet: rather than wait for one, book it
	// on the likeliest account so the money shows now. A statement that
	// covers it later confirms it (or the owner moves it).
	if id, err := guessAccount(ctx, q, bank, firstNonEmpty(ev.Currency, "GEL")); err != nil || id != 0 {
		return id, err
	}
	card := ""
	switch {
	case ev.CardLast4 != "":
		card = " (card ••••" + ev.CardLast4 + ")"
	case ev.CardName != "":
		card = " (" + ev.CardName + ")"
	}
	return 0, fmt.Errorf("%w%s: import a statement that shows this card first", ErrUnknownAccount, card)
}

// guessAccount picks the account a capture most likely belongs to when
// nothing names it: the bank's (any bank's, for Google Wallet) account in the
// payment's currency, else in any currency, the one used most recently first.
// Cash wallets are never guessed. 0 means the bank has no account at all.
func guessAccount(ctx context.Context, q store.Querier, bank, currency string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT a.id FROM accounts a
		WHERE a.bank != 'CASH' AND (? = '' OR a.bank = ?)
		ORDER BY a.currency = ? DESC,
		         (SELECT MAX(t.occurred_at) FROM transactions t WHERE t.account_id = a.id) DESC,
		         a.id
		LIMIT 1`, bank, bank, currency).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// adoptWalletCapture moves a Google Wallet capture of this payment that was
// booked on another account (its card wasn't known, so the account was a
// guess) to the account the bank's own message names. findSameEvent and
// findPlaceholder then merge them, so the payment counts once.
func adoptWalletCapture(ctx context.Context, q store.Querier, accID int64, ev *parse.Event, bit int) error {
	if bit == store.SourceGWallet || ev.Amount == 0 || ev.Declined {
		return nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM transactions
		WHERE account_id != ? AND sources = ? AND status IN ('pending', 'missing')
		  AND ((amount_minor = ? AND currency = ? AND occurred_at >= ? AND occurred_at <= ?)
		    OR (amount_minor = 0 AND status = 'missing' AND occurred_at >= ? AND occurred_at <= ?))
		ORDER BY amount_minor = 0, ABS(julianday(occurred_at) - julianday(?)) LIMIT 1`,
		accID, store.SourceGWallet, ev.Amount, firstNonEmpty(ev.Currency, "GEL"),
		store.FormatTime(ev.At.Add(-mergeWindow)), store.FormatTime(ev.At.Add(mergeWindow)),
		store.FormatTime(ev.At.Add(-walletMatchWindow)), store.FormatTime(ev.At.Add(walletMatchWindow)),
		store.FormatTime(ev.At)).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	_, err = q.ExecContext(ctx, `UPDATE transactions SET account_id = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, accID, id)
	return err
}

// RetryUnknownAccounts puts captures that failed only because their card
// wasn't known yet back in the queue: they're booked on a likely account now.
func RetryUnknownAccounts(ctx context.Context, db *store.DB) (int, error) {
	res, err := db.ExecContext(ctx, `UPDATE raw_events SET parse_status = 'pending', error = ''
		WHERE parse_status = 'failed' AND error LIKE ?`, "%"+ErrUnknownAccount.Error()+"%")
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// walletAccount finds the account behind a Google Wallet card that the
// notification names only by its name ("Student Card"): the account of the
// same payment seen by the bank's SMS or app, which is then remembered for
// that name, or else the account remembered from earlier payments.
func walletAccount(ctx context.Context, q store.Querier, ev *parse.Event) (int64, error) {
	key := "wallet_card:" + strings.ToLower(strings.TrimSpace(ev.CardName))
	var id int64
	err := q.QueryRowContext(ctx, `SELECT account_id FROM transactions
		WHERE amount_minor = ? AND currency = ? AND occurred_at >= ? AND occurred_at <= ?
		  AND (sources & ?) = 0 AND (sources & ?) != 0
		ORDER BY ABS(julianday(occurred_at) - julianday(?)) LIMIT 1`,
		ev.Amount, firstNonEmpty(ev.Currency, "GEL"),
		store.FormatTime(ev.At.Add(-mergeWindow)), store.FormatTime(ev.At.Add(mergeWindow)),
		store.SourceGWallet, store.SourceTBCSMS|store.SourceBOGSMS|store.SourceBOGPush|store.SourceTBCPush|store.SourceStatement,
		store.FormatTime(ev.At)).Scan(&id)
	switch {
	case err == nil:
		if ev.CardName != "" {
			if err := store.SetSetting(ctx, q, key, strconv.FormatInt(id, 10)); err != nil {
				return 0, err
			}
		}
		return id, nil
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}
	if ev.CardName == "" {
		return 0, nil
	}
	v, err := store.Setting(ctx, q, key)
	if err != nil || v == "" {
		return 0, err
	}
	id, _ = strconv.ParseInt(v, 10, 64)
	// A multi-currency account has one row per currency: a payment in euros
	// goes to the same account's EUR row, if it has one.
	var same int64
	err = q.QueryRowContext(ctx, `SELECT a2.id FROM accounts a JOIN accounts a2 ON a2.bank = a.bank AND a2.iban_masked = a.iban_masked
		WHERE a.id = ? AND a2.currency = ?`, id, firstNonEmpty(ev.Currency, "GEL")).Scan(&same)
	switch {
	case err == nil:
		return same, nil
	case !errors.Is(err, sql.ErrNoRows):
		return 0, err
	}
	return id, nil
}

// findSameEvent finds the transaction another source already created for
// this purchase: same account, amount and currency within 5 minutes, and not
// already seen by this source. An event without an amount (Google Wallet)
// matches on time alone.
func findSameEvent(ctx context.Context, q store.Querier, accID int64, ev *parse.Event, bit int) (int64, error) {
	cond, args, window := `amount_minor = ? AND currency = ?`, []any{accID, ev.Amount, firstNonEmpty(ev.Currency, "GEL")}, mergeWindow
	if ev.Amount == 0 {
		cond, args, window = `amount_minor < 0`, []any{accID}, walletMatchWindow
	}
	args = append(args, store.FormatTime(ev.At.Add(-window)), store.FormatTime(ev.At.Add(window)), bit, store.FormatTime(ev.At))
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM transactions
		WHERE account_id = ? AND `+cond+`
		  AND occurred_at >= ? AND occurred_at <= ?
		  AND (sources & ?) = 0
		  AND status IN ('pending', 'confirmed', 'missing')
		ORDER BY ABS(julianday(occurred_at) - julianday(?)) LIMIT 1`, args...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// findPlaceholder finds a no-amount placeholder (a Google Wallet tap) that
// this event, which has the amount, completes.
func findPlaceholder(ctx context.Context, q store.Querier, accID int64, ev *parse.Event, bit int) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM transactions
		WHERE account_id = ? AND status = 'missing' AND amount_minor = 0
		  AND occurred_at >= ? AND occurred_at <= ? AND (sources & ?) = 0
		ORDER BY ABS(julianday(occurred_at) - julianday(?)) LIMIT 1`,
		accID, store.FormatTime(ev.At.Add(-walletMatchWindow)), store.FormatTime(ev.At.Add(walletMatchWindow)), bit,
		store.FormatTime(ev.At)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// FillAmount completes a no-amount placeholder (a Google Wallet tap no SMS
// followed) with the amount the owner says was paid, a positive number. The
// statement import confirms it later like any other capture.
func FillAmount(ctx context.Context, db *store.DB, txID, amount int64) error {
	if amount <= 0 {
		return errors.New("the amount must be more than 0")
	}
	t, err := store.GetTransaction(ctx, db, txID)
	if err != nil {
		return err
	}
	if t.Status != store.StatusMissing || t.AmountMinor != 0 {
		return errors.New("this payment already has an amount")
	}
	var gel any
	if t.Currency == "GEL" {
		gel = -amount
	}
	_, err = db.ExecContext(ctx, `UPDATE transactions SET amount_minor = ?, amount_gel_minor = ?, status = 'pending',
		sources = sources | ?, updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`,
		-amount, gel, store.SourceManual, txID)
	return err
}

// recordBalance stores the balance a message states, for net worth.
func recordBalance(ctx context.Context, q store.Querier, accID int64, ev *parse.Event) error {
	if ev.Balance == nil {
		return nil
	}
	// The balance can be in another currency than the payment (a USD payment
	// from a GEL card): it belongs to that currency's account.
	if ev.BalanceCcy != "" {
		err := q.QueryRowContext(ctx, `SELECT a2.id FROM accounts a
			JOIN accounts a2 ON a2.bank = a.bank AND a2.iban_masked = a.iban_masked
			WHERE a.id = ? AND a2.currency = ?`, accID, ev.BalanceCcy).Scan(&accID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil // no account in that currency: can't tell whose balance it is
		}
		if err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO balance_snapshots (account_id, at, balance_minor, source)
		VALUES (?, ?, ?, ?)`, accID, store.FormatTime(ev.At), *ev.Balance, ev.Source)
	return err
}

// learnCards remembers which account each card number belongs to, from
// statement rows, so SMS that only show "••••1234" can be booked correctly.
func learnCards(ctx context.Context, q store.Querier, accID int64, last4 string) error {
	if last4 == "" {
		return nil
	}
	_, err := q.ExecContext(ctx, `INSERT OR IGNORE INTO cards (account_id, last4) VALUES (?, ?)`, accID, last4)
	return err
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
