# Phase 0: what I need from you

## Status (13 Oct 2026)

- [x] TBC and BoG statements (Jul–Oct 2026) exported into `private/`
- [x] Parsers fitted to the real formats (`internal/parse/tbc_xlsx.go`, `bog_xlsx.go`)
- [x] Masked samples + golden tests in `testdata/samples/` (git-ignored)
- [x] Imported into `finance.db`: 595 transactions, 99% categorized
- [x] Liberty Bank: salary lands there and is moved to BoG; transfers from it count as salary (Settings → "Salary paid into another account")
- [x] SMS language: TBC Georgian, BoG English
- [ ] SMS samples: export them with an app (below). No need to copy by hand
- [ ] Phone checks: Google Wallet notification content, small-payment SMS, Notification history
- [ ] Optional: statements for the second BoG account (`GE••BG••••9700`) that sent you 415 ₾

### Getting the SMS samples (≈10 minutes)

1. On the phone, install **SMS Backup & Restore** (by SyncTech) from Google Play.
2. Open it and choose **Back up**. Choose **only Messages** (no call logs), then
   **Selected conversations only**, and pick just the **TBC** and **BoG**
   conversations. Leave cloud backup off and save to the phone.
3. Copy the `.xml` file it creates to this project's `private/` folder, by USB
   or however you normally move files to the PC.
4. Tell me it's there. I'll build a reader that takes only the bank messages,
   masks them, and turns them into test samples. That covers every message
   type at once (purchases in GEL/USD/EUR, ATM, transfers, refunds, declines)
   without you hunting for examples.

BoG app push and Google Wallet notifications can't be exported. Don't collect
them by hand: in Phase 2, MacroDroid sends every notification to the server's
raw log, and their parsers get built from those.

### Phone checks (2 minutes each)

- Pay ~1 ₾ with Google Wallet using the BoG card. Does a BoG SMS arrive? In the
  BoG app, look for an SMS alert minimum amount and set it to 0.
- After that payment, does the Google Wallet notification show the amount and
  merchant? Check for the TBC card too.
- Settings → Notifications → turn on **Notification history**.

### Every week from now on

Export the latest statements from both banks into `private/` and import them
(dashboard → Import). Overlapping periods are fine; duplicates are skipped.

The rest of this guide is kept for reference.

---

You'll do four things, roughly in this order:

1. Export statements from both banks (about 15 minutes).
2. Run the inspect tool and send me its output (about 5 minutes).
3. Mask a copy of each statement for the test suite (about 10 minutes).
4. Over the next week or two, collect SMS and notification samples.

Everything real stays in a `private/` folder that git ignores.

---

## 1. Export statements (.xlsx)

You need **2–3 months** from **each** bank, covering **every account and
currency** you use (GEL, USD and EUR sub-accounts count separately).

Georgian internet banking usually calls this **Statement / ამონაწერი**:

1. Log in to internet banking **in a browser on your PC**. The web version
   usually has more export options than the phone app.
2. Open the account and find **Statement** (ამონაწერი) or **Account history**.
3. Choose the period, for example 1 July – 30 September.
4. Download it as **Excel (.xlsx)**.
5. Save it as `private/tbc-2026-07-09.xlsx`, `private/bog-2026-07-09.xlsx`, and
   so on, in this project folder.

I couldn't confirm the exact menu names for TBC or Bank of Georgia, so they may
differ a little. If a bank only offers **.xls**, open it in Excel and use
**Save As → .xlsx**. If it only offers **PDF or CSV**, tell me: CSV support is
quick to add. PDF is a last resort.

> Don't upload statements to online "PDF to Excel" converters. That gives your
> full transaction history to a third party.

## 2. Inspect: how the parser reads each file

Run this for each file. It prints **masked** values only, so the output is
safe to paste back to me:

```bash
go run ./cmd/mask -inspect private/tbc-2026-07-09.xlsx
```

```bash
go run ./cmd/mask -inspect private/bog-2026-07-09.xlsx
```

