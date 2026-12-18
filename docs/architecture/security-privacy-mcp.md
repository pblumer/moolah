# Security, privacy and MCP design

Status: proposed security baseline. This is not a security audit or assurance claim. The [threat model](threat-model.md) describes what is implemented.

## Threats and deployment

Financial data is sensitive. Threat model must cover local filesystem theft/access, browser/CSRF/XSS, compromised device or account, malicious imports, external AI leakage/prompt injection, untrusted agents, cross-space authorization bypass, bulk extraction, stale session/credentials, replay/double submission, lost/corrupt database/device/backup, and future sync relay compromise. Document assumptions and residual risks; validate encryption, authentication and key recovery before release. Local use or self-hosting alone does not guarantee safety.

- Default to loopback. Remote binding explicit, authenticated, with documented HTTPS setup and no insecure public defaults. Restrict host/origin/CORS, protect sessions, use CSRF controls, secure headers and content security policy. No default password or unauthenticated admin UI, including local mode if other processes/users may access it. First-run bootstrap token/session must not be exposed outside intended context.
- Credential store uses established secure password hashing/passkey or equivalent proven auth, short-lived scoped session credentials, rotation and revocation. Authentication choices are a design spike before implementation. Secure cookies and no frontend or log plaintext secrets. Rate-limit login and resource consumption. Remote browser secure contexts tested.
- Enforce space-scoped authorization at service and storage queries. Deny by default. Each shared membership is deliberate and independent; an admin is not automatically entitled to another person's financial records unless explicitly authorized by the deployment model and disclosed. Include negative tests for identifiers, summaries, autocomplete, exports, uploads, attachments, reports, search, logs and backups.
- Protect local database and original-file storage, filesystem permissions, keys and backups. Plain SQLite is not encrypted; select maintained, reviewable encryption strategy compatible with single-binary distribution and document threat coverage. No custom crypto routines. Ensure data restoration and key recovery on replacement devices. Never claim protection from an unlocked compromised host.
- Minimize sensitive diagnostics, network calls and telemetry; disabled by default. Explicit consent for optional providers, visible data sent and privacy/cost caveat. No real data as development/test fixtures. Publish resource limits, deletion/retention semantics and a vulnerability reporting process before beta.
- Backups must be consistent and restorable; test corrupt backup, wrong key, incompatible schema and partial files. Protect backups at least as strongly as primary data. Destructive restore/reset is explicit and should preserve existing data if practicable.

## Principal and policy model

A human, authorized agent or background job is a distinct principal with an identity and permitted capabilities in specific spaces. State mutation is only through authenticated application commands using the same validation and transaction path as UI. Agent grants use allowlists for tools/capabilities, accounts/categories/spaces, read/write limits and expiration; policy may impose amount ceilings, restricted operations, frequency thresholds or human approval. Deny absent rights. Agent credentials are independently revocable and never inherit an unrestricted human session by default.

Suggested modes:
- Disabled (default if not configured).
- Read only: scoped reports/queries; sensitive exports are a separate permission.
- Draft and propose: create preview or budget/categorization suggestion; no posting.
- Controlled write: explicit policy allows low-risk internal bookkeeping; approval for designated operations.
- Approval-required: persist exact normalized operation, actor, scope, payload hash, reason, expiry and revision. Human reviews before commit. Changed payload, scope, permissions or versions invalidates approval. Revalidate under the active policy at commit; an approval is not a standing bypass.

Administrative grants, arbitrary imports/exports, destructive reset/deletion and real bank actions must not be exposed as generic MCP primitives. No generic SQL/shell/filesystem execution. Limit paginated reads, redact fields not needed by a tool and prevent cross-space disclosure even on error.

## MCP contract proposal

Use the supported MCP protocol implementation/version pinned when coding; stdio is an optional local client entry point that connects to the same instance/validated service, not a second uncoordinated writer. For remote use, serve over an authenticated HTTPS transport with per-client identity and explicit config. Disable remote MCP by default. Do not invent a new cryptographic authentication scheme.

| Tool family | Examples | Effect |
| --- | --- | --- |
| Accounts and reports | list_accounts, get_account_balance, get_net_worth_summary, search_transactions, get_budget, forecast_cashflow, detect_anomalies | Read only under scoped permission |
| Drafting and simulation | propose_transaction, propose_budget, simulate_scenario, propose_categorization, preview_import | Read or create a draft; no posted finances |
| Bookkeeping | create_transaction, split_transaction, categorize_transaction, reverse_transaction, commit_import | Internal mutation, policy-gated; audit and idempotency |
| Budgeting | update_budget_draft, adopt_budget | Revisioned internal mutation, policy-gated |
| Review status | get_operation_status, list_pending_approvals | Scoped status, no agent self-approval |

Exact tool names are proposals; implement machine-readable input/output schemas and explicit error codes. Financial parameters include exact amount and currency, related account/space IDs, date, expected version, operation ID/idempotency key, context and reason. No bank payment initiation or real transfer; `create_transaction` records bookkeeping only. Machine output distinguishes draft, pending_approval, committed, rejected, duplicate/replayed and conflict. Do not state that a record is committed until the transaction succeeds. Replaying same operation/payload returns original result; different payload with same ID rejects. Rejected approval cannot be bypassed by switching UI/API tools.

Example policy (illustrative only): Agent A may read authorized household bank account; may create internal grocery entries up to CHF 100 each; no other categories, accounts, approvals, exports or access to private space. Above threshold yields pending approval with exact command snapshot; no posting. Test policy violations on the REST and MCP paths.

## Auditing and resilience

Audit security and financial mutations with actor (human/agent), space, command kind, idempotency/correlation ID, affected stable IDs, safe outcome, timestamp, requested/prepared version and approval reference. Preserve source/import identity and revisions. Avoid storing secrets, original statement text or unrestricted raw AI prompts in logs. Audit record integrity and access/retention are explicit; do not claim tamper-proof logging against owner/admin without threat-model evidence. Provide a user-visible audit trail and revoked-agent history; additional persistent app state is protected consistently.

Tests: cross-space IDOR including aggregates; roles, grants, expiry/rotation and revocation; retry and concurrent posting; approval TOCTOU/payload substitution, denied override, tenant-scoped MCP resources; CSRF/XSS/injection; large/malformed import and prompt injection; backup corruption and unauthorized reads; no network dependency and no telemetry by default. A security review should focus on reconciliation and correctness as well as privacy.
