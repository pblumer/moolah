# ADR-0004 — Scopes, agents and optional AI

Date: 2026-12-18
Status: Accepted user direction; exact role model, authentication and transport are proposed.

## Context

Several persons, private and shared finance areas, agent-driven bookkeeping and optional AI require strict data isolation and a uniform trust boundary.

## Decision

Every financial record has a private/shared space boundary. Explicit grants for humans and agents; deny by default. Use the same application-level security checks, validation, approval, atomic ledger mutation, idempotency and audit for UI, REST and MCP. Provide agent identities with granular, revocable permissions, allowed operations, amount/scope limits, and auditable human confirmation when required. Never expose real bank payment initiation, arbitrary shell, SQL or file access through MCP.

Categorization must work locally (rules and statistical methods) without an external service. External AI is an optional configured integration requiring explicit consent/destination, data minimization and output validation. Treat imports and model outputs as untrusted; never infer authority from them. See [security design](../architecture/security-privacy-mcp.md).

## Alternatives and consequences

Global owner-only model cannot meet household privacy. Unrestricted agent access or direct database SDK would bypass invariants; avoid both. Shared views, exports, reports, backups and errors must respect the same scope. Approval policies are evaluated at actual commit, not just preview. Test tenant isolation and authorization failure in every adapter.
