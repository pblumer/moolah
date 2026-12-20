# M3 implementation plan

Status: approved by the product owner on 2026-12-19, together with [ADR-0013](../adr/0013-annual-budget.md). Scope is work package M3 of the [beta program](beta-program.md).

## Outcome

A person gets a proposed annual budget from the imported and recorded transactions, sees where each amount comes from, changes it and adopts it. During the year, the program shows per category and month what was planned and what happened. Ledger and budget can be exported.

## Delivery order

Seven narrow PRs. Each leaves `main` usable. A budget can be entered by hand after M3.2, so the proposal is not needed for the first benefit.

| PR | Content | Depends on |
| --- | --- | --- |
| M3.1 | Budgets with revisions | ADR-0013 accepted |
| M3.2 | Budget page: enter, distribute, copy, adopt | M3.1 |
| M3.3 | Comparison with what happened | M3.2 |
| M3.4 | Recurring payments | - |
| M3.5 | Proposal from the history | M3.2, M3.4 |
| M3.6 | Export | M3.1 |
| M3.7 | Measurements and gate evidence | M3.3, M3.5, M3.6 |

### M3.1 - Budgets with revisions

- Package `internal/budget` with draft, adopted and archived revisions, exact monthly amounts, and the rule that only one category on a path has a line.
- Same checks as everywhere: access per space, repeated requests, changes by two people at the same time, audit trail. The database refuses changes to adopted revisions.
- If categories change later, existing revisions keep their lines. A draft that no longer fits names the category.

Acceptance: adopting, replacing and copying; a draft never changes an adopted budget; parent and child cannot both have a line; totals agree with a separate calculation; every route has its case in the access test.

Done: `internal/budget`, `internal/storage/sqlite/budget.go` with its tests, and the routes below `/budgets`. A category that was closed before adoption must be removed or reopened; one that the adopted budget already has may stay.

### M3.2 - Budget page

- A table of categories with the year and twelve months, on a phone one month or category at a time.
- Enter an amount per month or per year and distribute it equally, in chosen months, or by hand.
- Compare the draft with the adopted budget, copy an older year, adopt.
- Planned income, expenses and what remains are always visible.

Acceptance: browser test in both languages, usable with the keyboard alone.

Done: `web/src/budget.ts` and `web/src/plan.ts`, checked by `planBudget` in the browser test. It starts a draft, enters a line and adopts it with the keyboard alone, on a narrow screen; the other steps run there, too, and the table also on a wide screen. Screen readers were not tried, and neither was the view of a reviewer or viewer.

### M3.3 - Comparison with what happened

- Per category: planned, actual and difference, for a month and the year to date, with a link to the transactions.
- The overview shows the current month. Too much and too little are written out, not only colored.
- "Not budgeted" and amounts without an exchange rate have their own lines.

Acceptance: a synthetic year with refunds, splits, transfers, card payments, other currencies and contributions; results agree with a separate calculation and with the monthly reports.

Done: `internal/budget/compare.go`, checked by `TestComparison` against `testdata/comparison.py` and the monthly reports; pages in `web/src/comparison.ts`. Two limits: payments to and from other spaces have no link to their transactions, because the search cannot filter them. The link of a main category also finds its subcategories, even if they have their own lines.

### M3.4 - Recurring payments

- Candidates as in ADR-0013, with the payments they are based on. Confirm, change, reject or enter by hand; a rejected candidate does not come back.
- Also a list of what is due in the next weeks. No reminders, no payments.

Acceptance: a synthetic history with monthly, quarterly and yearly payments, changed amounts, shifted dates and missing months. Right, wrong and missed candidates are counted and reported, not promised.

Done: `internal/recurring`, pages in `web/src/recurring.ts`, checked by `TestDetect`, `TestRecurring` and `decideRecurring` in the browser test. In 100 invented households with 18 running contracts each, 1771 of 1800 were found, 29 missed and 38 proposals were wrong, so one wrong proposal in two or three households. Nearly all missed ones have gaps. Real statements were not tried; there, the names of counterparties change more often, which finds less.

Limits: payments without a counterparty or category are not looked at. Neither are transfers and payments to other spaces. Two contracts with the same counterparty and category are only told apart if each keeps its amount. Intervals of four weeks are not known.

### M3.5 - Proposal from the history

- Choose the year, accounts and period. The page shows which months are complete.
- One-off expenses are suggested and the person decides.
- Every line explains itself: months used, recurring payments, what was left out, rounding.
- The result is a draft. A new proposal asks before it replaces changes made by hand.

Acceptance: expected proposals calculated separately for 0, 3, 12 and 24 months; the same input gives the same result; no season below 24 months; missing months are never counted as zero.

### M3.6 - Export

- Transactions with categories and tags, and a budget with actual values, as CSV for one space.
- Texts that a spreadsheet would run as a formula are made harmless. Amounts have a fixed format that does not depend on the language.
- Owners and editors only. Every export is in the audit trail, without its content.

Acceptance: sums of the exported file agree with the reports; formulas in every text field; nothing from other spaces.

### M3.7 - Measurements and gate evidence

With 100,000 entries on the CI runner: proposal within 5 seconds, comparison of a year within 1 second. Updated threat model and user texts.

## Exit gate evidence to collect

| Gate requirement | Evidence |
| --- | --- |
| Independently computed annual and monthly totals match | M3.1, M3.3 |
| Repeated historical runs are reproducible | M3.5 |
| Draft, adopted and archived revisions are isolated | M3.1 |
| No duplicate parent and child values | M3.1 |
| One-off expenses can be left out | M3.5 |
| No false precision or unsupported trends | M3.5 |

## Not in M3

- Forecast of balances and year end, saving goals, scenarios, anomalies (M4).
- Agent access (M5), AI.
- Budgets over several years, carrying over what is left, reserves for yearly bills (reserves are part of M4).

## Risks

- **Little history.** With one month of data, the proposal says little. Importing older statements of all accounts helps more than any algorithm.
- **Incomplete accounts.** With card bills only, income and bank payments are missing. The proposal shows which accounts it is based on.
- **Wide table on small screens.** M3.2 is built for the phone from the start.

## Decided on 2026-12-19

| Decision | Result |
| --- | --- |
| ADR-0013: revisions, lines, calculation of the proposal | Accepted |
| Amounts of the proposal | Average of complete months, one-off expenses visible and removable, rounded to ten units |
| What is left in a month | Not carried over; month and year to date are shown |
| Who adopts | Owners and editors; reviewers prepare drafts |
| Order | By hand and comparison first, proposal afterwards |
