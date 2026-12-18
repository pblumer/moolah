# M0 implementation plan

Status: approved by the product owner on 2026-12-18. ADR-0007 and ADR-0008 are accepted. Scope is work package M0 of the [beta program](beta-program.md); accepted ADRs remain binding.

## Outcome

One native binary initializes a fresh data directory, serves the embedded UI on loopback, requires an authenticated owner, and preserves its data across restarts. It contains no finance features and must not be used with real financial data.

## Delivery order

Six narrow PRs. Each one leaves `main` buildable and is reviewed before the next is merged.

| PR | Content | Depends on |
| --- | --- | --- |
| M0.1 | Skeleton, embedded UI, CI | - |
| M0.2 | Storage and encryption spike, ADR-0007 | M0.1 |
| M0.3 | Data directory, migrations, snapshot | ADR-0007 accepted |
| M0.4 | Authentication ADR-0008, bootstrap and sessions | M0.3, ADR-0008 accepted |
| M0.5 | First-run wizard (EN/DE) | M0.4 |
| M0.6 | Exact money spike, threat model, gate evidence | M0.5 for the gate; money spike can start after M0.1 |

### M0.1 - Skeleton, embedded UI, CI

- Go module, `cmd/moolah` with `serve` and `version`; build metadata injected at link time.
- Product name defined once in a branding package and not used in persisted identifiers.
- Minimal TypeScript page built at development time and embedded with `go:embed`. EN/DE message catalogs with a test that both have the same keys.
- HTTP server on `127.0.0.1` with timeouts, body limits, Host validation, security headers, CSP without inline script, and graceful shutdown.
- CI: formatting, `go vet`, static analysis, vulnerability scan, race tests, frontend type check/lint/test, and `CGO_ENABLED=0` builds for Linux, macOS and Windows on amd64 and arm64.
- Build and run instructions, synthetic-fixture policy, `.gitignore` covering databases and statement files.

Acceptance: the built binary, started from an empty directory on a machine path without Node, serves the page and a health endpoint. A non-loopback Host header is rejected. Cross-compiled targets are reported as "builds", not "supported", unless they were also launched.

### M0.2 - Storage and encryption spike

Driver and encryption are decided together because the choice of one restricts the other.

| Candidate | Known on 2026-12-18 | To establish |
| --- | --- | --- |
| `github.com/ncruces/go-sqlite3` (v0.39.0) | MIT, no CGO, online backup, and documented encryption-at-rest VFSs (Adiantum, AES-XTS) | WAL and crash behavior, memory, binary size, maturity before v1, platform matrix |
| `modernc.org/sqlite` (v1.64.0) | No CGO, online backup, and an AES-XTS VFS added in this release (1 December 2026) without WAL support | Behavior under concurrent use, maturity |

The ncruces documentation states two limits that the ADR must address: its encryption is deterministic, so someone holding several snapshots can see which blocks changed; and it gives no protection against tampering or forgery. Backups therefore need their own authenticated encryption. `filippo.io/age` (v1.4.0) is the candidate to evaluate.

Result: [ADR-0007](../adr/0007-sqlite-driver-and-encryption.md), accepted.

Spike tests, run against both candidates where applicable:

1. Transaction rollback, foreign keys, concurrent readers with one writer, busy handling.
2. Process killed during a write and during a migration; database opens consistently afterwards.
3. Consistent snapshot while writes continue; the copy passes an integrity check.
4. Known marker text is absent from the database, WAL, journal and temporary files when encryption is on.
5. A wrong key fails cleanly and leaves the file unchanged.
6. Binary size and start time, dependency and license list.

ADR-0007 covers driver, encryption, key storage, recovery and backup protection. Key options to compare: passphrase-derived key wrapping, OS credential store, and both with a recovery key. A headless server has no dependable OS credential store, so that cannot be the only option.

Acceptance: reproducible results recorded in the ADR, and an owner decision. Spike code is not merged as production code.

### M0.3 - Data directory, migrations, snapshot

