# M1 implementation plan

Status: approved by the product owner on 2026-12-18, together with ADR-0009 and ADR-0010. Scope is work package M1 of the [beta program](beta-program.md).

## Outcome

A person keeps accounts and transactions by hand in a private space and in further spaces: income, expenses, transfers, splits, refunds and corrections, in several currencies. Balances and reports are exact. There is no import and no budget yet. The notice against real financial data stays, see the [threat model](../architecture/threat-model.md).

## Decided on 2026-12-18

- Movements between spaces are paired entries through a clearing account.
- Changing a category reverses and rebooks in the background. The history shows one correction. Imports in M2 let people review categories before posting.
- Optional AI is delivered only in M5 and removed from M2.

## Delivery order

Seven narrow PRs. Each leaves `main` usable.

| PR | Content | Depends on |
| --- | --- | --- |
| M1.1 | Spaces, memberships, access policy | Plan approved |
| M1.2 | Ledger core | M1.1 |
| M1.3 | Accounts and categories | M1.2 |
| M1.4 | Transactions and corrections | M1.3 |
| M1.5 | Movements between spaces | M1.4, ADR-0009 accepted |
| M1.6 | Several currencies | M1.4, ADR-0010 accepted |
| M1.7 | Labels, search and gate evidence | M1.5, M1.6 |

### M1.1 - Spaces, memberships, access policy

- A space is private or shared and has a name, reporting currency and fiscal-year start, initially from the defaults of M0.5. Setup creates one private space. Existing installations offer to create one after the next sign-in.
- Roles: owner, editor, viewer. Each is a fixed set of capabilities. The reviewer role follows with imports in M2.
- One place decides access. Storage functions for space data accept only the scope that this decision returns, not a plain space ID, so a forgotten check does not compile.
- An unknown space and a forbidden space give the same answer.
- Audit events gain space and subject.
- The interface gains navigation and a choice of space. An OpenAPI description starts here, with a test against the registered routes.

Acceptance: for every route, a test with two people and two spaces shows that a stranger is refused and learns nothing from the error. A new route without such a test fails the build.

### M1.2 - Ledger core

- Accounts of type asset, liability, income, expense and equity. Entries with a date, postings with amount, currency and scale.
- An entry is written, then sealed in the same transaction. Database triggers refuse sealing if it has fewer than two postings or does not balance, and refuse every later change. Composite foreign keys refuse accounts of another space.
- The application checks the same rules first and gives understandable errors. The triggers are the second line.
- Every command carries an operation ID. Repeating it returns the first result; the same ID with other content is a conflict.
- Entry, postings, operation and audit event commit together.
- Reversal: a new entry with opposite amounts, linked to the original. An entry can be reversed once.
- No user interface.

Acceptance: property tests with random entries, concurrent and repeated commands, and killed processes. The journal example of the domain model gives exactly its stated balances.

### M1.3 - Accounts and categories

- Bank, cash and credit-card accounts with name, currency, optional institution and masked reference. Full account numbers are not requested.
- Opening balance as an entry against opening equity. It is corrected like any other entry.
- Accounts with entries can be closed but not deleted. Closing requires a zero balance, or an explicit confirmation.
- Categories for income and expense with one level of subcategories, a small starter set in English and German, renaming and archiving.
- Simultaneous edits are detected by version.

Acceptance: browser test creates accounts and an opening balance in both languages; the balance is right after a restart.

### M1.4 - Transactions and corrections

- Forms for income, expense, transfer and refund, with splitting. No debit or credit in the interface.
- Transaction list per account with running balance, and a monthly summary of income and expenses.
- Editing amount, date, account or category creates reversal and new entry on the dates they concern. The list shows the current state with a "corrected" mark; the history shows each version, when it changed and by whom.
- A refund refers to its expense and reduces that category.

Acceptance: own transfers and credit-card payments never appear as expenses. Totals match fixtures whose expected values were calculated separately.

### M1.5 - Movements between spaces

As in ADR-0009: paired, one-sided and later linked movements, own line in reports, joint reversal.

Acceptance: each failure in between leaves neither side. Tests check every field a person with access to one side can see.

