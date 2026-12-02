# Finance: features

Everything below is built and live at fin.tuxa.ge, except section 11. The
numbers are for reference: "remove 5.7", "change 7.4", "add to 2".

## 1. Getting data in

- 1.1 Statement import (.xlsx) from TBC and Bank of Georgia. The bank is detected automatically. Works with GEL and foreign-currency accounts.
- 1.2 Import on the dashboard, with a preview before anything is saved: new rows, rows that confirm captured payments, rows already imported, unreadable rows.
- 1.3 Import by sending the .xlsx file to the Telegram bot.
- 1.4 Re-importing an overlapping period is safe: duplicates are skipped.
- 1.5 BoG statements' daily closing balances (the "ნაშთი" lines) are kept for net worth history.
- 1.6 Phone capture: the Finance Android app (section 12) sends bank SMS and banking-app notifications to the server, signed by the phone. MacroDroid, used before the app, can still send with its token; a message both send is booked once.
- 1.7 SMS readers for TBC (Georgian) and BoG (English): purchases, foreign-currency payments, ATM, transfers in and out, refunds, declined payments.
- 1.8 One payment seen by several sources (SMS, notification, statement) becomes a single transaction.
- 1.9 Captured payments stay "pending" until a statement confirms them. Card holds that never post are flagged and left out of totals.
- 1.10 Cash expenses from Telegram: `/add 15 taxi`.
- 1.11 Assets and debts added by hand (accounts at other banks, loans, savings), with dated values.
- 1.12 Raw message log: every captured message is kept and re-read after a parser fix. One-time codes and messages from non-bank senders are never stored.
- 1.13 Cash wallet:
  - starts with your first cash count (Net worth page, `/cash 120`, or the bot's Sunday question);
  - from then on an ATM withdrawal moves its cash into the wallet, in the currency the ATM paid out, instead of counting as spending;
  - cash spending comes out of it: `/add 15 taxi`, `/add 20 usd dinner`, or the form on the Net worth page;
  - each count books the difference to what the wallet expected: cash spent without logging it, or cash that came from somewhere.

## 2. Categorization

- 2.1 24 built-in categories (spending, income, transfers), each with its own icon and colour.
- 2.2 Built-in merchant rules for common Georgian shops, taxis, delivery, utilities, telecoms and subscriptions.
- 2.3 Merchant category code (MCC) fallback for card payments no rule covers.
- 2.4 Merchant names are cleaned up: terminal IDs, invoice references and company forms are removed, so one shop is one merchant.
- 2.5 Your own rules: match on merchant, description or counterparty, as "contains", "equals" or a regex. Your rules win over the built-in ones.
- 2.6 Changing a transaction's category can create a rule for that merchant, which also updates its past transactions.
- 2.7 Bulk recategorize: select several transactions and change them at once.
- 2.8 Review list of merchants without a category, busiest first.
- 2.9 AI suggestions (Claude) for unknown merchants, which you confirm. Only merchant names are sent; names that look like people are never sent.
- 2.10 Categories page: add categories, rename them, change their icon and colour, remove them or merge one into another (rules, merchants, subscriptions and the budget follow). Built-in categories keep working when renamed; the ones the app books into itself (cash, fees, own transfers, salary, other income, transfers to people, repayments) can't be removed.
- 2.11 Re-run categorization over all history.
- 2.12 Tags across categories ("Batumi trip", "Wedding"): any number per transaction, typed in its editor (with suggestions) or added to and removed from many at once on the Transactions page. A tag goes away when nothing carries it; renaming one to another's name merges them.
- 2.13 Split one payment across categories: part of a grocery bill booked to Shopping, say. Each part counts in its own category everywhere (see 6.7); the payment's own category keeps the rest.

## 3. Own transfers

- 3.1 Detects money moved between your own accounts (TBC to BoG, currency exchanges, BoG auto-conversion) and leaves it out of spending and income.
- 3.2 Your names as the banks print them (Settings) help recognize transfers to yourself.
- 3.3 Salary paid into an account you don't import counts as income.
- 3.4 Mark or unmark a transaction as an own transfer by hand.

## 4. Currencies

- 4.1 Official National Bank of Georgia rates, fetched daily. Every amount is also shown in GEL.
- 4.2 Foreign-currency payments show their original amount.
- 4.3 Currency conversion fees are booked as fees.

## 5. Dashboard pages

- 5.1 **Overview:**
  - spent this month, against last month at the same day and against a year ago;
  - income, and last month's spending and net;
  - a category donut over any period (this month by default);
  - net worth with one card per bank account number: its currencies' balances on a card in a colour you pick (presets or any colour);
  - an income vs spending chart over any period (6 months by default), and each month's gain or loss below it, as many months as fit;
  - budgets and the latest transactions, grouped by day.
- 5.2 **Transactions:**
  - search, filters (date, account, category, tag, type, status, own transfers, counts as spending or income) and quick filters (this month, last month, uncategorized, own transfers);
  - list grouped by day, with paging; rows show their tags and the other categories a payment is split into;
  - inline edit (category, note, tags, own transfer), bulk recategorize, and bulk add or remove a tag;
  - split a payment across categories (see 2.13), and with someone: their part (see 6.5).
- 5.3 **Trends → Spending** (every card has its own period: presets, any month, or a custom range):
  - summary: spent, income, net, per day and payments, with spending by category (or by merchant inside one category); this month by default;
  - spending day by day (week by week past a year), with the average, the biggest day and days without spending; last 3 months by default;
  - monthly spending stacked by category, with a table view; 12 months by default;
  - top merchants; 12 months by default;
  - drill into one category, one tag, or both (all views, including Merchants and Year over year).
- 5.4 **Trends → Year over year:** each month against the same month a year earlier, and the biggest changes by category or merchant.
- 5.5 **Net worth:**
  - total, assets, debts, and the change since last month;
  - daily history chart over any period;
  - bank account cards (as on the Overview, with where each balance came from) and items added by hand;
  - the cash wallet: its card, a count form and a cash spending form (1.13);
  - what people owe you (5.16).
- 5.6 **Budgets:**
  - a monthly limit per category, with suggestions from your average spending;
  - progress, comparison with an even pace, and what's left per day;
  - history of past months.
- 5.7 **Subscriptions & bills:**
  - detected recurring payments to confirm or dismiss;
  - monthly and yearly total, and the next charge;
  - late charges flagged ("cancelled?").
- 5.8 **Import:** see 1.2. The page also lists recent imports.
- 5.9 **Rules & merchants:** see section 2.
- 5.10 **Health:**
  - status of phone capture and the bot, the last import per bank, and the last backup;
  - messages per source over 7 days;
  - unreadable messages, with a retry button;
  - payments waiting for an amount (and older balance gaps), and captures older than a week that no statement has confirmed.
- 5.11 **Settings:**
  - your names, account names and types, and salary accounts;
  - recovery codes and "log out everywhere";
  - "detect own transfers again" and "fetch NBG rates".
- 5.12 **Trends → Merchants:** every merchant ranked by spending over any period (all time by default), searchable, within a category if one is picked.
- 5.13 **Merchant page:** total spent over any period (all time by default), payments, average and biggest payment, per month, first and last payment, money back; a spending chart by month (by day for short periods); every transaction, editable inline.
- 5.14 **Clickable charts:** a bar, slice or day opens the transactions behind it under the chart, with their total and a link to the Transactions page. Works on the donut, income vs spending, daily, monthly, year-over-year, net worth and merchant charts, and on the category list.
- 5.15 **Goals:** savings goals, each a target amount (in GEL, USD, EUR or GBP), optionally by a date, following the balances of the accounts and hand-added items you link to it:
  - progress, what's left, and the monthly amount needed to reach it by the date;
  - ahead of or behind a steady pace, the pace since it started and when that pace gets there;
  - a chart of the linked balances with the steady line to the target; archive or delete.
- 5.16 **Owed to you:** who owes you what from shared payments; the money that came in and may pay a share back (their name, the exact amount), to confirm; paid back in cash (into the wallet); forgive; a list of settled shares that can be reopened.
- 5.17 **Monthly report** (`/reports/2026-09`): spending, income and savings against last month, a year ago and the 3-month average; categories with their share and change; spending day by day; top merchants and largest payments; income; budgets; subscriptions; net worth, goals and what's owed. Prints as a white page, or saves as PDF from the print dialog.
- 5.18 **Categories:** see 2.10.
- 5.19 **Tags:** every tag with its transactions, dates and spending, latest first. Each tag has a page: spent, per day, money in and transactions over the tag's own dates (or any period); spending by category, by day (week or month for long ones) and by merchant, all clickable; its transactions, editable inline; rename (or merge) and remove.

## 6. Behind the numbers

- 6.1 Net worth comes from balances the banks state (statement closing balances, TBC SMS) plus everything since. The history is checked against the statements.
- 6.2 Balance gap check: off since 28 Oct 2026 (it only worked for TBC, which is rarely used). Gaps it found before stay until a statement replaces them.
- 6.3 Payments seen without an amount (a Google Wallet tap no SMS followed): type the amount in the transaction's editor. The statement import confirms it later.
- 6.4 Subscription detection:
  - weekly, monthly, quarterly and yearly rhythms;
  - follows price changes;
  - catches monthly bills whose amount varies;
  - a subscription is a plan, not a merchant: once one is confirmed, only charges at its price (old prices included) go under Subscriptions. Anything else bought from the same merchant gets its category from the card network's code or the AI suggestion, or is asked about, even when a rule names the merchant. Dismissing the plan undoes this.
- 6.5 Shared payments: when someone owes part of a payment, only your part counts as spending (in every total, chart, budget and report). Until it's paid back, their part counts as an asset in net worth. Money they pay back is a repayment: neither income nor spending. Forgiving a share makes the whole payment your spending again.
- 6.6 Goals measure the linked balances now against the end of the day before the goal started; foreign balances convert at NBG rates.
- 6.7 Category splits: every total, chart, budget, report and filter reads a split payment as its parts, each in its own category; it still counts as one payment. A payment that's split and also shared counts only your share of each part. When a statement changes the amount (a hold settling lower), the payment's own category takes the difference; parts that no longer fit shrink to fill it. Removing a category moves its parts along when merging, or gives them back to their payment's own category.

## 7. Telegram bot

- 7.1 Quiet: captured payments send no message. Besides the reports, only what needs an answer (7.7, 7.11, 7.12), a goal reached (7.13) and what broke (7.8) does.
- 7.2 What's waiting (categories, AI suggestions, missing amounts) is listed in the weekly report and handled on the dashboard.
- 7.3 Commands: `/today`, `/week`, `/month [category]`, `/balance`, `/budget`, `/subs`, `/report`, `/add` (any currency: `/add 20 usd dinner`), `/cash`, `/owed`, `/goals`, `/undo`, `/help`.
- 7.4 Weekly report (Sunday evening):
  - spending and top categories;
  - budgets at 80% or more, and charges coming up;
  - net worth, a to-do list (categories to pick or confirm, amounts to fill in), and a reminder to import statements.
- 7.5 Monthly report (1st of the month):
  - income, spending and the share saved;
  - comparisons with last month, a year ago and the 3-month average;
  - top categories, budgets kept, subscriptions, what's owed to you, goals and net worth;
  - a link to the full report page (5.17).
- 7.6 Budgets at 80% and over 100% are in the weekly report, not messages of their own.
- 7.7 Subscription reminders 2 days before each charge. New subscription candidates arrive daily with Yes / No buttons.
- 7.8 Alerts: a bank message the app couldn't read (at most once a day per source), a backup overdue.
- 7.9 Detail level: full (with merchant) or minimal (category only).
- 7.10 Answers only you.
- 7.11 Sunday cash count: after the weekly report it asks how much cash you have (reply with the amount). Before the wallet exists it asks once, as an invitation.
- 7.12 "Paid back?": when money arrives from someone you shared a payment with, for exactly their part, it asks whether that's the repayment (Yes / No).
- 7.13 A message when a goal reaches its target.

## 8. Design and app

- 8.1 Black and white glass design with solid icons; colour only for data.
- 8.2 On the phone: a bottom tab bar plus a menu drawer. On desktop: a sidebar.
- 8.3 Pages switch without reloading, and the Back button works.
- 8.4 Dropdowns with icons and search; on the phone they open from the bottom.
- 8.5 Installable on the phone's home screen. It shows an offline notice and keeps no financial data on the phone.

## 9. Security and privacy

- 9.1 Login with a password plus an authenticator code, and 10 recovery codes. Lockout after 5 failed attempts. Sessions last 30 days.
- 9.2 The server sits behind a Cloudflare Tunnel with no open ports, and is HTTPS only.
- 9.3 Card numbers and IBANs are masked before anything is stored.
- 9.4 Pages are never cached by Cloudflare or the browser.
- 9.5 "Log out everywhere" (e.g. after losing a phone).
- 9.6 The phone app opens the dashboard with a fingerprint instead of the password and code; its sessions last 12 hours. Lost phone: remove it on the Devices page.

## 10. Running it

- 10.1 One Go program plus a SQLite database on natro-vps.
- 10.2 Nightly encrypted backups to Cloudflare R2, kept for 30 days. Health shows the last one, and the bot warns if it's over 2 days old.
- 10.3 One-command deploy that keeps the previous version for rollback.
- 10.4 Command-line tools: import, recategorize, detect transfers, fetch rates, stats, AI suggestions, backup, demo data, reset login.
- 10.5 A masking tool that turns real exports into safe test samples, and prints masked templates of the captured notifications straight from the server's database, read-only (`mask -inspect -raw bog_push,gwallet`).
- 10.6 A summary API (`/api/summary`; the app's widget reads the signed `/api/app/summary`).

## 11. Not built yet

From the plan:

- 11.1 Readers for BoG app notifications and Google Wallet. On 15 Oct the server had 4 BoG app notifications, in 4 different formats, and no Google Wallet ones: too few samples yet.

## 12. Phone app (Android)

How to build, install and pair it: [ANDROID.md](ANDROID.md).

- 12.1 Pairing: Devices page → Pair a phone shows a one-time QR code (10 minutes); the app scans it, or the code is typed. The page lists paired phones with when each was last seen, and removes one.
- 12.2 Two keys made in the phone's hardware keystore: one signs every upload (with a timestamp and a one-time nonce, so nothing can be replayed), one works only after a fingerprint. Removing the phone on the dashboard stops both and ends the dashboard session it opened.
- 12.3 Bank SMS and notifications from chosen senders and apps; personal SMS and one-time codes never leave the phone.
- 12.4 Nothing is lost offline: every capture waits on the phone until the server confirms it. After a restart or an update, and hourly, it checks the SMS inbox for bank SMS it missed.
- 12.5 The whole dashboard as native screens in the app, opened with a fingerprint (no password or code there); it locks again 2 minutes after leaving the app, and nothing financial stays on the phone. Every page and form of the web is there: Overview, Activity (filters, selecting several), a transaction's editor, Trends, merchants, Budgets, Net worth and cash, Goals, Subscriptions, Owed to you, Reports, Import (a statement shared to the app), Rules, Categories, Tags, Health, Devices, Settings.
- 12.6 Capture settings: a permission checklist, senders and apps to capture, a test capture, the latest uploads with what the server answered, unpair.
- 12.7 Home-screen widget: this month's spending, the three fullest budgets, when the last payment was captured.
- 12.8 Log cash from a Quick Settings tile or the app icon's shortcut, offline too.
- 12.9 Next to MacroDroid: the copy that arrives second is kept aside, and Health compares what each one caught (both, app only, MacroDroid only).
- 12.10 A notification if capturing stops working (SMS permission or notification access taken away), once a day.
- 12.11 Updates over the network: the server hosts the signed release, the app checks daily (a notification per new version) and in Settings → App version, downloads it with a signed request, checks its SHA-256 and installs it. No USB after the first install of 1.4.

## 13. The connector and Natro

What it answers and how it keeps working: [CONNECT.md](CONNECT.md).

- 13.1 A read-only way in for your other programs: its own port on the server, its own token, only GETs. Finance works the same without it.
- 13.2 It works out where you stand: what's spendable and set aside, your salary and when it's next, the bills before it, what's left free at your next pay, and what's typical for you (medians of full months).
- 13.3 It can put a purchase against all that (bought today, saved for, by a date), show one payment against the merchant's history and the category's budget, and go over any stretch of time for what stands out.
- 13.4 It's a contract: fields are only ever added, and a test stops a deploy that would drop one, so changes here can't quietly break what reads it.
- 13.5 Natro's financist reads it to judge your decisions and plan purchases. It can't change anything here.
