// Command finance runs the personal finance tracker.
//
//	finance serve   [-db finance.db] [-addr 127.0.0.1:8080]   dashboard
//	finance import  [-db finance.db] [-bank auto|tbc|bog] file.xlsx...
//	finance recategorize                                       re-run rules on everything
//	finance detect-transfers                                   re-run own-transfer detection
//	finance fx                                                 convert foreign amounts to GEL (NBG)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/ledger"
	"tuxa.ge/finance/internal/parse"
	"tuxa.ge/finance/internal/store"
	"tuxa.ge/finance/internal/web"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("finance: ")
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	var err error
	switch cmd {
	case "serve":
		err = serve(ctx, args)
	case "import":
		err = importCmd(ctx, args)
	case "recategorize":
		err = withDB(ctx, args, func(db *store.DB) error {
			n, err := ledger.Recategorize(ctx, db)
			fmt.Printf("%d transactions changed category\n", n)
			return err
		})
	case "detect-transfers":
		err = withDB(ctx, args, func(db *store.DB) error {
			n, err := ledger.DetectTransfers(ctx, db, time.Date(2000, 1, 1, 0, 0, 0, 0, store.Tbilisi), time.Now())
			fmt.Printf("%d transactions newly marked internal\n", n)
			return err
		})
	case "fx":
		err = withDB(ctx, args, func(db *store.DB) error {
			n, err := fx.New(db).FillMissing(ctx)
			fmt.Printf("%d transactions converted to GEL\n", n)
			return err
		})
	case "demo":
		err = demoCmd(ctx, args)
	case "stats":
		err = withDB(ctx, args, func(db *store.DB) error { return statsCmd(ctx, db) })
	case "help", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: finance <command> [flags]

commands:
  serve             run the dashboard (default http://127.0.0.1:8080)
  import FILE...    import .xlsx bank statements
  recategorize      re-run categorization rules on all transactions
  detect-transfers  re-run own-transfer detection over all history
  fx                fetch NBG rates and convert foreign-currency amounts to GEL
  stats             categorization coverage and uncategorized merchants
  demo              create demo.db with six months of made-up data to explore the dashboard

run "finance <command> -h" for flags`)
}

func dbFlag(fs *flag.FlagSet) *string {
	def := os.Getenv("FINANCE_DB")
	if def == "" {
		def = "finance.db"
	}
	return fs.String("db", def, "SQLite database file (env FINANCE_DB)")
}

func withDB(ctx context.Context, args []string, fn func(*store.DB) error) error {
	fs := flag.NewFlagSet("finance", flag.ExitOnError)
	dbPath := dbFlag(fs)
	fs.Parse(args)
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	return fn(db)
}

func serve(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dbPath := dbFlag(fs)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address")
	useFX := fs.Bool("fx", true, "fetch NBG exchange rates after imports")
	fs.Parse(args)

	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	var fxc *fx.Client
	if *useFX {
		fxc = fx.New(db)
	}
	srv, err := web.New(db, fxc)
	if err != nil {
		return err
	}

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return fmt.Errorf("bad -addr: %w", err)
	}
	allowed := []string{"localhost", "127.0.0.1", "::1"}
	if host != "" && host != "0.0.0.0" && host != "::" {
		allowed = append(allowed, host)
	}
	if extra := os.Getenv("FINANCE_HOSTS"); extra != "" {
		allowed = append(allowed, strings.Split(extra, ",")...)
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(allowed),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpSrv.Shutdown(shutdown)
	}()
	abs, _ := filepath.Abs(*dbPath)
	log.Printf("database %s", abs)
	log.Printf("dashboard on http://%s", displayAddr(*addr))
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func displayAddr(addr string) string {
	host, port, _ := net.SplitHostPort(addr)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	return net.JoinHostPort(host, port)
}

func importCmd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("import", flag.ExitOnError)
	dbPath := dbFlag(fs)
	bank := fs.String("bank", "auto", "auto, tbc or bog")
	dry := fs.Bool("dry-run", false, "parse and show what would happen, without saving")
	fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("import: give at least one .xlsx file")
	}
	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	for _, path := range fs.Args() {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		st, err := parse.ParseXLSX(f, filepath.Base(path), *bank)
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for _, w := range st.Warnings {
			fmt.Printf("%s: warning: %s\n", path, w)
		}
		for _, e := range st.Errors {
			fmt.Printf("%s: %s row %d: %s\n", path, e.Sheet, e.Line, e.Err)
		}
		if *dry {
			prev, err := ledger.Preview(ctx, db, st)
			if err != nil {
				return err
			}
			newRows, dupes := 0, 0
			for _, p := range prev {
				if p.Duplicate {
					dupes++
				} else {
					newRows++
				}
			}
			fmt.Printf("%s: %s, %d rows (%d new, %d already imported) — dry run, nothing saved\n",
				path, st.Bank, len(st.Rows), newRows, dupes)
			continue
		}
		res, err := ledger.Import(ctx, db, st)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		fmt.Printf("%s: %s %s – %s: %d new, %d confirmed, %d duplicates, %d failed, %d uncategorized, %d internal\n",
			path, res.Bank, res.PeriodFrom.Format("2006-01-02"), res.PeriodTo.Format("2006-01-02"),
			res.New, res.Matched, res.Duplicates, res.Failed, res.Uncategorized, res.InternalMarked)
	}
	if n, err := fx.New(db).FillMissing(ctx); err != nil {
		fmt.Printf("exchange rates: %v (run \"finance fx\" later)\n", err)
	} else if n > 0 {
		fmt.Printf("converted %d foreign-currency transactions to GEL\n", n)
	}
	return nil
}
