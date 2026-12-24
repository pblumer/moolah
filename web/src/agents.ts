// Agents: programs that act for the person over MCP, with a key of their own
// and access to spaces the person owns. The server checks every limit; this
// page only collects the choices and shows the key once.

import { decimals, formatDecimal, parseAmount } from "./amount.ts";
import {
  type Account,
  type Agent,
  type AgentGrant,
  type AgentLevel,
  ApiError,
  api,
  type Category,
  type Space,
} from "./api.ts";
import { change, day, field, item, locale, moment, phrase, setText, text, translated } from "./content.ts";
import { askAgain, find, onClick, onSubmit, render, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { onForget } from "./spaces.ts";

const form = find<HTMLFormElement>("#agent-form");
const list = find<HTMLElement>("#agents");
const grantsArea = find<HTMLElement>("#agent-grants");
const keyArea = find<HTMLElement>("#agent-key");
const copyButton = find<HTMLButtonElement>("#copy-agent-key");
const confirmRevoke = find<HTMLElement>("#confirm-revoke-agent");
const renewDays = find<HTMLInputElement>("#renew-days");
const levels = ["none", "read", "propose", "book"] as const;

let editing: Agent | undefined;
let owned: Space[] = [];
let defaultDays = 90;
/** Shown once after a key was made, until another page is opened. */
let newKey = "";

function describeState(agent: Agent): HTMLElement {
  const about = document.createElement("span");
  about.className = "hint";
  const expired = new Date(agent.expires) <= new Date();
  about.append(
    agent.revoked
      ? phrase("span", "agent.revoked_on", { date: day(agent.revoked) })
      : phrase("span", expired ? "agent.expired" : "agent.active", { date: day(agent.expires) }),
    " · ",
    agent.last_used
      ? phrase("span", "agent.used", { moment: moment(agent.last_used) })
      : translated("span", "agent.never_used"),
  );
  return about;
}

function describeGrants(agent: Agent, spaces: Space[]): HTMLElement {
  const about = document.createElement("span");
  about.className = "hint";
  about.append(
    ...agent.grants.flatMap((grant, i) => {
      const name = spaces.find((one) => one.id === grant.space_id)?.name ?? "?";
      const level = document.createElement("span");
      level.dataset["i18n"] = `agent.level_${grant.level}`;
      const part = document.createElement("span");
      part.append(`${name}: `, level);
      return i === 0 ? [part] : [" · ", part];
    }),
  );
  return about;
}

onPage("agents", async () => {
  list.replaceChildren();
  // An earlier key goes at once, also when nothing can be loaded.
  keyArea.hidden = true;
  setText("#agent-key-value", "");
  const [{ agents, address }, spaces] = await Promise.all([api.agents(), api.spaces()]);
  keyArea.hidden = newKey === "";
  setText("#agent-key-value", newKey);
  setText("#agent-address", address);
  copyButton.dataset["i18n"] = "agent.copy";
  newKey = "";
  list.replaceChildren(
    ...agents.map((agent) => {
      const entry = agent.revoked ? document.createElement("li") : item(`agent/${agent.id}`, agent.name);
      if (agent.revoked) entry.append(text("span", agent.name));
      entry.append(describeState(agent), describeGrants(agent, spaces));
      return entry;
    }),
  );
  find<HTMLElement>("#no-agents").hidden = agents.length > 0;
  render();
});

copyButton.addEventListener("click", () => {
  navigator.clipboard.writeText(find<HTMLElement>("#agent-key-value").textContent).then(() => {
    copyButton.dataset["i18n"] = "action.copied";
    render();
  }, console.error);
});

function checkboxes(
  name: string,
  legend: string,
  options: { id: string; name: string }[],
  chosen: string[],
): HTMLElement {
  const set = document.createElement("fieldset");
  set.append(translated("legend", legend));
  for (const option of options) {
    const label = document.createElement("label");
    label.className = "check";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.name = name;
    input.value = option.id;
    input.checked = chosen.includes(option.id);
    label.append(input, text("span", option.name));
    set.append(label);
  }
  return set;
}

function labeled(key: string, values: Record<string, string>, input: HTMLInputElement): HTMLElement {
  const label = document.createElement("label");
  label.append(phrase("span", key, values), input);
  return label;
}

/** One group of choices per space the person owns. */
function describeGrant(
  space: Space,
  accounts: Account[],
  categories: Category[],
  grant?: AgentGrant,
): HTMLElement {
  const set = document.createElement("fieldset");
  set.dataset["space"] = space.id;
  set.append(text("legend", space.name));
  const select = document.createElement("select");
  select.name = `level-${space.id}`;
  for (const level of levels) {
    const option = translated("option", `agent.level_${level}`) as HTMLOptionElement;
    option.value = level;
    select.append(option);
  }
  select.value = grant?.level ?? "none";
  const book = document.createElement("div");
  const max = document.createElement("input");
  max.name = `max-${space.id}`;
  max.inputMode = "decimal";
  max.autocomplete = "off";
  max.value = grant?.max ? formatDecimal(grant.max, locale()) : "";
  const perDay = document.createElement("input");
  perDay.name = `per-day-${space.id}`;
  perDay.type = "number";
  perDay.min = "1";
  perDay.max = "1000";
  perDay.value = String(grant?.per_day ?? 10);
  book.append(
    checkboxes(
      `accounts-${space.id}`,
      "agent.accounts",
      accounts.filter((one) => !one.closed),
      grant?.accounts ?? [],
    ),
    checkboxes(
      `categories-${space.id}`,
      "agent.categories",
      categories.filter((one) => !one.closed),
      grant?.categories ?? [],
    ),
    labeled("field.agent_max", { currency: space.currency }, max),
    labeled("field.agent_per_day", {}, perDay),
  );
  const show = () => {
    book.hidden = select.value !== "book";
  };
  select.addEventListener("change", show);
  show();
  const label = document.createElement("label");
  label.append(translated("span", "agent.access"), select);
  set.append(label, book);
  return set;
}

/** The ID is "new" or that of an agent. */
onPage("agent", async (id) => {
  form.hidden = true;
  editing = undefined;
  const [{ agents, default_days }, spaces] = await Promise.all([api.agents(), api.spaces()]);
  defaultDays = default_days;
  editing = agents.find((agent) => agent.id === id && !agent.revoked);
  if (id !== "new" && !editing) {
    await go("agents");
    throw new ApiError("agent_not_found");
  }
  owned = spaces.filter((space) => space.role === "owner");
  const details = await Promise.all(
    owned.map((space) => Promise.all([api.accounts(space.id), api.categories(space.id)])),
  );
  form.reset();
  field<HTMLInputElement>(form, "name").value = editing?.name ?? "";
  field<HTMLInputElement>(form, "days").value = String(defaultDays);
  find<HTMLElement>("#agent-days").hidden = Boolean(editing);
  field<HTMLInputElement>(form, "days").disabled = Boolean(editing);
  grantsArea.replaceChildren(
    ...owned.map((space, i) => {
      const [accounts, categories] = details[i] ?? [[], []];
      return describeGrant(
        space,
        accounts,
        categories,
        editing?.grants.find((grant) => grant.space_id === space.id),
      );
    }),
  );
  find<HTMLElement>("#agent-title").dataset["i18n"] = editing ? "agent.change" : "agent.new";
  find<HTMLElement>("#agent-actions").hidden = !editing;
  const state = find<HTMLElement>("#agent-state");
  state.replaceChildren(...(editing ? [describeState(editing)] : []));
  renewDays.value = String(defaultDays);
  confirmRevoke.hidden = true;
  render();
  form.hidden = false;
});

function readGrants(): AgentGrant[] {
  const data = new FormData(form);
  const grants: AgentGrant[] = [];
  for (const space of owned) {
    const level = String(data.get(`level-${space.id}`) ?? "none");
    if (level === "none") continue;
    if (level !== "book") {
      grants.push({ space_id: space.id, level: level as AgentLevel, accounts: [], categories: [] });
      continue;
    }
    const max = parseAmount(String(data.get(`max-${space.id}`) ?? ""), decimals(space.currency));
    if (max === undefined) throw new ApiError("agent_invalid");
    grants.push({
      space_id: space.id,
      level: "book",
      accounts: data.getAll(`accounts-${space.id}`).map(String),
      categories: data.getAll(`categories-${space.id}`).map(String),
      max,
      per_day: Number(data.get(`per-day-${space.id}`)),
    });
  }
  return grants;
}

onSubmit(form, async () => {
  const input = { name: value(form, "name"), grants: readGrants() };
  const old = editing;
  if (old) {
    await change(
      () => api.changeAgent(old, input),
      () => go("agents"),
    );
    await go("agents");
    showSaved("settings.saved");
    return;
  }
  const { token } = await api.createAgent({ ...input, days: Number(value(form, "days")) });
  newKey = token;
  await go("agents");
});

onClick("#renew-agent", async () => {
  const old = editing;
  if (!old) return;
  const { token } = await change(
    () => api.renewAgent(old, Number(renewDays.value)),
    () => go("agents"),
  );
  newKey = token;
  await go("agents");
});

onClick("#revoke-agent", async () => {
  askAgain(confirmRevoke);
});
onClick("#confirm-revoke-agent", async () => {
  const old = editing;
  if (!old) return;
  await change(
    () => api.revokeAgent(old),
    () => go("agents"),
  );
  await go("agents");
  showSaved("agent.revoked");
});

onForget(() => {
  editing = undefined;
  owned = [];
  newKey = "";
  form.reset();
  list.replaceChildren();
  grantsArea.replaceChildren();
  setText("#agent-key-value", "");
  keyArea.hidden = true;
});
