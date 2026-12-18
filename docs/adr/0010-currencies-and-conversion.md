# ADR-0010 — Several currencies and conversion

Date: 2026-12-18
Status: Accepted by the product owner on 2026-12-18. Implemented in M1.6.

## Context

Entries must balance exactly, unlike currencies must never be added, and original amounts must be kept. Reports still need one currency. The domain model so far says that a multi-currency entry balances in a valuation currency; that needs a rate and rounding for every posting.

## Options

- **A: valuation per posting.** Every posting also stores its value in the currency of the space. Entries balance only after rounding, which needs rounding postings. Changing the reporting currency would require new valuations of old entries.
- **B: balance per currency.** Every entry balances separately in each of its currencies, through a currency clearing account. Rates are used only in reports.

## Decision

Option B.

Exchange of CHF 95.00 into EUR 100.00:

| Account | CHF | EUR |
| --- | --- | --- |
| Bank CHF | -95.00 | |
| Bank EUR | | +100.00 |
| Currency clearing | +95.00 | -100.00 |

**Ledger**

- Bank, cash and card accounts have one fixed currency. Categories and clearing accounts accept any.
- Both amounts of an exchange are entered as the bank states them. The rate follows from them and is not stored separately. A fee is an ordinary expense posting.
- A purchase abroad with a CHF card is an expense in CHF, as charged. The original amount and currency are kept as information.

**Reports**

- Rates are entered by hand in M1, with date and source, as exact decimal numbers. Nothing is fetched from the internet.
- The rate of a day is the latest one on or before it. Rates older than 31 days are marked as outdated. The inverse of a rate may be used; chains over a third currency may not.
- Income and expenses are converted per posting with the rate of the entry date, balances with the rate of the report date.
- Each converted amount is rounded to the smallest unit, halves away from zero, and only then added. A total therefore equals the sum of the rows shown.
- Without a rate, the amount stays in its currency and is listed separately. The total is marked as incomplete. Nothing is converted 1:1.
- Gains and losses from changed rates have their own line and are neither income nor expense.

## Evidence

A short trial with SQLite 3.55.0 confirmed that triggers can refuse entries that do not balance per currency, including one that would balance only across currencies, while accepting an exchange through clearing. The check needs neither rates nor rounding. The trial is not part of the repository; M1.2 and M1.6 turn it into tests.

## Consequences

- The ledger stays exact and independent of the reporting currency.
- Reports depend on rates. They state the rates used, and change if a rate is corrected.
- Invariant 1 becomes: "Signed postings sum to exactly zero in every currency of the entry."
- Not suitable for tax reporting of currency gains, which is out of scope.

## Implementation notes (M1.6)

- Rates belong to a space. There is one per day and pair of currencies, in whichever direction. A correction ends a rate and adds a new one, so earlier values and who changed them remain in the database.
- The monthly summary shows the difference from changed rates: the change in value of all accounts, minus what postings on other accounts explain at the rate of their day. It includes what an exchange gained or lost against the recorded rates, and roundings. If a rate is missing, the difference is shown as unknown.
- An entry before the first rate makes its month incomplete until there is a rate for that time.
- A fee of an exchange is recorded as a separate expense, not within the exchange.
- Both sides of a movement between spaces can be recorded at once only in the same currency.
- A converted amount that does not fit is an error, never a wrong number.
