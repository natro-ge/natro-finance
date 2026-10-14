# Finance: features

Everything below is built and live at fin.tuxa.ge, except section 11. The
numbers are for reference: "remove 5.7", "change 7.4", "add to 2".

## 1. Getting data in

- 1.1 Statement import (.xlsx) from TBC and Bank of Georgia. The bank is detected automatically. Works with GEL and foreign-currency accounts.
- 1.2 Import on the dashboard, with a preview before anything is saved: new rows, rows that confirm captured payments, rows already imported, unreadable rows.
- 1.3 Import by sending the .xlsx file to the Telegram bot.
- 1.4 Re-importing an overlapping period is safe: duplicates are skipped.
- 1.5 BoG statements' daily closing balances (the "ნაშთი" lines) are kept for net worth history.
- 1.6 Phone capture: MacroDroid forwards bank SMS and banking-app notifications to the server, protected by a token.
- 1.7 SMS readers for TBC (Georgian) and BoG (English): purchases, foreign-currency payments, ATM, transfers in and out, refunds, declined payments.
- 1.8 One payment seen by several sources (SMS, notification, statement) becomes a single transaction.
- 1.9 Captured payments stay "pending" until a statement confirms them. Card holds that never post are flagged and left out of totals.
- 1.10 Cash expenses from Telegram: `/add 15 taxi`.
- 1.11 Assets and debts added by hand (accounts at other banks, loans, savings), with dated values.
- 1.12 Raw message log: every captured message is kept and re-read after a parser fix. One-time codes and messages from non-bank senders are never stored.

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
- 2.10 Add your own categories, with an icon picked from about 50.
- 2.11 Re-run categorization over all history.

## 3. Own transfers

- 3.1 Detects money moved between your own accounts (TBC to BoG, currency exchanges, BoG auto-conversion) and leaves it out of spending and income.
- 3.2 Your names as the banks print them (Settings) help recognize transfers to yourself.
- 3.3 Salary paid into an account you don't import counts as income.
- 3.4 Mark or unmark a transaction as an own transfer by hand, or with "Ignore" in Telegram.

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
  - search, filters (date, account, category, type, status, own transfers, counts as spending or income) and quick filters (this month, last month, uncategorized, own transfers);
  - list grouped by day, with paging;
  - inline edit (category, note, own transfer) and bulk recategorize.
- 5.3 **Trends → Spending** (every card has its own period: presets, any month, or a custom range):
  - summary: spent, income, net, per day and payments, with spending by category (or by merchant inside one category); this month by default;
  - spending day by day (week by week past a year), with the average, the biggest day and days without spending; last 3 months by default;
  - monthly spending stacked by category, with a table view; 12 months by default;
  - top merchants; 12 months by default;
  - drill into one category.
- 5.4 **Trends → Year over year:** each month against the same month a year earlier, and the biggest changes by category or merchant.
- 5.5 **Net worth:**
  - total, assets, debts, and the change since last month;
  - daily history chart over any period;
  - bank account cards (as on the Overview, with where each balance came from) and items added by hand.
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
  - unanswered gaps and missing amounts, and captures older than a week that no statement has confirmed.
- 5.11 **Settings:**
  - your names, account names and types, and salary accounts;
  - recovery codes and "log out everywhere";
  - "detect own transfers again" and "fetch NBG rates".
- 5.12 **Trends → Merchants:** every merchant ranked by spending over any period (all time by default), searchable, within a category if one is picked.
- 5.13 **Merchant page:** total spent over any period (all time by default), payments, average and biggest payment, per month, first and last payment, money back; a spending chart by month (by day for short periods); every transaction, editable inline.
- 5.14 **Clickable charts:** a bar, slice or day opens the transactions behind it under the chart, with their total and a link to the Transactions page. Works on the donut, income vs spending, daily, monthly, year-over-year, net worth and merchant charts, and on the category list.

## 6. Behind the numbers

- 6.1 Net worth comes from balances the banks state (statement closing balances, TBC SMS) plus everything since. The history is checked against the statements.
- 6.2 Balance gap check (TBC only, because BoG SMS carry no balance): money that left without a message becomes a "What was it?" item.
- 6.3 Payments seen without an amount: the bot asks how much.
- 6.4 Subscription detection:
  - weekly, monthly, quarterly and yearly rhythms;
  - follows price changes;
  - catches monthly bills whose amount varies.

## 7. Telegram bot

- 7.1 A message for every captured payment: amount, merchant, category, account. Buttons: Change category, Add note, Ignore, and Confirm for AI suggestions.
- 7.2 Reply with the amount to fill in a payment that came without one.
- 7.3 Commands: `/today`, `/week`, `/month [category]`, `/balance`, `/budget`, `/subs`, `/report`, `/add`, `/undo`, `/help`.
- 7.4 Weekly report (Sunday evening):
  - spending and top categories;
  - budgets at risk and charges coming up;
  - net worth, a to-do list, and a reminder to import statements.
- 7.5 Monthly report (1st of the month):
  - income, spending and the share saved;
  - comparisons with last month, a year ago and the 3-month average;
  - top categories, budgets kept, subscriptions, and net worth.
- 7.6 Budget alerts at 80% and 100%.
- 7.7 Subscription reminders 2 days before each charge. New subscription candidates arrive daily with Yes / No buttons.
- 7.8 Alerts: a bank message the app couldn't read, bank SMS silent for days, a backup overdue.
- 7.9 Detail level: full (with merchant) or minimal (category only).
- 7.10 Answers only you.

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

## 10. Running it

- 10.1 One Go program plus a SQLite database on natro-vps.
- 10.2 Nightly encrypted backups to Cloudflare R2, kept for 30 days. Health shows the last one, and the bot warns if it's over 2 days old.
- 10.3 One-command deploy that keeps the previous version for rollback.
- 10.4 Command-line tools: import, recategorize, detect transfers, fetch rates, stats, AI suggestions, backup, demo data, reset login.
- 10.5 A masking tool that turns real exports into safe test samples.
- 10.6 A summary API (`/api/summary`) for a future app or widget.

## 11. Not built yet

From the plan:

- 11.1 Readers for BoG app notifications and Google Wallet (waiting for real samples).
- 11.2 Own Android app, only if MacroDroid misses payments: capture that never loses messages, a home-screen widget, fingerprint login.
- 11.3 QR phone pairing and signed uploads (only needed for that app).
- 11.4 Monthly report as an HTML or PDF file.
- 11.5 Cash wallet tracking.
- 11.6 Split transactions, tags, savings goals.

Small gaps I noticed:

- 11.7 Rename existing categories or change their icon (today only new categories get the icon picker).
- 11.8 Delete or merge categories.
