# ADR-0006 — Open source licensing and provisional brand

Date: 2026-12-18
Status: Accepted AGPL 3.0 (SPDX `AGPL-3.0-only`, confirmed by the product owner on 2026-12-18) and provisional working name.

## Context

The user chose AGPL 3.0 and may publish the project internationally. Moolah is already used by financial applications, so it is an internal working title, not a cleared commercial brand.

## Decision

Include the full AGPL v3 license text from the SPDX License List Data's AGPL-3.0-only text. The SPDX identifier is AGPL-3.0-only. Verify all third-party component and asset licenses before integrating them. Maintain license inventory and notices (`internal/notices`; shown by the `licenses` command). Centralize branding in configuration/assets; do not hard-code product name into persisted domain data formats, authorization scope or import provenance. Keep stable IDs and migration strategy if repository, executable, application install path or public distribution name changes.

## Update of 2026-12-19

The product owner made the repository public and keeps the name Moolah for now, perhaps for good. This replaces the conditions below about visibility and about a review before publication. No trademark review has been done, and the name can still change.

## Consequences

No public launch or repository visibility change as part of concept work. Review the final name and trademarks before publication. The user may change the working name later; registry/package links, executable and application installation/storage paths require a planned migration if already released. No claim of definitive trademark clearance or legal advice.
