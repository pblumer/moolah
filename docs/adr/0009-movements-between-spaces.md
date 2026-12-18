# ADR-0009 — Movements between financial spaces

Date: 2026-12-18
Status: Accepted by the product owner on 2026-12-18. Implemented in M1.5.

## Context

Every journal entry belongs to one space (ADR-0004), and postings to another space are forbidden. Paying from a private account into a household account is still routine. Both spaces must be correct on their own, and neither may reveal the other.

## Options

- **A: paired entries.** One balanced entry per space, each against a clearing account of that space, connected by a link.
- **B: one entry across spaces.** Breaks the space boundary in storage, queries and backups.
- **C: expense on one side, income on the other.** Simple, but overstates both in a combined view and hides that the money still exists.

## Decision

Option A.

| Space | Posting | Clearing account "other spaces" |
| --- | --- | --- |
| Private | Bank -1'500.00 | +1'500.00 |
| Household | Household bank +1'500.00 | -1'500.00 |

- **Clearing account:** each space has one, created with the space. It is neither income nor expense.
- **Reports:** the movement has its own line, "Contributions to other spaces" or "Contributions from other spaces", separate from income and expense. M3 can budget this line. A combined view of both spaces leaves out linked pairs.
- **Both sides at once:** needs the right to post in both spaces. Both entries and the link commit together or not at all.
- **One side only:** a person without that right records their own side. It stays unlinked. Somebody with rights in both spaces can link two existing entries later; imports in M2 will need the same step.
- **Linking rule:** opposite direction and different spaces, each entry in at most one pair. Differing amounts or dates are shown and must be confirmed, never matched silently.
- **What the other side sees:** that a counterpart exists, and whether it was reversed. Not its space, account, description, amount or author. People with access to both spaces see both. Members of the receiving space see who recorded the entry there, as with any entry.
- **Corrections:** with rights in both spaces, both sides are reversed together. Otherwise only the own side is reversed, and the other shows that its counterpart was reversed.

## Consequences

- The clearing balance of a space is the sum of what went to and came from other spaces. It does not return to zero and is not a debt. Who owes whom in a household is a separate feature and not part of the beta.
- A combined view is complete only for pairs that are linked. Unlinked movements are shown as such.
- Deleting or leaving a space must keep the link harmless for the other side.

## Implementation notes (M1.5)

- A link joins two versions, not two transactions. If only one side is corrected, the other shows that its counterpart was reversed, and the corrected version can be linked again.
- With rights in both spaces, a correction keeps equal what was equal: the same amount and the same date change on both sides. Values that already differed, and the accounts, stay as they are.
- A wrong link can be ended by somebody with rights in both spaces. Both movements stay.
