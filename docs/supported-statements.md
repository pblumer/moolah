# Supported statements

As of 2026-12-19. Other files are refused or need a mapping; nothing is guessed.

| File | Supported | Evidence |
| --- | --- | --- |
| CAMT.053 (XML) of any bank | Versions 001.02, 001.04 and 001.08 | Invented files according to the standard; no file of a real bank checked yet |
| CSV or text table of any bank | Yes, a person says once what the columns mean | Invented files |
| PDF bill of the Cumulus credit card of Migros Bank, issued by Viseca | German, layout of December 2026, purchases in francs and other currencies, several cards | Structure report and extracts of one real bill, rebuilt as an invented file. The product owner imported one real bill on 2026-12-19 and found no mistake |

Not supported: other PDF files, among them those of PostFinance, UBS, accounts of Migros Bank and other cards of Viseca; scanned files; PDF files with a password. For PostFinance, UBS and accounts of Migros Bank, use CAMT.053 or CSV.

## Cumulus credit card

- Every card must add up to its total, and the last balance, payments and all rows to the total of the bill. Otherwise the whole file is refused.
- A purchase counts on its value date, because the bill is divided by it. The date of the purchase stays in the text.
- "Ihre Zahlung - Danke" can be recorded as a transfer from the bank account.
- Not seen yet, and therefore possibly refused: a bill in your favour, fees and interest, other languages.

To get another layout supported, see [structure reports](development.md#structure-reports).
