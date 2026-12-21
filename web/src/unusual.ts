// Transactions that may be wrong, each with its reason in numbers. The server
// finds them; a person only marks one as fine. Nothing is blocked or changed.

import { negate } from "./amount.ts";
import { api, type Finding, type Unusual } from "./api.ts";
import {
  allowChanges,
  change,
  day,
  load,
  money,
  phrase,
  spaceId,
  text,
  today,
  translated,
} from "./content.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { find, render, run, showSaved } from "./page.ts";
import { onPage } from "./pages.ts";

const area = (name: string) => find<HTMLElement>(`#unusual-${name}`);

/** The reason, in numbers. */
function reason(names: Names, one: Finding): HTMLElement {
  const amount = money(one.amount, one.currency);
  const usual = one.usual === null ? "" : money(one.usual, one.currency);
  switch (one.kind) {
    case "high":
      return phrase("p", "unusual.why_high", { amount, usual, count: one.count });
    case "new":
      return phrase("p", "unusual.why_new", { amount, usual });
    case "duplicate":
      return translated("p", "unusual.why_duplicate");
    case "changed":
      return one.low === one.usual
        ? phrase("p", "unusual.why_changed_one", { amount, usual, count: one.count })
        : phrase("p", "unusual.why_changed", {
            amount,
            low: money(one.low ?? "", one.currency),
            usual,
            count: one.count,
          });
    case "missing":
      return phrase("p", "unusual.why_missing", {
        date: day(one.date),
        amount,
        recorded: day(one.recorded),
        account: accountName(names, one.account_id),
      });
  }
}

function link(path: string, key: string): HTMLElement {
  const element = translated("a", key) as HTMLAnchorElement;
  element.href = `#/${path}`;
  return element;
}

function describe(names: Names, one: Finding, fine: boolean): HTMLElement {
  const entry = document.createElement("li");
  const name = text("strong", one.counterparty || categoryName(names, one.category_id));
  name.id = `unusual-${one.kind}-${one.subject}`;
  const about = text("span", "", "hint");
  about.append(
    translated("span", `unusual.${one.kind}`),
    ` · ${day(one.date)} · ${accountName(names, one.account_id)}`,
  );
  entry.append(
    about,
    name,
    text("span", money(negate(one.amount), one.currency), "amount"),
    reason(names, one),
  );
  const actions = text("div", "", "actions");
  if (one.transaction_id) actions.append(link(`transaction/${one.transaction_id}`, "unusual.show"));
  if (one.other) actions.append(link(`transaction/${one.other}`, "unusual.show_other"));
  if (one.kind === "missing") actions.append(link("recurring", "recurring.title"));
  const decide = translated("button", fine ? "unusual.not_fine" : "unusual.fine") as HTMLButtonElement;
  decide.type = "button";
  decide.className = "secondary";
  decide.dataset["change"] = "";
  decide.setAttribute("aria-describedby", name.id);
  decide.addEventListener(
    "click",
    () =>
      void run(async () => {
        await change(() => api.setFine(spaceId(), today(), one, !fine), show);
        await show();
        find<HTMLElement>("#unusual-title").focus();
        showSaved(fine ? "unusual.taken_back" : "unusual.marked_fine");
      }),
  );
  actions.append(decide);
  entry.append(actions);
  return entry;
}

function fill(names: Names, all: Unusual): void {
  area("list").replaceChildren(...all.findings.map((one) => describe(names, one, false)));
  area("none").hidden = all.findings.length > 0;
  area("fine-list").replaceChildren(...all.fine.map((one) => describe(names, one, true)));
  area("fine").hidden = all.fine.length === 0;
  allowChanges();
  render();
}

async function show(): Promise<void> {
  const answer = await load(async (space) => {
    const [names, unusual] = await Promise.all([loadNames(), api.unusual(space, today())]);
    return { names, unusual };
  });
  if (answer?.names) fill(answer.names, answer.unusual);
}

onPage("unusual", async () => {
  area("list").replaceChildren();
  area("fine-list").replaceChildren();
  area("none").hidden = true;
  await show();
});

/** The number on the overview; nothing if there is none. */
export async function showUnusualCount(): Promise<void> {
  const notice = find<HTMLElement>("#unusual-notice");
  notice.hidden = true;
  const all = await load((space) => api.unusual(space, today()));
  if (!all || all.findings.length === 0) return;
  const count = phrase("span", "unusual.count", { count: all.findings.length, days: all.window });
  count.id = "unusual-count";
  find<HTMLElement>("#unusual-count").replaceWith(count);
  notice.hidden = false;
  render();
}
