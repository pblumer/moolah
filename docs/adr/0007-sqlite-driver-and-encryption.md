# ADR-0007 — SQLite driver, encryption at rest and key recovery

Date: 2026-12-18
Status: Accepted by the product owner on 2026-12-18. Implemented in M0.3 with the two refinements listed at the end.

## Context

ADR-0001 requires one executable without CGO. The security design requires data at rest to be protected with maintained, reviewable cryptography. Encryption has to sit below SQLite so that it also covers logs and temporary files, therefore driver and encryption are one decision.

## Options

| | A: `ncruces/go-sqlite3` v0.39.0, Adiantum | B: `modernc.org/sqlite` v1.64.0, XTS | C: no encryption by the application |
| --- | --- | --- | --- |
| Encryption available since | April 2024 | 1 December 2026 | - |
| Journal | WAL | Rollback journal only | Either |
| Cipher | Adiantum from `lukechampine.com/adiantum`; 4096-byte blocks | AES-256-XTS on the Go standard library; 16-byte blocks | Depends on the user's disk encryption |
| On-disk format documented as stable | Not stated in its package documentation | Yes, "format 1" | - |
| Licenses | MIT, MIT-0, BSD | BSD and similar permissive | - |

## Evidence

Code: [`spikes/0007-storage`](../../spikes/0007-storage). Run with `CGO_ENABLED=0 go test -v -bench . .` in that directory. All tests passed locally (linux/amd64) and on Linux, macOS and Windows runners in CI run 50312450956.

| Check | A | B |
| --- | --- | --- |
| Rollback, foreign keys, snapshot during writes | Pass | Pass |
| 25 process kills during writes, per system | No acknowledged entry lost, none partial | Same |
| 20 kills around a schema migration, per system | Always entirely old or entirely new | Same |
| Plaintext in database, log and temporary files | None; the unencrypted control was detected | None |
| Wrong key | Rejected, file unchanged | Rejected, file unchanged |
| One byte changed in each of 8 pages | `integrity_check` noticed all 8 | Missed 5 |
| One committed entry, local NVMe disk | 3.4 ms (unencrypted control 3.6 ms) | 14.3 ms |
| 4 readers and 1 writer for 2 s, Windows runner | 98,463 reads, 56 writes | 5 reads, 23 writes |
| Same, Linux runner | 112,550 reads, 543 writes | 2,143 reads, 345 writes |
| Size added to a linux/amd64 executable | 6.6 MB | 4.8 MB |
| Cross-compiles to all six targets | Yes | Yes |

Limits of this evidence: killing a process is not a power failure. Runner timings vary. Temporary files that are already unlinked could only be inspected on Linux. The three CI-launched systems do not cover linux/arm64, darwin/amd64 or windows/arm64. The damage check is a small sample, not a guarantee.

## Decision

**Driver and encryption: option A.** B blocks readers while writing, which hurts an application that imports and reports at the same time, and its encryption is under three weeks old. Access stays behind `internal/storage/sqlite`. A logical copy with `VACUUM INTO` or SQL keeps a later change possible.

**Keys.** Only `filippo.io/age` and the driver perform cryptography; nothing is designed here beyond which file is encrypted to whom.

- A random 256-bit database key encrypts the database. It is never stored in plaintext, logged or put in a DSN.
- An instance identity (age X25519) is stored encrypted with the owner's passphrase (age scrypt).
- A recovery identity is generated at setup, shown once for the owner to keep, and not stored.
- The database key and every backup are encrypted to both identities. A backup carries the passphrase-protected instance identity, so either the passphrase or the recovery key opens it on a new device.
- Changing the passphrase re-encrypts the instance identity only. Older backups still open with the passphrase that was valid when they were made.

**Unlocking.** The passphrase is required at each start. Other users then sign in with their own credentials, which do not unlock the database. Unattended servers may read the passphrase from an explicitly configured file. The OS credential store may follow as an opt-in.

**Loss.** If both passphrase and recovery key are lost, the data cannot be recovered. Setup says so and requires confirmation.

During the spike only the age round trip, wrong identity, changed bytes and truncation were tested. M0.3 tests the whole arrangement, including restore into an empty data directory.

## Consequences and residual risks

- Protects a copied or stolen data directory. Does not protect against malware or another user on an unlocked, compromised computer.
- Both ciphers are deterministic: several copies of the database file show which blocks changed. Neither authenticates: someone with write access can restore older blocks. Backups in age detect changed content, but anyone who knows the public recipients could create a different valid backup.
- The Adiantum implementation is a small project (last change May 2024), and its README mentions no independent audit. The driver fixed overlapping encrypted reads and writes as recently as November 2026. It is pre-v1, so versions stay pinned and the spike tests become regression tests in M0.3.
- Fallback within option A: the same driver offers AES-XTS, which uses more common primitives but detects less damage.
- An unattended restart leaves the instance locked unless a passphrase file is configured. That file then is as sensitive as the data.

## Refinements during implementation

- **Hybrid instead of X25519 identities.** The documentation of age v1.4.0 recommends that new systems use only its post-quantum hybrid keys. Backups are kept for years, so both identities use them. Who can open what is unchanged.
- **Each database copy has its own key.** A backup contains a copy under a key used only there, and a restored instance gets a new one. The public recipient of the recovery key is stored only inside encrypted data, so that nobody can exchange it unnoticed and receive later backups.
- **Passphrase in the browser** (product owner, 2026-12-18). Setup and unlocking happen in the browser, so that nobody needs a terminal for them. The passphrase then crosses the loopback connection as plain HTTP; it does not leave the computer. Remote access must not offer this without HTTPS. Attempts are limited like sign-ins. The commands and the passphrase file stay available.
