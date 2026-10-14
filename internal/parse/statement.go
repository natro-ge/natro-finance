// Package parse turns bank exports and (later) SMS / notifications into
// normalized rows. One parser per bank × source (PLAN.md section 7.1).
package parse

import (
	"errors"
	"time"
)

// Row is one statement line, already masked.
type Row struct {
	Sheet               string
	Line                int // 1-based spreadsheet row
	AccountIBAN         string
	Currency            string
	Date                time.Time
	PostedDate          time.Time // zero if the statement has no separate posting date
	Amount              int64     // signed minor units in Currency
	Balance             *int64
	Description         string
	Merchant            string // raw merchant text (not normalized)
	Counterparty        string
	CounterpartyAccount string
	Ref                 string
	Type                string
	OriginalAmount      int64
	OriginalCurrency    string
	CardLast4           string
	MCC                 string
	Raw                 map[string]string // header -> cell, for raw_events
}

// RowError is a line that looked like data but could not be parsed.
type RowError struct {
	Sheet string
	Line  int
	Err   string
	Raw   map[string]string // header -> masked cell, kept so the row can be looked at
}

// SheetInfo describes how a sheet was read (shown on the import preview).
type SheetInfo struct {
	Name      string
	HeaderRow int               // 1-based
	Columns   map[string]string // header text -> canonical field
	IBAN      string
	Currency  string
	Rows      int
}

// Balance is a closing balance found in the statement.
type Balance struct {
	AccountIBAN string
	Currency    string
	At          time.Time
	Minor       int64
}

// Statement is a parsed export file.
type Statement struct {
	Bank       string // TBC / BOG
	Source     string // tbc_xlsx / bog_xlsx
	Filename   string
	Rows       []Row
	Errors     []RowError
	Warnings   []string
	Sheets     []SheetInfo
	Closing    []Balance
	Balances   []Balance // end-of-day balances inside the statement (BoG "ნაშთი" lines)
	OwnerNames []string  // account holder as printed in the statement header
	PeriodFrom time.Time
	PeriodTo   time.Time
}

// ErrUnknownBank means the file didn't say which bank it came from.
var ErrUnknownBank = errors.New("could not tell which bank this statement is from; choose TBC or BoG explicitly")

// ErrNoHeader means no sheet had a recognizable header row.
var ErrNoHeader = errors.New("no sheet has a recognizable header row (need at least a date and an amount column)")
