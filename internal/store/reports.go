package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

// SQL fragments shared by reports. "Counted" excludes internal transfers and
// reversed holds; GEL amounts are used so currencies add up.
const (
	// The unary + keeps SQLite off the status index, which matches nearly
	// every row, so it uses the selective one (dates, mostly).
	countedSQL = `+t.status IN ` + CountedStatusSQL + ` AND t.is_internal_transfer = 0`
	expenseSQL = `(c.kind = 'expense' OR (c.id IS NULL AND t.amount_minor < 0))`
	incomeSQL  = `(c.kind = 'income' OR (c.id IS NULL AND t.amount_minor > 0))`
	// amountSQL is a whole transaction's GEL amount as it counts for you: of
	// a payment shared with other people, only your part.
	amountSQL = `(CASE WHEN t.shared_minor = 0 THEN t.amount_gel_minor
		ELSE t.amount_gel_minor * (t.amount_minor + t.shared_minor) / t.amount_minor END)`

	// Totals by category read transactions in parts (the tx_parts view, one
	// row per part with the transaction's columns): a payment split across
	// categories counts in each with its part. In partsFrom t is the part and
	// c its category, so expenseSQL and incomeSQL judge each part by its own
	// category; count transactions with COUNT(DISTINCT t.id).
	partsFrom = ` FROM tx_parts t LEFT JOIN categories c ON c.id = t.part_category_id`
	// partSQL is a part's GEL amount as totals count it: its share of the
	// transaction's, and of a payment shared with other people only your part.
	partSQL = `(CASE WHEN t.part_minor = t.amount_minor AND t.shared_minor = 0 THEN t.amount_gel_minor
		ELSE CAST(ROUND(t.amount_gel_minor * (1.0 * t.part_minor / t.amount_minor)
			* (1.0 * (t.amount_minor + t.shared_minor) / t.amount_minor)) AS INTEGER) END)`
)

// Scope narrows totals to one category (its parts of split payments), one
// tag, one merchant, or any mix; zero fields don't narrow. Queries using it
// read partsFrom.
type Scope struct {
	CategoryID int64
	TagID      int64
	MerchantID int64
}

// sql is the scope's extra conditions (each starting with AND) and their
// arguments.
func (s Scope) sql() (string, []any) {
	var where string
	var args []any
	if s.CategoryID > 0 {
		where, args = where+` AND t.part_category_id = ?`, append(args, s.CategoryID)
	}
	if s.TagID > 0 {
		where, args = where+` AND EXISTS (SELECT 1 FROM transaction_tags tt WHERE tt.transaction_id = t.id AND tt.tag_id = ?)`,
			append(args, s.TagID)
	}
	if s.MerchantID > 0 {
		where, args = where+` AND t.merchant_id = ?`, append(args, s.MerchantID)
	}
	return where, args
}

// MonthStart returns the first instant of t's month in Tbilisi.
func MonthStart(t time.Time) time.Time {
	t = t.In(Tbilisi)
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, Tbilisi)
}

// Totals is spending and income over a period, in GEL minor units.
type Totals struct {
	Spending    int64
	Income      int64
	Count       int
	Payments    int // transactions that count as spending
	Unconverted int // foreign-currency transactions without a GEL amount yet
}

// Net is income minus spending.
func (t Totals) Net() int64 { return t.Income - t.Spending }

func PeriodTotals(ctx context.Context, q Querier, from, to time.Time) (Totals, error) {
	return PeriodTotalsIn(ctx, q, from, to, Scope{})
}

// totalsSQL are the Totals columns over parts: transactions are counted
// once however many parts they have.
const totalsSQL = `COALESCE(-SUM(CASE WHEN ` + expenseSQL + ` THEN ` + partSQL + ` END), 0),
	COALESCE(SUM(CASE WHEN ` + incomeSQL + ` THEN ` + partSQL + ` END), 0),
	COUNT(DISTINCT t.id),
	COUNT(DISTINCT CASE WHEN ` + expenseSQL + ` THEN t.id END),
	COUNT(DISTINCT CASE WHEN t.amount_gel_minor IS NULL THEN t.id END)`

