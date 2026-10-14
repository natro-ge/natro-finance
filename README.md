# Finance

A personal finance tracker for TBC Bank and Bank of Georgia: statement imports,
automatic categorization, own-transfer detection, and a web dashboard. One Go
binary with SQLite. See [PLAN.md](PLAN.md) for the full design and roadmap.

**Status:** Phase 1 done on real data (TBC + BoG, Jul–Oct 2026, 99%
categorized). Phase 2 is live at fin.tuxa.ge: login with 2FA, phone capture
via `/ingest` and the TBC/BoG SMS parsers, the Telegram bot, AI suggestions,
Health page (setup steps in [docs/GO-LIVE.md](docs/GO-LIVE.md)). Phase 3 adds
net worth (accounts plus assets and debts by hand), budgets with alerts,
subscription and bill detection with reminders, balance-gap checks on TBC
SMS, and weekly/monthly reports.

## Run

Requires Go 1.25+ (built with 1.27).

```bash
go build -o finance.exe ./cmd/server
```

```bash
./finance.exe demo -db demo.db
```

```bash
./finance.exe serve -db demo.db
```

Then open http://127.0.0.1:8080. Without `-db`, the app uses `finance.db` (or
`$FINANCE_DB`).

| Command | What it does |
|---|---|
| `serve [-addr 127.0.0.1:8080] [-no-auth] [-tls-cert … -tls-key …] [-cloudflare]` | Dashboard, `/ingest`, Telegram bot (settings via env, see `deploy/finance.env.example`) |
| `import [-bank auto\|tbc\|bog] [-dry-run] FILE.xlsx…` | Import statements (re-importing overlaps is safe) |
| `recategorize` | Re-run rules on every automatically categorized transaction |
| `detect-transfers` | Re-run own-transfer detection over all history |
| `fx` | Fetch NBG rates and convert foreign-currency amounts to GEL |
| `demo [-db demo.db]` | Create a database of made-up data |
| `stats` | Categorization coverage and what's left |
| `ai-suggest` | Ask Claude Haiku 5.5 for unknown merchants' categories (needs `ANTHROPIC_API_KEY`) |
| `gen-token` | Random secret for `FINANCE_INGEST_TOKEN` |
| `backup -out FILE` | Consistent database snapshot (safe while serving) |
| `auth-reset` | Remove the dashboard password and 2FA |

The mask tool prepares real exports as test samples:

```bash
go run ./cmd/mask -inspect private/statement.xlsx
```

## Test

```bash
go test ./...
```

## Layout

```
cmd/server        the finance binary (serve, import, …)
cmd/mask          mask / inspect real exports for samples
internal/store    SQLite schema, migrations, seed categories & rules, queries
internal/parse    statement parsers (generic .xlsx reader + TBC / BoG profiles)
internal/ledger   import, dedupe, reconciliation, own-transfer detection
internal/categorize  merchant normalization and the rules engine
internal/networth balances and net worth from statement / SMS anchors
internal/recurring   subscription and bill detection
internal/bot      Telegram bot: payment messages, commands, reports, alerts
internal/fx       National Bank of Georgia rates
internal/mask     masking of IBANs, cards, IDs, phones, names
internal/web      dashboard (html/template + htmx + Chart.js, embedded)
docs/PHASE0.md    what's needed from you next
```

## Security notes

- Login: Argon2id password plus TOTP (or a single-use recovery code), a
  15-minute lockout after 5 failures, and 30-day `__Host-` session cookies
  (Secure, HttpOnly, SameSite=Strict). First-run setup needs a one-time link
  printed at startup. `-no-auth` only works on 127.0.0.1.
- `/ingest` answers 404 without the token; any path the app doesn't have
  is also a 404. Requests with a foreign Host header are rejected, cross-site
  POSTs are blocked, and every page is `Cache-Control: no-store`.
- In production the app listens on 127.0.0.1 only and is published through a
  Cloudflare Tunnel (`cloudflared` dials out), so the VPS opens no ports for it.
- Card numbers and IBANs are masked before anything is stored. OTPs and
  messages from non-bank senders are never stored with their text.
- AI suggestions send only normalized merchant names; names that look like
  people are never sent.
- `*.db`, `private/`, `testdata/samples/` and env files are git-ignored.
