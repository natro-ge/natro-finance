# Bank statements

## Every week

Export the latest statements from both banks and import them: send the
`.xlsx` files to the Telegram bot, or use the dashboard's Import page.
Overlapping periods are fine; rows already imported are skipped. The import
confirms the payments captured from SMS and fills in what the SMS missed.

## Exporting a statement (.xlsx)

1. Log in to internet banking in a browser (the web version has more export
   options than the phone app).
2. Open the account and find **Statement** (ამონაწერი) or **Account history**.
3. Choose the period and download it as **Excel (.xlsx)**.

Each currency sub-account (GEL, USD, EUR) is a separate statement. If a bank
only offers `.xls`, open it in Excel and use **Save As → .xlsx**.

> Don't upload statements to online "PDF to Excel" converters. That gives your
> full transaction history to a third party.

## When a statement isn't recognized

Keep real exports in `private/` (git-ignored) and run the inspect tool. It
prints only masked values, so its output is safe to share:

```bash
go run ./cmd/mask -inspect private/statement.xlsx
```

It shows which row it took as the header, what it thinks each column is, a few
masked rows, and what the parser made of them. Add `-me "YOUR NAME,შენი სახელი"`
(both scripts) so your own name shows as `ME`.

## Masked samples for the tests

A masked copy of a real export becomes a golden test, so a later change can't
silently break parsing of that format:

```bash
go run ./cmd/mask -me "YOUR NAME,შენი სახელი" private/statement.xlsx testdata/samples/tbc/tbc-2026-07.xlsx
```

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

Then open the masked file and skim it. The tool can't recognize a name it was
never told about, such as a friend named only inside a transfer description.
Write those one per line into `private/names.txt` and add
`-names private/names.txt`. Masked samples are git-ignored too
(`testdata/samples/`), so they stay on this machine.
