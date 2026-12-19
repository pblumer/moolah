# Statement import and categorization

Status: design and validation plan. Since M2.6, CAMT.053 and CSV files can be read, reviewed, booked, undone, sorted with rules and compared with the balances of the bank as decided in [ADR-0011](../adr/0011-statement-import.md). The PDF bill of the Cumulus credit card of Migros Bank (Viseca) is the first provider layout; [supported statements](../supported-statements.md) has the list.

## Initial formats and provider priorities

| Provider | Planned format(s) to validate | Notes |
| --- | --- | --- |
| PostFinance | CAMT.053 XML, PDF if needed; generic CSV if export provided | Validate ISO namespace/version, transaction detail and reversal/charges handling; access depends on account setup. |
| Migros Bank | CSV, PDF | Validate date/decimal separator, headers, signed amount or credit/debit columns, optional sensitive data and balances. |
| UBS | CSV, CAMT.053 where enabled, PDF | Validate account/card exports, optional header metadata and language/localization. |
| Viseca | PDF statement | Priority because card spending and settlement must reconcile; extract text layout and foreign currency/fee data, detect summary vs transaction lines. |
| Any bank | Generic configurable CSV; CAMT.053 common profile | User-defined mapping profiles; encoding, date formats, locale-decimals, statement currency, separators and field direction. No universal PDF claim. |

Provider formats are planned adapters, not guaranteed service availability; validate with user's own export before declaring support. Sample data must be synthetic or irreversibly anonymized locally. Do not place real account statements or banking credentials in GitHub, test fixtures, logs, issues, screenshots or remote AI requests. Original documents processed locally.

## Pipeline

```mermaid
flowchart LR
  A[Input files] --> B[Validate type and limits]
  B --> C[Detect format/profile]
  C --> D[Parse and normalize]
  D --> E[Preview and warnings]
  E --> F[Duplicate / transfer candidates]
  F --> G[User review and adjustments]
  G --> H[Commit atomically]
  H --> I[Reconcile balance]
  I --> J[Categorization and reports]
```

1. Create a scoped import batch and hash byte content before parse. Inspect actual magic bytes and declared format; enforce upload/resource limits (bytes, rows, columns, nested XML depth, entity limits, page count, timeouts). Disable XML external entity resolution/remote references; do not execute PDF scripts/macros or fetch remote embedded references. Handle filenames safely and prevent directory traversal/log PII. Reject unsupported encrypted or image-only documents with actionable message.
2. Select account, profile and currency; do not silently guess on ambiguity. Detect parser profile/version; persist mapping and normalized source reference. Include preview, original row number/page, amount/currency, booking/value date, counterparty, text, transaction ID, type, reversal/fee, opening/closing balance when present. Preserve ambiguity and parse errors; never treat missing amount as zero. For grouped CAMT entries or card summaries, avoid silently double counting aggregates and details.
3. Normalize signed money exactly. Validate currency code and scale, decimal/thousands separator, date parsing, encoding and timezone/date semantics. CSV mapping may choose one signed column or debit/credit pair and compare opening or closing balances. Handle embedded quotes/newlines and BOM. Use safe exports (spreadsheet formula injection mitigation).
4. Deduplication: byte-level same import → safe retry; account + bank-supplied stable IDs → clear identity when reliable; normalized fingerprint + occurrence/context → candidate, not definitive proof. Same payment repeatedly on same day may be legitimate. Overlapping exports must not duplicate committed ledger entries; uncertain matches enter review. Different original files may contain the same records. Persist provenance for matched entries.
5. Transfer and credit-card payment matching: compare own accounts and currencies, complementary signs, amounts, references, dates and provider evidence. Offer suggested links and show unknown/out-of-scope sides. Never merge incompatible accounts or cross space without permission. Card purchases contribute expenses once, bank payments settle liabilities. External fees are separate expense postings.
6. Review all rows including skipped/excluded duplicates, errors, uncertainty, categorization and expected balances. Preview has stable version and mutation of mappings requires new preview. Commit only selected/reviewed rows via one transaction or explicitly documented chunked immutable batches with exact resume/checkpoint semantics; rollback on failure. Retry returns same result under same idempotency key and rejects changed payload with same key.
7. Reconcile statement covered period with opening/closing and transaction sum where available. Report any difference, partial coverage, missing dates or unsupported parsing explicitly; do not manufacture balancing adjustments. User may create explicit correction with audit trail. Track reconciled vs unreconciled accounts and statement coverage.
8. Respect per-space/source retention policy: retain source file in protected storage, optionally discard after successful normalized import, or explicitly delete by owner action. Keep minimal provenance needed for audit/dedupe without retaining the original document if user chooses. Retention of originals in backups and later sync is separately visible.

## Categorization

Rules are ordered, scoped, versioned and inspectable (e.g. normalized counterparty, description pattern, amount range, account). Use robust, bounded pattern matching. Exact user-approved overrides are preserved. Rule precedence with manual lock and conflict explanation: suggested default manual override > explicit system rule > learned local statistical candidate > optional AI candidate > uncategorized. Never auto-learn from one heuristic as if it were verified truth; learn from approved examples, measure quality and show confidence/evidence. User can review, change, disable or replay rules; history changes must be auditable and respect ledger corrections.

AI is optional, not required to import or create a budget. External provider is configured explicitly, with visible intended fields, redaction/minimization, destination, consent, and no secret leakage. Treat all document text and model output as untrusted; advice is parsed against bounded category/operation schemas. Prompt injection in statement descriptions cannot authorize tool calls or financial actions. Avoid auto-upload of originals. Model output may propose changes only within applicable policy/approval.

## Import acceptance fixtures

Generate representative sanitized data for each profile: encoding, quotes/newlines, missing dates/amounts, changing language and decimal locale, foreign currency and fees, partial and overlapping periods, repeated identical payments, transfers, card settlement, reversals and refunds, split transactions, PDF page breaks/totals and malformed/large documents. Derive expected row counts, sum, opening/closing balances and journal effect independently. Track verified parser versions, documented input profiles and failure modes. No claim of full provider support before fixtures and manual user trial pass. User's first trial may provide a locally anonymized structural sample; no real private banking data ever enters the repo.
