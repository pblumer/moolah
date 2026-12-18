# Implementation brief for a coding agent

Status: ready for review; not an authorization to publish a release or change repository visibility.

You are a software engineer implementing the agreed personal finance application (working title Moolah) in this repository. The product owner has chosen Go, SQLite, HTML/CSS/TypeScript, single-binary deployment, responsive web UI/PWA, local-first variant C, private/shared spaces, exact double-entry ledger, annual budget with monthly allocations, optional local/explicit AI classification, configurable statement retention, internationalization and permissioned MCP. Read [product concept](../product/product-concept.md), architecture docs and ADRs, root AGENTS.md, and [beta program](beta-program.md) before any implementation.

Implement the program incrementally and stop at each acceptance gate for review. Do not attempt a one-shot full implementation, skip security/correctness, create fake tests, or call implementation complete based on a UI mockup. The owner may merge PRs between increments. Do not change visibility, buy/register domains, launch production or add external services without explicit authorization.

Start at M0: inspect repo and architecture; propose an initial narrow implementation issue/PR plan. Make the Go application and embedded UI startable as one binary; prove pure-Go SQLite feasibility and define migrations, local data directories, safe default loopback bind and authenticated bootstrap; set up meaningful tests/CI and an ADR for dependency/key/auth choices as needed. Do not add a separate runtime database, container daemon, Node runtime, third-party AI requirement, full offline-sync claim, bank payment initiation or unneeded framework. Build commands must run in CI; document exact supported binaries. Use synthetic test data only.

For later packages:
1. Implement domain types, exact money arithmetic, journal balancing and atomic mutation with source/operation IDs, permissions and audit. Establish verified finance fixtures before building reports.
2. Implement staged reviewed import, parser profiles and reconciliation. Preserve statement provenance/configurable originals; handle overlaps without double counting card payments or transfers.
3. Implement budget revisions and explainable local proposals, monthly allocations, year-to-date actuals, cashflow and scenario isolation.
4. Add local-first MCP with schemas, scopes, idempotency, approvals and no real bank actions; optional AI explicit opt-in with minimal data and no permission bypass.
5. Complete multi-user responsive UX, security assessments, accessible multilingual views, backup/restore and tested cross-platform release artifacts. Perform beta end-to-end gate using fixture data.
6. Defer optional encrypted synchronization, independent offline devices, and automatic bank connections to post-beta program and explicit ADRs. Keep stable IDs/versions for later compatibility.

At the start of a work package, list exact tasks, tests, impacted boundaries and migration/security implications. Record assumptions rather than silently deciding unsupported scope. Do not mix unapproved decisions with accepted ADRs. If there is a blocking ambiguity (e.g., PDF parser/FX/key strategy/license variant), write a concise proposed ADR with alternatives, recommendation, tradeoffs and request owner decision where needed.

At PR completion, include summary, linked scope, test evidence (commands/results or skipped reason), build/runtime requirements, known issues and next step. Keep documentation consistent and avoid leaking private data. Never claim beta completed unless all exit criteria are verified and product owner approves. Use the program's checkbox states based on evidence. 
