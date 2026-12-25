# Moolah

**Your money. Your data. Your freedom.**

Moolah is a planned open-source, local-first personal finance application for individuals and households. Its primary goal is to generate a credible annual budget from actual account statements, explain how that budget was calculated, and show the expected financial outcome for the rest of the year.

> **Project status:** early development (M1, M3, M4 and M5 are done; of M6 the [trial by hand](docs/planning/m6-trial.md) is open; M2 lacks layouts of some banks). Accounts, transactions, several currencies, search and simple reports work with data entered by hand. Statements (CAMT.053, CSV and [one PDF layout](docs/supported-statements.md)) can be imported and reviewed, including payments between own accounts and rules for categories, tested only with invented files. An annual budget can be entered by hand and adopted; the program compares it with what happened. Recurring payments are proposed and count once a person confirms them. A draft can be proposed from the history, with the reasons for each line. A forecast estimates how the year will end, as planned and as so far, how the balance of each account will go on, what to set aside for bills that are not monthly, which transactions look unusual, what would change in a scenario, and how far saving goals are. Trends show two years beside the year before, and a kept forecast can later be compared with what happened. In invented households, forecasts of regular spending were within a few percent of the year; irregular income and changes nobody planned are not foreseen. Transactions and budgets can be exported as CSV files. Several people can use one instance, share a space by invitation and keep others private, also from a phone in a private network over HTTPS; regular encrypted backups are made while the program runs. Do not enter real financial data. The product owner keeps the name Moolah for now, perhaps for good (2026-12-19). Other financial applications use it too, and no trademark review has been done.

## Product principles

- Import bank and credit-card statements without requiring a bank connection.
- Organize financial accounts and transactions, without exposing double-entry complexity in the normal UI.
- Generate explainable annual budgets with individually configurable monthly allocations.
- Analyze income, spending, recurring commitments, cash flow and forecast uncertainty.
- Separate personal and shared financial spaces with explicit authorization.
- Run from a single native executable per operating system and CPU architecture, with a responsive embedded Web UI.
- Keep financial data on a user-controlled instance; no required hosted account, external AI, or sync service.
- Provide a permissioned MCP interface for read and bookkeeping operations, not real-world payment initiation.
- Support internationalization and multiple currencies from the start.
- Preserve a path toward optional encrypted synchronization and full per-device offline operation after beta.

## Documentation

- [Product concept](docs/product/product-concept.md)
- [Architecture](docs/architecture/architecture.md)
- [Domain model](docs/architecture/domain-model.md)
- [Bank statement import](docs/architecture/statement-import.md)
- [Security, privacy and MCP](docs/architecture/security-privacy-mcp.md)
- [Installing, updating and removing](docs/install.md)
- [Access from other devices](docs/remote-access.md)
- [Starting with the computer](docs/autostart.md)
- [Backups](docs/backups.md)
- [Accessibility and languages](docs/accessibility.md)
- [Connecting an agent](docs/agents.md)
- [Category suggestions from a local language model](docs/local-model.md)
- [Threat model](docs/architecture/threat-model.md)
- [Architecture decision records](docs/adr/README.md)
- [Beta delivery program](docs/planning/beta-program.md)
- [M4 plan](docs/planning/m4-plan.md)
- [M5 plan](docs/planning/m5-plan.md)
- [M6 plan](docs/planning/m6-plan.md) and [trial by hand](docs/planning/m6-trial.md)
- [M3 plan](docs/planning/m3-plan.md)
- [M2 plan](docs/planning/m2-plan.md)
- [M1 plan](docs/planning/m1-plan.md)
- [Reporting vulnerabilities](SECURITY.md)
- [Development guide](docs/development.md)
- [Making a release](docs/releasing.md)
- [M0 implementation plan](docs/planning/m0-plan.md)
- [Implementation prompt](docs/planning/implementation-prompt.md)

## Intended technology

Go, embedded SQLite (pure-Go driver candidate), HTML/CSS/TypeScript, REST and MCP. No separate database service, container runtime or frontend development toolchain is required at runtime. Desktop, tablet and mobile share a responsive web application. Mobile clients initially require connectivity to their chosen instance; fully offline mobile operation is later work.

## License

GNU Affero General Public License v3.0 only (`AGPL-3.0-only`). See [LICENSE](LICENSE).

No personal or real financial data may be included in this repository. Use generated or irreversibly anonymized test fixtures.