// PeriodTotalsIn is PeriodTotals within a scope.
func PeriodTotalsIn(ctx context.Context, q Querier, from, to time.Time, sc Scope) (Totals, error) {
	where, args := sc.sql()
	var t Totals
	err := q.QueryRowContext(ctx, `SELECT `+totalsSQL+partsFrom+`
		WHERE `+countedSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where,
		append([]any{FormatTime(from), FormatTime(to)}, args...)...).Scan(&t.Spending, &t.Income, &t.Count, &t.Payments, &t.Unconverted)
	return t, err
}

// MonthlyTotals is PeriodTotals for each calendar month ("2026-09") that has
// transactions in [from, to).
func MonthlyTotals(ctx context.Context, q Querier, from, to time.Time) (map[string]Totals, error) {
	rows, err := q.QueryContext(ctx, `SELECT substr(t.occurred_at, 1, 7), `+totalsSQL+partsFrom+`
		WHERE `+countedSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?
		GROUP BY 1`, FormatTime(from), FormatTime(to))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Totals{}
	for rows.Next() {
		var m string
		var t Totals
		if err := rows.Scan(&m, &t.Spending, &t.Income, &t.Count, &t.Payments, &t.Unconverted); err != nil {
			return nil, err
		}
		out[m] = t
	}
	return out, rows.Err()
}

// CategoryTotal is net spending (or income) in one category.
type CategoryTotal struct {
	CategoryID int64 // 0 = uncategorized
	Name       string
	Icon       string
	Kind       string
	Amount     int64 // positive: spent (expense) or received (income)
	Count      int
}

// CategoryTotals lists expense categories by spending (kind "expense") or
// income categories by amount (kind "income") for a period.
func CategoryTotals(ctx context.Context, q Querier, from, to time.Time, kind string) ([]CategoryTotal, error) {
	return CategoryTotalsIn(ctx, q, from, to, kind, Scope{})
}

// CategoryTotalsIn is CategoryTotals within a scope (a tag, say).
func CategoryTotalsIn(ctx context.Context, q Querier, from, to time.Time, kind string, sc Scope) ([]CategoryTotal, error) {
	cond, sign := expenseSQL, "-"
	if kind == "income" {
		cond, sign = incomeSQL, ""
	}
	where, args := sc.sql()
	rows, err := q.QueryContext(ctx, `SELECT COALESCE(c.id, 0), COALESCE(c.name, 'Uncategorized'), COALESCE(c.icon, ''),
			COALESCE(c.kind, ?), `+sign+`SUM(COALESCE(`+partSQL+`, 0)), COUNT(DISTINCT t.id)`+partsFrom+`
		WHERE `+countedSQL+` AND `+cond+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where+`
		GROUP BY 1 ORDER BY 5 DESC`, append([]any{kind, FormatTime(from), FormatTime(to)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CategoryTotal
	for rows.Next() {
		var c CategoryTotal
		if err := rows.Scan(&c.CategoryID, &c.Name, &c.Icon, &c.Kind, &c.Amount, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MonthlySeries is spending per category per month, for stacked bar charts.
type MonthlySeries struct {
	Months []string // "2026-09"
	Series []CategorySeries
	Income []int64 // total income per month
}

type CategorySeries struct {
	CategoryID int64
	Name       string
	Icon       string
	Values     []int64 // per month, positive = spent
	Total      int64
}

// Monthly returns the last n months (including the current one) of spending
// by category, within a scope.
func Monthly(ctx context.Context, q Querier, now time.Time, n int, sc Scope) (MonthlySeries, error) {
	start := MonthStart(now).AddDate(0, -(n - 1), 0)
	return MonthlyRange(ctx, q, start, MonthStart(now).AddDate(0, 1, 0), sc)
}

// MonthlyRange is spending by category for each calendar month touched by
// [from, to); the first and last month count only the days inside it.
func MonthlyRange(ctx context.Context, q Querier, from, to time.Time, sc Scope) (MonthlySeries, error) {
	var ms MonthlySeries
	idx := map[string]int{}
	for m := MonthStart(from); m.Before(to); m = m.AddDate(0, 1, 0) {
		idx[m.Format("2006-01")] = len(ms.Months)
		ms.Months = append(ms.Months, m.Format("2006-01"))
	}
	n := len(ms.Months)
	ms.Income = make([]int64, n)

	where, args := sc.sql()
	rows, err := q.QueryContext(ctx, `SELECT substr(t.occurred_at, 1, 7), COALESCE(c.id, 0), COALESCE(c.name, 'Uncategorized'),
			COALESCE(c.icon, ''), CASE WHEN `+incomeSQL+` THEN 1 ELSE 0 END, SUM(COALESCE(`+partSQL+`, 0))`+partsFrom+`
		WHERE `+countedSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where+`
		GROUP BY 1, 2, 5`, append([]any{FormatTime(from), FormatTime(to)}, args...)...)
	if err != nil {
		return ms, err
	}
	defer rows.Close()
	byCat := map[int64]*CategorySeries{}
	var order []int64
	for rows.Next() {
		var month, name, icon string
		var catID, amount int64
		var isIncome bool
		if err := rows.Scan(&month, &catID, &name, &icon, &isIncome, &amount); err != nil {
			return ms, err
		}
		i, ok := idx[month]
		if !ok {
			continue
		}
		if isIncome {
			ms.Income[i] += amount
			continue
		}
		s := byCat[catID]
		if s == nil {
			s = &CategorySeries{CategoryID: catID, Name: name, Icon: icon, Values: make([]int64, n)}
			byCat[catID] = s
			order = append(order, catID)
		}
		s.Values[i] += -amount
		s.Total += -amount
	}
	if err := rows.Err(); err != nil {
		return ms, err
	}
	for _, id := range order {
		ms.Series = append(ms.Series, *byCat[id])
	}
	// Biggest categories first so the stack order is stable and readable.
	sortSeries(ms.Series)
	return ms, nil
}

func sortSeries(s []CategorySeries) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].Total > s[j-1].Total; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// MerchantTotal is spending at one merchant.
type MerchantTotal struct {
	MerchantID int64
	Name       string
	Amount     int64
	Count      int
}

// TopMerchants ranks merchants by spending over [from, to) within a scope.
func TopMerchants(ctx context.Context, q Querier, from, to time.Time, sc Scope, limit int) ([]MerchantTotal, error) {
	where, args := sc.sql()
	args = append(append([]any{FormatTime(from), FormatTime(to)}, args...), limit)
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.normalized_name, -SUM(COALESCE(`+partSQL+`, 0)), COUNT(DISTINCT t.id)`+
		partsFrom+` JOIN merchants m ON m.id = t.merchant_id
		WHERE `+countedSQL+` AND `+expenseSQL+` AND t.occurred_at >= ? AND t.occurred_at < ?`+where+`
		GROUP BY m.id ORDER BY 3 DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MerchantTotal
	for rows.Next() {
		var m MerchantTotal
		if err := rows.Scan(&m.MerchantID, &m.Name, &m.Amount, &m.Count); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Coverage measures how much of the ledger is categorized automatically
// (the Phase 1 "done when" metric).
type Coverage struct {
	Total         int // counted, non-internal transactions
	Categorized   int
	ByUser        int
	Uncategorized int
	Internal      int
	Unconverted   int
}

func (c Coverage) Percent() int {
	if c.Total == 0 {
		return 0
	}
	return c.Categorized * 100 / c.Total
}

func GetCoverage(ctx context.Context, q Querier) (Coverage, error) {
	var c Coverage
	err := q.QueryRowContext(ctx, `SELECT
			COUNT(*) FILTER (WHERE is_internal_transfer = 0),
			COUNT(*) FILTER (WHERE is_internal_transfer = 0 AND category_id IS NOT NULL),
			COUNT(*) FILTER (WHERE is_internal_transfer = 0 AND category_origin = 'user'),
			COUNT(*) FILTER (WHERE is_internal_transfer = 0 AND category_id IS NULL),
			COUNT(*) FILTER (WHERE is_internal_transfer = 1),
			COUNT(*) FILTER (WHERE amount_gel_minor IS NULL)
		FROM transactions WHERE status IN `+CountedStatusSQL).
		Scan(&c.Total, &c.Categorized, &c.ByUser, &c.Uncategorized, &c.Internal, &c.Unconverted)
	return c, err
}

// TxView is a transaction joined with display names.
type TxView struct {
	Transaction
	AccountLabel string
	Bank         string
	CategoryName string
	CategoryIcon string
	CategoryKind string
	MerchantName string
	Tags         []Tag
	SplitCats    []string // the other categories it's split into
}

// TxFilter selects transactions for the Transactions page.
type TxFilter struct {
	Query       string
	From, To    string // YYYY-MM-DD, inclusive
	AccountID   int64
	CardOf      int64   // every account of this account's card (same bank and number)
	CategoryID  int64   // -1 = uncategorized
	CategoryIDs []int64 // any of these ("Other" in a chart)
	TagID       int64
	MerchantID  int64
	Status      string
	Type        string
	Source      int
	Internal    string // "", "yes", "no"
	Kind        string // "spending" or "income": only what the totals count as such
	Limit       int
	Offset      int
}

// Kinds are the TxFilter.Kind values.
var Kinds = []string{"spending", "income"}

// where builds the filter's conditions. Category and kind are about parts: a
// payment split across categories is in each of them. With parts set the
// query reads partsFrom and they narrow it to the matching parts (so sums
// match the charts); otherwise a transaction matches when any part does.
func (f TxFilter) where(parts bool) (string, []any) {
	var conds, partConds []string
	var args, partArgs []any
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, `(t.description LIKE ? OR t.merchant_raw LIKE ? OR t.counterparty LIKE ? OR t.note LIKE ? OR m.normalized_name LIKE ?)`)
		args = append(args, like, like, like, like, like)
	}
	if f.From != "" {
		conds = append(conds, `t.occurred_at >= ?`)
		args = append(args, f.From)
	}
	if f.To != "" {
		if d, err := time.ParseInLocation(DateLayout, f.To, Tbilisi); err == nil {
			conds = append(conds, `t.occurred_at < ?`)
			args = append(args, d.AddDate(0, 0, 1).Format(DateLayout))
		}
	}
	if f.AccountID > 0 {
		conds = append(conds, `t.account_id = ?`)
		args = append(args, f.AccountID)
	}
	if f.CardOf > 0 {
		conds = append(conds, `t.account_id IN (SELECT a2.id FROM accounts a JOIN accounts a2
			ON a2.bank = a.bank AND a2.iban_masked = a.iban_masked WHERE a.id = ?)`)
		args = append(args, f.CardOf)
	}
	switch {
	case f.CategoryID > 0:
		partConds = append(partConds, `t.part_category_id = ?`)
		partArgs = append(partArgs, f.CategoryID)
	case f.CategoryID < 0:
		partConds = append(partConds, `t.part_category_id IS NULL`)
	}
	if len(f.CategoryIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(f.CategoryIDs)), ", ")
		partConds = append(partConds, `t.part_category_id IN (`+marks+`)`)
		for _, id := range f.CategoryIDs {
			partArgs = append(partArgs, id)
		}
	}
	switch f.Kind {
	case "spending":
		conds = append(conds, countedSQL)
		partConds = append(partConds, expenseSQL)
	case "income":
		conds = append(conds, countedSQL)
		partConds = append(partConds, incomeSQL)
	}
	if f.TagID > 0 {
		conds = append(conds, `EXISTS (SELECT 1 FROM transaction_tags tt WHERE tt.transaction_id = t.id AND tt.tag_id = ?)`)
		args = append(args, f.TagID)
	}
	if f.MerchantID > 0 {
		conds = append(conds, `t.merchant_id = ?`)
		args = append(args, f.MerchantID)
	}
	if f.Status != "" {
		conds = append(conds, `t.status = ?`)
		args = append(args, f.Status)
	}
	if f.Type != "" {
		conds = append(conds, `t.type = ?`)
		args = append(args, f.Type)
	}
	if f.Source > 0 {
		conds = append(conds, `(t.sources & ?) != 0`)
		args = append(args, f.Source)
	}
	switch f.Internal {
	case "yes":
		conds = append(conds, `t.is_internal_transfer = 1`)
	case "no":
		conds = append(conds, `t.is_internal_transfer = 0`)
	}
	if len(partConds) > 0 {
		if parts {
			conds = append(conds, partConds...)
		} else {
			// The subquery's own t and c (the part and its category) hide the
			// outer ones; it doesn't refer to them, so it runs once.
			conds = append(conds, `t.id IN (SELECT t.id`+partsFrom+` WHERE `+strings.Join(partConds, " AND ")+`)`)
		}
		args = append(args, partArgs...)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

const txViewFrom = ` FROM transactions t
	JOIN accounts a ON a.id = t.account_id
	LEFT JOIN categories c ON c.id = t.category_id
	LEFT JOIN merchants m ON m.id = t.merchant_id`

// txViewSelect lists TxView's columns (scanTxView reads them). Tags come as
// "id<US>name" joined by <RS>, split categories' names joined by <RS>.
var txViewSelect = `SELECT ` + prefixed("t.", txColumns) + `, a.bank, a.name, a.iban_masked, a.currency,
	COALESCE(c.name, ''), COALESCE(c.icon, ''), COALESCE(c.kind, ''), COALESCE(m.normalized_name, ''),
	COALESCE((SELECT GROUP_CONCAT(g.id || char(31) || g.name, char(30)) FROM transaction_tags tt
		JOIN tags g ON g.id = tt.tag_id WHERE tt.transaction_id = t.id), ''),
	CASE WHEN t.split_minor = 0 THEN '' ELSE COALESCE((SELECT GROUP_CONCAT(sc.name, char(30)) FROM splits s
		JOIN categories sc ON sc.id = s.category_id WHERE s.transaction_id = t.id), '') END`

// ListTransactions returns matching transactions (newest first) and the total count.
func ListTransactions(ctx context.Context, q Querier, f TxFilter) ([]TxView, int, error) {
	where, args := f.where(false)
	var total int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*)`+txViewFrom+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	rows, err := q.QueryContext(ctx, txViewSelect+txViewFrom+where+` ORDER BY t.occurred_at DESC, t.id DESC LIMIT ? OFFSET ?`,
		append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []TxView
	for rows.Next() {
		v, err := scanTxView(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, v)
	}
	return out, total, rows.Err()
}

// TxSum is how many transactions match and their signed sum in GEL. With a
// category filter only the parts in it count, as in the charts.
func TxSum(ctx context.Context, q Querier, f TxFilter) (int, int64, error) {
	where, args := f.where(true)
	var n int
	var sum int64
	err := q.QueryRowContext(ctx, `SELECT COUNT(DISTINCT t.id), COALESCE(SUM(`+partSQL+`), 0)`+partsFrom+`
		LEFT JOIN merchants m ON m.id = t.merchant_id`+where, args...).Scan(&n, &sum)
	return n, sum, err
}

// GetTxView loads one transaction with display names.
func GetTxView(ctx context.Context, q Querier, id int64) (TxView, error) {
	return scanTxView(q.QueryRowContext(ctx, txViewSelect+txViewFrom+` WHERE t.id = ?`, id))
}

func scanTxView(s interface{ Scan(...any) error }) (TxView, error) {
	var v TxView
	var acc Account
	var tags, splits string
	t := &v.Transaction
	err := s.Scan(&t.ID, &t.AccountID, &t.OccurredAt, &t.PostedAt, &t.AmountMinor, &t.Currency, &t.AmountGELMinor,
		&t.FXRate, &t.OriginalAmountMinor, &t.OriginalCurrency, &t.Type, &t.Description, &t.MerchantRaw,
		&t.MerchantID, &t.Counterparty, &t.CounterpartyAccount, &t.CategoryID, &t.CategoryOrigin, &t.Status,
		&t.IsInternalTransfer, &t.InternalOrigin, &t.TransferPairID, &t.Sources, &t.StatementRef, &t.ImportKey,
		&t.BalanceAfterMinor, &t.CardLast4, &t.Note, &t.MCC, &t.SharedMinor, &t.SplitMinor,
		&acc.Bank, &acc.Name, &acc.IBANMasked, &acc.Currency,
		&v.CategoryName, &v.CategoryIcon, &v.CategoryKind, &v.MerchantName, &tags, &splits)
	v.Bank = acc.Bank
	v.AccountLabel = acc.Label()
	for _, item := range strings.Split(tags, "\x1e") {
		if id, name, ok := strings.Cut(item, "\x1f"); ok {
			n, _ := strconv.ParseInt(id, 10, 64)
			v.Tags = append(v.Tags, Tag{ID: n, Name: name})
		}
	}
	sortTags(v.Tags)
	if splits != "" {
		v.SplitCats = strings.Split(splits, "\x1e")
	}
	return v, err
}

func prefixed(prefix, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = prefix + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

// Import is a row of the imports table.
type Import struct {
	ID         int64
	Filename   string
	Bank       string
	ImportedAt string
	PeriodFrom sql.NullString
	PeriodTo   sql.NullString
	Total      int
	New        int
	Matched    int
	Dupe       int
	Failed     int
}

func RecentImports(ctx context.Context, q Querier, limit int) ([]Import, error) {
	rows, err := q.QueryContext(ctx, `SELECT id, filename, bank, imported_at, period_from, period_to, rows_total, rows_new,
		rows_matched, rows_dupe, rows_failed FROM imports ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Import
	for rows.Next() {
		var im Import
		if err := rows.Scan(&im.ID, &im.Filename, &im.Bank, &im.ImportedAt, &im.PeriodFrom, &im.PeriodTo, &im.Total,
			&im.New, &im.Matched, &im.Dupe, &im.Failed); err != nil {
			return nil, err
		}
		out = append(out, im)
	}
	return out, rows.Err()
}

// MerchantView is a merchant with its usage, for the Rules & merchants page.
type MerchantView struct {
	ID            int64
	Name          string
	CategoryName  string
	Count         int
	Uncategorized int
}

// MerchantsNeedingReview lists merchants that have uncategorized transactions, busiest first.
func MerchantsNeedingReview(ctx context.Context, q Querier, limit int) ([]MerchantView, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.normalized_name, COALESCE(c.name, ''), COUNT(t.id),
			COUNT(t.id) FILTER (WHERE t.category_id IS NULL)
		FROM merchants m JOIN transactions t ON t.merchant_id = m.id LEFT JOIN categories c ON c.id = m.category_id
		WHERE t.is_internal_transfer = 0
		GROUP BY m.id HAVING COUNT(t.id) FILTER (WHERE t.category_id IS NULL) > 0
		ORDER BY 5 DESC, 4 DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MerchantView
	for rows.Next() {
		var m MerchantView
		if err := rows.Scan(&m.ID, &m.Name, &m.CategoryName, &m.Count, &m.Uncategorized); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AISuggestion is a merchant whose category came from the AI and awaits confirmation.
type AISuggestion struct {
	MerchantID   int64
	Merchant     string
	CategoryID   int64
	CategoryName string
	CategoryIcon string
	Count        int
}

func AISuggestions(ctx context.Context, q Querier, limit int) ([]AISuggestion, error) {
	rows, err := q.QueryContext(ctx, `SELECT m.id, m.normalized_name, c.id, c.name, c.icon,
			(SELECT COUNT(*) FROM transactions t WHERE t.merchant_id = m.id AND t.category_origin = 'ai')
		FROM merchants m JOIN categories c ON c.id = m.ai_suggested_category_id
		WHERE m.category_id IS NULL ORDER BY 6 DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AISuggestion
	for rows.Next() {
		var a AISuggestion
		if err := rows.Scan(&a.MerchantID, &a.Merchant, &a.CategoryID, &a.CategoryName, &a.CategoryIcon, &a.Count); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RuleView is a rule with its category name and how many transactions it covers.
type RuleView struct {
	Rule
	CategoryName string
	CategoryIcon string
}

func RuleViews(ctx context.Context, q Querier) ([]RuleView, error) {
	rows, err := q.QueryContext(ctx, `SELECT r.id, r.field, r.match_type, r.pattern, r.category_id, r.priority, r.origin,
			r.created_at, c.name, c.icon
		FROM rules r JOIN categories c ON c.id = r.category_id
		ORDER BY CASE r.origin WHEN 'user' THEN 0 WHEN 'bot' THEN 1 WHEN 'ai' THEN 2 ELSE 3 END, c.name, r.pattern`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RuleView
	for rows.Next() {
		var r RuleView
		if err := rows.Scan(&r.ID, &r.Field, &r.MatchType, &r.Pattern, &r.CategoryID, &r.Priority, &r.Origin,
			&r.CreatedAt, &r.CategoryName, &r.CategoryIcon); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// InflowAccount is an untracked account in the owner's name that sent money
// to a tracked one (a candidate salary account).
type InflowAccount struct {
	IBAN   string
	Bank   string
	Count  int
	Total  int64 // GEL minor
	Last   string
	Salary bool
}

// bankNames maps the two letters after "GE" + check digits in a Georgian IBAN.
// Other banks show their code.
var bankNames = map[string]string{"TB": "TBC Bank", "BG": "Bank of Georgia", "LB": "Liberty Bank"}

// BankFromIBAN names the bank of a (masked) Georgian IBAN.
func BankFromIBAN(iban string) string {
	r := []rune(iban)
	if len(r) >= 6 {
		if n, ok := bankNames[string(r[4:6])]; ok {
			return n
		}
		return string(r[4:6])
	}
	return ""
}

// OwnInflowAccounts lists accounts that aren't imported here but sent money
// as the owner (own transfers without a pair) or are marked as salary accounts.
func OwnInflowAccounts(ctx context.Context, q Querier) ([]InflowAccount, error) {
	salary, err := SalaryAccounts(ctx, q)
	if err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, `SELECT counterparty_account, COUNT(*), SUM(COALESCE(amount_gel_minor, 0)), MAX(occurred_at)
		FROM transactions
		WHERE amount_minor > 0 AND counterparty_account != ''
		  AND counterparty_account NOT IN (SELECT iban_masked FROM accounts)
		  AND transfer_pair_id IS NULL
		  AND (is_internal_transfer = 1 OR type = 'salary')
		GROUP BY counterparty_account ORDER BY 2 DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InflowAccount
	for rows.Next() {
		var a InflowAccount
		if err := rows.Scan(&a.IBAN, &a.Count, &a.Total, &a.Last); err != nil {
			return nil, err
		}
		a.Bank, a.Salary = BankFromIBAN(a.IBAN), salary[a.IBAN]
		out = append(out, a)
	}
	return out, rows.Err()
}

// SourceLabel renders a sources bitmask as "Statement + TBC SMS".
func SourceLabel(bits int) string {
	var names []string
	for _, s := range SourceNames {
		if bits&s.Bit != 0 {
			names = append(names, s.Name)
		}
	}
	if len(names) == 0 {
		return "—"
	}
	return strings.Join(names, " + ")
}

// Itoa is a template helper.
func Itoa(v int64) string { return strconv.FormatInt(v, 10) }
