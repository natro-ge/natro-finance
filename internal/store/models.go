package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Sources bitmask: which inputs have seen a transaction.
const (
	SourceTBCSMS    = 1 << 0
	SourceBOGSMS    = 1 << 1
	SourceBOGPush   = 1 << 2
	SourceGWallet   = 1 << 3
	SourceStatement = 1 << 4
	SourceManual    = 1 << 5
	// SourceGap marks a placeholder for money an SMS balance says left the
	// account without a message about it (PLAN.md 7.4).
	SourceGap = 1 << 6
	// SourceCash marks what the cash wallet books itself: ATM cash going
	// into it, differences found by counting, cash paid back.
	SourceCash = 1 << 7
	// SourceTBCPush is a notification from TBC's app.
	SourceTBCPush = 1 << 8
)

// SourceNames lists bitmask values in display order.
var SourceNames = []struct {
	Bit  int
	Name string
}{
	{SourceTBCSMS, "TBC SMS"},
	{SourceBOGSMS, "BoG SMS"},
	{SourceBOGPush, "BoG push"},
	{SourceTBCPush, "TBC push"},
	{SourceGWallet, "Google Wallet"},
	{SourceStatement, "Statement"},
	{SourceManual, "Manual"},
	{SourceGap, "Balance check"},
	{SourceCash, "Cash wallet"},
}

// Transaction types.
const (
	TypePurchase    = "purchase"
	TypeATM         = "atm_withdrawal"
	TypeTransferIn  = "transfer_in"
	TypeTransferOut = "transfer_out"
	TypeFX          = "fx_exchange"
	TypeFee         = "fee"
	TypeInterest    = "interest"
	TypeRefund      = "refund"
	TypeSalary      = "salary"
	TypeOther       = "other"
)

var Types = []string{TypePurchase, TypeATM, TypeTransferIn, TypeTransferOut, TypeFX, TypeFee, TypeInterest, TypeRefund, TypeSalary, TypeOther}

// Transaction statuses.
const (
	StatusPending        = "pending"
	StatusConfirmed      = "confirmed"
	StatusMissing        = "missing"
	StatusDeclined       = "declined"
	StatusNotInStatement = "not_in_statement"
)

var Statuses = []string{StatusPending, StatusConfirmed, StatusMissing, StatusDeclined, StatusNotInStatement}

// CountedStatuses are included in totals.
const CountedStatusSQL = `('pending', 'confirmed', 'missing')`

type Account struct {
	ID         int64
	Bank       string
	Name       string
	IBANMasked string
	Currency   string
	Type       string
	Color      string // its card's colour ("" = the bank's)
}

// Number is the end of the account number ("7720").
func (a Account) Number() string {
	tail := a.IBANMasked
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	return tail
}

// Label is a short human name like "TBC •4567 GEL".
func (a Account) Label() string {
	if a.Name != "" {
		return a.Name
	}
	return fmt.Sprintf("%s •%s %s", a.Bank, a.Number(), a.Currency)
}

type Category struct {
	ID       int64
	Name     string
	ParentID sql.NullInt64
	Icon     string // icon key, optionally with a colour: see SplitIcon
	Kind     string
	Builtin  string // the seeded name for built-in categories, kept when renamed; "" for your own
}

// Protected says whether the app itself books into this category (ATM cash,
// fees, own transfers, salary, …), so it can be renamed but not removed.
func (c Category) Protected() bool { return protectedCategories[c.Builtin] }

var protectedCategories = map[string]bool{
	CatCash: true, CatFees: true, CatInternal: true, CatSalary: true, CatIncomeOther: true,
	CatTransfersOut: true, CatRepayments: true,
}

// SplitIcon separates a stored category icon into its key and the colour
// picked for it ("" = the icon's own colour): "cart" or "cart #e9496f".
func SplitIcon(icon string) (key, color string) {
	key, color, _ = strings.Cut(icon, " ")
	return key, color
}

// JoinIcon is the stored form of an icon key and an optional colour.
func JoinIcon(key, color string) string {
	if color == "" {
		return key
	}
	return key + " " + color
}

type Rule struct {
	ID         int64
	Field      string
	MatchType  string
	Pattern    string
	CategoryID int64
	Priority   int
	Origin     string
	CreatedAt  string
}

type Merchant struct {
	ID             int64
	NormalizedName string
	CategoryID     sql.NullInt64
	AICategoryID   sql.NullInt64 // suggestion awaiting confirmation
	Confirmed      bool
}

