# System architecture

Status: baseline and proposed implementation architecture. Architecture variant C (staged local-first) is agreed.

## Deployment and runtime

A native Go executable hosts a modular monolith, web assets (built during development and embedded into the release artifact), authenticated REST API, local SQLite database and optional MCP. No runtime Node.js, Docker, separately installed database, or mandatory external network services. Packages are per OS and CPU architecture, not a universal binary. Candidate platforms: Linux, Windows, macOS on AMD64 and ARM64; release support must be proven per platform.

The executable and persistent data are separate. First launch initializes a user-chosen/default OS-specific data directory, permissions, schema, and bootstrap identity, without overwriting an existing database. Local mode binds loopback only, opens browser after readiness and uses a secure bootstrap/session mechanism. Server mode binds remotely only by explicit configuration, enforces authentication and secure HTTPS deployment. Local instance mode and self-hosted server mode use the same binary and business logic. PWA installability depends on supported browser/platform and secure contexts; mobile access initially requires the instance to be reachable. Do not claim fully offline mobile at beta.

Proposed CLI shapes (not implemented): 
- `moolah` / `moolah serve --local`
- `moolah serve --listen ...` (explicit remote config)
- `moolah mcp` (authenticated stdio adapter/connection to an instance; no competing writer)
- `moolah backup`, `moolah restore --input ...`, `moolah version`
- Later: encrypted sync mode, optional hosted sync relay.

## Context and logical components

```mermaid
flowchart TD
  UI[Responsive embedded Web UI / PWA] --> API[HTTP API]
  Agent[Authorized Agent] --> MCP[MCP adapter]
  CLI[CLI] --> APP[Application use cases]
  API --> APP
  MCP --> APP
  APP --> AUTH[Identity / Scope / Policy]
  APP --> DOMAIN[Domain services]
  DOMAIN --> LED[Ledger and reconciliation]
  DOMAIN --> IMP[Import and normalization]
  DOMAIN --> CAT[Rules and classification]
  DOMAIN --> BUD[Budget / Forecast / Scenario]
  DOMAIN --> REP[Reports / projections]
  APP --> STORE[Persistence / atomic transaction boundary]
  STORE --> DB[(Local SQLite)]
  STORE --> DOC[Optional source document store]
  APP --> AUD[Audit / Outbox]
  AUD --> DB
  SYNC[Future encrypted sync] -.-> AUD
```

UI, CLI, HTTP and MCP are adapters. They cannot directly mutate databases or bypass domain invariants or policy decisions. Application use cases coordinate domain, persistence, approvals and transaction commit. Prefer explicit dependencies and plain Go packages over a framework-driven architecture.

## Proposed repository layout

```text
cmd/moolah/                 CLI and server bootstrap
internal/domain/            identity, ledger, budget, reports, money, goals
internal/application/       use cases and ports
internal/importer/          format adapters, validation, reconciliation
internal/classification/    rules / local statistical strategies / optional AI adapter
internal/storage/sqlite/    migrations, repository adapters, transactions
internal/security/          authentication, policy, audit
internal/transport/http/    API, UI delivery, sessions
internal/transport/mcpserver/ MCP tools, authorization-aware adapter (ADR-0015)
internal/backup/            consistent export/import/restore
web/                        responsive HTML/CSS/TypeScript source and i18n
testdata/                   synthetic or irreversibly anonymized fixtures only
docs/                       decisions, concepts, reference, runbooks
```

Directory layout is illustrative; refine when initializing code. Keep platform/version/build variables and UI branding centralized. Build pipelines embed compiled static assets. Build tooling may require a compiler/toolchain but release users do not. Choose a pure-Go SQLite driver through a dependency/license/build spike; test portability, journaling, backup and transaction semantics. Prefer minimal dependencies; use pinned, reproducible frontend and Go inputs; document third-party components.

## Data architecture

SQLite is authoritative storage for a single local instance. Use carefully scoped database transactions for journal operations, import commit, reconciliation, rule modifications, budget revisions, approvals, audit events and durable operation records. Use foreign keys, appropriate constraints, indexes and migrations. Serialize writes at the application/DB boundary as needed; SQLite is not positioned as a horizontally shared clustered DB. Do not store multiple instances accessing the same SQLite file via network share as a sync solution.

Data directory: database, optional original files, encrypted or integrity-protected backups, local config and minimally necessary key material in suitable OS credential storage where available. A clear storage threat model and tested encryption strategy are required before beta; do not imply ordinary SQLite is encrypted. Protect files at rest with a validated vault/data-storage approach; never roll bespoke cryptography. File deletion/retention and backup semantics must be documented. Backup must produce a coherent snapshot that includes retained originals and recovery material where appropriate, without silently copying secrets to external destinations.

Store source identity, immutable journal records, audit history and versioned records using globally unique, stable IDs. Maintain read models and cached projections only as rebuildable artifacts from authoritative state; invalidate caches on mutations and enforce scope during reads. Avoid unbounded computations/queries for historical data. Create migration tests and safe recovery/rollback instructions.

## Architecture variant C: phase boundaries

**Stage 1 (beta):** a local or self-hosted, user-controlled authoritative instance; full responsive UI; multi-user access via HTTPS when remote; all core functionality usable without external integrations. Internet is not required if local or reachable on LAN. Do not conflate service availability with an offline PWA cached shell.

**Stage 2 (post-beta):** optional encrypted synchronization system, both self-hosted and optional managed service. A relay should not need plaintext financial data. Define device enrollment, recovery, revocation, space-specific encryption domains, metadata leakage and a clear conflict model; revocation cannot erase data already received offline. No blanket last-writer-wins for ledger transactions. Synchronize validated operations/events, with stable operation IDs, idempotency, schema/protocol versions and explicit conflicts; no double posting or broken journal invariants. Establish signed/authenticated device identity, recovery model and key rotation with threat-model review. Separate roles for authoritative validated local domain versus untrusted sync transport. Evaluate offline browser data durability and limitations per platform. A post-beta sync ADR and prototype must precede implementation.

**Stage 3:** optional bank read connectivity behind provider-specific interfaces and explicit credential consent; no bank transaction execution. Each connector requires supported API, threat model, tests and provider terms review. Do not store banking session/passwords or scrape bank login pages.

## API and operations

Use versioned REST endpoints, strict input schemas, consistent typed error codes, pagination, filters and request correlation IDs (no personal payload in logs). Create OpenAPI definitions as use cases are added; MCP tools map to the same versioned application contracts. Mutations validate idempotency keys and optimistic versions, returning clear conflicts. Cross-space queries require authorization for each involved space; default to deny. Rate and resource limits apply both to local and remote ingress, including import and classification.

Use deterministic tests, transaction fault injection, migration/restore tests and synthetic fixture-driven acceptance, including multi-currency and historical corrections. CI should verify native build/launch, no runtime dependency, embedded UI delivery, database migrations and backup restore. Signed artifacts, checksums, SBOM, dependency/license checks and provenance are proposed release gates.
