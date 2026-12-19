# M2 implementation plan

Status: approved by the product owner on 2026-12-19, together with [ADR-0011](../adr/0011-statement-import.md). Scope is work package M2 of the [beta program](beta-program.md).

## Outcome

A person imports statements of bank and card accounts, sees what is new, already there or uncertain, gives categories with the help of rules, and books the reviewed rows in one step. Importing overlapping files does not count anything twice. The program says whether the ledger agrees with the balances on the statement.

Formats: CAMT.053, CSV with a configurable mapping, and the Viseca PDF if the spike in M2.7 succeeds. There is no AI and no bank connection.

## Delivery order

Nine narrow PRs. Each leaves `main` usable.

| PR | Content | Depends on |
| --- | --- | --- |
| M2.1 | Structure report for statement files | Plan approved |
| M2.2 | CAMT.053 and CSV parsers | M2.1 |
| M2.3 | Review, duplicates and booking | M2.2, ADR-0011 accepted |
| M2.4 | Import pages and CSV mapping | M2.3 |
| M2.5 | Transfers, card payments and reconciliation | M2.4 |
| M2.6 | Rules, suggestions and inbox | M2.4 |
| M2.7 | PDF spike with a proposed ADR-0012 | M2.1 |
| M2.8 | Provider profiles, including the Viseca PDF | M2.5, M2.7, ADR-0012 accepted, structure reports |
| M2.9 | Original files, measurements and gate evidence | M2.6, M2.8 |

### M2.1 - Structure report for statement files

Parsers need the real layouts, but real statements must never reach the repository, a chat or an AI service. A command reads a file locally and describes only its structure: encoding, separators, number of columns, XML element names, date and number patterns, and for PDF the position of text. Every value is replaced; letters become `x` and digits become `9`.

- Column titles are needed but could be mistaken for data. Only words from a built-in list are shown; others are masked.
- The report is a text file. The person reads it before passing it on. Nothing is sent.
- The PDF part follows with M2.7, because it needs the PDF reader.
- `SECURITY.md` describes how to report vulnerabilities.

Acceptance: synthetic files with names, account numbers, references and amounts in every position; none of these values appears in the report.

### M2.2 - CAMT.053 and CSV parsers

- Package `internal/importer` turns bytes into normalized rows or errors. It knows neither the database nor spaces.
- A row keeps its position, booking and value date, exact amount, currency, text, counterparty, bank reference and original currency amount, as far as present. A missing amount is an error, never zero.
- CAMT.053: an explicit list of supported versions; others are refused by name. Collective entries are booked once, either as the total or as their details.
- CSV: encoding, separator, decimal and date format, one signed column or two for debit and credit. Ambiguous dates or numbers are reported, not guessed.
- Limits for bytes, rows, columns, field length, XML depth and time. No entities or external references.

Acceptance: fixtures whose expected rows, sums and balances are calculated separately; fuzz tests without panic and within the limits.

### M2.3 - Review, duplicates and booking

As in ADR-0011: an import is a draft until it is booked; rows are new, already there, or uncertain; booking is one transaction; an import can be undone by reversal.

- The reviewer role, announced for M2 in the M1 plan, may prepare an import but not book it.
- Uploads accept only the expected content type, with the same origin and session checks as every other request.

Acceptance: the same file, overlapping files, two equal payments on one day, repeated and simultaneous booking, and killed processes. Every route has its case in the access test.

Done: `internal/ledger/statement.go` with its tests in `internal/storage/sqlite/statement_test.go`, and the routes below `/imports`. `TestRandomOverlaps` compares overlapping files in random order with a single import. Imported rows become expenses or income; transfers between own accounts follow with M2.5.

### M2.4 - Import pages and CSV mapping

- Choose a file and an account, check the rows, set categories, book. Works on a phone and in both languages.
- A CSV mapping is shown with the first rows and saved per account. Changing it makes a new preview.
- Every row is accounted for: booked, already there, left out by the person, or faulty.

Acceptance: browser test in both languages; texts with markup and instructions are shown as plain text.

Done: `web/src/imports.ts` and `web/src/mapping.ts`. The browser test maps columns, decides, books, imports the same file again, undoes, and chooses one of two accounts in a CAMT.053 file, in both languages. The mapping is that of the last import of the account. The view of a reviewer is not part of the browser test, because people cannot be added in the pages yet; their rights are tested on the server.

### M2.5 - Transfers, card payments and reconciliation

- A payment between own accounts is booked once. The row of the second statement is connected to the existing transaction.
- The program suggests the other account by amount, currency, date and reference. The person confirms.
- Opening and closing balances are compared with the ledger. A difference is shown with its likely rows; nothing is balanced automatically.

Acceptance: bank and card statements of three months in both orders give the same balances and expenses, and the card payment is no expense.