type Transaction struct {
	ID                  int64
	AccountID           int64
	OccurredAt          string
	PostedAt            sql.NullString
	AmountMinor         int64
	Currency            string
	AmountGELMinor      sql.NullInt64
	FXRate              sql.NullFloat64
	OriginalAmountMinor sql.NullInt64
	OriginalCurrency    sql.NullString
	Type                string
	Description         string
	MerchantRaw         string
	MerchantID          sql.NullInt64
	Counterparty        string
	CounterpartyAccount string
	CategoryID          sql.NullInt64
	CategoryOrigin      string
	Status              string
	IsInternalTransfer  bool
	InternalOrigin      string
	TransferPairID      sql.NullInt64
	Sources             int
	StatementRef        sql.NullString
	ImportKey           sql.NullString
	BalanceAfterMinor   sql.NullInt64
	CardLast4           string
	MCC                 string
	Note                string
	SharedMinor         int64 // others' part of a payment (open and paid shares), positive
	SplitMinor          int64 // parts booked to other categories (signed like AmountMinor)
}

// OwnAmount is what the transaction counts as for you: a shared payment
// without the other people's part.
func (t Transaction) OwnAmount() int64 { return t.AmountMinor + t.SharedMinor }

// MainPart is what the transaction's own category keeps of it: the amount
// without the parts split into other categories.
func (t Transaction) MainPart() int64 { return t.AmountMinor - t.SplitMinor }

// EnsureAccount returns the id of the account (bank, iban, currency), creating it if needed.
func EnsureAccount(ctx context.Context, q Querier, bank, ibanMasked, currency string) (int64, bool, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM accounts WHERE bank = ? AND iban_masked = ? AND currency = ?`,
		bank, ibanMasked, currency).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}
	res, err := q.ExecContext(ctx, `INSERT INTO accounts (bank, name, iban_masked, currency) VALUES (?, '', ?, ?)`,
		bank, ibanMasked, currency)
	if err != nil {
		return 0, false, err
	}
	id, err = res.LastInsertId()
	return id, true, err
}

func Accounts(ctx context.Context, q Querier) ([]Account, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, bank, name, iban_masked, currency, type, color FROM accounts ORDER BY bank, iban_masked, currency`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Bank, &a.Name, &a.IBANMasked, &a.Currency, &a.Type, &a.Color); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func Categories(ctx context.Context, q Querier) ([]Category, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, name, parent_id, icon, kind, builtin FROM categories
		ORDER BY CASE kind WHEN 'expense' THEN 0 WHEN 'income' THEN 1 ELSE 2 END, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Category
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.ParentID, &c.Icon, &c.Kind, &c.Builtin); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CategoryIDByName finds a category by its name, or a built-in one by the
// name it was seeded with.
func CategoryIDByName(ctx context.Context, q Querier, name string) (int64, error) {
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM categories WHERE name = ? OR builtin = ? ORDER BY name = ? DESC LIMIT 1`,
		name, name, name).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("category %q: %w", name, err)
	}
	return id, nil
}

func InsertCategory(ctx context.Context, q Querier, name, icon, kind string) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO categories (name, icon, kind) VALUES (?, ?, ?)`, name, icon, kind)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func Rules(ctx context.Context, q Querier) ([]Rule, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, field, match_type, pattern, category_id, priority, origin, created_at FROM rules`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rule
	for rows.Next() {
		var r Rule
		if err := rows.Scan(&r.ID, &r.Field, &r.MatchType, &r.Pattern, &r.CategoryID, &r.Priority, &r.Origin, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// UpsertRule inserts a rule, or re-points an identical one at a new category.
func UpsertRule(ctx context.Context, q Querier, r Rule) (int64, error) {
	_, err := q.ExecContext(ctx, `INSERT INTO rules (field, match_type, pattern, category_id, priority, origin)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (field, match_type, pattern, origin) DO UPDATE SET category_id = excluded.category_id, priority = excluded.priority`,
		r.Field, r.MatchType, r.Pattern, r.CategoryID, r.Priority, r.Origin)
	if err != nil {
		return 0, err
	}
	var id int64
	err = q.QueryRowContext(ctx, `SELECT id FROM rules WHERE field = ? AND match_type = ? AND pattern = ? AND origin = ?`,
		r.Field, r.MatchType, r.Pattern, r.Origin).Scan(&id)
	return id, err
}

func DeleteRule(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM rules WHERE id = ?`, id)
	return err
}

