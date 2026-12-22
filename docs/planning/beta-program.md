# Development program to beta

Status: proposed delivery program implementing agreed concept. All work unstarted unless recorded with a verified commit and test evidence. No arbitrary schedule commitments or false progress. Deliver vertical increments in reviewed PRs.

## Program goal

A user can download one packaged binary, initialize their private finance space, import actual-compatible statements from priority providers, distinguish transfers and card payments, generate/edit/adopt a realistic annual budget with monthly allocations, view actuals and expected liquidity, manage shared rights, and use an authorized MCP agent to record internal transactions. All without mandatory cloud or bank connectivity.

## Work packages and gates

### M0 — Technical foundation and engineering guardrails (V0.1)
- [x] Bootstrap Go module, CLI and modular packages, embedded web UI, localization resources (EN/DE), version/build metadata and centrally configured working name.
- [x] Spike pure-Go SQLite driver, exact money approach, native build matrix, migration transaction/backup API; evaluate licenses. Document choices as ADRs and limitations.
- [x] First-run wizard, data directory/loopback binding, authenticated bootstrap baseline, session security, no external dependency at runtime. No default credential.
- [x] CI format/test/static checks, frontend lint/build/test, embedded assets smoke, native release checks; synthetic fixtures policy. Provide build/run instructions.
- [x] Threat model design and test structure; resolve data-at-rest and key management proposal before any personal beta data.
- Evidence for checked items: PR #3, CI run 50308412562 (checks, six builds, binaries launched on linux/amd64, darwin/arm64 and windows/amd64); ADR-0007 and ADR-0008 with PRs #4 to #6; setup assistant in PR #7, CI run 50341355362; exact money, license notices and [threat model](../architecture/threat-model.md) in PR #8. Details and limits: [M0 plan](m0-plan.md#exit-gate-evidence).
- **Exit gate**: native local binary can initialize a fresh data directory and serve original UI without Node, Docker or DB service; restart preserves data; tests and release build verified. No real financial import before appropriate privacy protections.

### M1 — Financial spaces and ledger (V0.2)
Plan: [M1 plan](m1-plan.md), approved on 2026-12-18.
- [x] Financial spaces, membership policy, personal/shared visibility and account lifecycle.
- [x] Account types, exact amount currency/scale, chart of accounts and journal/postings storage, typed domain commands.
- [x] Resolve FX/valuation convention via ADR; implement multi-currency bookkeeping and reporting with explicit missing-rate handling (initially manual rates if needed).
- [x] Create income/expense, transfer, opening balance, split, refund, correction/reversal; account balances and basic transaction history.
- [x] Categories, tags, counterparties and search; audit trail and idempotency for writes; policy across UI and API.
- Evidence for checked items: PRs #10 to #18, CI run 50411835864. Details and limits: [M1 plan](m1-plan.md#exit-gate-evidence).
- **Exit gate**: all journal entries balance and commit atomically; deterministic fixture totals; own transfers and credit-card settlement not expenses; cross-space access denied including aggregate/report paths; verified date, FX/overflow, concurrency and reversal tests.

### M2 — Statement ingestion and categorization (V0.3)
Plan: [M2 plan](m2-plan.md), approved on 2026-12-19.
- [ ] CSV profile mapping UI, import validation and preview, CAMT.053 versioned parser, normalized staging and commit pipeline.
- [ ] Provider-specific adapters for PostFinance, Migros Bank, UBS, Viseca; prioritize available verified CSV/XML and Viseca text PDF. Document supported variants and reject unsupported scans safely.
- [ ] Local controlled PDF text parser feasibility spike compatible with single binary (no mandatory OCR tool); derive fixture coverage and clear supported-version report.
- [ ] Source/retention settings, protected original document storage, idempotency and duplicate review; match transfers and card settlements, reconciliation report with closing balances.
- [ ] Rule engine, inbox, user-reviewed corrections and local statistical baseline. Optional AI follows in M5 (product owner, 2026-12-18).
- **Exit gate**: synthetic plus irreversibly anonymized fixture profiles for each advertised provider; repeated/overlapping inputs do not double-count; ambiguous rows surfaced; known opening/closing balances reconcile or flagged. Bank passwords and real statements never committed or uploaded to external AI.

### M3 — Budgeting (V0.4)
Plan: [M3 plan](m3-plan.md), approved on 2026-12-19.
- [x] Fiscal year and reporting currency, category budget revisions and flexible allocations.
- [x] Infer recurring candidate payments and configurable explicit commitments; income and expense history coverage.
- [x] Proposal engine with reasons and data quality, robust historical baseline and configurable recurrence, trend and seasonal estimates only where data sufficient.
- [x] Edit monthly amounts or allocation method, adopt/revise/copy annual budget; show actuals and category rollups, handle missing FX transparently.
- [x] Exports for reconciled ledger and budget (CSV, other formats proposed); safe CSV for spreadsheets and scope controls.
- Evidence for checked items: PRs #32 to #38, CI run 50626697028. Details and limits: [M3 plan](m3-plan.md#exit-gate-evidence).
- **Exit gate**: independently computed synthetic annual and monthly totals match; repeated historical runs reproducible; draft/adopt/revision isolation; no duplicate parent/child budget values; unusual one-off expenses optionally excluded, no false precision or unsupported trends.

