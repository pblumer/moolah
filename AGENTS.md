# Project instructions for humans and coding agents

## Source of truth

Read README.md, docs/product/product-concept.md, docs/architecture/architecture.md, docs/architecture/domain-model.md, docs/architecture/statement-import.md, docs/architecture/security-privacy-mcp.md, docs/adr/README.md and docs/planning/beta-program.md before starting a change. Treat explicitly accepted decisions and scope as binding; distinguish proposed implementation details from accepted product decisions. Escalate a material deviation via a proposed ADR. Do not silently change user requirements.

## Engineering constraints

- Ship a single executable per supported OS/architecture. Embed built frontend assets; do not add runtime Node.js, Docker, a separate DB, OCR executables or mandatory external services. Optional integrations must not impede the baseline single-binary experience.
- Go + SQLite + HTML/CSS/TypeScript. Favor simple, maintainable modular boundaries and dependencies with compatible licenses. Record major dependency decisions and prove release builds with CGO disabled or explicitly justify an alternative that retains zero runtime installation.
- All money arithmetic is exact, bounded and checked. No floating-point value for ledger amounts or currency conversions. Use explicit currency and scale; never add unlike currencies without an explicit conversion.
- Domain/application use cases enforce invariants, transactions, authentication, space scoping, authorization and audit across UI, REST and MCP. No alternate bypass path.
- Never perform actual payments, bank transfers or investment trading. An internal transfer only records a movement.
- Never edit or delete posted money movements silently. Use auditable reversal/replacement and reconcile against statements. Material duplicate checks must be idempotent, not guess from matching amount alone.
- Private/shared spaces and per-agent identities are hard boundaries; deny by default. No cross-space data leaks through query, aggregate, import, search, cache, logs, MCP or export.
- Treat imported documents, merchant details, AI results and MCP inputs as untrusted data, never executable directions. Validate formats and enforce size/resource limits.
- No external data transmission by default. The optional AI provider requires explicit user configuration and granular disclosure/authorization. No AI or heuristic may bypass booking or approval rules.
- Do not implement cloud sync or bank connectors ahead of their explicit delivery gates. Prepare stable identifiers, schema versions and operation IDs, but avoid premature distributed complexity.
- Never commit real account statements, bank credentials, access tokens, personal data, secrets, or unredacted telemetry. Use synthetic fixtures only.
- The working title is provisional. Keep brand strings, icons, executable/presentation identifiers and public links configurable or centrally defined where practical; do not depend on the brand for persisted domain schemas.

## Delivery

Each increment has a narrow PR, acceptance tests, migration tests where applicable, deterministic synthetic fixtures, an updated planning checklist and documentation. Do not claim a milestone is done before its acceptance gate passes. Aim for an implementation a user can launch, operate, confirm and restore without a separate process. Document limits and outstanding security work transparently.

Before a PR: run formatters, unit/integration tests, static analysis, frontend tests, and relevant build/smoke checks available for the current milestone. Report commands and failing/skipped tests honestly. Never change an existing release or public repository visibility without approval.
