# Natro Finance

The money side of [Natro](https://github.com/natro-ge/natro), and an app of its own: a personal finance tracker for TBC Bank and Bank of Georgia: statement imports,
automatic categorization, own-transfer detection, and a web dashboard. One Go
binary with SQLite. See [PLAN.md](PLAN.md) for the full design and roadmap.

**Status:** live at fin.tuxa.ge with two years of TBC and BoG history.
Payments arrive in real time from bank SMS and notifications (via the own
Android app in `android/`) and are confirmed
by the weekly statement import. Categorization is automatic (rules, MCC codes,
AI suggestions), and there's net worth, budgets, subscriptions, trends,
year-over-year comparisons, a cash wallet, payments shared with other people,
savings goals, printable monthly reports, a quiet Telegram bot (weekly and
monthly reports, commands, a few alerts), 2FA login and nightly encrypted backups. The full list is in
[docs/FEATURES.md](docs/FEATURES.md); setup steps are in
[docs/GO-LIVE.md](docs/GO-LIVE.md).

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
| `gen-token` | Random secret for `FINANCE_INGEST_TOKEN` or `FINANCE_CONNECT_TOKEN` |
| `backup -out FILE` | Consistent database snapshot (safe while serving) |
| `auth-reset` | Remove the dashboard password and 2FA |

The mask tool prepares real exports as test samples:

```bash
go run ./cmd/mask -inspect private/statement.xlsx
```

It also prints masked templates of the notifications a database has
captured, opening it read-only (safe on the live server):

```bash
mask -inspect -raw bog_push,gwallet -min 3 -db /var/lib/finance/finance.db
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
internal/parse    statement and SMS parsers (generic .xlsx reader + TBC / BoG profiles)
internal/ingest   /ingest endpoint for phone capture, and the message processor
internal/device   phone pairing, signed requests, fingerprint login challenges
internal/ledger   import, dedupe, reconciliation, own-transfer detection, gap checks
internal/categorize  merchant normalization and the rules engine
internal/ai       AI category suggestions for unknown merchants
internal/networth balances and net worth from statement / SMS anchors
internal/recurring   subscription and bill detection
internal/bot      Telegram bot: commands, reports, alerts
internal/fx       National Bank of Georgia rates
internal/money    amounts in minor units: parsing and formatting
internal/textutil Georgian-aware string helpers
internal/auth     password + TOTP login, sessions, recovery codes
internal/mask     masking of IBANs, cards, IDs, phones, names
internal/web      dashboard (html/template + htmx + Chart.js, embedded) and the app's /api/v1
internal/connect  read-only connector for your other programs (Natro): a contract of its own
deploy/           systemd unit, server setup, deploy and backup scripts
android/          the phone app (Kotlin, Compose): capture, outbox, widget, the dashboard
docs/ANDROID.md      building, installing and pairing the phone app
docs/STATEMENTS.md   exporting statements, teaching the parser a new format
docs/FEATURES.md     every feature, numbered
docs/GO-LIVE.md      server, tunnel, bot and backup setup
docs/CONNECT.md      the connector: what it answers and how it keeps working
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
- The connector is off unless its address and token are set, listens on a
  loopback port the tunnel doesn't forward, and only reads. What reads it
  decides what goes on from there: Natro's financist sends what you ask it about
  to Anthropic, amounts included.
- `*.db`, `private/`, `testdata/samples/` and env files are git-ignored.
