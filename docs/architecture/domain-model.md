# Finance domain model and invariants

Status: proposed detailed model implementing accepted double-entry, annual budgets, multi-space and multi-currency requirements.

## Aggregates and concepts

```mermaid
erDiagram
  PERSON ||--o{ MEMBERSHIP : has
  FINANCIAL_SPACE ||--o{ MEMBERSHIP : grants
  FINANCIAL_SPACE ||--o{ ACCOUNT : owns
  FINANCIAL_SPACE ||--o{ JOURNAL_ENTRY : owns
  JOURNAL_ENTRY ||--|{ POSTING : comprises
  ACCOUNT ||--o{ POSTING : receives
  FINANCIAL_SPACE ||--o{ CATEGORY : owns
  CATEGORY ||--o{ CATEGORY : parent
  FINANCIAL_SPACE ||--o{ COUNTERPARTY : owns
  FINANCIAL_SPACE ||--o{ BUDGET_REVISION : owns
  BUDGET_REVISION ||--o{ MONTHLY_ALLOCATION : contains
  CATEGORY ||--o{ MONTHLY_ALLOCATION : budgets
  FINANCIAL_SPACE ||--o{ IMPORT_BATCH : owns
  IMPORT_BATCH ||--o{ STATEMENT_ROW : contains
  FINANCIAL_SPACE ||--o{ RECURRENCE : owns
  FINANCIAL_SPACE ||--o{ RULE : owns
  FINANCIAL_SPACE ||--o{ SAVING_GOAL : owns
  FINANCIAL_SPACE ||--o{ SCENARIO : owns
  FINANCIAL_SPACE ||--o{ AGENT_GRANT : authorizes
  FINANCIAL_SPACE ||--o{ AUDIT_EVENT : records
```

| Concept | Meaning and key fields |
| --- | --- |
| Person / Identity | Individual, authentication credential metadata, locale, timezone; agents separate principals. |
| FinancialSpace | Private or shared scope, display/report currency, fiscal-year configuration, settings. All finance records belong to one scope. |
| Membership | Person-to-space grant, capabilities, status, revision, grantor. |
| Account | Asset/liability/income/expense/equity type; user-visible bank, cash, credit card, and internal accounting accounts. Currency, institution, masked reference, opening metadata, active/closed. |
| Money | Exact signed quantity in specified currency and scale; amounts stored as checked integers (minor units) for ledger money, not binary floating point. Currency metadata version for unusual scales, exact decimal/rational rates for conversions and explicit rounding. |
| JournalEntry | Immutable posted financial event, stable ID, transaction date, booking/value dates if applicable, description, provenance, counterparty/tag metadata references, revision/related entries, issuer and status. Drafts may change before posting. |
| Posting | Entry + account + exact amount + currency and conversion valuation (if applicable). All entries balance. User-facing view derives from postings. |
| Category | Configurable hierarchical income/expense classification, stable category IDs, localized labels, budget eligibility, active/archived; map to internal accounts/postings. Prevent cycles. |
| Counterparty / Tag | Reusable local identity for merchant or payer; free-form tags provide additional non-accounting classification. |
| ImportBatch / StatementRow | Provenance, statement IDs, source reference and file fingerprint, normalized rows, original retention policy, parser/profile version, commit state, review status. |
| Reconciliation | Account, period, prior/closing balance if provided, linked rows/entries, differences and reviewer. |
| Recurrence | Pattern, cadence, amount/range, next due date, confidence, evidence, user confirmation, linked actuals. Prediction is not booking. |
| Rule | Ordered scoped categorization/normalization predicate, target, explanation, author and revision; conflict and override semantics explicit. |
| BudgetRevision | Space/year/currency, state (draft/adopted/archived), source period, history coverage, assumptions and generated proposal parameters. |
| MonthlyAllocation | Budget category + month/fiscal slot + exact amount, proposal and overrides, allocation strategy and explanation. |
| Forecast | Computed run with cutoff, input versions, algorithm version, horizon, assumptions, expected values/ranges, coverage. |
| Scenario | Isolated versioned changes relative to baseline; no mutation of actuals or adopted budgets without a distinct authorized action. |
| SavingGoal | Name, exact target, currency, target date, allocation strategy, optional linked account; allocations are not automatically expenses. |
| AuditEvent / Operation | Mutation event, actor, source, correlation/idempotency IDs, scope, version, action, approval context, outcome and minimal metadata. |
| AgentGrant / Approval | Scoped agent capability, limits, rules, credential metadata, revocation and expiry; immutable proposed operation plus review/approval decision. |

## Ledger invariants

