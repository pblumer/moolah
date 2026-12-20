// The page that saves the content of a space as files for spreadsheets.

import { api, type Budget } from "./api.ts";
import { periodName } from "./budget.ts";
import { allowChanges, field, load, phrase, spaceId, today } from "./content.ts";
import { find, onSubmit, render, showSaved, value } from "./page.ts";
import { onPage } from "./pages.ts";

const transactions = find<HTMLFormElement>("#export-transactions");
const budget = find<HTMLFormElement>("#export-budget");

let revisions: { id: string; state: string; number: number; first_month: string }[] = [];

/** Offers all revisions; the one in force is selected. */
function fillBudgets(all: Budget[]): void {
  revisions = all.flatMap((one) =>
    one.revisions.map((about) => ({ ...about, first_month: one.first_month })),
  );
  const options = revisions.map(({ id, state, number, first_month }) => {
    const option = phrase("option", `export.budget_${state}`, {
      period: periodName(first_month),
      number,
    }) as HTMLOptionElement;
    option.value = id;
    return option;
  });
  const select = field(budget, "budget");
  select.replaceChildren(...options);
  const preferred = revisions.find(({ state }) => state === "adopted") ?? revisions[0];
  if (preferred) select.value = preferred.id;
  budget.hidden = revisions.length === 0;
}

onPage("export", async () => {
  transactions.reset();
  budget.hidden = true;
  allowChanges();
  const all = await load(api.budgets);
  if (all) fillBudgets(all);
  render();
});

/** Lets the browser save a file that the page received. */
function save(content: Blob, name: string): void {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(content);
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 60_000);
  showSaved("export.done");
}

onSubmit(transactions, async () => {
  const [from, to] = [value(transactions, "from"), value(transactions, "to")];
  const name = `transactions-${[from, to || today()].filter(Boolean).join("-")}.csv`;
  save(await api.exportTransactions(spaceId(), from, to), name);
});

onSubmit(budget, async () => {
  const chosen = revisions.find(({ id }) => id === value(budget, "budget"));
  if (!chosen) return;
  save(await api.exportBudget(spaceId(), chosen.id), `budget-${chosen.first_month}-${chosen.number}.csv`);
});
