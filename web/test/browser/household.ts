// An invented household with something on every page, recorded over the API.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { Account, Category, Import, ImportReview, RecurringOverview, Space } from "../../src/api.ts";
import { passphrase, password } from "./app.ts";

type Id = { id: string };

/** Somebody who can call the API; the address is that of the door on the computer itself. */
export interface Person {
  readonly address: string;
  call<T>(method: string, path: string, body?: unknown): Promise<T>;
}

/** A person at the API. The server wants to know from where a change comes. */
export class Client implements Person {
  readonly address: string;
  #cookie = "";

  constructor(address: string) {
    this.address = address;
  }

  async call<T>(method: string, path: string, body?: unknown): Promise<T> {
    const { origin } = new URL(this.address);
    const headers = { Origin: origin, Cookie: this.#cookie, "Content-Type": "application/json" };
    const response = await fetch(`${origin}/api/v1/${path}`, {
      method,
      headers,
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    });
    const text = await response.text();
    assert.ok(response.ok, `${method} ${path} ${JSON.stringify(body)}: ${text}`);
    const [cookie] = response.headers.getSetCookie();
    if (cookie) this.#cookie = cookie.split(";")[0] ?? "";
    return (text ? JSON.parse(text) : undefined) as T;
  }
}

/** An agent calls a tool. It is a program, not a web page, so there is no Origin. */
export async function callTool(
  address: string,
  token: string,
  name: string,
  args: Record<string, unknown>,
): Promise<Record<string, unknown>> {
  const response = await fetch(new URL("mcp", address), {
    method: "POST",
    headers: {
      Authorization: `Bearer ${token}`,
      "Content-Type": "application/json",
      Accept: "application/json, text/event-stream",
      "MCP-Protocol-Version": "2025-11-25",
    },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/call", params: { name, arguments: args } }),
  });
  const reply = (await response.json()) as {
    result?: { structuredContent?: Record<string, unknown> };
    error?: unknown;
  };
  assert.ok(reply.result?.structuredContent, JSON.stringify(reply));
  return reply.result.structuredContent;
}

export interface Household {
  spaces: Record<"home" | "shared" | "empty", string>;
  /** The address of a page for each name in data-page, with an ID if it needs one. */
  pages: Record<string, string>;
}

export interface Wishes {
  /** A word that is added to every text a person enters, so that a test finds it again. */
  mark?: string;
  /** A shared space that exists already, with an account to send money to. */
  shared?: { space: string; purse: string };
}

/** What people write themselves. */
const written = ["name", "institution", "counterparty", "set_counterparty", "note", "source", "why"];

function withMark(value: unknown, mark: string, key = ""): unknown {
  if (Array.isArray(value)) return value.map((one) => withMark(one, mark, key));
  if (value !== null && typeof value === "object")
    return Object.fromEntries(Object.entries(value).map(([name, one]) => [name, withMark(one, mark, name)]));
  const adds = mark && typeof value === "string" && value && written.includes(key) && !value.includes(mark);
  return adds ? `${value} ${mark}` : value;
}

/** Today, or a day of an earlier month. */
export function dayOf(monthsBack: number, day: number): string {
  const now = new Date();
  return new Date(Date.UTC(now.getFullYear(), now.getMonth() - monthsBack, day, 12))
    .toISOString()
    .slice(0, 10);
}

const monthOf = (monthsBack: number) => dayOf(monthsBack, 1).slice(0, 7);

/** Sets up the instance in German or English for "anna". */
export async function setUp(address: string, data: string, locale: string): Promise<Client> {
  const owner = new Client(address);
  const link = new URL(readFileSync(join(data, "setup-link"), "utf8").trim());
  const setup_token = new URLSearchParams(link.hash.slice(1)).get("setup");
  const { recovery_key } = await owner.call<{ recovery_key: string }>("POST", "setup/prepare", {
    setup_token,
    passphrase,
  });
  await owner.call("POST", "setup/finish", {
    setup_token,
    login_name: "anna",
    password,
    settings: { locale, currency: "CHF", time_zone: "Europe/Zurich", fiscal_year_start_month: 1 },
    confirmation: recovery_key.slice(-6),
  });
  return owner;
}

/** Creates an agent that proposes an expense. */
export async function proposeSomething(
  owner: Person,
  space_id: string,
  account_id: string,
  category_id: string,
  mark = "",
): Promise<{ agent: Id }> {
  const grants = [{ space_id, level: "propose", accounts: [], categories: [], max: "", per_day: 0 }];
  const agent = withMark({ name: "Helper", grants }, mark);
  const created = await owner.call<{ agent: Id; token: string }>("POST", "agents", agent);
  const texts = { counterparty: "Bike shop", why: "From a receipt" };
  const proposed = await callTool(owner.address, created.token, "propose_transaction", {
    ...{ space_id, operation: randomUUID(), kind: "expense", date: dayOf(1, 24), account_id },
    ...{ parts: [{ category_id, amount: "42.50" }], ...(withMark(texts, mark) as typeof texts) },
  });
  assert.equal(proposed["result"], "proposed");
  return created;
}

export async function furnish(owner: Person, { mark = "", shared: given }: Wishes = {}): Promise<Household> {
  const spaces = await owner.call<Space[]>("GET", "spaces");
  const home = spaces.find(({ kind }) => kind === "private")?.id ?? "";
  assert.ok(home);
  const post = <T = Id>(path: string, body: object = {}) =>
    owner.call<T>("POST", `spaces/${home}/${path}`, withMark({ operation: randomUUID(), ...body }, mark));
  const details = { currency: "CHF", fiscal_year_start_month: 1, keep_originals: false, keep_months: 0 };
  const shared = given
    ? { id: given.space }
    : await owner.call<Space>("POST", "spaces", { kind: "shared", name: "Family", ...details });
  const unused = withMark({ kind: "private", name: "Empty", ...details }, mark);
  const empty = await owner.call<Space>("POST", "spaces", unused);

  // Accounts and categories
  const account = (name: string, kind: string, opening_balance: string, currency = "CHF") =>
    post<Account>("accounts", {
      ...{ name, kind, currency, opening_balance, opening_date: dayOf(14, 1) },
      ...{ institution: "Test bank", reference: "4242" },
    });
  const main = await account("Main account", "bank", "4200.00");
  const savings = await account("Savings", "bank", "12000.00");
  const card = await account("Card", "card", "-250.40");
  const euros = await account("Travel cash", "cash", "300.00", "EUR");
  const vault = await account("Vault", "cash", "2000.00");
  const old = await account("Old account", "cash", "0.00");
  await owner.call("PUT", `spaces/${home}/accounts/${old.id}/state`, {
    ...{ version: old.version, closed: true, confirmed: true },
  });
  const categories = await owner.call<Category[]>("GET", `spaces/${home}/categories`);
  const top = (type: string) =>
    categories.filter((one) => one.type === type && !one.parent_id && !one.uncategorized);
  const [wages] = top("income");
  const [rent, food, insurance, fun] = top("expense");
  assert.ok(wages && rent && food && insurance && fun);
  await post("categories", { type: "expense", name: "Market", parent_id: food.id });

  // Fourteen months
  const money = (
    kind: string,
    date: string,
    amount: string,
    category: string,
    counterparty: string,
    more: object = {},
  ) =>
    post("transactions", {
      ...{ kind, date, account_id: main.id, to_account_id: "", amount: "", refunds: "" },
      parts: [{ category_id: category, amount }],
      labels: { counterparty, note: "", tags: [] },
      ...more,
    });
  const transfer = (date: string, amount: string, to_account_id: string, more: object = {}) =>
    post("transactions", {
      ...{ kind: "transfer", date, account_id: main.id, to_account_id, amount, parts: [], refunds: "" },
      ...more,
    });
  for (let back = 13; back > 0; back--) {
    await money("income", dayOf(back, 25), "6200.00", wages.id, "Employer Ltd");
    await money("expense", dayOf(back, 1), "1650.00", rent.id, "Landlord");
    await money("expense", dayOf(back, 9), `${400 + back * 7}.35`, food.id, "Grocer", {
      account_id: card.id,
    });
    await money("expense", dayOf(back, 12), "45.00", fun.id, "Phone company");
    await transfer(dayOf(back, 26), "500.00", savings.id);
  }
  for (const back of [13, 1]) await money("expense", dayOf(back, 15), "840.00", insurance.id, "Insurer");
  const dinner = await money("expense", dayOf(1, 20), "86.50", fun.id, "Bistro", {
    labels: { counterparty: "Bistro", note: "Dinner with friends", tags: ["friends", "out"] },
  });
  await money("refund", dayOf(1, 21), "20.00", fun.id, "Bistro", { refunds: dinner.id });
  await money("expense", dayOf(1, 22), "2900.00", fun.id, "Bicycle shop"); // unusual
  await money("expense", dayOf(1, 23), "12.00", fun.id, "Kiosk", { account_id: euros.id });
  const wrong = await money("expense", dayOf(1, 23), "9.00", fun.id, "Mistake");
  const history = await owner.call<{ version: string }>("GET", `spaces/${home}/transactions/${wrong.id}`);
  await post(`transactions/${wrong.id}/deletion`, { version: history.version });
  const rate = await post("rates", {
    ...{ date: dayOf(13, 1), base: "EUR", quote: "CHF", value: "0.94", source: "Test bank" },
  });

  // Regular payments
  const now = new Date();
  const today = dayOf(0, now.getDate());
  const recurring = { state: "confirmed", currency: "CHF" };
  await post("recurring", {
    ...{ ...recurring, counterparty: "Landlord", category_id: rent.id, interval: 1 },
    ...{ due: dayOf(1, 1), amount: "1650.00", payments: [] },
  });
  await post("recurring", {
    ...{ ...recurring, counterparty: "Insurer", category_id: insurance.id, interval: 12 },
    ...{ due: dayOf(1, 15), amount: "840.00", payments: [] },
  });
  // Of what the program proposes, one is refused and one stays open.
  const { candidates } = await owner.call<RecurringOverview>(
    "GET",
    `spaces/${home}/recurring?today=${today}`,
  );
  const refused = candidates.find(({ counterparty }) => counterparty?.startsWith("Employer Ltd"));
  assert.ok(refused && candidates.length > 1);
  await post("recurring", {
    ...{ ...refused, state: "rejected" },
    payments: refused.payments.map((one) => one.transaction_id),
  });
  await post("transfers", {
    ...{ state: "confirmed", from_id: main.id, to_id: savings.id, interval: 1 },
    ...{ due: dayOf(1, 26), amount: "500.00", currency: "CHF", payments: [] },
  });

  // A budget in force and a draft
  const year = `${new Date().getFullYear()}-01`;
  const started = await post<Id & { version: number }>("budgets", { first_month: year, copy_of: "" });
  const lines = [
    { category_id: wages.id, amounts: Array(12).fill("6200.00") },
    { category_id: rent.id, amounts: Array(12).fill("1650.00") },
    { category_id: food.id, amounts: Array(12).fill("420.00") },
    { category_id: fun.id, amounts: Array(12).fill("150.00") },
  ];
  const filled = await owner.call<Id & { version: number }>("PUT", `spaces/${home}/budgets/${started.id}`, {
    ...{ version: started.version, lines },
  });
  await post(`budgets/${started.id}/adoption`, { version: filled.version });
  const draft = await post("budgets", { first_month: year, copy_of: started.id });
  const scenario = await post("scenarios", {
    name: "A new car",
    changes: [
      {
        kind: "once",
        category_id: fun.id,
        recurring_id: "",
        from: monthOf(0),
        to: "",
        amount: "9000",
        note: "",
      },
    ],
  });
  const goal = await post("goals", {
    ...{ name: "Holiday", amount: "3000", currency: "CHF", due: dayOf(-8, 1), account_id: "" },
    parts: [{ account_id: savings.id, amount: "800" }],
  });
  await post("goals", {
    ...{ name: "Reserve", amount: "20000", currency: "CHF", due: "", account_id: vault.id, parts: [] },
  });
  const kept = await post("kept-forecasts", { note: "Before the car", first_month: year, complete: [] });

  // A rule, a booked import and a draft
  const rules = await post<Id[]>("rules", {
    ...{ enabled: true, counterparty: "Baker*", text: "", min: "", max: "", currency: "CHF" },
    ...{ account_id: "", category_id: food.id, set_counterparty: "Baker", tags: ["bread"] },
  });
  await post("rules", {
    ...{ enabled: false, counterparty: "", text: "Kiosk", min: "", max: "20", currency: "CHF" },
    ...{ account_id: main.id, category_id: fun.id, set_counterparty: "", tags: [] },
  });
  const statement = async (rows: string[]) => {
    const marked = rows.map((row) =>
      mark ? row.replace(/;([^;]+);([^;]+);/, `;$1 ${mark};$2 ${mark};`) : row,
    );
    const file = Buffer.from(["Datum;Text;Empfänger;Betrag", ...marked].join("\n")).toString("base64");
    const columns = { booked: { title: "Datum" }, amount: { title: "Betrag" } };
    return post<ImportReview>("imports", {
      ...{ account_id: main.id, file, part: 0 },
      mapping: {
        ...{ separator: ";", currency: "CHF", dates: "ymd", decimal: ".", ...columns },
        ...{ counterparty: { title: "Empfänger" }, texts: [{ title: "Text" }] },
      },
    });
  };
  const small = await statement([
    `${dayOf(1, 11)};Bread;Baker 12;-7.40`,
    `${dayOf(1, 12)};Paid by phone;Somebody;-31.00`,
  ]);
  const chosen = await owner.call<ImportReview>("PUT", `spaces/${home}/imports/${small.id}/rows`, {
    review: small.review,
    rows: [1, 2].map((number) => ({
      ...{ number, action: "book", category_id: "", category_chosen: false },
      ...{ transaction_id: "", transfer_account_id: "" },
    })),
  });
  await post(`imports/${small.id}/booking`, { review: chosen.review });
  const review = await statement([
    `${dayOf(1, 20)};Dinner;Bistro;-86.50`,
    `${dayOf(1, 13)};Bread;Baker 12;-5.20`,
    `${dayOf(1, 14)};To savings;Anna;-500.00`,
    `${dayOf(1, 16)};Broken;Somebody;twelve`,
  ]);
  const imports = await owner.call<Import[]>("GET", `spaces/${home}/imports`);
  assert.equal(imports.length, 2);

  // Somebody who may join, and an agent
  if (!given) await owner.call("POST", `spaces/${shared.id}/invitations`, { role: "editor" });
  const purse = given
    ? { id: given.purse }
    : await owner.call<Account>("POST", `spaces/${shared.id}/accounts`, {
        ...{ operation: randomUUID(), name: "Joint purse", kind: "cash", currency: "CHF" },
        ...{ institution: "", reference: "", opening_balance: "150.00", opening_date: dayOf(2, 1) },
      });
  const sent = await post("transactions", {
    ...{ kind: "sent", date: dayOf(1, 27), account_id: main.id, to_account_id: "", amount: "200.00" },
    ...{ parts: [], refunds: "", other_space_id: shared.id, other_account_id: purse.id },
  });
  assert.ok(sent.id);
  const { agent } = await proposeSomething(owner, home, main.id, food.id, mark);

  return {
    spaces: { home, shared: shared.id, empty: empty.id },
    pages: {
      overview: "overview",
      account: `account/${main.id}`,
      agent: `agent/${agent.id}`,
      budget: `budget/${draft.id}`,
      "budget-line": `budget-line/${draft.id}.${food.id}`,
      category: `category/${food.id}`,
      goal: `goal/${goal.id}`,
      import: `import/${review.id}`,
      "kept-forecast": `kept-forecast/${kept.id}`,
      month: `month/${monthOf(1)}`,
      rate: `rate/${rate.id}`,
      "recurring-payment": "recurring-payment/new",
      rule: `rule/${rules[0]?.id}`,
      scenario: `scenario/${scenario.id}`,
      transaction: `transaction/${dinner.id}`,
      transfer: "transfer/new",
      entry: "entry/new",
    },
  };
}
