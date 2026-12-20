// What to set aside for expenses that come less often than monthly. The server
// calculates; nothing here is stored, booked or paid.

import { api, type Reserve, type Reserves } from "./api.ts";
import { day, load, money, phrase, text, today, translated } from "./content.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { find, render } from "./page.ts";
import { onPage } from "./pages.ts";

const area = (name: string) => find<HTMLElement>(`#reserves-${name}`);

function describe(names: Names, today: string, one: Reserve): HTMLElement {
  const entry = document.createElement("li");
  const title = text("h3", one.counterparty);
  const category = text("p", categoryName(names, one.category_id), "hint");
  const due = phrase("p", one.next < today ? "reserves.late" : "reserves.next", {
    amount: money(one.amount, one.currency),
    date: day(one.next),
  });
  const often = translated("p", `recurring.every_${one.interval}`);
  often.className = "hint";
  const monthly = document.createElement("p");
  monthly.append(phrase("strong", "reserves.monthly", { amount: money(one.monthly, one.currency) }));
  const now = phrase("p", "reserves.now", {
    amount: money(one.now, one.currency),
    months: one.months,
    interval: one.interval,
  });
  const progress = document.createElement("progress");
  progress.max = one.interval;
  progress.value = one.months;
  progress.setAttribute("aria-hidden", "true");
  entry.append(title, category, often, due, monthly, now, progress);
  if (one.account_id)
    entry.append(phrase("p", "reserves.paid_from", { account: accountName(names, one.account_id) }));
  return entry;
}

function show(names: Names, all: Reserves): void {
  area("none").hidden = all.reserves.length > 0;
  area("result").hidden = all.reserves.length === 0;
  area("totals").replaceChildren(
    ...all.totals.map((one) =>
      phrase("p", "reserves.total", {
        monthly: money(one.monthly, one.currency),
        now: money(one.now, one.currency),
      }),
    ),
  );
  area("list").replaceChildren(...all.reserves.map((one) => describe(names, all.today, one)));
  render();
}

onPage("reserves", async () => {
  area("body").ariaBusy = "true";
  try {
    const answer = await load(async (space) => {
      const [names, reserves] = await Promise.all([loadNames(), api.reserves(space, today())]);
      return { names, reserves };
    });
    if (answer?.names) show(answer.names, answer.reserves);
  } finally {
    area("body").ariaBusy = null;
  }
});
