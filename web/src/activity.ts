// Who did what in a space, for its owners, and what happened with the own
// account (M6.8). The server decides who sees what; this page only puts the
// kinds of the audit trail into words. Names come from people and agents: they
// are shown as text, never as markup.

import { type ActivityEvent, type ActivityPage, api } from "./api.ts";
import { day, load, moment, month, phrase, text } from "./content.ts";
import { kindKey, sameAs } from "./kinds.ts";
import { find, onClick, programName, render, say } from "./page.ts";
import { onPage, visit } from "./pages.ts";
import { row } from "./rows.ts";
import { onForget } from "./spaces.ts";

function who({ person = "", agent }: ActivityEvent): string {
  return agent ? say("activity.agent", { agent, person }) : person || programName();
}

function link(path: string, key: string, values: Record<string, string> = {}): HTMLElement {
  const element = phrase("a", key, values) as HTMLAnchorElement;
  element.href = `#/${path}`;
  return element;
}

function details(one: ActivityEvent): HTMLElement[] {
  const out: HTMLElement[] = [];
  if (one.name) out.push(text("span", one.name));
  if (one.month) out.push(phrase("span", "activity.budget", { month: month(one.month) }));
  if (one.transaction_id && one.date)
    out.push(
      link(`transaction/${encodeURIComponent(one.transaction_id)}`, "activity.transaction", {
        date: day(one.date),
      }),
    );
  if (one.import_id) out.push(link(`import/${encodeURIComponent(one.import_id)}`, "activity.import"));
  return out;
}

function describe(events: readonly ActivityEvent[]): HTMLLIElement[] {
  const rows: HTMLLIElement[] = [];
  for (let i = 0; i < events.length; ) {
    const one = events[i] as ActivityEvent;
    let next = i + 1;
    for (let other = events[next]; other && sameAs(one, other); other = events[next]) next++;
    const times = next - i > 1 ? [phrase("span", "activity.times", { count: next - i })] : [];
    rows.push(
      row(
        one.id,
        phrase("span", kindKey(one.action, one.outcome), { who: who(one) }),
        [text("span", moment(one.at)), ...times, ...details(one)],
        [],
      ),
    );
    i = next;
  }
  return rows;
}

/** A list that continues with older events on request. */
function activityList(name: string, request: (after: string) => Promise<ActivityPage | undefined>) {
  const list = find<HTMLElement>(`#${name}`);
  const more = find<HTMLButtonElement>(`#more-${name}`);
  let next = "";
  const add = async () => {
    const after = next;
    const page = await request(after);
    if (!page || after !== next) return;
    const rows = describe(page.events);
    if (after) list.append(...rows);
    else list.replaceChildren(...rows);
    next = page.next ?? "";
    more.hidden = !next;
    render();
    const [first] = rows;
    if (after && first) {
      first.tabIndex = -1;
      first.focus();
    }
  };
  const forget = () => {
    next = "";
    more.hidden = true;
    list.replaceChildren();
  };
  onClick(`#more-${name}`, add);
  onForget(forget);
  return async () => {
    forget();
    await add();
  };
}

onPage(
  "activity",
  activityList("activity", (after) => load((space) => api.spaceActivity(space, after))),
);

/** The list on the page with the password and the devices. */
export const showOwnActivity = activityList("own-activity", async (after) => {
  const started = visit();
  const page = await api.ownActivity(after);
  return visit() === started ? page : undefined;
});
