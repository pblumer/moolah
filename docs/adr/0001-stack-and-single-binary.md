# ADR-0001 — Go, SQLite and a single executable

Date: 2026-12-18
Status: Accepted baseline (user selected Go, SQLite and HTML/CSS/TypeScript); dependency/runtime details proposed.

## Context

The personal finance app must start with simple installation, support common desktop platforms, provide an equal responsive experience on tablets/phones using a browser, and integrate MCP without requiring separate services.

## Decision

Use a Go modular monolith, embedded SQLite, embedded compiled HTML/CSS/TypeScript assets, the same HTTP/application services for UI/API and MCP, and one release executable per supported OS/CPU architecture. Data persists separately. No mandatory container runtime, separate database, Node runtime, external AI or cloud service. Local mode defaults to loopback; server mode is explicitly enabled with authenticated remote access. Use a pure-Go driver candidate and verify native packaging; evaluate dependency licenses and encryption before selecting implementation.

## Alternatives

Native Rust/desktop UI: attractive for performance and offline control, but a separate web/mobile stack increases complexity. Central cloud-only application: easy multi-device access but undermines local-first goals. Distributed external database/microservices: unnecessary for first personal deployments and violates installation simplicity.

## Consequences

Web UI/PWA works on mobile when a user-controlled instance is reachable. It cannot run the same native desktop binary on iOS. Fully offline device state and encrypted sync are later architecture work. SQLite is per instance, not a network-shared database. Release builds must verify embedded assets, database migrations and startup on the declared platform matrix.