Done: `internal/ledger/reconcile.go`, the counterparts in `internal/ledger/statement.go` and the tests in `internal/storage/sqlite/transfer_import_test.go`. `TestMonthsInAnyOrder` imports three months in five orders, each with the payment recognized at once or only with the second statement. A refund on a statement still counts as income; connecting it with its expense is not planned yet.

### M2.6 - Rules, suggestions and inbox

- Rules by counterparty, text, amount range and account set category, counterparty and tags. They have an order, can be switched off, and each suggestion names its rule.
- Without a rule, the program suggests the category used most often for the same counterparty in this space, with the numbers behind it. This is the local statistical baseline.
- An inbox lists booked transactions without a category. A choice made by a person is never overwritten.
- Text patterns are plain text with a wildcard, not regular expressions.

Acceptance: precedence, switched-off and conflicting rules; the share of right suggestions on a synthetic year is measured and reported, not promised.

Done: `internal/ledger/rule.go`, `internal/storage/sqlite/rule.go` with its tests, `web/src/rules.ts` and `web/src/inbox.ts`. `TestSuggestionQuality` invents payments of a year, imports them month by month and corrects every wrong suggestion. With the statistics alone, 61% of 300 suggestions were right, 11% wrong and 27% missing; in the next year, with one rule, 87% were right and 13% wrong. These shares depend on the invented payments and say nothing about real statements. In the inbox, only the category is set; the counterparty and tags of a rule apply when importing.

### M2.7 - PDF spike

Compare Go libraries that read text with positions, without CGO and with a compatible license. Check hostile files, memory and time limits, and whether reading has to happen in a separate process of the same executable. The result is ADR-0012, or the statement that PDF is not supported yet. Scanned pages are recognized and refused.

Done: [`spikes/0012-pdf`](../../spikes/0012-pdf) and [ADR-0012](../adr/0012-pdf-text.md), accepted on 2026-12-19. `moolah structure` reads PDF files since then (`internal/pdftext`); profiles follow in M2.8.

### M2.8 - Provider profiles

Profiles for PostFinance, Migros Bank, UBS and Viseca, each built from a structure report and tested with synthetic files of the same structure. A list states which formats and versions are supported. A provider without a report is not advertised; the CSV mapping remains available for it.

Done for one layout: the PDF bill of the Cumulus credit card of Migros Bank, issued by Viseca. [Supported statements](../supported-statements.md) has the list. Open until there are structure reports: PostFinance, UBS and accounts of Migros Bank. Other Viseca cards are not claimed.

### M2.9 - Original files, measurements and gate evidence

- Setting per space whether original files are kept, with a view of what is stored and deletion.
- Target with 100,000 existing entries on the CI runner: preview of 5,000 rows within 5 seconds, booking them within 10 seconds.
- Updated threat model, and evidence for the gate.

Done, except for the gate evidence that depends on M2.8. Files are kept only if the owner of a space switches it on; owners and editors can download or delete one, the owner can delete all. `make measure` runs on every pull request and fails above the targets. On the developer's computer with 100,000 entries and kept files, the preview of 5,000 rows took 0.5 seconds and booking them 3.9 seconds; a file of nearly 20 MB took 2.2 and 3.1 seconds.

## Exit gate evidence to collect

| Gate requirement | Evidence |
| --- | --- |
| Synthetic or anonymized fixtures for each advertised provider | [Supported statements](../supported-statements.md); `testdata/statements`, all invented |
| Repeated and overlapping inputs do not double-count | M2.3, M2.5 |
| Ambiguous rows are shown | M2.2 to M2.4 |
| Known balances reconcile or are flagged | M2.5 |
| No passwords, real statements or external AI | M2.1; review of all fixtures |

## Not in M2

- AI (M5), bank connections, text recognition in scanned pages.
- Finding recurring payments (M3).
- Export (M3).

## Risks

- **Missing layouts.** M2.8 depends on files only the product owner has. M2.1 to M2.6 do not wait for them.
- **Real data too early.** An import invites people to use real statements. The notice stays until the list in the [threat model](../architecture/threat-model.md) is done.
- **Structure reports.** Masking can miss something. Therefore the person reads the report first, and it is not committed; only synthetic files derived from it are.
- **PDF.** Layouts change without notice. A profile checks the totals of the statement and refuses if they do not match.

## Decided on 2026-12-19

| Decision | Result |
| --- | --- |
| ADR-0011: duplicates, booking in one step, undo | Accepted |
| Keep original files by default | No. Rows and the file's fingerprint are kept; keeping the file can be switched on per space |
| Book rows without a category | Yes, into a visible "Not categorized", listed in the inbox |
| Order: CAMT.053 and CSV first, PDF last | Yes |
| Trial with own statements at the end of M2 | Only on the owner's computer, in a separate data directory that is deleted afterwards |
