# Architecture decision records

Records capture accepted design directions from the product discussion (accepted baseline) and explicitly mark unresolved implementation details (proposed). An accepted baseline is not proof that anything is implemented or tested. Material technical changes require a new proposed ADR and review.

| Record | Decision | Status |
| --- | --- | --- |
| [ADR-0001](0001-stack-and-single-binary.md) | Go, embedded SQLite, Web UI, single binary | Accepted baseline |
| [ADR-0002](0002-double-entry-and-money.md) | Double-entry ledger and exact monetary arithmetic | Accepted baseline; FX specifics proposed |
| [ADR-0003](0003-staged-local-first.md) | Local-first architecture variant C | Accepted baseline |
| [ADR-0004](0004-spaces-and-agent-access.md) | Private/shared spaces, permissioned MCP and optional AI | Accepted baseline |
| [ADR-0005](0005-annual-budget-and-import.md) | Historical import, annual budget, transparent proposals | Accepted baseline |
| [ADR-0006](0006-license-and-branding.md) | AGPL 3.0 + provisional branding | Accepted |
| [ADR-0007](0007-sqlite-driver-and-encryption.md) | SQLite driver, encryption at rest, key recovery | Accepted |
| [ADR-0008](0008-authentication.md) | Password sign-in, sessions, first owner | Accepted |
| [ADR-0009](0009-movements-between-spaces.md) | Paired entries for movements between spaces | Accepted |
| [ADR-0010](0010-currencies-and-conversion.md) | Balance per currency, conversion only in reports | Accepted |
| [ADR-0011](0011-statement-import.md) | Reviewed statement import, duplicates, undo | Accepted |
| [ADR-0012](0012-pdf-text.md) | Reading text from PDF statements | Accepted |
| [ADR-0013](0013-annual-budget.md) | Annual budget, revisions, proposal | Accepted |
| [ADR-0014](0014-forecast-scenarios-goals.md) | Forecast, reserves, scenarios, saving goals | Accepted |
| [ADR-0015](0015-agents-and-mcp.md) | Agents, MCP and approvals | Accepted |
| [ADR-0016](0016-remote-access.md) | Access from other devices over HTTPS | Proposed |
| [ADR-0017](0017-people-and-invitations.md) | People, invitations and the administrator | Proposed |

Next proposed decisions (before relevant implementation): backup format, synchronized operation/conflict model (post-beta), dependency/license scans, locale and accessibility test approach. These are not implicitly approved by this document.
