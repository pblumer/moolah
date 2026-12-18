# ADR-0003 — Staged local-first architecture (variant C)

Date: 2026-12-18
Status: Accepted baseline.

## Context

Users want local data, optional self-hosted or managed synchronization, and meaningful access on all devices; a fully distributed offline architecture would substantially increase initial implementation risk.

## Decision

Beta uses one user-controlled authoritative instance (locally or self-hosted), a responsive Web/PWA interface, no mandatory external account or connection, and reliable backup/restore. Mobile devices need access to the instance for financial operations. Prepare for future sync with stable IDs, revisions, durable operation IDs and idempotency; do not implement distributed state prematurely. Later define end-to-end encryption, device identity, key recovery, membership/revocation, authenticated transport, lifecycle and conflict resolution. Support self-hosting and an optional relay without requiring plaintext finance data on a sync provider. Independent offline work must preserve ledger integrity.

## Alternatives

A central server-only model is simpler but reduces personal autonomy and offline options. Full per-device decentralized local-first from day one risks delaying a usable version and creating difficult monetary conflicts. A shared SQLite file is not a sync protocol.

## Consequences

Document current capabilities accurately (online to local instance vs fully offline per-device). No promise of cloud sync in beta. Release should not require internet or a hosted account for local use. Validate future sync with a dedicated ADR, threat model, prototype and invariant tests rather than a blanket last-writer-wins merge.
