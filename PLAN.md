# Personal Finance Tracker — Plan

Track spending across **TBC Bank** and **Bank of Georgia** automatically: capture transactions in real time from the phone, confirm them with statement imports, and explore everything through a **Telegram bot** and a **web dashboard**.

---

## 1. Goals

1. **See where money goes**: categories, monthly breakdowns, top merchants, trends.
2. **Budgets & alerts**: monthly limits per category, with warnings at 80% and 100%.
3. **Net worth / balances**: total across both banks and all currencies (GEL/USD/EUR), tracked over time.
4. **Subscriptions & bills**: detect recurring charges and remind before they hit.

## 2. Decisions

| Topic | Decision |
|---|---|
| Phone | Android |
| TBC real-time source | SMS |
| BoG real-time source | SMS (enabled). BoG app push kept as a backup source |
| Google Wallet | Capture its notifications if they include amount/merchant (to be tested) |
| Source of truth | Bank statement export (.xlsx), imported **weekly** |
| Interface | Telegram bot (quick, real-time) + web dashboard (deep analysis) |
| Hosting | The existing VPS (`natro-vps`, Ubuntu 26.04), shared with other small services |
| Network | `fin.tuxa.ge` published through a **Cloudflare Tunnel**: the app listens on 127.0.0.1 and `cloudflared` dials out, so the VPS opens no port. Only two things are reachable: the token-protected `/ingest` endpoint and the dashboard. **No VPN on the phone** |
| Dashboard login | Password + 6-digit TOTP code from an authenticator app |
| Phone app | Dashboard installable as a web app (PWA) from Phase 2. Own Kotlin app in Phase 4 with its own capture settings, replacing MacroDroid (decided 20 Oct 2026: MacroDroid hasn't missed payments, but a native app is wanted) |
| Language | **Go**: single binary, ~15–30 MB RAM, instant pages, trivial deploy |
| AI categorization | Yes. Only the **merchant name** is sent (Claude Haiku 5.5), never amounts or account data |
| Bank credentials | **Never stored or used.** No scraping of internet banking |
| Net worth | Tracked TBC/BoG accounts, plus assets and debts entered by hand (another bank's account, a loan, savings elsewhere) |
| Balance history | Starts with the statements (Jul 2026). The SMS export's older balances aren't imported |
| Cash | A cash wallet from the first count: ATM withdrawals move money into it instead of counting as spending; counts (asked every Sunday) book what wasn't logged |
| Shared payments | "Someone owes me part of this": only your part is spending; their part is owed to you (an asset) until paid back |
| Category splits | One payment can be split across categories; each part counts in its own category everywhere, and the payment's own category keeps the rest |
| Tags | Any number per transaction, across categories (a trip, a wedding), each with its own page |
| Savings goals | Follow the balances of linked accounts and hand-added items |
| Other programs | A read-only connector on a local port (docs/CONNECT.md), for Natro first. It's a contract: fields are only ever added, and a test stops a deploy that drops one. Finance doesn't depend on what reads it (5 Nov 2026) |
| Natro's financist | What it asks about (amounts, merchants, balances) goes to Anthropic through Natro: your call, 5 Nov 2026, for a planner that judges on real numbers. The categorizer's AI stays as it was, merchant names only |

## 3. Data sources

| Source | Captures | Reliability | Role |
|---|---|---|---|
| TBC SMS | Card payments, ATM, some transfers, balance | High | Primary real-time (TBC) |
| BoG SMS | Card payments, ATM, some transfers, balance | High (verify small amounts) | Primary real-time (BoG) |
| BoG app push | Larger transactions only (small ones missing) | Medium | Backup / merchant-name enrichment |
| Google Wallet notification | Tap-to-pay purchases (if bank shares details) | Unknown, needs testing | Backup for small purchases |
| Statement .xlsx (both banks) | **Everything**: transfers, fees, interest, salary, final FX amounts | Complete | Source of truth, reconciliation |
| Manual (`/add` in bot) | Cash spending | n/a | Cash tracking |

## 4. Architecture

```
 ANDROID PHONE                         VPS (one Go binary)                              YOU
 ─────────────                         ───────────────────                              ───
 TBC SMS ─────────┐
 BoG SMS ─────────┤  MacroDroid
 BoG push ────────┤  HTTP POST  ──►  /ingest ──► raw_events (every message, kept forever)
 Google Wallet ───┘  (HTTPS+token)                   │
                                                     ▼
 Statement .xlsx ── dashboard / bot upload ──►  parsers (per bank × source)
                                                     ▼
                                normalize → merge duplicates → categorize
                                → detect own transfers → FX to GEL → gap check
                                                     ▼
                                                  SQLite ──► Telegram bot ──► phone
                                                         └─► Dashboard   ──► browser (HTTPS + 2FA login)
```

Core principles:

1. **Log raw first, parse second.** Every SMS/notification is stored before parsing. When a bank changes its wording, fix the parser and re-run it over history. Nothing is lost.
2. **Real-time = pending, statement = confirmed.** Statement import confirms pending transactions, corrects final amounts (FX, holds), and adds anything the phone missed.
3. **Balances are data.** Each SMS includes the balance, which feeds net worth and gap detection.
4. **Every correction teaches.** Recategorizing a merchant creates a rule, so the same fix is never needed twice.
5. **Money is stored as integers** (tetri/cents), never floats.

## 5. Tech stack

| Part | Choice | Notes |
|---|---|---|
| Language | Go | Cross-compile on Windows: `GOOS=linux go build` |
| Database | SQLite (`modernc.org/sqlite`, pure Go), WAL mode | No CGO, so it builds on Windows for Linux. Years of data stay under ~50 MB |
| Excel import | `github.com/xuri/excelize/v2` | Both banks' statements |
| Telegram | `github.com/go-telegram/bot` | Long polling, outbound only, so no public port needed |
| Dashboard | Go `html/template` + htmx + Chart.js, embedded via `embed.FS` | No separate frontend build, everything ships in one binary |
| AI | Anthropic Go SDK, Claude Haiku 5.5 | Batched, cached per merchant |
| FX rates | National Bank of Georgia official daily rates | Fetched once a day, stored locally |
| Phone capture | MacroDroid (Phase 2), own Android app (Phase 4) | See section 10.1 |
| Android app (Phase 4, 6) | Kotlin, Compose, kotlinx.serialization, SQLite outbox, WorkManager, BiometricPrompt, Jetpack Glance, ML Kit code scanner | Capture, settings and the whole dashboard as native screens on `/api/v1` (section 10.2). Built with Gradle in `android/` |
| HTTPS | Cloudflare Tunnel (`cloudflared`), HTTPS at Cloudflare's edge | No certificate to manage and no inbound port, so the VPS firewall and its other services stay untouched. No Caddy/Nginx process |
| 2FA | `github.com/pquerna/otp` (TOTP) + `golang.org/x/crypto/argon2` (password hash) | Works with any authenticator app |
| Backups | Nightly `VACUUM INTO` snapshot, age-encrypted, uploaded to object storage (Cloudflare R2 / Backblaze B2) | Keep 30 days, test restores |

## 6. Data model (SQLite)

| Table | Key columns | Purpose |
|---|---|---|
| `accounts` | id, bank (`TBC`/`BOG`), name, iban_masked, currency, type (current/card/savings/deposit) | One row per IBAN × currency (Georgian accounts are multi-currency) |
| `cards` | id, account_id, last4, label | Maps the card digits in an SMS to an account |
| `raw_events` | id, client_event_id (unique, makes retries safe), received_at, source, sender_or_package, body, parse_status, parser_version, error, transaction_id, device_id, duplicate_of | Immutable log of every incoming message / statement row. `device_id` is the phone that sent it (NULL = MacroDroid's token); `duplicate_of` marks the second capturer's copy, which is never parsed |
| `transactions` | id, account_id, occurred_at, posted_at, amount_minor (signed), currency, amount_gel_minor, fx_rate, type, merchant_raw, merchant_id, category_id, status, is_internal_transfer, transfer_pair_id, sources (bitmask), statement_ref, note | The ledger |
| `merchants` | id, normalized_name, category_id, ai_suggested_category_id, confirmed | Merchant cache, so AI is asked once per merchant |
| `categories` | id, name, parent_id, icon (key, optionally with a colour), kind (expense/income/transfer), builtin | `builtin` is the seeded name, kept when the category is renamed |
| `rules` | id, field, match_type (contains/regex/equals), pattern, category_id, priority, origin (seed/user/bot/ai) | Categorization rules |
| `budgets` | id, category_id, monthly_limit_gel_minor, alert_at (e.g. 80,100) | |
| `balance_snapshots` | account_id, at, balance_minor, source | From SMS and statement closing balances |
| `fx_rates` | date, currency, rate_to_gel | NBG official |
| `recurring` | id, match_key (merchant or counterparty), name, typical_amount, currency, typical_gel, period (weekly/monthly/quarterly/yearly), charges, first/last_seen, next_expected, status (candidate/confirmed/dismissed) | Subscriptions & bills |
| `manual_items`, `manual_values` | name, kind (asset/debt), currency; dated values | Net worth items the app can't see |
| `alerts_sent` | kind, key, sent_at | Avoid duplicate alerts |
| `devices` | id, name, upload_public_key, login_public_key, created_at, last_seen, revoked_at | Paired phones (Phase 4 app) |
| `pairing_codes`, `device_nonces` | code_hash, expires_at, device_id; nonce, expires_at | One-time QR codes; nonces of signed requests, kept until their timestamp would be refused anyway |
| `shares` | transaction_id, person, amount_minor, status (open/paid/forgiven), repaid_by, settled_at | Part of a payment someone owes back; `transactions.shared_minor` sums the open and paid ones |
| `splits` | transaction_id, category_id, amount_minor (signed like the transaction) | Parts booked to other categories; `transactions.split_minor` sums them. Totals read the `tx_parts` view: the transaction's own category with the rest, then each split. A trigger shrinks splits that no longer fit when the amount changes |
| `tags`, `transaction_tags` | name (unique, any case); transaction_id, tag_id | Tags across categories |
| `goals`, `goal_links` | name, target_minor, currency, target_date, start_date, archived; account or manual item | Savings goals |

**Transaction `type`**: purchase, atm_withdrawal, transfer_in, transfer_out, fx_exchange, fee, interest, refund, salary, other.
**Transaction `status`**: pending (real-time only), confirmed (matched to statement), missing (placeholder from gap detection / Wallet without amount), declined, not_in_statement (pending > 10 days with no statement match).

## 7. Processing rules

### 7.1 Parsing
- One parser per **bank × source**: `tbc_sms`, `bog_sms`, `bog_push`, `gwallet`, `tbc_xlsx`, `bog_xlsx`.
- Each parser is covered by **golden tests** built from real (masked) samples in `testdata/`.
- A message that fails to parse goes to `raw_events` with `parse_status=failed`, and the bot alerts you ("TBC SMS format changed?").
- OTP codes, marketing, and login alerts are recognized and marked `ignored`.
- Card numbers and IBANs are masked **at ingest**.

### 7.2 Merging duplicates (real-time sources)
One purchase can produce a BoG SMS + BoG push + Google Wallet notification. Merge when:
- same amount and currency, **and**
- |Δtime| ≤ 5 min, **and**
- same card/account (when the source reveals it).

Keep the best merchant name, and record all sources in the `sources` bitmask.

### 7.3 Statement reconciliation
For each statement row, find a pending transaction with:
- the same account,
- the same amount (or the same original-currency amount for foreign purchases; otherwise GEL within ±3%),
- a date within ±3 days,
- and a similar merchant.

Then:
- **Matched:** update to the statement's final amount/date, set `status=confirmed`.
- **Unmatched statement row:** create a new confirmed transaction (fees, transfers, interest, missed payments).
- **Pending > 10 days without a match:** mark `not_in_statement` (likely a reversed hold) and exclude it from totals.

### 7.4 Gap detection (balance check)
SMS include the balance after each transaction. For consecutive SMS on the same account:
`expected = previous_balance + amount`. If `|expected − reported| > 0.01`:
- create a `missing` placeholder for the difference,
- the bot asks: "−3.40 ₾ unaccounted on BoG between 12:10 and 15:45. What was it?"
- the weekly statement import replaces it with the real transaction.

Caveat: SMS balance is usually the *available* balance (it includes holds), so compare only consecutive SMS. Treat this as a hint, not truth.

**As built (Phase 3).** Measured on the real SMS export (`cmd/mask -inspect -sms -gaps`): BoG SMS state **no balance**, so this only works for TBC. Of 773 consecutive TBC balance pairs, 207 don't add up, mostly by less than 1 ₾ or by money coming in (transfers TBC doesn't text about). So:
- the check counts everything captured between the two SMS (and the SMS's own transaction), and skips windows with a foreign-currency payment, a payment without an amount, or more than 4 days between the SMS;
- only money **going out, at least 1.00**, becomes a placeholder (source "Balance check", status `missing`); money coming in is left to the statement;
- a late SMS for that amount fills the placeholder in; the statement import confirms it with the matching row (its time, merchant, category), or retires it as `not_in_statement` once the statement covers that day without one.

**Turned off 28 Oct 2026.** TBC is rarely used now, and every placeholder was a question to answer. SMS balances still feed net worth; placeholders booked before stay until a statement confirms or retires them.

### 7.5 Own-transfer detection
Mark both sides as `is_internal_transfer` (excluded from income/expense) when:
- an outgoing transfer from your account A matches an incoming transfer to your account B,
- with the same amount (or the FX-converted equivalent),
- within ±2 days.

Currency exchanges between your own sub-accounts (GEL ↔ USD) count as internal too.

### 7.6 Categorization pipeline
1. **Normalize merchant**: uppercase, strip terminal IDs, digits, city/country suffixes, and legal prefixes (`LTD`, `შპს`). Example: `NIKORA 123 TBILISI GE` becomes `NIKORA`.
2. **User rules** (highest priority), then **seed rules**.
3. **Merchant cache** (already known merchant).
4. **AI suggestion** (Claude Haiku 5.5): send only the normalized merchant name and the category list, get back `{category, confidence}`. It's stored as a *suggestion* that you confirm on the Rules page (the weekly report counts what's waiting). Confirming creates a rule.
5. Fallback: `Uncategorized`.

**Seed categories:** Groceries, Restaurants & Cafés, Food delivery, Taxi, Fuel, Public transport, Utilities, Mobile & Internet, Rent, Health & Pharmacy, Shopping, Entertainment, Subscriptions, Travel, Education, Gifts, Fees & Interest, Cash withdrawals, Transfers (internal), Income: Salary, Income: Other.

**Seed rules (examples):**

| Merchant contains | Category |
|---|---|
| GLOVO, WOLT | Food delivery |
| BOLT, YANDEX | Taxi |
| NIKORA, CARREFOUR, SPAR, FRESCO, AGROHUB, GOODWILL, ORI NABIJI | Groceries |
| AVERSI, PSP, GPC, PHARMADEPOT | Health & Pharmacy |
| MAGTI, SILKNET, CELLFIE | Mobile & Internet |
| TELASI, GWP, TBILISI ENERGY | Utilities |
| GULF, ROMPETROL, SOCAR, LUKOIL, WISSOL | Fuel |
| NETFLIX, SPOTIFY, APPLE.COM, GOOGLE | Subscriptions |

### 7.7 Subscriptions detection
A **candidate** is a merchant with ≥ 2–3 charges that have:
- a similar amount (±10%),
- a regular interval (weekly / monthly / yearly, ±3 days).

You confirm or dismiss each candidate. Confirmed ones get a "next expected" date and a reminder 2 days before.

**As built (Phase 3).** Payees are merchants, or for transfers (rent) the counterparty's account. Foreign charges compare their own price, not the GEL amount. Charges far from the median (a one-off purchase from the same shop) are left out; monthly gaps may be 25–35 days, or twice that (one skipped charge); a price change continues the same subscription. Two charges are enough for a monthly plan when the amounts match within 2%; weekly needs three. Detection runs daily (new candidates arrive in Telegram with Yes / No buttons), and on the Subscriptions page and `/subs`. Candidates that stop qualifying disappear; confirmed ones stay and show as late. **A subscription is a plan, not a merchant (Dec 2026):** a confirmed plan keeps the range of prices it has been charged at (`amount_low`/`amount_high`, widening only). At its merchant, categorization passes over Subscriptions (rules, the merchant's own category, MCC, AI) for charges outside that range, so other services from the same company aren't counted as the subscription. Confirming, dismissing or a confirmed plan's price moving re-runs categorization.

### 7.8 Net worth
- Latest balance per account × currency (SMS snapshot or statement closing balance).
- Converted to GEL with the NBG rate for that date.
- A daily series feeds the trend chart.

**As built (Phase 3).** Balances banks state are anchors: statement closing balances (the booked balance at the end of the statement's last day) and TBC SMS (the available balance). The balance at any time is the nearest earlier anchor plus the transactions since, or before the first anchor, the first anchor minus the transactions in between. Statement rows follow their booking date. After a statement, captures it hasn't booked (from up to 10 days before its end) are added, which gives the available balance. On real data the end-of-day TBC balance matches the statement's running balance on every day. Rates: the newest stored NBG rate on or before each day; today's are fetched daily.

## 8. Telegram bot

**Security:** the bot replies only to your Telegram user ID. Amount/merchant detail level is configurable, since Telegram chats are not end-to-end encrypted.

**Quiet by design (28 Oct 2026).** Captured payments send no message: until then every payment got one with category buttons, and it was too much. Categories, notes and AI suggestions are handled on the dashboard, and a payment that came without an amount gets it from the transaction's editor. The weekly report lists what's waiting. Budget alerts moved into the weekly report too, and the "no SMS for days" capture check is gone (the phone app warns on the phone itself when it loses SMS permission or notification access).

- No emojis: messages use bold titles, italics and bullets (Telegram HTML).
- Parser failure, at most once a day per source: "Couldn't read a bog_sms message… did the bank change its format?"

**Commands**

| Command | Action |
|---|---|
| `/today`, `/week`, `/month [category]` | Spending summary |
| `/budget` | Progress per category |
| `/balance` | Balances per account + net worth in GEL |
| `/subs` | Subscriptions + next charges, with Yes / No buttons for new candidates |
| `/report` | Last month's report |
| `/add 15 taxi` | Log a cash expense (`/add 20 usd dinner` in another currency) |
| `/cash`, `/cash 80` | The cash wallet; record a count |
| `/owed` | Who owes you what |
| `/goals` | Savings goals |
| `/undo` | Revert last change |
| *(send .xlsx file)* | Import a bank statement directly from the phone |

**Scheduled**

| When | Message |
|---|---|
| Sunday 20:00 | Weekly summary: spending, budgets at 80% or more, charges coming up, net worth, a to-do list (categories to pick or confirm, amounts to fill in), reminder to import statements |
| 1st of the month | Monthly report |
| 2 days before renewal | Subscription reminder |
| Daily | New subscription/bill candidates (with Yes / No buttons) |
| Sunday, after the weekly summary | "How much cash do you have?" (reply with the amount) |
| Hourly | "Paid back?" when a transfer from someone matches their share exactly; a goal that reached its target |
| When it happens | A bank message no parser could read; the nightly backup more than 2 days old |

## 9. Dashboard (HTTPS + password + 2FA)

Works from any browser, on PC or phone, at `https://fin.tuxa.ge`.

**Installable on the phone (PWA):** Chrome → "Add to Home screen" gives an app icon that opens the dashboard full screen. The session lasts 30 days, so it opens in one tap. Needs only a web manifest, an icon, and a tiny service worker. It does **not** cache financial data offline.

**Login (2FA)**
- Password (stored as an Argon2id hash) + 6-digit TOTP code from your authenticator app.
- First run: a one-time setup page shows a QR code to scan, plus 10 recovery codes. Store them offline; they're the way back in if you lose the phone.
- 15-minute lockout after 5 failed attempts.
- Session cookie: `Secure`, `HttpOnly`, `SameSite=Strict`, valid 30 days.
- Every dashboard page sends `Cache-Control: no-store`, so neither Cloudflare nor the browser caches financial data.

| Page | Contents |
|---|---|
| **Overview** | This month vs last month, budget bars, net worth + trend, top categories, latest transactions |
| **Transactions** | Filters (date/account/category/source/status), search, inline edit, bulk recategorize |
| **Trends** | 12-month stacked bars by category, category drill-down, top merchants |
| **Budgets** | Set limits, progress, history |
| **Net worth** | Balances per account/currency, GEL total, history chart |
| **Subscriptions** | Detected recurring charges, next dates, monthly total, confirm/dismiss |
| **Import** | Upload .xlsx, preview, result (matched / new / conflicts) |
| **Rules & merchants** | Manage rules, review AI suggestions |
| **Health** | Failed parses, last message per source, payments waiting for an amount |
| **Goals** | Savings goals: progress, monthly amount needed, pace, chart |
| **Owed to you** | Shares of payments people owe, repayment suggestions, settle or forgive |
| **Reports** | A month's report to read, print or save as PDF |
| **Categories** | Rename, icon and colour, remove or merge |

## 10. Android capture (MacroDroid)

Two macros, so it fits the free tier:

1. **SMS macro**
   - Trigger: SMS received from the TBC sender **or** the BoG sender.
   - Action: HTTP POST to `https://fin.tuxa.ge/ingest`.
   - Body: `{type:"sms", sender, body, received_at}`, with header `X-Token: <secret>`.
2. **Notification macro**
   - Trigger: notification from the **Bank of Georgia** app **or** **Google Wallet**.
   - Action: same POST with `{type:"notification", package, title, text, received_at}`.

The server decides the exact source from the sender/package.

**Apps to install on the phone:** MacroDroid (Google Play) and Telegram. Nothing else, no VPN. MacroDroid only wakes up when an SMS or notification arrives, so its battery use is negligible.

Phone settings:
- Exclude MacroDroid from battery optimization.
- Turn on Notification history (Settings → Notifications), which is useful for collecting samples and for debugging.

If a POST fails (offline, phone restarted), gap detection and the weekly statement import catch it. If that happens often, Phase 4 replaces MacroDroid with an own app that never loses messages (section 10.1).

### 10.1 Own Android app (Phase 4)

A small Kotlin app that replaces MacroDroid **and** opens the dashboard with a fingerprint. Decided on 20 Oct 2026: MacroDroid hasn't missed payments, but a native app with its own configuration is wanted instead of MacroDroid's hand-made macros.

**What it does**

| Part | How |
|---|---|
| SMS capture | `BroadcastReceiver` for incoming SMS, filtered on the phone to the TBC/BoG senders. OTPs and personal SMS never leave the phone |
| Notification capture | `NotificationListenerService`, filtered to the Bank of Georgia and Google Wallet apps |
| Outbox | Every captured message is saved to a local SQLite database first. A background job (WorkManager) uploads it and retries until the server confirms. Nothing is lost while offline |
| Inbox catch-up | After a reboot or an app update, and hourly, it scans the SMS inbox (up to 3 days back) for bank messages it hasn't sent. This recovers anything missed while the app was killed (SMS only; missed notifications can't be recovered) |
| Settings | The app's own configuration instead of MacroDroid macros: server address and pairing, which SMS senders and apps to capture, battery-optimisation and permission checks, a test capture, and the latest uploads with their result |
| Dashboard | Native screens for every page of the dashboard (section 10.2; until 30 Oct 2026 a full-screen WebView of `fin.tuxa.ge`), unlocked with a fingerprint and locked again 2 minutes after leaving the app. More links to the capture settings |
| Widget | Home-screen widget (Jetpack Glance): month spend, the three fullest budgets, "Last capture 2 hours ago" |
| Quick add | Quick Settings tile / shortcut to log a cash expense |
| History import | One-time upload of past bank SMS from the inbox. Adds balance history; the transactions themselves already come from statements |

**Pairing & security**
- Pair once: the dashboard shows a QR code, and the app scans it to register itself.
- The app creates two key pairs in the Android Keystore (hardware-backed; private keys never leave the phone):
  - an **upload key**, usable in the background, that signs every upload with a timestamp + nonce, so a captured request can't be replayed,
  - a **login key**, usable only after a fingerprint check (BiometricPrompt), that signs a server challenge. The server answers with a session token (12 hours) that the app's dashboard sends to `/api/v1`. The phone is the second factor, so there's no TOTP typing in the app. TOTP stays for browsers.
- Lost phone: revoke it on the dashboard's Devices page, and both keys stop working. A dashboard session it opened ends at once too (sessions record their phone since 30 Oct 2026).

**Distribution**
- Not on Google Play (Play restricts apps that read SMS). Install the APK from Android Studio / ADB over USB.
- After installing: App info → ⋮ → **Allow restricted settings**, then grant notification access. Android 13+ requires this for apps installed outside Play.
- Play Protect may warn about an unknown app that reads SMS. That's expected for a self-built app.
- Keep an eye on Google's developer verification for apps installed outside Play (rolling out from 2026, global in 2027). Installing over ADB onto your own phone is expected to keep working.
- Exclude the app from battery optimization.

**Server side**
- `POST /ingest/batch`: many events per request, each with a `client_event_id`, so retries never create duplicates. It takes the app's signed requests next to MacroDroid's token, and keeps working for paired phones with the token unset.
- Devices page: pairing QR codes, paired phones with last seen, remove.
- `/api/app/`: `pair` (with a code), and signed `challenge`, `login` (the dashboard's session token), `summary` (the widget's data and the categories for a cash expense), `cash`.
- `/api/v1/`: the dashboard for the app, with that token (section 10.2).
- Signed requests: `X-Device`, `X-Timestamp` (within 5 minutes), `X-Nonce` (single use) and `X-Signature` (ECDSA P-256 over method, path, timestamp, nonce and the body's SHA-256; `internal/device`).
- Running next to MacroDroid: a message another capturer already sent within 5 minutes (same source and text) is stored as a copy and not parsed; Health compares the two.
- Using it: [docs/ANDROID.md](docs/ANDROID.md).

### 10.2 Native dashboard (Phase 6)

**Decided 30 Oct 2026.** The app's dashboard becomes native Compose screens instead of a WebView of `fin.tuxa.ge`. The WebView needs a workaround for each way it differs from a browser or an app: bar heights injected into every page, overscroll and its scrollbar turned off, the session cookie handed over through a one-time ticket, login pages watched so the app can lock again, the file picker bridged. It still doesn't feel like an app. The web dashboard stays as it is for browsers (htmx, one Go binary); only the app stops showing it.

This drops the "one UI to maintain" choice of section 10.1: the app has its own UI, on a JSON API that runs the same code as the web pages, so the numbers and the rules behind every form stay in one place.

**Screens**

The bottom bar is the web's phone tab bar: Overview, Activity, Trends, Budgets, More. Every page of the web dashboard is a native screen (30 Oct 2026: the WebView is gone, so nothing is left to it).

| Screen | Shows | You can |
|---|---|---|
| Overview | This month against last month at the same day and a year ago, net worth and its change this month, bank cards, the fullest budgets, where it went (donut + list), income and spending per month, latest transactions | Change each card's range; tap a category, month or payment to open it |
| Activity | Transactions, paged, newest first, by day; search; quick filters and every filter of the web (dates, account, category, tag, status, kind, own transfers) | Long-press to select several: recategorize (and learn it), tag or untag |
| A transaction | Its details, foreign amounts, where it was seen | Change the category (and learn it for the merchant), note, tags, own-transfer flag; fill in a missing amount; split across categories; share with someone |
| Trends | Spending: summary, by category, day by day, month by month by category, top merchants. Year over year. Every merchant, searchable | Each card's range; a category or tag on its own; tap a bar or month for its payments |
| A merchant | What it took, payments, biggest, refunds, over time, its payments | Change its category (a rule) |
| Budgets | This month per category, pace, spending without a budget, the last 6 months | Change limits |
| More → Net worth | Accounts with where each balance came from, hand-added items, GEL total, history, month ends, cash wallet | Card colour; count cash, log cash spending; add, update, remove an item |
| More → Goals | Progress, monthly amount needed, pace, chart | Add, change, archive, restore, delete |
| More → Subscriptions | Confirmed, suggested and dismissed charges, the next one, monthly total | Confirm, dismiss, back to suggestions |
| More → Owed to you | People, what each owes, payments that look like repayments, settled shares | Settle with a repayment or in cash, forgive, reopen, remove |
| More → Reports | A month's report | Previous and next month |
| More → Import | A statement's preview: new, confirmed, already in | Import a bank .xlsx picked from files or shared to the app; confirm |
| More → Rules | Coverage, AI suggestions, merchants to categorize, every rule | Accept or change a suggestion, categorize a merchant, add or delete a rule, run them again |
| More → Categories | By kind, with what uses each | Add, rename, icon and colour, remove or merge |
| More → Tags | Each tag's count and spending; a tag's page like a merchant's | Rename (merging), remove |
| More → Health | Capture per source, failed messages, payments waiting for an amount, old pending ones, backups | Read failed messages again |
| More → Devices | Paired phones | Pair another (QR and code), remove |
| More → Settings | Your names, accounts, salary accounts, recovery codes | Save them; detect own transfers, fetch NBG rates, categorize again; new recovery codes; log out everywhere |
| More → Capture settings | The app's own: SMS senders, apps, permissions, uploads | |

**Choices (30 Oct 2026)**

- Look: the web dashboard's black-and-white glass, as `Theme.kt` already draws setup and settings, so app and site look like one product. Not Material You.
- Nothing financial is kept on the phone: screens load after the fingerprint, and offline the app shows nothing.
- First build: Overview and Activity, read only, behind a switch next to the WebView. The same day: every page native, the WebView removed.

**Server: `/api/v1`**

- Every page and form of the web dashboard is also `/api/v1` + its path (`GET /api/v1/budgets`, `POST /api/v1/goals/{id}/archive`, …), served by the same handler (`apiweb.go`). The app sends the same form fields as the web's forms. The handler writes into an `apiWriter`, and what a browser would have got becomes JSON:
  - a page (`render`): its data, through the page's converter (`apipages.go`)
  - a redirect with a flash message: `{"message": …}`, news or a problem alike, as the browser shows either
  - the transaction editor's forms: the transaction, or 400 with the editor's message
  - an error: `{"error": kind, "message": …}` with the same status
- Overview, Activity and a transaction have their own handlers (`api.go`): `GET /api/v1/meta` (what the pickers need), `/overview`, `/transactions` (the web's filters, plus `page`, 50 a page), `/transactions/{id}`; and `POST /api/v1/logout`.
- Responses are their own structs with `json` tags (snake_case), not the `store` types. Amounts are integer minor units (principle 5); dates `YYYY-MM-DD`, times RFC 3339. Ranges take the web's presets (`this-month`, `6m`, … in `periods.go`).
- Tests (`api_test.go`, `apiweb_test.go`) check every page answers JSON, the forms answer with their message, and Overview's totals match the HTML page's.

**Login: a token instead of a cookie**

- The fingerprint step stays: the login key signs the server's challenge, and `/api/app/login` checks it and returns a session token. The app keeps it in memory only (never on disk) and sends `Authorization: Bearer <token>`. It's an ordinary 12-hour app session, so Settings → Log out everywhere ends it too.
- A request to `/api/v1/` without a bearer token gets a plain 404, like every other path the visitor can't use. One with a token that's wrong or expired gets the 401, so the app knows to lock.
- `/api/v1/` reads the bearer token and no cookie, so there are no cross-site requests to guard against.
- Not signed with the upload key as well: the token already comes from a fingerprint and travels over HTTPS only, like the browser's cookie.
- Locking (2 minutes in the background) drops the token and calls `/api/v1/logout`. A killed app loses it anyway.
- App sessions record their phone, so removing it on Devices ends the token at once.

**App**

- The web's tab bar and a small back stack of the dashboard's own (no navigation library); pull to refresh; a form's message shows at the bottom. What the screens loaded lives in one object per unlock, dropped on lock.
- Financial data isn't stored on the phone, like the web's `no-store` rule. The widget keeps the little it shows.
- Requests: `HttpURLConnection`, with `kotlinx.serialization` for the answers (`Dashboard.kt`, `Pages.kt`).
- Charts drawn on a `Canvas` (donut, bars, stacked bars, lines), styled like the web's; no chart library.
- Category and interface icons: `go generate ./internal/web` turns the glyphs in `internal/web/icons.go` into Android vector drawables and `Glyphs.kt`, so they have one source; a test fails when the app's copies are stale.
- Removed with the WebView (30 Oct 2026): `androidx.webkit`, the bar-height script, the file-picker bridge, `/api/app/session` and its tickets, the dashboard's `in-app` styles and its link to the app's settings.
- Later, not in this phase: links to `fin.tuxa.ge` (from the bot, say) opening the native screen through Android App Links.

## 11. Security & privacy

- No bank passwords anywhere. No internet-banking scraping.
- **Hidden server:** the app listens on 127.0.0.1 only; `cloudflared` connects out to Cloudflare, which forwards `fin.tuxa.ge` through that tunnel. The VPS IP isn't in DNS and opens no port for the app, so scanners hitting the raw IP find nothing of it. SSH key-only login is recommended (all logins already use keys).
- Every path except `/ingest` and the dashboard returns 404.
- `/ingest`: long random secret token in a header, POST only, request size limit, rate limit. Requests without a valid token get a plain 404.
- Dashboard: password + TOTP 2FA (see section 9).
- The app takes the visitor's real IP from Cloudflare's `CF-Connecting-IP` header (for lockouts and rate limits). That's safe because only `cloudflared` on the same machine can reach 127.0.0.1:8080. `-no-auth` refuses to start together with `-cloudflare` or `-public-url`.
- Trade-off: Cloudflare decrypts traffic at its edge (that's how proxying works), so it can technically see requests. The alternative is DNS-only mode + Let's Encrypt: encryption end to end, but the VPS IP is public and port 443 must open.
- Telegram bot uses long polling (outbound only), so it needs no open port. It replies only to your user ID.
- Card numbers / IBANs masked at ingest.
- The categorizer's AI receives **only normalized merchant names**. Natro's financist reads what you ask it about, amounts included, through the connector (section 2).
- The connector listens on a loopback port of its own that the tunnel doesn't forward, refuses any other address, only answers GETs, and leaves out IBANs, card digits, raw messages, logins and devices.
- Secrets in an env file (`chmod 600`), never in the repo.
- Backups encrypted (age) before leaving the server.

## 12. Deployment

- **VPS:** the existing `natro-vps` (2 vCPU, 4 GB RAM, Ubuntu 26.04), reached over Tailscale for SSH and deploys. It runs other small services, so the setup adds only the app's own user, directories and systemd units: no packages, no firewall or SSH changes. The app needs < 50 MB RAM (`MemoryMax=300M`).
- **Firewall:** none needed for the app (no inbound port). The server's existing setup stays as it is; one of its other services is used from outside, so a default-deny firewall would break it.
- **Build & deploy** (`deploy.ps1` on Windows): `GOOS=linux GOARCH=amd64 go build` → `scp` → `systemctl restart finance`.
- **systemd:** run as an unprivileged user with `Restart=always`.
- **Backups:** nightly encrypted snapshot to object storage. Keep 30 days. Do a restore test once per phase.
- **Monitoring:**
  - bot alerts on parser failures and source silence,
  - optional external uptime ping (e.g. healthchecks.io).

### 12.1 Cloudflare setup (`tuxa.ge`)

DNS for `tuxa.ge` is already on Cloudflare, so nothing changes at proservice.ge.

1. **Tunnel:** Cloudflare One → Networks → Connectors → Cloudflare Tunnels → create a `cloudflared` tunnel named `finance` and run its install command on the VPS (it contains the tunnel token, so you run it).
2. **Route:** add a published application route `fin.tuxa.ge` → `http://127.0.0.1:8080`. Cloudflare creates the DNS record itself.
3. (No origin certificate or SSL mode needed: the tunnel carries the traffic.)
4. **SSL/TLS → Edge Certificates:** turn on Always Use HTTPS and set minimum TLS to 1.2.
5. **Security → Bots:** keep **Bot Fight Mode off**. It can challenge MacroDroid's requests (they don't come from a browser), and the POSTs would silently fail.
6. **Security → WAF custom rules (free):**
   - block `/ingest` requests that aren't `POST`,
   - optional: block countries other than Georgia (turn it off when travelling).
7. **Rate limiting** (the free plan includes one basic rule): limit `/login` to ~10 requests per 10 s per IP.
8. **Test:** send a test POST from MacroDroid and confirm it shows up on the dashboard's Health page.

## 13. Project layout

```
finance/
  cmd/server/main.go
  internal/
    store/        schema, migrations, queries
    ingest/       /ingest webhook, raw_events
    parse/        tbc_sms.go, bog_sms.go, bog_push.go, gwallet.go, tbc_xlsx.go, bog_xlsx.go
    ledger/       merge, reconciliation, own-transfer detection
    categorize/   normalization, rules engine, AI suggestions
    recurring/    subscription detection
    fx/           NBG rates
    bot/          commands, reports and alerts, scheduler
    web/          handlers, templates/, static/ (embedded)
  testdata/       masked SMS / notification / statement samples
  deploy/         systemd unit, backup script, deploy.ps1
  android/        Kotlin app (Phase 4)
  PLAN.md
```

## 14. Roadmap

### Phase 0: Preparation (you)
- [x] Enable BoG SMS notifications
- [x] **Verify** a small Google Wallet payment (~1 GEL) produces a BoG SMS. Check for a minimum-amount setting and set it to 0 (1 GEL gives an SMS)
- [x] **Test** Google Wallet notifications: they show the amount and the merchant (20 Oct 2026)
- [x] Enable Android Notification history (20 Oct 2026)
- [x] Collect ~10 samples each of **TBC SMS** and **BoG SMS** (full SMS Backup & Restore export: 2,199 messages, Apr 2024 – Oct 2026); BoG push / Google Wallet notifications will come from MacroDroid's raw log. Cover:
  - [x] card purchase in GEL
  - [x] card purchase in USD/EUR
  - [x] ATM withdrawal
  - [x] incoming transfer
  - [x] outgoing transfer
  - [x] refund
  - [x] declined payment
- [x] Export 2–3 months of statements (.xlsx) from both banks (Jul–Oct 2026)
- [x] Mask card numbers, IBANs, and people's names (keep amounts, merchants, dates, exact wording): `cmd/mask`
- [x] Choose the project folder; install Go and Git

### Phase 1: Foundation (runs locally on Windows)
- [x] Go module, SQLite schema + migrations
- [x] TBC and BoG statement importers (+ golden tests)
- [x] Merchant normalization, seed categories and rules (+ MCC fallback)
- [x] Own-transfer detection (+ salary accounts at untracked banks)
- [x] Dashboard v1: Overview, Transactions (edit), Trends, Import

**Done when:** 3 months of history are imported, ≥ 90% are auto-categorized after rule tweaks, and internal transfers are excluded.
✅ 13 Oct 2026: 595 transactions (Jul–Oct), 99% categorized, 130 internal transfers/exchanges excluded.

### Phase 2: Real time
- [x] VPS: systemd service and deploy script on `natro-vps` (live 14 Oct 2026, data copied over)
- [x] Encrypted nightly backups to R2 (14 Oct 2026: age-encrypted, 03:30 UTC, 30 days kept; restore tested; Health shows the last one and the bot warns after 2 days)
- [x] Cloudflare: tunnel + `fin.tuxa.ge` route, Always Use HTTPS, Bot Fight Mode off, WAF rule (section 12.1). Checked from outside on 14 Oct: GET /ingest blocked, origin ports closed
- [x] Dashboard login: password + TOTP 2FA, recovery codes
- [x] `/ingest` endpoint + `raw_events`
- [x] Parsers: TBC SMS, BoG SMS with tests (0 failures on 2,199 real messages; 45/50 TBC and 11/11 BoG match the statements)
- [x] Parsers: BoG push (`ge.bog.mobilebank`), Google Wallet, TBC push (`com.icomvision.bsc.tbc`), 1 Dec 2026. Built from the 331 notifications captured since 14 Oct: 185 BoG pushes agree with the SMS about the same payment. A dry run over all of them changed no balance. Google Wallet names only the card ("Student Card"), so the account comes from the bank's own message about the payment and is remembered. TBC's app is read as a TBC SMS until real samples arrive (a mismatch raises the parser-failure alert)
- [x] 1 Dec 2026: no SMS had been parsed since 13 Nov. 200+ notifications waiting for a parser filled every batch the processor read (fixed). SMS that arrive after their statement now join its row instead of being booked twice
- [x] Multi-source merge
- [x] MacroDroid macros: SMS and app notifications reach `/ingest` (14 Oct; real payments reach Telegram, confirmed 20 Oct)
- [x] Telegram bot: transaction messages, category buttons, `/today` `/month` `/add`, .xlsx import via bot
- [x] Statement reconciliation (pending → confirmed)
- [x] AI category suggestions + confirm flow
- [x] Parser-failure and source-silence alerts
- [x] Dashboard as an installable web app (PWA): manifest, icon, service worker
- [x] App-ready groundwork: `/ingest/batch` with client event IDs, `/api/summary`, `devices` table
- [x] App-ready groundwork: QR pairing, signed requests (section 10.1); built in Phase 4

**Done when:**
- a card payment appears in Telegram within ~10 seconds,
- after the weekly import every pending transaction is confirmed or flagged.

✅ 20 Oct 2026: real card payments reach Telegram (confirmed by you).

### Phase 3: Insights
- [x] NBG FX rates, GEL conversion everywhere (done early, in Phase 1)
- [x] Balance snapshots, net worth page, `/balance` (accounts from statement and SMS anchors, assets and debts by hand, daily history)
- [x] Gap detection + missing-amount prompts (TBC only: BoG SMS state no balance). Gap detection turned off 28 Oct 2026; amounts are filled in on the dashboard
- [x] Budgets + 80/100% alerts, `/budget` (alerts in the weekly report since 28 Oct 2026)
- [x] Subscription detection, reminders, page, `/subs`
- [x] Weekly and monthly summaries (+ `/report`)

✅ 14 Oct 2026: live. Two years of statements imported (BoG Oct 2024 – Oct 2026 with its daily "ნაშთი" balance lines, TBC GEL and USD): 3,173 transactions. Net worth history checks out against the banks: 2,178 of 2,180 consecutive BoG daily balances add up exactly, and the worked-back TBC balance equals the statement's running balance on all 354 days. Fixed along the way: BoG converted card payments booked as exchanges (23, now spending), merchant names with invoice references ("SPOTIFY P3968D44E"), the cards table never filled for early imports.

### Phase 4: Own Android app

**Decided 20 Oct 2026:** build it. MacroDroid hasn't missed payments, but you want a native app with its own configuration (section 10.1) instead of MacroDroid's macros.

- [x] Android project (Kotlin, Compose, Gradle), package `ge.tuxa.finance`, in `android/`
- [x] Settings screen: server and pairing, senders and apps to capture, permission and battery checks, test capture, latest uploads
- [x] SMS receiver + notification listener, with sender/app filtering on the phone
- [x] Outbox (SQLite) + upload worker (WorkManager, retry with backoff)
- [x] SMS inbox catch-up after reboots, app updates and hourly
- [x] QR pairing, Keystore keys, signed uploads
- [x] Dashboard WebView with fingerprint login (replaced by native screens in Phase 6)
- [x] Home-screen widget + cash quick-add tile
- [ ] One-time history import from the SMS inbox
- [x] Run alongside MacroDroid and compare captures on the Health page (20–28 Oct 2026; MacroDroid uninstalled on 28 Oct when its free weeks ran out, the app captures alone since)

**Done when:**
- for two weeks, every card payment in the statement was already captured in real time,
- MacroDroid is uninstalled.

20 Oct 2026: app built and installed on the Nothing Phone (2), server side deployed. Tested first on an Android 16 emulator against a demo server: pairing, an SMS becoming a pending transaction, MacroDroid's copy kept aside, notifications, the fingerprint challenge.

### Phase 5: Extras
- [x] Monthly report page to read, print or save as PDF (`/reports`), linked from the bot's monthly report
- [x] Cash wallet: ATM cash goes into it, cash spending comes out, Sunday counts book the rest
- [x] Payments shared with people: only your part is spending, what's owed is an asset, repayments matched and confirmed
- [x] Savings goals following linked balances
- [x] Categories: rename, icon and colour, remove, merge
- [x] Tags (with a page each, a Trends and Transactions filter, bulk tagging) and splitting one payment across categories (20 Oct 2026)
- [x] Year-over-year comparisons (Trends view, Overview, monthly report)

### Phase 6: Native dashboard

**Decided 30 Oct 2026:** the app's dashboard as native screens instead of a WebView (section 10.2).

First build (Overview and Activity, read only):
- [x] Bearer sessions from the fingerprint login; `/api/v1` behind them
- [x] Overview's data split from its HTML handler (Transactions shares the page's filter code); web pages unchanged
- [x] `/api/v1/meta`, `/overview`, `/transactions`, `/transactions/{id}`, `/logout`; tests that the API's totals match the HTML page's
- [x] Category icons generated from `icons.go` (`go generate ./internal/web`; a test fails when they're stale)
- [x] App: API client and response types, tab bar (Overview, Activity, More), transaction details, behind a switch in Capture settings; the WebView stays the default

Then, the same day (every page native, decided 30 Oct 2026):
- [x] Every page and form of the web also `/api/v1` + its path, from the same handlers (`apiweb.go`), with tests
- [x] Activity: every filter; selecting several to recategorize or tag. A transaction: category (and learning it), note, tags, own-transfer flag, missing amount, splits, shares
- [x] Trends, a merchant, Budgets
- [x] More: Net worth and cash, Goals, Subscriptions, Owed to you, Reports, Import (a picked or shared .xlsx), Rules, Categories, Tags, Health, Devices, Settings
- [x] The WebView removed from the app (and `androidx.webkit`), the login tickets and `in-app` styles from the server
- [ ] Tried on the phone against the updated server

**Done when:**
- a week of daily use on the phone without missing anything from the web,
- the WebView code is gone from the app and the server (done 30 Oct 2026).

### Phase 7: The connector

**Decided 5 Nov 2026:** Natro acts as a financial planner on real numbers, with Finance still used on its own (docs/CONNECT.md).

- [x] `internal/connect`: position, habits, afford, spending, transactions, one purchase in context, review, sections
- [x] Its own loopback listener and token; only GETs
- [x] The contract test (`testdata/v1_fields.txt`), and totals checked against Overview's
- [x] Token set on the server, and tried through Natro on real data (5 Nov 2026). On a snapshot of the real ledger, 30 of 30 numbers matched the dashboard's: net worth, this month, six months' income and spending, budgets

## 15. Risks & mitigations

| Risk | Mitigation |
|---|---|
| Bank changes SMS/notification wording | Raw log + golden tests + failure alert. Fix the parser and reprocess history |
| Small BoG payments not covered by SMS | Verify in Phase 0. Google Wallet notifications + weekly import |
| Android kills MacroDroid in background | Battery exclusions + "source silence" alert |
| Foreign-currency purchases: hold ≠ final amount | Statement reconciliation updates to the final GEL amount |
| SMS shows *available* balance (holds included) | Used for net worth between statements only; the statement's booked balance takes over |
| Reversed holds never posted | `not_in_statement` status after 10 days, excluded from totals |
| VPS loss | Encrypted nightly off-site backups + restore tests |
| Public endpoints get probed or attacked | VPS IP hidden behind Cloudflare, firewall admits Cloudflare only, token-protected `/ingest` that answers 404 otherwise, 2FA dashboard, rate limits |
| Cloudflare bot protection blocks MacroDroid | Bot Fight Mode off, end-to-end test in Phase 2, source-silence alert |
| Installing apps outside Play gets harder (Play Protect, restricted settings, Google developer verification) | ADB install onto your own phone. If the app can't be installed, MacroDroid + PWA keep working |

## 16. Open questions

- [ ] Subdomain name: `fin.tuxa.ge` by default, easy to change
- [x] SMS language: **TBC in Georgian, BoG in English**
- [x] Salary is paid into an own account at **Liberty Bank** (not imported) and moved to BoG; transfers from it count as salary (Settings → Salary accounts)
- [x] Monthly budget amounts per category: set on the Budgets page (20 Oct 2026)
- [ ] Telegram detail level: full (amount + merchant) or minimal (amount + category)
