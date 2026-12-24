# ADR-0011 — Importing statements without counting twice

Date: 2026-12-19
Status: Accepted by the product owner on 2026-12-19. Drafts, duplicates, booking and undo are implemented since M2.3, transfers, suggested opening balances and comparing balances since M2.5, rules and suggestions since M2.6; keeping original files since M2.9, for a chosen time since M6.8.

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
- The owner of a space switches this on; it applies to new imports. A file is stored once per space. Owners and editors can download or delete it, the owner can delete all. Reviewers and viewers only see that it exists, because it can contain more than the rows. Deleting a file changes neither rows nor transactions; discarding the last draft of a file deletes the file, too.

## Consequences

- Correct handling depends on the review page being clear about uncertain rows.
- Two banks' texts for the same payment stay visible side by side.
- A statement line contains text about other people. It must not appear in logs, error messages or the audit trail.
- The five days are a starting value, to be checked with fixtures.

## Details decided during implementation (M2.3)

They only ask a person more often than the table above. None of them books or drops anything by itself.

- A line explains at most one row. Rows with an equal reference are matched first.
- A known reference that occurs more often than there are lines is uncertain, and so is one that occurs twice in a new file.
- Rows that equal a line except for a unique reference are uncertain instead of already there: either these are two payments, or the bank changed its references.
- The text can only be compared between files that write it the same way. If the line came from another format or column mapping, a row with the same date and amount is uncertain instead of new.
- A decision of a person counts only as long as the state of the row stays the same.
- Not recognizable: a file without references that ends in the middle of a day, followed by one that starts there. Equal payments of this day are then suggested as already there, although they are different ones. Files of whole days are not affected.

## Details decided during implementation (M2.5)

- A row is uncertain if another open account with the same currency has the opposite amount at most five days apart, either as an expense or income or in a draft. Equal payment references come first, then the closest day. This is a hint: equal amounts prove nothing, so a person decides.
- If the first statement booked the payment as an expense or income, connecting the second row turns that transaction into a transfer. Like every correction, this is a reversal and a new version; the date stays. Undoing the second import brings the former version back as a new one. Undoing the first import is refused until then.
- A transaction with refunds or an amount in another currency is not offered for this.
- A decision for a transfer no longer counts if the other side was booked meanwhile.
- An expense or income can also be corrected to a transfer by hand, not the other way round.
- The suggested opening balance belongs to the day before the statement. If the account has one on a later day, because an older statement came later, moving that one is suggested, but only if the balance on its day stays the same. Otherwise the gap is shown.
- A transaction is compared on the day of its line; one without a line on its own day. Until the statement of the next month is there, a payment around the end of a month can therefore show as a difference, with the payment named.
- Not recognizable: payments in different currencies, payments more than five days apart and one payment that settles several others. A person can still choose the other account.

## Details decided during implementation (M2.6)

- The first enabled rule that fits counts, with all its results. Other rules that fit are counted on the page and have no effect. A new rule comes first. A space has at most 200 rules.
- The category of a rule applies to a draft at once and is booked with it; the row names the rule. The most frequent category is only a hint until a person accepts it, for one row or for all. If two categories are equally frequent, nothing is suggested.
- A decision of a person comes before every rule, also the decision for no category. Rules are part of what the person reviewed: if one changes, the draft has to be looked at again before booking.
- The most frequent category counts current expenses and income of the same counterparty in the same space. Nothing is stored about it, and nothing is learned from a suggestion that nobody accepted.
- A rule never changes what is booked. The inbox suggests a category for booked transactions; saving it corrects the transaction like by hand. After that, as after every correction, the import can no longer be undone as a whole; its transactions can still be deleted one by one. The page says so.
- Every change of a rule raises its version and adds an audit event with the person. The earlier content of a rule is not kept.
- A pattern is cut at each `*`; the pieces have to occur in this order. There is nothing to repeat, so a hostile text cannot make it slow.

## Evidence to collect

Property test: cutting a random statement into overlapping files and importing them in any order gives the same balances as one import. Equal payments on one day, bank and card in both orders, killed processes, simultaneous bookings, undo and renewed import.