### M1.6 - Several currencies

As in ADR-0010: accounts in any supported currency, exchange between own accounts, manual rates, converted reports with the rates used.

Acceptance: property tests for rounding and overflow; a report without a rate is marked as incomplete and never treats it as 1:1.

### Interface - decided on 2026-12-18, before M1.7

All pages share one layout: accounts and a line to record beside the pages on wide screens, navigation at the bottom on phones, buttons for frequent categories, the net worth over six months and a comparison of six months. Each person will choose one of three themes.

1. Layout with the theme "Bergpanorama" for light and dark.
2. The themes "Kontobuch" and "Farbfelder", and the choice of theme and of light or dark in the settings.

The net worth history and the comparison read several months; M1.7 measures them with many entries.

### M1.7 - Labels, search and gate evidence

- Notes, tags and counterparties. They can change without a reversal, and each change is kept.
- Search and filters by text, period, amount, account, category and tag, within permitted spaces only.
- Measurements with 100,000 synthetic entries for list, search and summary; target below 300 ms each on the CI runner.
- Updated threat model, and evidence for the gate.

## Exit gate evidence

All tests named here ran in CI run 50411835864 for PR #18, on Linux, macOS (arm64) and Windows (amd64), except the browser test and the measurements, which ran on Linux only.

| Gate requirement | Evidence |
| --- | --- |
| All entries balance and commit atomically | `TestRandomEntries`, `TestTriggers`, `TestTriggersExist`, `TestKillDuringPosting` (the process is killed six times while posting) and `TestMovementFailures` |
| Deterministic fixture totals | `TestExampleJournal` (journal of the domain model), `TestHousehold` and `TestConvertedMonth`, with expected values calculated separately |
| Own transfers and card payments are not expenses | `TestHousehold`; `TestRandomTransactions` with random transfers |
| Cross-space access denied, including sums and reports | `TestSpaceRoutes` calls every route below a space in every role and fails for a route without a case; `TestOneSideOfAMovement` checks what one side of a movement can see |
| Date, currency, overflow, concurrency and reversal tests | `TestRefusedEntries`, `TestRefusedTransactions`, `TestArithmeticProperties`, `TestConvertProperties`, `TestRandomCurrencies`, `TestRepeatedOperations`, `TestSimultaneousCorrections`, `TestCorrections` |

Measured on the CI runner with 100,000 entries (`make measure`, same run), target below 300 ms each:

| Query | Slowest time |
| --- | --- |
| Transactions of an account | 25 ms; 71 ms with deleted ones |
| Search | 2 to 94 ms, depending on the filters |
| Month summary | 16 ms |
| Comparison of six months | 93 ms |
| Net worth; its history over six months | 51 ms; 89 ms |

The measurement calls the services directly, without HTTP and browser, and with freshly built indexes.

Limits that remain after M1:

- A power failure is not tested, only killed processes.
- linux/arm64, darwin/amd64 and windows/arm64 are built but were never launched. The browser test runs only in Chrome on Linux.
- No independent security review. The [threat model](../architecture/threat-model.md) lists what is missing before real data.
- Exchange rates are entered by hand and not checked for plausibility.

## Not in M1

- **Inviting other people.** They could only use the computer itself until remote access exists, so both come in M6. Memberships and roles are built and tested in M1, and one person can already use several spaces.
- Import, rules, budgets, forecasts, and settling who owes whom.
- Loans and investments beyond a plain account balance.

## Risks

- **Passphrase and privacy.** Whoever knows the passphrase can reset any password and so reach every private space (ADR-0008). The interface must say this before a second person joins in M6.
- **Many entries from corrections.** Reversals triple the entries of a corrected transaction. The measurements in M1.7 include them.
- **Trigger migrations.** Later schema changes to ledger tables must recreate the triggers. A test compares the expected triggers with the database after every migration.

## Further decisions on 2026-12-18

| Decision | Result |
| --- | --- |
| ADR-0009: show contributions to other spaces as their own line, not as expenses | Yes |
| ADR-0010: balance per currency, convert only in reports | Yes |
| Invite other people only in M6, together with remote access | Yes |
