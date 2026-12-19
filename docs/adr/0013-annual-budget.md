# ADR-0013 — Annual budget and how it is proposed

Date: 2026-12-19
Status: Accepted by the product owner on 2026-12-19. Refines [ADR-0005](0005-annual-budget-and-import.md).

## Context

ADR-0005 decided that a budget comes from actual history, has individual amounts per month and is explainable. Open is how revisions work, how categories and their subcategories share a budget, and how a proposal is calculated. Wrong choices here are hard to notice: a plausible number gets believed.

Two facts limit what is possible. In the first months there is little history. And with one year of data, nobody can tell a seasonal pattern from a coincidence.

## Decision

**Budget and revisions**
- A budget belongs to one space and twelve months from a first month, in the currency of the space at that time. Budgets of a space do not overlap. If the space changes its fiscal year or currency, existing budgets stay as they are.
- A budget has at most one draft and at most one adopted revision. Adopting archives the previous one. Adopted and archived revisions never change; changing the budget during the year means adopting a new revision.
- Nothing is adopted automatically. Owners and editors adopt; reviewers can prepare a draft.
- Copying an older year makes a draft.

**Amounts**
- A line is a category with twelve exact monthly amounts. The year is their sum. An equal distribution puts the remainder into single months, so that the sum stays exact.
- On a path from a main category to a subcategory, only one has a line. A line of a main category covers its subcategories. The total adds lines only, so nothing counts twice.
- Contributions to and from other spaces have their own lines ([ADR-0009](0009-movements-between-spaces.md)). Transfers between own accounts are not part of the budget.

**Comparison with what happened**
- Actual values come from the same calculation as the monthly report. Each month is rounded and the year is the sum of its months.
- Spending in categories without a line is shown as "not budgeted", never left out.
- If an exchange rate is missing, the amount is shown separately and the comparison is marked as incomplete.
- What is left in a month is not carried over. The page shows the month and the year to date.

**Proposal**

Deterministic, calculated locally, without AI. The same data, settings and program version give the same result. The draft keeps the settings, the period and the reason for each line.

1. *Coverage.* A month counts only if it is complete: it lies in the past, and the accounts chosen for the proposal have records that cover it. The person sees the result and can change it. Months without data are never treated as months without spending.
2. *Recurring payments* that a person confirmed are placed in the months in which they are due, with their last amount.
3. *One-off expenses* are suggested for leaving out. The person decides; nothing is left out silently.
4. *Everything else* becomes the average of the complete months per category, in equal amounts, rounded to ten units of the currency.
5. *Season.* Only with at least 24 complete months, and only if a category shows the same pattern in both years, can the person choose to distribute it like that.
6. *Trend.* A change between the last twelve months and the twelve before is shown as a hint. It does not change the amounts.

| Complete months | Result |
| --- | --- |
| 0 | No proposal; entering by hand and copying are available |
| 1 to 5 | Proposal, marked as weak: yearly and half-yearly payments are probably missing |
| 6 to 11 | Proposal, with the note that yearly payments can be missing |
| 12 to 23 | Proposal |
| 24 and more | Proposal, season available |

**Recurring payments**
- Candidates are payments of the same counterparty and category at a regular interval: monthly, every two or three months, half-yearly or yearly. At least three payments are needed, two for yearly ones.
- A candidate becomes a recurring payment only when a person confirms it. People can also enter one by hand. It never creates a transaction.

## Alternatives

- **Median instead of average.** Less sensitive to outliers, but it leaves out irregular spending such as repairs, so the year would be too low. Outliers are handled by step 3, visibly.
- **Budget on every level.** Flexible, but a main category and its subcategories could contradict each other.
- **Carrying over what is left** (envelopes). Useful for some, but it changes what a monthly amount means. Possible later as a view.
- **Statistical forecast or AI.** Not convincing with one or two years of data, and harder to explain.

## Consequences

- With little history, the proposal is modest and says so. People enter yearly bills by hand.
- The average follows past spending. It is a starting point, not a recommendation.
- Detecting recurring payments depends on consistent counterparties; rules from M2.6 help.
