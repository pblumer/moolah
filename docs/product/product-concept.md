# Product concept

Status: agreed product baseline; additional design details marked as proposals.
Date: 2026-12-18. Name: Moolah, kept for now by the product owner (2026-12-19). It is reversible and has no trademark review ([ADR-0006](../adr/0006-license-and-branding.md)).

## Purpose and target user

The primary customer is a private individual who receives statement exports from multiple banks and card providers and wants an annual budget based on how money actually flows. Households can manage shared expenses while keeping personal accounts private. International usage is a first-class goal: start with Swiss import sources and English/German UI, without assuming CHF, Swiss dates or one household per deployment.

Unlike a spreadsheet-only planner, the application connects transactions, history, annual allocations, recurring payment projections, savings goals, and expected liquidity. Unlike a business accounting product, users do not need to understand bookkeeping accounts, debits/credits or accounting periods to use it.

## User-approved requirements

| ID | Requirement |
| --- | --- |
| P01 | Annual budget and configurable monthly budgets, using actual financial history. Existing years remain viewable; Multi-year budgeting as a formal planning product is not in beta. |
| P02 | Bank accounts, cash and credit-card accounts, including balances and liabilities arising from credit cards. Detailed investment, real estate, vehicle valuation, pension, and loan portfolio management are deferred. |
| P03 | Multiple persons and private/shared financial spaces with individual access rights. Separate and combined views must reflect real authorization. |
| P04 | Manual statement import first; bank connectivity is optional later. Priority institutions: PostFinance, Viseca, Migros Bank and UBS. Generic CSV mapping as fallback. |
| P05 | Local automatic categorization using rules/statistics; optional explicitly configured AI provider. |
| P06 | Budget proposals based on historical values, recurrence, trend, seasonality and configurable assumptions. Anomaly detection, projections and what-if scenarios. |
| P07 | Responsive web UI across desktop, tablet and mobile, with initial online access to a user-controlled instance. Later encrypted sync and decentralized offline use; both self-hosted and optional hosted sync envisioned. |
| P08 | Go, SQLite and HTML/CSS/TypeScript, one executable per supported OS and architecture. |
| P09 | Full double-entry accounting under a simple personal-finance interface. |
| P10 | MCP for agent reads and autonomous bookkeeping subject to configurable access and approval policies. No bank payments. |
| P11 | Configurable retention of original imported statement files. |
| P12 | Internationalization, multiple currencies, open source (AGPL 3.0). |

Initial release is deliberately not a broker, tax filing program, payment service, credit service, bank aggregator, or investment advisor. Basic recording of a debt reflected by an authorized account is distinct from specialist asset and loan management. This scope interpretation is proposed for review.

## Principal journeys

### First launch
Download the appropriate binary, launch locally, and complete an initialization wizard. Select language, time zone, reporting currency, budget-year start and data directory; create a private financial space and a first bank account. No required registration outside the instance.

### Import and reconcile
Create or select a financial account. Drop one or more CSV/XML/PDF documents, see inferred origin/format, dates, currency, opening/closing balance (when present), count, normalized rows, duplicate candidates, and warnings. Choose mappings or correct ambiguous rows. Commit a reviewed batch atomically; do not silently discard rejected or uncertain rows. Record import source and reconcile against the statement balance when available. Original retention is selected independently of audit/provenance.

### Categorize and learn
List uncategorized transactions in an inbox. Suggest category and counterparty using deterministic rules first and local statistical classification second. Show the evidence and confidence; user changes can create or improve local rules with consent. Optional AI is off by default, visibly gated and never a required part of the workflow. Identify possible transfers/card payments before treating them as expenses.

### Create annual budget
Select target year, space scope, reporting currency and historical period (suggest 12–24 months where available). Show history coverage and explain incomplete data. Provide a draft based on the history, actual recognized recurring commitments, seasonal patterns and adjustable assumptions. Exclude or explicitly spread one-off expenses. Allow editing categories, amounts and twelve monthly allocations. Store revisions, compare draft with adopted budget; adoption is explicit. Users may copy an older year without requiring multiple simultaneous planning years.

### Follow the year
Display actual vs budget vs forecast by category, month and year, with income, expenses, surplus/deficit, savings goals, upcoming recurring commitments, anomalies and cash-flow projections. Distinguish account balances from spending; internal transfers, card settlements and savings allocations are not double-counted expenses. Drill down to source transactions. Distinguish observable facts from projected amounts and present forecast assumptions/coverage.

### Forecast and simulate
Run hypotheses with edited income/expense parameters, start dates, one-off or recurring expenses, and expected account balance. A scenario is separate from actual transactions and the adopted budget until explicitly applied. Provide comparisons (baseline and scenario) and clear assumptions, not promises or investment recommendations.

### Share and automate
Invite another person into a specific shared space with owner/manager, editor, reviewer or read-only roles or equivalent capability grants. Private spaces remain invisible. A user can authorize an agent with dedicated credential and granular scope. Agents can create internal transactions, propose categorization/budget changes or read reports according to their policy; certain operations require approval before commit.

## User interface

Use a distinct, original design: calm, information-rich, accessible, simple onboarding rather than recreating Microsoft Money. Optional brand motif (Swiss alpine landscape/cow), centrally defined brand resources with no names embedded in persisted schema. Responsive layout, dark/light themes as a proposed enhancement, keyboard navigation, readable charts and tables; minimum tap targets, screen-reader labels, no data solely conveyed by color. Navigation: Overview, Accounts, Transactions, Budgets, Analysis, Forecasts & Scenarios, Goals, Import, Settings. Each report shows space, currency, date and filters, and explanatory data coverage.

## Initial beta requirements

- At least fully functional English and German UI, local date/number/currency formats, configurable reporting currency and fiscal-year start; no hard-coded Swiss locale.
- Reviewable CSV and CAMT.053 imports, supported document profiles for named Swiss providers tested against synthetic/anonymized samples; text PDF adapters where feasible. Image-only PDFs must be explicitly flagged as unsupported unless embedded OCR is validated. Do not advertise unsupported formats.
- Search, filtering, splits, corrections, transfer matching, tags/counterparties, reconciliation and export.
- Budget engine with transparent deterministic proposals, configurable monthly breakdown and forecast; configurable simple anomaly indicators and scenarios.
- Local-first/two-device online user experience, secure multi-user spaces, backup and restore tests, optional original retention.
- Permissioned MCP with scoped writes, approval rules, audit and clear distinction between planned and committed operations.
- Packaging, reproducible fixture dataset, security and correctness test gates, setup and maintenance documentation.

Exact device support, dependency choices, statistical method, UI design and additional import profiles are implementation proposals and may be refined by ADR. The license is AGPL-3.0-only (see ADR-0006).