- OS-specific default directory, `--data-dir` override, owner-only permissions, and a lock that prevents a second process from using it.
- Initialization never overwrites an existing database or a non-empty unknown directory.
- Embedded, ordered, checksummed migrations, each in a transaction. A snapshot is taken before migrating existing data. A newer, unknown schema is refused.
- Initial schema only: instance metadata, migration history, audit event. No ledger tables. Identity and session tables follow in M0.4, because ADR-0008 determines them.
- Key storage, backup and restore as decided in ADR-0007, available as commands until the interface offers them.

Acceptance: fresh start, restart, interrupted migration, changed checksum, newer schema, second process and unwritable directory are tested.

### M0.4 - Authentication and bootstrap

Decided in [ADR-0008](../adr/0008-authentication.md): password first, passkeys later.

- Single-use, expiring bootstrap token shown only to the launching user and never written to logs.
- Server-side sessions with hashed tokens, `HttpOnly` and `SameSite` cookies, idle and absolute expiry, rotation at login, and revocation.
- CSRF and Origin checks on mutations, login rate limiting, deny-by-default routing, audit events.
- Non-loopback binding is refused in M0. Remote mode comes with its own HTTPS work.

Acceptance: negative tests for reused or expired token, missing session, foreign Origin, rate limit, and a second bootstrap attempt. Every route except an explicit allowlist rejects anonymous requests.

### M0.5 - First-run wizard

- Language, time zone, reporting currency, fiscal-year start, owner credentials and recovery-key confirmation.
- The data directory is chosen before the program starts, through the flag or default. The wizard does not move it.
- Passphrase entry and unlocking in the browser, decided by the product owner on 2026-12-18.
- The choices are stored as settings of the person (language, time zone) and as defaults for new spaces (currency, fiscal-year start). Financial spaces may differ from these defaults in M1.
- Creating a financial space and first account remains M1. The wizard says so rather than storing placeholders.
- Keyboard operable, labeled controls, usable at mobile width.

Acceptance: an automated browser test completes setup in English and German, restarts the binary, signs in and finds the same settings.

### M0.6 - Money spike, threat model, exit gate

- Money prototype: checked `int64` minor units with currency and scale, parsing without floats, and property tests for overflow, scale mismatch and exact allocation. FX remains a separate ADR in M1.
- Threat model based on what M0 actually built, with residual risks.
- Third-party license inventory.
- Gate evidence recorded and program checkboxes updated only where evidence exists.

## Exit gate evidence

| Gate requirement | Evidence |
| --- | --- |
| Initializes a fresh directory and serves the UI without Node, Docker or DB service | Smoke test of the finished binary without `PATH` and `HOME`, in CI on linux/amd64, darwin/arm64 and windows/amd64 (run 50341355362) |
| Restart preserves data | Browser test in English and German on Linux; smoke test on all three systems (same run) |
| Tests and release build verified | Same run. Launched: the three targets above. Built but never launched: linux/arm64, darwin/amd64, windows/arm64 |
| No real financial import before privacy protections | No import code; visible pre-release notice; ADR-0007 implemented; [threat model](../architecture/threat-model.md) lists what is still missing before real data |

## Decisions needed from the product owner

| When | Decision | Recommendation |
| --- | --- | --- |
| Decided 2026-12-18 | License variant | `AGPL-3.0-only` |
| Decided 2026-12-18 | Passphrase at every start | Yes; OS credential store may follow as opt-in |
| Decided 2026-12-18 | Passphrase and recovery key both lost | Data is unrecoverable, stated clearly during setup |
| Decided 2026-12-18 | Password or passkey first | Password first |

## Concept questions to settle before M1

These did not block M0. The product owner accepted all three proposals on 2026-12-18; see the [M1 plan](m1-plan.md).

1. **Movements between private and shared spaces.** Cross-space postings are forbidden, yet paying into a household account is routine. Proposal: an ADR for paired entries, one per space, each balanced against a clearing account and linked without revealing the other side's details.
2. **Recategorization.** Changing a category on a posted entry requires reversal and rebooking. Proposal: review categories in import staging before posting, and group corrections in the user-facing history.
3. **Optional AI appears in M2 and M5.** Proposal: deliver it only in M5.
