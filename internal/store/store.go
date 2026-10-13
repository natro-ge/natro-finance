// Package store owns the SQLite database: opening it, migrations, and queries
// shared by the rest of the app.
package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"tuxa.ge/finance/internal/mask"
	"tuxa.ge/finance/internal/textutil"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// TimeLayout is how timestamps are stored: local Tbilisi time, no zone suffix.
const TimeLayout = "2006-01-02T15:04:05"

// DateLayout is used for date-only columns (fx_rates.date) and date filters.
const DateLayout = "2006-01-02"

// Tbilisi is the zone all stored timestamps are in.
var Tbilisi = mustZone("Asia/Tbilisi")

func mustZone(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		// Georgia has been UTC+4 without DST since 2005.
		return time.FixedZone("GET", 4*60*60)
	}
	return loc
}

// FormatTime converts t to the stored representation.
func FormatTime(t time.Time) string { return t.In(Tbilisi).Format(TimeLayout) }

// ParseTime parses a stored timestamp (or a bare date).
func ParseTime(s string) (time.Time, error) {
	if len(s) == len(DateLayout) {
		return time.ParseInLocation(DateLayout, s, Tbilisi)
	}
	return time.ParseInLocation(TimeLayout, s, Tbilisi)
}

// DB wraps *sql.DB. SQLite allows one writer at a time, so the pool is limited
// to a single connection: callers must never hold a transaction while issuing
// queries on DB itself.
type DB struct {
	*sql.DB
}

// Open opens (creating if needed) the database at path and applies migrations.
func Open(ctx context.Context, path string) (*DB, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	if path == ":memory:" {
		dsn = "file::memory:?_pragma=foreign_keys(1)"
	}
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	db := &DB{sqlDB}
	if err := db.migrate(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := db.seed(ctx); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("seed: %w", err)
	}
	return db, nil
}

func (db *DB) migrate(ctx context.Context) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	applied := map[int]bool{}
	rows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			rows.Close()
			return err
		}
		applied[v] = true
	}
	rows.Close()

	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, e := range entries {
		name := e.Name()
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %s: bad name", name)
		}
		if applied[version] {
			continue
		}
		body, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		err = db.InTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(body)); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)`,
				version, FormatTime(time.Now()))
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// InTx runs fn inside a transaction, committing if it returns nil.
func (db *DB) InTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Querier is satisfied by *sql.DB, *sql.Tx and *DB.
type Querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Setting reads a value from the settings table ("" if unset).
func Setting(ctx context.Context, q Querier, key string) (string, error) {
	var v string
	err := q.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

// SetSetting stores a value in the settings table.
func SetSetting(ctx context.Context, q Querier, key, value string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Setting keys.
const (
	SettingOwnerNames     = "owner_names"     // comma-separated names as they appear on statements
	SettingSalaryAccounts = "salary_accounts" // comma-separated masked IBANs whose transfers in are salary
)

// SalaryAccounts returns the masked IBANs of untracked accounts (e.g. the
// owner's account at another bank where the employer pays) whose transfers
// into tracked accounts count as salary rather than own transfers.
func SalaryAccounts(ctx context.Context, q Querier) (map[string]bool, error) {
	v, err := Setting(ctx, q, SettingSalaryAccounts)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, a := range strings.Split(v, ",") {
		if a = mask.IBAN(a); a != "" {
			out[a] = true
		}
	}
	return out, nil
}

// AddOwnerNames appends names (e.g. the account holder printed on a statement)
// to the owner_names setting, skipping ones already there.
func AddOwnerNames(ctx context.Context, q Querier, names []string) (int, error) {
	have, err := OwnerNames(ctx, q)
	if err != nil {
		return 0, err
	}
	known := map[string]bool{}
	for _, h := range have {
		known[h] = true
	}
	cur, err := Setting(ctx, q, SettingOwnerNames)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, n := range names {
		n = strings.TrimSpace(strings.ReplaceAll(n, ",", " "))
		if n == "" || known[textutil.Fold(n)] {
			continue
		}
		known[textutil.Fold(n)] = true
		if strings.TrimSpace(cur) != "" {
			cur += ", "
		}
		cur += n
		added++
	}
	if added == 0 {
		return 0, nil
	}
	return added, SetSetting(ctx, q, SettingOwnerNames, cur)
}

// OwnerNames returns the owner's names (upper-cased) used to recognize own transfers.
func OwnerNames(ctx context.Context, q Querier) ([]string, error) {
	v, err := Setting(ctx, q, SettingOwnerNames)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, n := range strings.Split(v, ",") {
		if n = strings.TrimSpace(n); n != "" {
			names = append(names, textutil.Fold(n))
		}
	}
	return names, nil
}
