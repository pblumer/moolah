// What the entries of the audit trail have in common, without the page.
import type { ActivityEvent } from "./api.ts";

/** The text for a kind; all calls of tools that did not succeed share one. */
export function kindKey(action: string, outcome: string): string {
  if (outcome === "success") return `done.${action}`;
  return `done.${action.startsWith("agent.call.") ? "agent.call" : action}.${outcome}`;
}

/**
 * Events that one line can tell together: an agent that reads page by page, or
 * somebody who is refused again and again. Of all others, every time counts.
 */
export function sameAs(a: ActivityEvent, b: ActivityEvent): boolean {
  const plain = ({ name, month, transaction_id, import_id }: ActivityEvent) =>
    !name && !month && !transaction_id && !import_id;
  return (
    (a.action.startsWith("agent.call.") || a.outcome === "denied") &&
    plain(a) &&
    plain(b) &&
    a.action === b.action &&
    a.outcome === b.outcome &&
    a.person === b.person &&
    a.agent === b.agent
  );
}
