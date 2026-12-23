// Proposals of agents that a person approves or refuses (M5.5). Everything
// shown comes from the stored command, and the decision names its hash, so a
// person approves exactly what they see. Texts come from the agent: they are
// shown as text, never as markup.

import { type AgentProposal, api, type LabelInput, type Part, type TransactionKind } from "./api.ts";
import { allowChanges, belongsTo, day, load, money, spaceId, text, translated } from "./content.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { find, render, run, showSaved } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { currentSpace, mayPost, onForget } from "./spaces.ts";

const open = find<HTMLElement>("#approvals");
const decided = find<HTMLElement>("#approvals-decided");

interface Recorded {
  kind: TransactionKind;
  date: string;
  account_id: string;
  to_account_id: string;
  amount: string;
  to_amount?: string;
  parts: Part[] | null;
  labels?: LabelInput;
}

type Choice = { transaction_id: string; version: string; category_id: string };

/** A line with a translated label and a value as text. */
function labelled(key: string, value: string): HTMLElement {
  const line = document.createElement("p");
  line.append(translated("span", key), document.createTextNode(": "), text("span", value));
  return line;
}

function transactionLink(id: string): HTMLAnchorElement {
  const link = translated("a", "approval.transaction") as HTMLAnchorElement;
  link.href = `#/transaction/${encodeURIComponent(id)}`;
  return link;
}

function command(names: Names, one: AgentProposal): HTMLElement[] {
  const currency = (account: string) => names.accounts.get(account)?.currency ?? "";
  if (one.kind === "transaction.record") {
    const input = one.input as Recorded;
    const out = [
      text("strong", ""),
      labelled("field.date", day(input.date)),
      labelled(`field.account_${input.kind}`, accountName(names, input.account_id)),
    ];
    out[0]?.append(translated("span", `transaction.${input.kind}`));
    if (input.to_account_id) out.push(labelled("field.to_account", accountName(names, input.to_account_id)));
    if (input.amount) out.push(labelled("field.amount", money(input.amount, currency(input.account_id))));
    if (input.to_amount)
      out.push(labelled("field.amount_in", money(input.to_amount, currency(input.to_account_id))));
    for (const part of input.parts ?? [])
      out.push(
        text(
          "p",
          `${categoryName(names, part.category_id)}: ${money(part.amount, currency(input.account_id))}`,
        ),
      );
    const { counterparty = "", note = "", tags = [] } = input.labels ?? {};
    if (counterparty) out.push(labelled("field.counterparty", counterparty));
    if (note) out.push(labelled("field.note", note));
    if (tags.length > 0) out.push(labelled("field.tags", tags.join(", ")));
    return out;
  }
  if (one.kind.startsWith("inbox")) {
    return (one.input as Choice[]).map((choice) => {
      const line = document.createElement("p");
      line.append(
        transactionLink(choice.transaction_id),
        document.createTextNode(" → "),
        text("span", categoryName(names, choice.category_id)),
      );
      return line;
    });
  }
  const [id = ""] = one.input as string[];
  const line = document.createElement("p");
  line.append(translated("span", "approval.reverse"), document.createTextNode(" "), transactionLink(id));
  return [line];
}

function entry(names: Names, one: AgentProposal): HTMLLIElement {
  const item = document.createElement("li");
  item.dataset["proposal"] = one.id;
  const who = translated("p", "approval.by");
  who.dataset["i18nValues"] = JSON.stringify({ agent: one.agent_name });
  who.className = "hint";
  const content = command(names, one);
  item.append(who, ...content);
  if (one.reasons.length > 0) {
    const reasons = translated("p", "approval.beyond");
    reasons.dataset["i18nValues"] = "{}";
    for (const reason of one.reasons) reasons.append(" ", translated("span", `approval.reason_${reason}`));
    item.append(reasons);
  }
  if (one.why) item.append(labelled("approval.why", one.why));
  if (one.state !== "proposed") {
    const state = translated("p", `approval.state_${one.state}`);
    state.className = "hint";
    item.append(state);
    return item;
  }
  const until = translated("p", "approval.until");
  until.dataset["i18nValues"] = JSON.stringify({ day: day(one.expires.slice(0, 10)) });
  until.className = "hint";
  item.append(until);
  if (!mayPost(currentSpace())) return item;
  const actions = text("p", "", "actions");
  for (const [decision, key, className] of [
    ["approval", "approval.approve", ""],
    ["refusal", "approval.refuse", "secondary"],
  ] as const) {
    const button = translated("button", key) as HTMLButtonElement;
    button.type = "button";
    button.className = className;
    button.addEventListener(
      "click",
      () =>
        void run(async () => {
          try {
            await api.decideProposal(spaceId(), one, decision);
          } finally {
            await go("approvals"); // shows what became of it either way
          }
          showSaved(decision === "approval" ? "approval.approved" : "approval.refused");
        }),
    );
    actions.append(button);
  }
  item.append(actions);
  belongsTo(item, content);
  return item;
}

function forget(): void {
  open.replaceChildren();
  decided.replaceChildren();
  find<HTMLElement>("#approvals-empty").hidden = true;
  find<HTMLElement>("#approvals-decided-title").hidden = true;
}

onPage("approvals", async () => {
  forget();
  const names = await loadNames();
  const all = await load(api.proposals);
  if (!names || !all) return;
  const waiting = all.filter(({ state }) => state === "proposed");
  open.append(...waiting.map((one) => entry(names, one)));
  decided.append(
    ...all
      .filter(({ state }) => state !== "proposed")
      .slice(0, 20)
      .map((one) => entry(names, one)),
  );
  find<HTMLElement>("#approvals-empty").hidden = waiting.length > 0;
  find<HTMLElement>("#approvals-decided-title").hidden = decided.childElementCount === 0;
  allowChanges();
  render();
});

onForget(forget);