### M4 — Forecasts, anomalies and goals (V0.5)
Plan: [M4 plan](m4-plan.md), approved on 2026-12-20.
- [x] Account-specific cashflow and year-end forecast using future commitments, dates, current balances and assumptions.
- [x] Separate normalized monthly reserve targets from actual cash payment dates, identify adverse liquidity as an informational signal.
- [x] Explain early anomaly flags (unexpected amount, new payee, duplicate candidate, changed recurrence), manage user review and false signals.
- [x] Separate scenarios (e.g. change future income or recurring expenditure); compare estimated outcomes without posting.
- [x] Saving goals, date/target and allocation progress, transfers not expenses. Overview and trend reports.
- Evidence for checked items: PRs #40 to #47, CI run 50840690743. Details and limits: [M4 plan](m4-plan.md#exit-gate-evidence).
- **Exit gate**: forecast output reproducible from recorded assumptions/cutoff, update on input changes, actuals never changed by simulation, missing history and FX visible. Accuracy limitations explained, no advice automation or bank payments.

### M5 — Agent interface and AI policy (V0.6)
Plan: [M5 plan](m5-plan.md), approved on 2026-12-21.
- [x] MCP implementation/version/transport spike; tool schema aligned with versioned application services.
- [x] Scoped agent credentials, grants, expiry and revocation, read and draft tools first.
- [x] Internal create/split/categorize/reverse tools with idempotency, capability, amount and time limits; persisted approval with exact operation/version; commit revalidation, audit and safe errors. Dedicated agent UI/settings.
- [x] Optional configured AI adapter for suggestions (local provider or explicitly authorized external provider), minimal schema-validated data, no silent uploads/no autonomous authority; test prompt injection and leakage. In M5 only a local provider, as decided; external providers later.
- Evidence for checked items: PRs #49 to #59. Details and limits: [M5 plan](m5-plan.md#exit-gate-evidence).
- **Exit gate**: denied/approved/replayed/expired/conflict flows demonstrate no mutation bypass. Negative cross-space and batch extraction tests. A sample agent records only allowed fixture transactions and sees committed state; no actual bank transactions exposed. Authenticated remote MCP strictly opt-in.

### M6 — Multi-user, UX, reliability and packaging (V0.7)
Plan: [M6 plan](m6-plan.md), approved on 2026-12-22.
- [ ] Complete shared membership/permissions (secure invitation/revocation), authorized consolidated views with explicit privacy, protected original retention controls.
- [ ] Responsive on desktop/tablet/mobile, accessible navigation, i18n and multi-currency formatting, errors, empty states and review workflows; PWA installability on tested browsers when secure context available.
- [ ] At-rest protection and key recovery verified, TLS/remote setup documentation, no unexpected telemetry, log redaction, backup/restore end-to-end and integrity checks. Update/migration strategy and backup before migration, known limitations.
- [ ] Release matrix for Linux/macOS/Windows and architectures actually verified; signed artifacts/checksums where feasible, dependency license inventory/SBOM, reproducibility, install/uninstall/update docs.
- **Exit gate**: two persons can share only intended space using two reachable devices; unauthorized account/report/export access denied. Single executable smoke tests per supported matrix; clean backup restored into separate data dir and ledger/budget results compare. Accessibility/locale tests and documented limitations.

### M7 — Beta readiness review
- [ ] Integrate full journey using synthetic demo dataset across at least two historical years (multi-year history, single-year budget), recurring annual bills, cash, cards, transfers, refunds, foreign currency and shared spaces.
- [ ] Manual user testing: PostFinance, Migros Bank, UBS and Viseca formats via local authorized anonymized samples before declaring provider support; documented unsupported variants and import limitations.
- [ ] Security review, threat model, dependency/license checks, recovery tests, migrations, performance/resource smoke on realistic household histories; no unresolved critical/high severity defects without explicit documented go/no-go.
- [ ] User guide, configuration and MCP permission guide, runbooks, backup/restore, troubleshooting, privacy/retention guidance. Confirm brand and SPDX license variant before public launch; repository visibility remains owner's decision.
- [ ] Tag beta only after acceptance. Publish release artifacts only with explicit permission; mark technical preview/beta and residual risks honestly.
- **Exit gate**: end-to-end acceptance scenario below succeeds, product owner accepts known issues and scope.

## End-to-end acceptance scenario (proposed fixture)

Create private user and household space with second user, configure CHF and locale DE; add PostFinance, Migros Bank, UBS, Viseca and cash accounts. Import verified overlapping historical fixtures, review ambiguous duplicates, match own-account transfers and card settlement. Include mixed categories, annual bill, refund, foreign-currency transaction and split. Reconciliation balances match independent fixture expectations. Generate 2027 budget with monthly allocations from 2025/2026 data, inspect explanation, override monthly amounts/adopt, forecast year-end and simulate one changed commitment. Verify scenarios do not post. Record authorized small fixture expense via MCP and repeat same idempotency ID; one journal entry only. Attempt denied private-space/oversized action; scope denied or approval required; human approval revalidated. Partner cannot see private rows or inferred balances. Backup, restart, restore into isolated data dir and compare postings, accepted budget and audit. Mobile opens reachable instance and can complete corresponding permitted tasks; offline limitation visible.

## After beta (not required for beta)

- **S1:** encrypted sync protocol and device enrollment/recovery, explicit conflicts and idempotent operation replay; prototype and ADR before use.
- **S2:** local device data, offline mobile/browser storage policy and protected per-space keys; test synchronization, revocation, migration and recovery.
- **S3:** optional self-hosted and optional managed encrypted relay; document metadata/privacy and operational controls.
- **B1:** optional provider-approved read-only bank integrations; separate credentials and consent, no real payment initiation.
- **E1:** additional countries/languages/provider formats, sophisticated forecasting, optional asset/loan/vorsorge capabilities as separately approved scope.

## Status reporting

For each PR record work package, feature IDs, explicit ADRs, evidence (test commands and results, fixture counts, CI build matrix), known limits, security/privacy impact, migration/recovery impact and user acceptance. Never label missing work as passed. Prefer small reviewable increments. The next implementation task is M0 only.