It shows which row it took as the header, what it thinks each column is, a few
masked rows, and what the parser made of them. Paste me the full output. If it
says "no header row recognized", that's expected for a new format, and the
output still tells me what I need.

Add `-me "GIORGI BERIDZE,გიორგი ბერიძე"` with **your** name in both scripts, so
your own name shows as `ME` and own-transfer detection gets tested properly.

## 3. Mask a copy for the test suite

The masked copy becomes a golden test, so a later change can't silently break
parsing of your real format.

```bash
go run ./cmd/mask -me "YOUR NAME,შენი სახელი" private/tbc-2026-07-09.xlsx testdata/samples/tbc/tbc-2026-07.xlsx
```

What the tool does:

| Data | Becomes |
|---|---|
| IBANs | `GE••TB••••0008`. The bank code and last 4 digits stay, so accounts remain distinguishable |
| Card numbers | `••••1234` |
| Personal ID numbers (11 digits) | `•••••••••••` |
| Phone numbers, emails | `5•• •• •• ••`, `•••@•••` |
| People in the beneficiary / sender column | `PERSON-1`, `PERSON-2`, … The same person gets the same label everywhere, including inside descriptions |
| Your own names (`-me`) | `ME` |
| Businesses (LLC, LTD, შპს, ბანკი …) | kept |
| Amounts, dates, merchants, wording | kept exactly |

Then **open the masked file in Excel and skim it**. The tool can't recognize a
name it was never told about, such as a friend named only inside a transfer
description. For those, write the names one per line into `private/names.txt`
and add `-names private/names.txt`. Re-run until it's clean.

Masked samples are git-ignored too (`testdata/samples/`), so they stay on this
machine. Tell me once they're in place.

## 4. SMS and notification samples (for Phase 2)

These aren't needed until Phase 2, but they take time to collect because you
have to wait for real transactions. Over the next week or two, collect around
10 of each:

- [ ] **TBC SMS** and **BoG SMS**, covering:
  - card purchase in GEL
  - card purchase in USD/EUR
  - ATM withdrawal
  - incoming transfer
  - outgoing transfer
  - refund
  - declined payment
  - balance-only messages, if they send any
- [ ] **BoG app push notifications**: a few
- [ ] **Google Wallet notifications**: a few, for both cards. Does it show the
  amount and merchant?

Also check these on your phone:

- [ ] Does a **small** Google Wallet payment (~1 GEL) produce a BoG SMS? Look
  for a minimum-amount setting for SMS alerts and set it to 0.
- [ ] Turn on **Notification history** (Settings → Notifications). It keeps
  pushes you've already dismissed.

How to record them: put everything in `private/sms.txt`, one message per
block, **copied exactly**. Wording, punctuation and line breaks matter:

```
=== sender: TBC Bank | 2026-10-12 14:32 | type: purchase GEL
<the SMS text exactly as received>

=== sender: BOG | 2026-10-12 18:05 | type: purchase USD
<text>

=== push: Bank of Georgia | 2026-10-13 09:10 | title: <notification title>
<notification text>
```

Then mask it the same way:

```bash
go run ./cmd/mask -me "YOUR NAME,შენი სახელი" private/sms.txt testdata/samples/sms/sms.txt
```

## 5. Two quick answers

These help me tune the parsers:

- Are your bank SMS in **Georgian or English**? (Both banks let you choose.)
- Which accounts do you have at each bank (current, card, savings, deposit) and
  in which currencies?

---

## Meanwhile: try the app on demo data

```bash
go build -o finance.exe ./cmd/server
```

```bash
./finance.exe demo -db demo.db
```

```bash
./finance.exe serve -db demo.db
```

Then open http://127.0.0.1:8080. Everything in `demo.db` is made up.

Once your parsers are confirmed, import real statements into the real database
(`finance.db` by default):

```bash
./finance.exe serve
```

Then use the **Import** page, or the command line:

```bash
./finance.exe import private/tbc-2026-07-09.xlsx private/bog-2026-07-09.xlsx
```
