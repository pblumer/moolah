# ADR-0006 — Open source licensing and provisional brand

Date: 2026-12-18
Status: Accepted AGPL 3.0 and provisional working name. SPDX variant AGPL-3.0-only proposed; confirm before public release.

## Context

The user chose AGPL 3.0 and may publish the project internationally. Moolah is already used by financial applications, so it is an internal working title, not a cleared commercial brand.

## Decision

Include the full AGPL v3 license text from the SPDX License List Data's AGPL-3.0-only text. Proposed explicit SPDX identifier is AGPL-3.0-only, pending confirmation (choice of -only versus -or-later). Verify all third-party component and asset licenses before integrating them. Maintain license inventory and notices. Centralize branding in configuration/assets; do not hard-code product name into persisted domain data formats, authorization scope or import provenance. Keep stable IDs and migration strategy if repository, executable, application install path or public distribution name changes.

## Consequences

No public launch or repository visibility change as part of concept work. Review the final name and trademarks before publication. The user may change the working name later; registry/package links, executable and application installation/storage paths require a planned migration if already released. No claim of definitive trademark clearance or legal advice.
