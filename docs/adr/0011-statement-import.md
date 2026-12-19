# ADR-0011 — Importing statements without counting twice

Date: 2026-12-19
Status: Accepted by the product owner on 2026-12-19. Not implemented yet.

## Context

Statements overlap, are imported repeatedly and describe the same payment from two accounts. Equal date, amount and text do not prove that two rows are the same payment. Posted entries cannot change, so a wrong import must be found before booking or be reversed as a whole. Some transactions were already entered by hand.

## Options

- **A: book directly, correct later.** Simple, but mistakes fill the ledger with reversals.
- **B: draft, review, then book everything in one step.** Needs stored drafts and a review page.
- **C: as B, but book in chunks.** Suits very large files, but leaves partly booked imports.

## Decision: B

**Import and statement line**
- An import belongs to one account in one space and is a draft until it is booked. Drafts never count in balances, reports or search.
- Booked rows become statement lines. A line belongs to one account and is connected to one transaction. It keeps what the bank wrote, also when the transaction is corrected later.
- One transaction has at most one line per account. A payment between own accounts therefore has up to two lines, one from each statement.

**Recognizing what is already there**, in this order:

| Case | Result |
| --- | --- |
| Same file for the same account, already booked | Shown as already imported |
| Same bank reference in this account, same amount and currency | Already there |
| Same bank reference, other amount or currency | Uncertain |
| Same date, amount, currency and text as existing lines | As many rows as there are existing lines are suggested as already there; further ones are new |
| Transaction without a line for this account, same amount, at most five days apart | Uncertain, with a suggestion to connect |
| Anything else | New |

- A bank reference counts only for formats where the profile declares it reliable.
- Two equal rows in one file are both kept.
- Uncertain rows need a decision by a person. Suggested duplicates are visible and can be booked anyway. Nothing is dropped silently.

**Booking**
- All chosen rows, their lines, the operation and the audit event commit together or not at all. The operation ID makes repetition safe.
- The check for duplicates runs again inside this transaction. If the result changed since the review, nothing is booked and the person sees the new state.
- The number of rows is limited so that one transaction is enough.
- Rows without a category go to "Not categorized", one for income and one for expenses.

**Undo**
- Undoing an import reverses its transactions and releases their lines, so the file can be imported again. Connections to older transactions are removed; these transactions stay.
- If a transaction was corrected or refunded since, undo names it and stops.

**Balances on the statement**
- They are compared, never booked. The opening balance of an account without entries can be suggested, and the person confirms it.
- A transfer has one date, but two banks may book it on different days. The comparison uses the dates of the lines and lists transactions without a line separately.

**Original file**
- Not kept by default; its fingerprint and the rows are. If kept, it is stored in the encrypted database, so that access, backup and deletion follow the same rules as other data of the space. Older backups keep a deleted file.

## Consequences

- Correct handling depends on the review page being clear about uncertain rows.
- Two banks' texts for the same payment stay visible side by side.
- A statement line contains text about other people. It must not appear in logs, error messages or the audit trail.
- The five days are a starting value, to be checked with fixtures.

## Evidence to collect

Property test: cutting a random statement into overlapping files and importing them in any order gives the same balances as one import. Equal payments on one day, bank and card in both orders, killed processes, simultaneous bookings, undo and renewed import.
