# Finance

A personal finance tracker for TBC Bank and Bank of Georgia: statement imports,
automatic categorization, own-transfer detection, and a web dashboard. One Go
binary with SQLite. See [PLAN.md](PLAN.md) for the full design and roadmap.

**Status:** Phase 1 (local). Real TBC and BoG statement exports import end to end
(Jul–Oct 2026 imported, 99% categorized). Next steps are in
[docs/PHASE0.md](docs/PHASE0.md).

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
| `serve [-addr 127.0.0.1:8080] [-fx=false]` | Dashboard |
| `import [-bank auto\|tbc\|bog] [-dry-run] FILE.xlsx…` | Import statements (re-importing overlaps is safe) |
| `recategorize` | Re-run rules on every automatically categorized transaction |
| `detect-transfers` | Re-run own-transfer detection over all history |
| `fx` | Fetch NBG rates and convert foreign-currency amounts to GEL |
| `demo [-db demo.db]` | Create a database of made-up data |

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
internal/fx       National Bank of Georgia rates
internal/mask     masking of IBANs, cards, IDs, phones, names
internal/web      dashboard (html/template + htmx + Chart.js, embedded)
docs/PHASE0.md    what's needed from you next
```

## Security notes (Phase 1)

- The dashboard listens on `127.0.0.1` only. It has no login yet; password +
  TOTP arrives in Phase 2, before anything goes on a server.
- Requests with a foreign `Host` header get a 404, which blocks DNS rebinding.
  Cross-site POSTs are rejected. Every page is sent with
  `Cache-Control: no-store`.
- Card numbers and IBANs are masked before anything is stored.
- `*.db`, `private/` and `testdata/samples/` are git-ignored.
