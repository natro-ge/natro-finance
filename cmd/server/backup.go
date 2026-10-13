package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"tuxa.ge/finance/internal/store"
)

// backupCmd writes a snapshot with VACUUM INTO, which is consistent even
// while the server is writing (WAL mode). deploy/backup.sh encrypts and
// uploads it.
func backupCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	dbPath := dbFlag(fs)
	out := fs.String("out", "", "snapshot file to create (must not exist)")
	fs.Parse(args)
	if *out == "" {
		return errors.New("backup: -out is required")
	}
	if _, err := os.Stat(*out); err == nil {
		return fmt.Errorf("backup: %s already exists", *out)
	}
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, *out); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	// Check the snapshot opens and has the data.
	snap, err := store.Open(ctx, *out)
	if err != nil {
		return fmt.Errorf("backup: snapshot unreadable: %w", err)
	}
	defer snap.Close()
	var n int
	if err := snap.QueryRowContext(ctx, `SELECT COUNT(*) FROM transactions`).Scan(&n); err != nil {
		return fmt.Errorf("backup: snapshot check: %w", err)
	}
	fmt.Printf("wrote %s (%d transactions)\n", *out, n)
	return nil
}
