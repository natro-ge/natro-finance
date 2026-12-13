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
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"tuxa.ge/finance/internal/ai"
	"tuxa.ge/finance/internal/auth"
	"tuxa.ge/finance/internal/bot"
	"tuxa.ge/finance/internal/connect"
	"tuxa.ge/finance/internal/fx"
	"tuxa.ge/finance/internal/ingest"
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
	case "gen-token":
		fmt.Println(genToken())
	case "backup":
		err = backupCmd(ctx, args)
	case "ai-suggest":
		err = withDB(ctx, args, func(db *store.DB) error {
			key := os.Getenv("ANTHROPIC_API_KEY")
			if key == "" {
				return errors.New("set ANTHROPIC_API_KEY")
			}
			w := ai.NewWorker(db, ai.New(key))
			total := 0
			for {
				n, err := w.RunOnce(ctx)
				if err != nil {
					return err
				}
				total += n
				if n == 0 {
					break
				}
			}
			fmt.Printf("looked at %d merchants\n", total)
			return nil
		})
	case "auth-reset":
		err = withDB(ctx, args, func(db *store.DB) error {
			if err := auth.Reset(ctx, db); err != nil {
				return err
			}
			fmt.Println("login reset: restart the server and open the setup link it prints")
			return nil
		})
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
  gen-token         print a random secret for FINANCE_INGEST_TOKEN or FINANCE_CONNECT_TOKEN
  ai-suggest        ask Claude for categories of unknown merchants (needs ANTHROPIC_API_KEY)
  backup -out FILE  write a consistent snapshot of the database (safe while serving)
  auth-reset        remove the dashboard password and 2FA (e.g. phone and recovery codes lost)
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
	addr := fs.String("addr", envOr("FINANCE_ADDR", "127.0.0.1:8080"), "listen address (env FINANCE_ADDR)")
	useFX := fs.Bool("fx", true, "fetch NBG exchange rates after imports")
	noAuth := fs.Bool("no-auth", false, "skip the login (only allowed when listening on 127.0.0.1/localhost)")
	cloudflare := fs.Bool("cloudflare", os.Getenv("FINANCE_CLOUDFLARE") == "1",
		"trust CF-Connecting-IP for the client IP (only when Cloudflare alone reaches the app: a tunnel to loopback, or a Cloudflare-only firewall; env FINANCE_CLOUDFLARE=1)")
	tlsCert := fs.String("tls-cert", os.Getenv("FINANCE_TLS_CERT"), "TLS certificate (Cloudflare origin certificate; env FINANCE_TLS_CERT)")
	tlsKey := fs.String("tls-key", os.Getenv("FINANCE_TLS_KEY"), "TLS private key (env FINANCE_TLS_KEY)")
	publicURL := fs.String("public-url", os.Getenv("FINANCE_PUBLIC_URL"), "public base URL for links, e.g. https://fin.tuxa.ge (env FINANCE_PUBLIC_URL)")
	hosts := fs.String("hosts", os.Getenv("FINANCE_HOSTS"), "extra host names to accept, comma-separated, e.g. a Tailscale name (env FINANCE_HOSTS)")
	connectAddr := fs.String("connect-addr", os.Getenv("FINANCE_CONNECT_ADDR"), "loopback address of the read-only connector for your other programs, with FINANCE_CONNECT_TOKEN set (env FINANCE_CONNECT_ADDR)")
	fs.Parse(args)

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return fmt.Errorf("bad -addr: %w", err)
	}
	loopback := host == "localhost" || net.ParseIP(host).IsLoopback()
	if *noAuth && !loopback {
		return errors.New("-no-auth is only allowed when listening on 127.0.0.1 or localhost")
	}
	// Behind a Cloudflare Tunnel the app listens on loopback but is public.
	if *noAuth && (*cloudflare || *publicURL != "") {
		return errors.New("-no-auth can't be combined with -cloudflare or -public-url: the dashboard would be public")
	}
	if (*tlsCert == "") != (*tlsKey == "") {
		return errors.New("give both -tls-cert and -tls-key, or neither")
	}

	db, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if n, err := ledger.RepairCardConversions(ctx, db); err != nil {
		return fmt.Errorf("repair: %w", err)
	} else if n > 0 {
		log.Printf("repaired %d converted card payments that were booked as currency exchanges", n)
	}
	if n, err := ledger.RepairLateCaptures(ctx, db); err != nil {
		return fmt.Errorf("late captures: %w", err)
	} else if n > 0 {
		log.Printf("late captures: %d folded into their statement rows or marked not in the statement", n)
	}
	if n, err := ledger.RetryUnknownAccounts(ctx, db); err != nil {
		return fmt.Errorf("unknown accounts: %w", err)
	} else if n > 0 {
		log.Printf("unknown accounts: %d captures queued again to book on a likely account", n)
	}
	if merged, moved, err := ledger.RepairForeignCaptures(ctx, db); err != nil {
		return fmt.Errorf("foreign captures: %w", err)
	} else if merged+moved > 0 {
		log.Printf("captures: %d SMS/push doubles merged, %d foreign-currency payments moved to their currency sub-account", merged, moved)
	}
	if n, err := ledger.RepairUnlinkedMerchants(ctx, db); err != nil {
		return fmt.Errorf("unlinked merchants: %w", err)
	} else if n > 0 {
		log.Printf("linked %d transactions to the merchant a capture named", n)
	}
	if n, err := ledger.RenormalizeMerchants(ctx, db); err != nil {
		return fmt.Errorf("merchant names: %w", err)
	} else if n > 0 {
		log.Printf("re-linked %d transactions to cleaned-up merchant names", n)
	}

	var fxc *fx.Client
	if *useFX {
		fxc = fx.New(db)
	}
	srv, err := web.New(db, fxc)
	if err != nil {
		return err
	}
	srv.NoAuth, srv.TrustCloudflare = *noAuth, *cloudflare
	// deploy/backup.sh writes the time of each successful backup next to the database.
	stampPath := filepath.Join(filepath.Dir(*dbPath), "last-backup")
	lastBackup := func() (time.Time, bool) {
		b, err := os.ReadFile(stampPath)
		if err != nil {
			return time.Time{}, false
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
		return t, err == nil
	}
	srv.LastBackup = lastBackup
	// deploy/deploy-app.ps1 publishes the app's release next to the database.
	srv.AppDir = filepath.Join(filepath.Dir(*dbPath), "app")

	// Phone capture: /ingest takes messages from paired phones (the app signs
	// them) and, when FINANCE_INGEST_TOKEN is set, from MacroDroid.
	proc := ingest.NewProcessor(db)
	tok := os.Getenv("FINANCE_INGEST_TOKEN")
	if tok != "" && len(tok) < 24 {
		return errors.New("FINANCE_INGEST_TOKEN must be at least 24 characters (finance gen-token makes one)")
	}
	srv.Ingest = &ingest.Handler{DB: db, Token: tok, Devices: srv.Devices, ClientIP: srv.ClientIP, Notify: proc.Notify}
	srv.IngestTokenOn = tok != ""
	srv.PublicURL = strings.TrimSuffix(*publicURL, "/")

	// AI category suggestions: enabled when ANTHROPIC_API_KEY is set.
	var aiWorker *ai.Worker
	if key := os.Getenv("ANTHROPIC_API_KEY"); key != "" {
		aiWorker = ai.NewWorker(db, ai.New(key))
		log.Printf("AI category suggestions on (%s; only merchant names are sent)", ai.Model)
	}

	// Telegram bot: enabled when TELEGRAM_BOT_TOKEN and TELEGRAM_USER_ID are set.
	if tok := os.Getenv("TELEGRAM_BOT_TOKEN"); tok != "" {
		uid, _ := strconv.ParseInt(os.Getenv("TELEGRAM_USER_ID"), 10, 64)
		core := &bot.Core{DB: db, Detail: envOr("TELEGRAM_DETAIL", "full"), PublicURL: strings.TrimSuffix(*publicURL, "/")}
		b, err := bot.New(tok, uid, core)
		if err != nil {
			return fmt.Errorf("telegram: %w", err)
		}
		b.FX = fxc
		sched := &bot.Scheduler{Core: core, Send: b.SendText, LastBackup: lastBackup, SendReply: func(ctx context.Context, r bot.Reply) {
			if _, err := b.Send(ctx, r); err != nil {
				log.Printf("telegram: send: %v", err)
			}
		}}
		sched.Ask = b.Ask
		proc.OnFailure = sched.ParseFailure
		srv.BotOn = true
		go b.Start(ctx)
		go sched.Run(ctx)
		log.Printf("telegram bot on (answers user %d only)", uid)
	} else {
		log.Printf("telegram bot off (set TELEGRAM_BOT_TOKEN and TELEGRAM_USER_ID)")
	}
	srv.OnRetry = proc.Notify
	go proc.Run(ctx)
	if fxc != nil {
		go fxc.RunDaily(ctx) // net worth converts at today's rates
	}
	if aiWorker != nil {
		go aiWorker.Run(ctx)
	}
	// The connector is a door for other programs, not part of the app: one that
	// can't start is only logged, and the dashboard goes on without it.
	if token := os.Getenv("FINANCE_CONNECT_TOKEN"); *connectAddr != "" && token != "" {
		go func() {
			log.Printf("connector on %s (read-only, this server only)", *connectAddr)
			c := connect.New(db, token)
			// The few writes (cash by voice first): a token of their own, off without it.
			if write := os.Getenv("FINANCE_CONNECT_WRITE_TOKEN"); write != "" && len(write) >= 24 && write != token {
				c.WriteToken = write
				log.Printf("connector writes on (cash, categorize, note, undo)")
			}
			if err := c.Serve(ctx, *connectAddr); err != nil {
				log.Printf("connector off: %v", err)
			}
		}()
		// What happened, for /events: the same summaries as the Telegram bot's, bot or no bot.
		reports := &bot.Core{DB: db, Detail: envOr("TELEGRAM_DETAIL", "full"), PublicURL: strings.TrimSuffix(*publicURL, "/")}
		watcher := &connect.Watcher{DB: db, Now: time.Now, Weekly: reports.WeeklyReport, Monthly: reports.MonthlyReport}
		go watcher.Run(ctx)
	} else {
		log.Printf("connector off (set FINANCE_CONNECT_ADDR and FINANCE_CONNECT_TOKEN)")
	}

	allowed := []string{"localhost", "127.0.0.1", "::1"}
	if host != "" && host != "0.0.0.0" && host != "::" {
		allowed = append(allowed, host)
	}
	for _, h := range strings.Split(*hosts, ",") {
		if h = strings.TrimSuffix(strings.TrimSpace(h), "."); h != "" {
			allowed = append(allowed, h)
		}
	}

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(allowed),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    32 << 10,
	}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		httpSrv.Shutdown(shutdown)
	}()

	scheme := "http"
	if *tlsCert != "" {
		scheme = "https"
	}
	base := strings.TrimSuffix(*publicURL, "/")
	if base == "" {
		base = scheme + "://" + displayAddr(*addr)
	}
	abs, _ := filepath.Abs(*dbPath)
	log.Printf("database %s", abs)
	log.Printf("dashboard on %s", base)
	switch configured, err := srv.Auth.Configured(ctx); {
	case err != nil:
		return err
	case *noAuth:
		log.Printf("WARNING: login disabled (-no-auth)")
	case !configured:
		log.Printf("login isn't set up yet. Open this one-time link to set it up:")
		log.Printf("    %s/setup?token=%s", base, srv.Auth.SetupToken())
	}
	if srv.IngestTokenOn {
		log.Printf("phone capture on %s/ingest (MacroDroid's token and paired phones)", base)
	} else {
		log.Printf("phone capture on %s/ingest for paired phones (set FINANCE_INGEST_TOKEN for MacroDroid)", base)
	}

	if *tlsCert != "" {
		err = httpSrv.ListenAndServeTLS(*tlsCert, *tlsKey)
	} else {
		err = httpSrv.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func genToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		log.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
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