1. For each committed journal entry, there are at least two postings. Postings must use valid active accounting accounts and all belong to the same financial space. In one-currency entries, signed postings sum exactly to zero. A multi-currency entry must balance in its documented valuation currency and preserve each actual original-currency amount; where an FX crossing or rate difference exists, record explicit clearing/valuation/rounding postings, never add unlike currency amounts. ADR and property tests must formalize the chosen multicurrency convention before implementing it.
2. A journal entry and related postings, idempotency record and audit event commit atomically or not at all. Amount arithmetic must be overflow-checked, scale-aware and reproducible.
3. Posted economic amounts and movement provenance are immutable. Reverse/rebook when correcting amount/date/account or any posting/category mapping that changes the accounting facts. Append auditable metadata revisions for non-accounting labels (tag, counterparty display, note) where appropriate. User sees an intuitive edit experience, with history available. Do not silently hard-delete posted records. A documented reset/whole-vault deletion can be an explicit owner action, separate from bookkeeping.
4. Account balances derive from opening/adjustment postings plus journal postings; no arbitrary mutable balance and no direct balance imports without matching journal records. Statement closing balances validate the ledger; they do not overwrite balances.
5. An expense is derived from expense postings; revenues from income postings. Transfers use only balance accounts/clearing and do not appear as spending. Reimbursements/refunds are correctly linked and not double counted. Credit-card settlement is not a second expense.
6. Draft, predicted, imported-unreviewed and scenario values are never counted as committed actuals. Recurring commitments may be projected; only explicit confirmed record/import or authorized bookkeeping action creates posted entries.
7. Duplicate handling is scoped by financial account and provenance; same date, description and amount alone do not prove identity. Explicit stable bank reference, deterministic source row identity and reviewed matching are preferred. Ambiguous duplicates must be reviewed.
8. Date/zone semantics distinguish date-only financial dates, booking date, value date, import time and UTC audit time. Budget and report periods use configured fiscal calendar and local time zone, not host clock assumptions.
9. Category budgets sum the exact monthly allocations for the fiscal year. Parent totals derive from leaf categories or explicitly defined allocation policy; never sum a parent and its children twice. Changes are revisions; old adopted budgets remain reproducible.
10. Every mutation and privileged read respects current authenticated principal, financial space & capability. Disallow direct cross-space postings: represent authorized counterpart movements with linked or redacted reference only, without leaking private data. Consolidated reporting deduplicates permitted internal cross-space transfers only when both sides are authorized and explicit matching permits it.

## Illustrative CHF journal

For clarity sign convention here is debit positive, credit negative, with signed account balance interpreted by account type:

| Activity | Posting A | Posting B | Expense |
| --- | --- | --- | --- |
| Opening bank balance | Bank +5'000.00 | Opening equity -5'000.00 | 0 |
| Buy groceries by Viseca | Groceries +100.00 | Credit card liability -100.00 | 100.00 |
| Pay credit-card bill | Credit card liability +100.00 | Bank -100.00 | 0 |
| Transfer to cash | Cash +50.00 | Bank -50.00 | 0 |
| Split grocery/household purchase | Groceries +60.00; household +25.00 | Bank -85.00 | 85.00 |
| Refund of groceries | Bank +10.00 | Groceries -10.00 | -10.00 |

An end user sees simple expense, income, transfer, split and refund. The accounting representation is internal, optionally inspectable by an advanced user.

## Annual budget and cashflow semantics

Separate three views: adopted budget (target), realized actuals (posted entries), forecast (computed estimate). Monthly allocations can be equal, seasonal, periodic or individually edited. An annual CHF 2'400 insurance bill planned in January consumes CHF 2'400 of actual liquidity then; a separate reserve calculation can recommend setting aside CHF 200 per month. Do not conflate normalized reserve/allocation display with actual payment timing. Clearly label whether a graph shows booked cashflow, category accrual-like planning allocations, or reserve funding.

Historical inputs: completed periods, account/space coverage, category coverage, recurrence candidates, exceptional transfers/refunds and currency conversion policy. Use deterministic explainable baselines with configurable recurring commitments, trend, seasonality (only with adequate data), planned adjustments and special items. Do not infer trend/season from insufficient observations; fallback to robust baseline and report uncertainty. Store source window, inputs/versions, expected/actual conversion assumptions and methodology per proposal. No promised outcome or automatic financial action.

Provide income, expense, net cash flow, actual vs budget/forecast, account balance projection and goal progress. Money valued across currencies must use documented as-of rates or explicit user-supplied rates; distinguish missing/stale rates. Reports must not silently treat an unavailable conversion as 1:1. Proposals should include reason, sample/coverage, classification quality and confidence/limitations where material.

## Domain verification

Golden and property tests: balance every entry, transfers/card settlement no double spending, split exactness, FX rounding/overflow, refund/reversal, repeated import with overlap, opening/closing reconciliation, category rollups, fiscal-year boundary, missing FX, partially authorized consolidated reports, concurrent attempts/retries, scenario isolation. All synthetic fixture values must reconcile to independently computed expected totals.
