# ADR-0005 — Actual history, explainable annual budgets and import retention

Date: 2026-12-18
Status: Accepted user direction; algorithms and provider profiles proposed.

## Context

Annual budget planning from real bank and card movements is the primary use case. Data from multiple providers may be incomplete, duplicated or structured inconsistently.

## Decision

Manual imports first: adapter-based CSV, CAMT.053 and document-specific PDF parsing (validated provider profiles; safe fallback/reject). Raw source document retention is configurable; normalized data, provenance and duplicate handling remain auditable. Preview and reconciliation before/after posting. Prioritize PostFinance, Migros Bank, UBS and Viseca. No automatic online bank connectivity until later.

One adopted annual budget supports individual monthly allocations, history, recurrence, trend, seasonality and adjustable assumptions; proposals and forecasts are explainable, revisioned and distinguish actual, budget, projected cash flow and simulated values. Budget suggestions are not posted financial events or promises. Formal multi-year planning is out of beta scope, but historical years and future annual forecast remain useful.

## Alternatives and consequences

Manual-only budgeting loses the key benefit; a black-box AI forecast is not robust or privacy-preserving. Start deterministic and locally explainable; advanced statistics can evolve after evidence. Do not claim unsupported PDF profiles or seasonality on insufficient data. User may correct a suggested category or amount; approved overrides are preserved and do not create duplicate transactions.