// EnsureMerchant returns the merchant row for a normalized name, creating it if needed.
func EnsureMerchant(ctx context.Context, q Querier, name string) (Merchant, error) {
	m := Merchant{NormalizedName: name}
	err := q.QueryRowContext(ctx, `SELECT id, category_id, ai_suggested_category_id, confirmed FROM merchants WHERE normalized_name = ?`, name).
		Scan(&m.ID, &m.CategoryID, &m.AICategoryID, &m.Confirmed)
	if err == nil {
		return m, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return m, err
	}
	res, err := q.ExecContext(ctx, `INSERT INTO merchants (normalized_name) VALUES (?)`, name)
	if err != nil {
		return m, err
	}
	m.ID, err = res.LastInsertId()
	return m, err
}

// SetMerchantCategory records the category a merchant usually belongs to.
func SetMerchantCategory(ctx context.Context, q Querier, merchantID, categoryID int64, confirmed bool) error {
	_, err := q.ExecContext(ctx, `UPDATE merchants SET category_id = ?, confirmed = MAX(confirmed, ?) WHERE id = ?`,
		categoryID, confirmed, merchantID)
	return err
}

const txColumns = `id, account_id, occurred_at, posted_at, amount_minor, currency, amount_gel_minor, fx_rate,
	original_amount_minor, original_currency, type, description, merchant_raw, merchant_id, counterparty,
	counterparty_account, category_id, category_origin, status, is_internal_transfer, internal_origin,
	transfer_pair_id, sources, statement_ref, import_key, balance_after_minor, card_last4, note, mcc, shared_minor,
	split_minor`

func scanTx(s interface{ Scan(...any) error }) (Transaction, error) {
	var t Transaction
	err := s.Scan(&t.ID, &t.AccountID, &t.OccurredAt, &t.PostedAt, &t.AmountMinor, &t.Currency, &t.AmountGELMinor,
		&t.FXRate, &t.OriginalAmountMinor, &t.OriginalCurrency, &t.Type, &t.Description, &t.MerchantRaw,
		&t.MerchantID, &t.Counterparty, &t.CounterpartyAccount, &t.CategoryID, &t.CategoryOrigin, &t.Status,
		&t.IsInternalTransfer, &t.InternalOrigin, &t.TransferPairID, &t.Sources, &t.StatementRef, &t.ImportKey,
		&t.BalanceAfterMinor, &t.CardLast4, &t.Note, &t.MCC, &t.SharedMinor, &t.SplitMinor)
	return t, err
}

// InsertTransaction stores t and sets t.ID.
func InsertTransaction(ctx context.Context, q Querier, t *Transaction) error {
	res, err := q.ExecContext(ctx, `INSERT INTO transactions (account_id, occurred_at, posted_at, amount_minor, currency,
		amount_gel_minor, fx_rate, original_amount_minor, original_currency, type, description, merchant_raw, merchant_id,
		counterparty, counterparty_account, category_id, category_origin, status, is_internal_transfer, internal_origin,
		transfer_pair_id, sources, statement_ref, import_key, balance_after_minor, card_last4, note, mcc)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.AccountID, t.OccurredAt, t.PostedAt, t.AmountMinor, t.Currency, t.AmountGELMinor, t.FXRate,
		t.OriginalAmountMinor, t.OriginalCurrency, t.Type, t.Description, t.MerchantRaw, t.MerchantID,
		t.Counterparty, t.CounterpartyAccount, t.CategoryID, orDefault(t.CategoryOrigin, "none"), t.Status,
		t.IsInternalTransfer, orDefault(t.InternalOrigin, "auto"), t.TransferPairID, t.Sources, t.StatementRef,
		t.ImportKey, t.BalanceAfterMinor, t.CardLast4, t.Note, t.MCC)
	if err != nil {
		return err
	}
	t.ID, err = res.LastInsertId()
	return err
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func GetTransaction(ctx context.Context, q Querier, id int64) (Transaction, error) {
	return scanTx(q.QueryRowContext(ctx, `SELECT `+txColumns+` FROM transactions WHERE id = ?`, id))
}

// QueryTransactions runs a SELECT over transactions with the given WHERE clause
// (without the WHERE keyword) and trailing ORDER/LIMIT.
func QueryTransactions(ctx context.Context, q Querier, where string, args ...any) ([]Transaction, error) {
	query := `SELECT ` + txColumns + ` FROM transactions`
	if strings.TrimSpace(where) != "" {
		query += ` WHERE ` + where
	}
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		t, err := scanTx(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetCategory changes a transaction's category.
func SetCategory(ctx context.Context, q Querier, txID int64, categoryID sql.NullInt64, origin string) error {
	_, err := q.ExecContext(ctx, `UPDATE transactions SET category_id = ?, category_origin = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%S', 'now', 'localtime') WHERE id = ?`, categoryID, origin, txID)
	return err
}
