# ADR-0002 — Double-entry accounting and exact money

Date: 2026-12-18
Status: Accepted double-entry baseline; precise FX schema/rounding and implementation proposed.

## Context

Multiple accounts, card settlements, splits, internal transfers, refunds and balances must remain correct. Single-sided transaction categorization can double count expenses. The normal UI must remain understandable without accounting terminology.

## Decision

Use balanced journal entries/postings; underlying account types include assets, liabilities, expenses, income and equity. Postings are exact checked monetary values with currency and scale. Never use binary floats for ledger values. Make committed postings immutable, correct with auditable reversals/rebookings; maintain authorized metadata revision history. Commit journal, provenance, idempotency and audit atomically. Treat recurring projections, forecasts and drafts separately from actuals.

Before implementing multi-currency posting, define a specific conversion/valuation convention, rounding/error rules and explicit FX/clearing handling through a follow-up ADR. Preserve original amount/currency. Never sum different currencies directly. See [domain model](../architecture/domain-model.md).

## Alternatives and consequences

A single-entry expense tracker is easier initially but creates ambiguities and double-counting risk when importing payment cards and transfers. Double entry increases implementation/test effort and requires an internal chart of accounts; the UI hides debit/credit by default. Ledger correctness, reconciliation, idempotent imports, FX and corrections are mandatory beta gates.
