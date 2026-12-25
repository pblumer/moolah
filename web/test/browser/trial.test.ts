// The trial of M6: two people with a browser each, over HTTPS, share one space
// and keep one for themselves. Everything that the API offers is asked across
// the border. Then a backup is restored elsewhere and gives the same reports.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { type TestContext, test } from "node:test";
import type { Account, Category, Space } from "../../src/api.ts";
import { makeCertificate, passphrase, password, publicHost, startApp, stopApp } from "./app.ts";
import { Page, type Secure } from "./browser.ts";
import { Client, dayOf, furnish, type Household, type Person, setUp } from "./household.ts";
import { chooseSpace, complete, countRequests, show, signIn, state } from "./pages.ts";

const here = `https://${publicHost}/`;
const invented = "00000000-0000-7000-8000-000000000000";
/** An ID that does not exist, but would be in the same place of a sorted list. */
const beside = (id: string) => id.slice(0, -4) + (id.endsWith("ffff") ? "0000" : "ffff");
const uuids = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g;

type Answer = { status: number; text: string };
type Call = { method: string; path: string; body: unknown };

/** A person at their own browser. Every request leaves from the open page, with its cookie. */
class Visitor implements Person {
  readonly page: Page;
  /** Only an agent uses it: a program on the computer itself. */
  readonly address: string;
  /** What this person did, in order. */
  readonly done: Call[] = [];

  constructor(page: Page, address: string) {
    this.page = page;
    this.address = address;
  }

  ask(method: string, path: string, body?: unknown): Promise<Answer> {
    const init = {
      method,
      headers: { "Content-Type": "application/json" },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    };
    return this.page.evaluate<Answer>(`(async () => {
      const response = await fetch(${JSON.stringify(`/api/v1/${path}`)}, ${JSON.stringify(init)});
      return { status: response.status, text: await response.text() };
    })()`);
  }

  async call<T>(method: string, path: string, body?: unknown): Promise<T> {
    const { status, text } = await this.ask(method, path, body);
    assert.ok(status < 300, `${method} ${path} ${JSON.stringify(body)}: ${status} ${text}`);
    if (method !== "GET") this.done.push({ method, path, body });
    return (text ? JSON.parse(text) : undefined) as T;
  }
}

/** Everything the API can tell about a space, from its description, so that no new report is missed. */
const reports = Object.entries(
  (
    JSON.parse(readFileSync(new URL("../../../docs/api/openapi.json", import.meta.url), "utf8")) as {
      paths: Record<string, Record<string, unknown>>;
    }
  ).paths,
)
  .filter(([path, methods]) => path.startsWith("/api/v1/spaces/{space}") && "get" in methods)
  .map(([path]) => path.replace("/api/v1/spaces/{space}", "").replace(/^\//, ""));

/** Records of a space, for the names in the paths of the API. */
type Records = Record<string, string>;

const today = dayOf(0, new Date().getDate());
const year = `${today.slice(0, 4)}-01`;

/** What only calculates or writes a file has a body, so it is a POST. */
const calculations = (records: Records): Record<string, unknown> => ({
  forecast: { today, first_month: year },
  balances: { today, first_month: year },
  "budget-proposal": { today, first_month: year },
  "scenarios/{scenario}/comparison": { today, first_month: year },
  "kept-forecasts/{kept}/comparison": { today, complete: [] },
  "transactions/export": { from: "", to: "" },
  "budgets/{budget}/export": {},
  "imports/columns": { file: records["file"], separator: "" },
});

/** Every question about a space, without those about records that it does not have. */
function questions(records: Records): Call[] {
  const put = (path: string) => path.replace(/\{(\w+)\}/g, (name) => records[name.slice(1, -1)] ?? name);
  const all: Call[] = [];
  for (const path of reports) {
    // Some have the transaction of a movement or the import with a kept file.
    const at = path.endsWith("/candidates") ? path.replace("{transaction}", "{movement}") : path;
    const wanted =
      path === "search"
        ? ["", "?text=o", "?account={account}", "?category={category}", "?min=1&max=5000"]
        : path === "trend"
          ? ["", `?category={category}&today=${today}`]
          : ["recurring", "transfers", "reserves", "unusual", "goals"].includes(path)
            ? [`?today=${today}`]
            : [""];
    for (const query of wanted) all.push({ method: "GET", path: put(at + query), body: undefined });
  }
  for (const [path, body] of Object.entries(calculations(records)))
    if (!path.startsWith("imports") || records["file"]) all.push({ method: "POST", path: put(path), body });
  return all.filter(({ path }) => !path.includes("{"));
}

const nameOf = ({ method, path }: Call) => `${method} ${path}`;

/** The answers to all questions about a space, asked at once like by a page that loads. */
async function read(visitor: Visitor, space: string, records: Records): Promise<Map<string, Answer>> {
  const all = questions(records);
  const answers = await Promise.all(
    all.map(({ method, path, body }) => {
      const separator = path && !path.startsWith("?") ? "/" : "";
      return visitor.ask(method, `spaces/${space}${separator}${path}`, body);
    }),
  );
  return new Map(all.map((one, i) => [nameOf(one), answers[i] as Answer]));
}

const textsOf = (answers: Map<string, Answer>) => [...answers.values()].map(({ text }) => text).join("\n");
const idsIn = (text: string) => new Set(text.match(uuids));

/**
 * Without what changes by asking: the activity tells about exports, and the
 * list of sessions when each was last used.
 */
const steady = (answers: Map<string, Answer>) =>
  new Map([...answers].filter(([name]) => name !== "GET activity" && name !== "sessions"));

/** Finds the records of a household that the questions name. */
async function recordsOf(visitor: Visitor, house: Household): Promise<Records> {
  const { home, shared } = house.spaces;
  const id = (name: string) => house.pages[name]?.split("/")[1] ?? "";
  const accounts = await visitor.call<Account[]>("GET", `spaces/${home}/accounts`);
  const sent = visitor.done.find(({ body }) => (body as { kind?: string })?.kind === "sent")?.body;
  const { transactions } = await visitor.call<{ transactions: { id: string; kind: string }[] }>(
    "GET",
    `spaces/${home}/accounts/${id("account")}/transactions`,
  );
  const movement = transactions.find(({ kind }) => kind === "sent");
  const booked = visitor.done.find(({ path }) => /imports\/[^/]+\/booking$/.test(path))?.path.split("/")[3];
  const statement = visitor.done.find(({ path }) => path.endsWith("/imports"))?.body;
  assert.ok(accounts.length > 5 && sent && movement && booked);
  return {
    ...{ account: id("account"), category: id("category"), transaction: id("transaction") },
    ...{ movement: movement.id, import: booked, budget: id("budget"), scenario: id("scenario") },
    ...{ kept: id("kept-forecast"), month: dayOf(1, 1).slice(0, 7), until: dayOf(0, 1).slice(0, 7) },
    ...{ home, shared, file: (statement as { file: string }).file },
  };
}

/** Lets the files of statements stay, so that there is something to download. */
async function keepFiles(visitor: Visitor): Promise<string> {
  const home = (await visitor.call<Space[]>("GET", "spaces")).find(({ kind }) => kind === "private");
  assert.ok(home);
  const { version, name, currency, fiscal_year_start_month } = home as Space & { version: number };
  const details = { name, currency, fiscal_year_start_month, keep_originals: true, keep_months: 0 };
  await visitor.call("PUT", `spaces/${home.id}`, { version, ...details });
  return home.id;
}

/** All places in a body that have an ID, as a way to put another one there. */
function places(value: unknown, at: (string | number)[] = []): (string | number)[][] {
  if (typeof value === "string") return value.match(uuids)?.[0] === value ? [at] : [];
  if (value === null || typeof value !== "object") return [];
  return Object.entries(value).flatMap(([key, one]) => places(one, [...at, key]));
}
const look = (value: unknown, at: (string | number)[]): unknown =>
  at.reduce<unknown>((one, key) => (one as Record<string, unknown> | undefined)?.[key], value);
function exchange(value: unknown, at: (string | number)[], to: string): unknown {
  const copy = structuredClone(value);
  (look(copy, at.slice(0, -1)) as Record<string, unknown>)[at.at(-1) ?? ""] = to;
  return copy;
}
const renew = (body: unknown) =>
  body !== null && typeof body === "object" && "operation" in body
    ? { ...body, operation: randomUUID() }
    : body;

/**
 * Repeats everything that somebody did in the own space, each time with one
 * record of the other person in place of the own one. The answer has to be the
 * same as for a record that does not exist.
 */
async function reach(visitor: Visitor, other: Visitor): Promise<Map<string, number>> {
  const shape = ({ method, path }: Call) => `${method} ${path.replace(uuids, "*")}`;
  const seen = new Map<string, number>();
  const answers = new Map<string, number>();
  for (const mine of [...visitor.done]) {
    const number = seen.get(shape(mine)) ?? 0;
    seen.set(shape(mine), number + 1);
    const theirs = other.done.filter((one) => shape(one) === shape(mine))[number];
    if (!theirs) continue;
    const kind = (mine.body as { kind?: string } | undefined)?.kind ?? "";
    /** The same every month is tried twice only. */
    const again = (place: string) => {
      const what = `${shape(mine)} ${kind} ${place}`;
      const times = seen.get(what) ?? 0;
      seen.set(what, times + 1);
      return times > 1;
    };
    const attempts: ((id: (own: string, foreign: string) => string) => Call)[] = [];
    const [ownIds, foreignIds] = [mine.path.match(uuids) ?? [], theirs.path.match(uuids) ?? []];
    ownIds.forEach((own, i) => {
      const foreign = foreignIds[i] ?? "";
      if (own !== foreign && !again(`path ${i}`))
        attempts.push((id) => ({
          ...mine,
          path: mine.path.replace(own, id(own, foreign)),
          body: renew(mine.body),
        }));
    });
    for (const at of places(mine.body)) {
      if (at.includes("operation")) continue;
      const [own, foreign] = [look(mine.body, at), look(theirs.body, at)] as [string, string | undefined];
      if (foreign && foreign !== own && !again(at.join(".")))
        attempts.push((id) => ({ ...mine, body: renew(exchange(mine.body, at, id(own, foreign))) }));
    }
    for (const attempt of attempts) {
      const wanted = attempt((_, foreign) => foreign);
      const got = await visitor.ask(wanted.method, wanted.path, wanted.body);
      const unknown = attempt((_, foreign) => beside(foreign));
      const expected = await visitor.ask(unknown.method, unknown.path, unknown.body);
      const what = `${wanted.method} ${wanted.path} ${JSON.stringify(wanted.body)}`;
      assert.ok(got.status >= 400 && got.status < 500, `${what}: ${got.status} ${got.text}`);
      assert.deepEqual(got, expected, what);
      const { error } = JSON.parse(got.text) as { error: { code: string } };
      answers.set(error.code, (answers.get(error.code) ?? 0) + 1);
    }
  }
  return answers;
}

/**
 * Does everything that somebody did in the own space once more, and sends money
 * to the other own space instead of the shared one. Returns what was possible.
 */
async function repeat(visitor: Visitor, shared: string, empty: string): Promise<string[]> {
  const wallet = await visitor.call<{ id: string }>("POST", `spaces/${empty}/accounts`, {
    ...{ operation: randomUUID(), name: "Wallet", kind: "cash", currency: "CHF", institution: "" },
    ...{ reference: "", opening_balance: "0", opening_date: dayOf(2, 1) },
  });
  // A year has one draft, and a day one rate.
  const instead: Record<string, object> = {
    budgets: { first_month: `${Number(today.slice(0, 4)) + 1}-01`, copy_of: "" },
    rates: { date: dayOf(12, 1) },
  };
  const possible = new Set<string>();
  for (const { method, path, body } of [...visitor.done]) {
    const { kind, other_space_id } = (body ?? {}) as { kind?: string; other_space_id?: string };
    const what = path.endsWith("/transactions") ? (kind ?? "") : (path.split("/").at(-1) ?? "");
    if (method !== "POST" || path.includes(shared) || possible.has(what)) continue;
    const other = other_space_id && { other_space_id: empty, other_account_id: wallet.id };
    const { status } = await visitor.ask(method, path, {
      ...(renew(body) as object),
      ...other,
      ...instead[what],
    });
    if (status < 300) possible.add(what);
  }
  return [...possible];
}

/** Opens pages and returns those that contain each text anywhere, also where nobody sees it. */
async function pagesWith(
  page: Page,
  addresses: Record<string, string>,
  texts: readonly string[],
): Promise<string[][]> {
  const found: string[][] = texts.map(() => []);
  for (const [name, address] of Object.entries(addresses)) {
    await page.evaluate(`location.hash = "#/${address}"`);
    await page.evaluate(complete);
    await page.idle();
    const contained = await page.evaluate<boolean[]>(`(() => {
      const fields = [...document.querySelectorAll("input, textarea")].map((e) => e.value).join(" ");
      const all = document.documentElement.outerHTML + fields;
      return ${JSON.stringify(texts)}.map((text) => all.includes(text));
    })()`);
    contained.forEach((yes, i) => {
      if (yes) found[i]?.push(name);
    });
  }
  return found;
}

/** How many transactions a search finds; the field is empty afterwards. */
async function search(page: Page, text: string): Promise<number> {
  await show(page, "search", "search");
  let found = 0;
  for (const wanted of [text, ""]) {
    await page.evaluate(`(() => {
      const form = document.querySelector("#search-form");
      form.elements.text.value = "${wanted}";
      form.requestSubmit();
    })()`);
    await page.evaluate(complete);
    await page.idle();
    if (wanted) found = await page.evaluate<number>(`document.querySelectorAll("#found li").length`);
  }
  return found;
}

function run(...args: string[]): string {
  const { status, stdout, stderr } = spawnSync(process.env["APP_BINARY"] ?? "", args, {
    encoding: "utf8",
    env: {},
  });
  assert.equal(status, 0, `${args[0]}: ${stdout}${stderr}`);
  return stdout;
}

/** A browser at the door for other devices. */
async function device(t: TestContext, secure: Secure, width: number, height: number): Promise<Page> {
  const page = await Page.launch("en-GB", secure);
  t.after(() => page.close());
  await page.resize(width, height);
  return page;
}

/** The word in everything that each of them writes in the own space. */
const marks = { anna: "Quittenbrot", bea: "Birnenmost" };
/** Where they spend money that both see. */
const shops = ["Holzofen Anna", "Holzofen Bea"] as const;

test("two people share one space and keep one each", { timeout: 120_000 }, async (t) => {
  const root = mkdtempSync(join(tmpdir(), "app-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const key = makeCertificate(root);
  const { app, address, remotePort } = await startApp(t, root);
  // Setting up happens on the computer itself, everything else over HTTPS.
  await setUp(address, join(root, "data"), "en");
  const secure = { host: publicHost, port: remotePort, key };
  const computer = await device(t, secure, 1280, 900);
  await signIn(computer, here);
  const anna = new Visitor(computer, address);
  await keepFiles(anna);
  const annas = await furnish(anna, { mark: marks.anna });
  const { shared } = annas.spaces;
  const [purse] = await anna.call<Account[]>("GET", `spaces/${shared}/accounts`);
  assert.ok(purse);

  const common: Records = { month: dayOf(1, 1).slice(0, 7), until: dayOf(0, 1).slice(0, 7) };

  // Anna invites, Bea joins on a phone.
  await computer.evaluate(`localStorage.setItem("space", "${shared}")`);
  await computer.open(here);
  await computer.waitFor(state("signed_in"));
  await computer.evaluate(countRequests);
  await show(computer, "members", "members");
  await computer.evaluate(`(() => {
    const form = document.querySelector("#invite-form");
    form.elements.role.value = "editor";
    form.requestSubmit();
  })()`);
  const value = "document.querySelector('#invite-link-value').textContent";
  await computer.waitFor(`${value}.includes("#invite=")`);
  const link = await computer.evaluate<string>(value);
  assert.ok(link.startsWith(`${here}#invite=`), link);
  const phone = await device(t, secure, 390, 780);
  await phone.open(link);
  await phone.waitFor(state("invited"));
  for (const [name, text] of Object.entries({ login_name: "bea", password, repeat: password })) {
    await phone.evaluate(`document.querySelector("#invited-form [name=${name}]").focus()`);
    await phone.type(text);
  }
  await phone.press("Enter");
  await phone.waitFor(state("signed_in"));
  await phone.idle();
  await phone.evaluate(countRequests);
  const bea = new Visitor(phone, address);
  const spaces = await bea.call<Space[]>("GET", "spaces");
  assert.deepEqual(spaces.map(({ kind, role }) => `${kind} ${role}`).sort(), [
    "private owner",
    "shared editor",
  ]);
  await keepFiles(bea);
  const beas = await furnish(bea, { mark: marks.bea, shared: { space: shared, purse: purse.id } });

  await t.test("both work in the shared space at the same time", async () => {
    const categories = await anna.call<Category[]>("GET", `spaces/${shared}/categories`);
    const food = categories.find(({ type, uncategorized }) => type === "expense" && !uncategorized);
    assert.ok(food);
    const expense = (counterparty: string, amount: string) => ({
      ...{ operation: randomUUID(), kind: "expense", date: dayOf(1, 28), account_id: purse.id },
      ...{ to_account_id: "", amount: "", refunds: "", parts: [{ category_id: food.id, amount }] },
      labels: { counterparty, note: "", tags: [] },
    });
    const both = [
      [anna, shops[0], "3.10"],
      [bea, shops[1], "4.20"],
    ] as const;
    await Promise.all(
      both.flatMap(([who, shop, amount]) =>
        Array.from({ length: 10 }, () =>
          who.call("POST", `spaces/${shared}/transactions`, expense(shop, amount)),
        ),
      ),
    );
    const budget = await bea.call<{ id: string; version: number }>("POST", `spaces/${shared}/budgets`, {
      ...{ operation: randomUUID(), first_month: year, copy_of: "" },
    });
    const lines = [{ category_id: food.id, amounts: Array(12).fill("80.00") }];
    const filled = await anna.call<{ version: number }>("PUT", `spaces/${shared}/budgets/${budget.id}`, {
      ...{ version: budget.version, lines },
    });
    await bea.call("POST", `spaces/${shared}/budgets/${budget.id}/adoption`, {
      ...{ operation: randomUUID(), version: filled.version },
    });
    Object.assign(common, { account: purse.id, category: food.id, budget: budget.id });
    // 150 at the start, 200 from each of them, and what they spent
    for (const [who] of both) {
      const [now] = await who.call<(Account & { balance: string })[]>("GET", `spaces/${shared}/accounts`);
      assert.equal(now?.balance, "477.00");
    }
  });

  const [annasRecords, beasRecords] = [await recordsOf(anna, annas), await recordsOf(bea, beas)];
  const people = [
    { who: anna, mark: marks.anna, house: annas, records: annasRecords },
    { who: bea, mark: marks.bea, house: beas, records: beasRecords },
  ] as const;
  const { members } = await anna.call<{ members: { id: string; login_name: string }[] }>(
    "GET",
    `spaces/${shared}/members`,
  );
  const ids = new Map(members.map(({ id, login_name }) => [login_name === "anna" ? anna : bea, id]));
  const [first, second] = people;
  const pairs = [
    [first, second],
    [second, first],
  ] as const;

  /** The answers about the own things, whichever space they belong to. */
  const personal = async (who: Visitor) => {
    const answers = new Map<string, Answer>();
    for (const path of [
      "settings",
      "sessions",
      "activity",
      "agents",
      "spaces",
      `together/${common["month"]}`,
    ])
      answers.set(path, await who.ask("GET", path));
    return answers;
  };

  await t.test("both get the same reports about the shared space", async () => {
    const [one, two] = [await read(anna, shared, common), await read(bea, shared, common)];
    // Only the role and who asks may differ.
    const neutral = (answer?: Answer) => ({
      ...answer,
      text: answer?.text.replace(/"role":"\w+"|"you":\w+/g, ""),
    });
    for (const [name, answer] of one) {
      assert.equal(answer.status, 200, `${name}: ${answer.text}`);
      const forOwners = name === "GET activity" || name === "GET invitations";
      if (forOwners) assert.equal(two.get(name)?.status, 403, name);
      else assert.deepEqual(neutral(two.get(name)), neutral(answer), name);
    }
    assert.ok(one.size > 25, `${one.size} reports`);
  });

  await t.test("nothing that one of them gets to see belongs to the other", async () => {
    const inShared = textsOf(await read(anna, shared, common));
    for (const [one, other] of pairs) {
      const own = [
        await read(one.who, one.house.spaces.home, one.records),
        await read(one.who, one.house.spaces.empty, { month: common["month"] ?? "" }),
        await personal(one.who),
      ];
      for (const [name, { status, text }] of own.flatMap((some) => [...some]))
        assert.ok(status === 200 || /export_empty|budget_not_found/.test(text), `${name}: ${status} ${text}`);
      const mine = own.map(textsOf).join();
      const secret = [...idsIn(mine)].filter((id) => !inShared.includes(id));
      assert.ok(secret.length > 150 && mine.includes(one.mark), `${secret.length} records`);
      const known = [...idsIn(mine)].filter((id) => inShared.includes(id));
      assert.deepEqual(known.sort(), [ids.get(one.who), shared].sort(), "only the person and the space");

      const theirs = [
        await read(other.who, other.house.spaces.home, other.records),
        await read(other.who, shared, common),
        await personal(other.who),
      ].map(textsOf);
      for (const text of theirs) {
        assert.equal(text.includes(one.mark), false, "a text of the other person");
        assert.deepEqual(
          secret.filter((id) => text.includes(id)),
          [],
          "records of the other person",
        );
      }
    }
  });

  await t.test(
    "a question about the other person gets the answer for something that does not exist",
    async () => {
      for (const [one, other] of pairs) {
        const { home, empty } = other.house.spaces;
        // The own file, because the answer about columns contains what was sent.
        const theirs = { ...other.records, file: one.records["file"] ?? "" };
        const nowhere = await read(one.who, invented, theirs);
        for (const [name, { status, text }] of nowhere)
          assert.ok(status === 404 && text.includes("space_not_found"), `${name}: ${status} ${text}`);
        for (const space of [home, empty]) assert.deepEqual(await read(one.who, space, theirs), nowhere);

        // Their records in a space that one may read
        const nothing = Object.fromEntries(
          Object.entries(theirs).map(([name, id]) => [name, id.match(uuids) ? beside(id) : id]),
        );
        for (const space of [one.house.spaces.home, shared]) {
          const got = await read(one.who, space, theirs);
          assert.equal(textsOf(got).includes(other.mark), false);
          const expected = [...(await read(one.who, space, nothing)).values()];
          const names = [...got.keys()];
          [...got.values()].forEach((answer, i) => {
            if (names[i] !== "GET activity") assert.deepEqual(answer, expected[i], names[i]);
          });
        }
      }
    },
  );

  await t.test("nothing can be done with records of the other person", async () => {
    const before = await Promise.all(
      people.map(({ who, house, records }) => read(who, house.spaces.home, records)),
    );
    for (const [one, other] of pairs) {
      const tried = await reach(one.who, other.who);
      const counts = JSON.stringify([...tried]);
      const sum = [...tried.values()].reduce((a, b) => a + b, 0);
      assert.ok(sum > 60, counts);
      t.diagnostic(`${sum} attempts with records of the other person: ${counts}`);
      const { sessions } = await other.who.call<{ sessions: { id: string }[] }>("GET", "sessions");
      const agents = await other.who.call<{ id: string }[]>("GET", "agents");
      const session = sessions[0]?.id ?? "";
      const agent = agents[0]?.id ?? "";
      const grants = { name: "Mine now", grants: [] };
      const chosen = { currency: "CHF", spaces: [other.house.spaces.home] };
      for (const [method, path, body] of [
        ["POST", `sessions/${session}/ending`, undefined],
        ["PUT", `agents/${agent}`, grants],
        ["POST", `agents/${agent}/renewal`, undefined],
        ["POST", `agents/${agent}/revocation`, undefined],
        ["PUT", "together", chosen],
      ] as const) {
        const got = await one.who.ask(method, path, body);
        const unknown = JSON.parse(JSON.stringify(body ?? null).replace(uuids, invented)) ?? undefined;
        const expected = await one.who.ask(method, path.replace(uuids, invented), unknown);
        assert.equal(got.status, 404, `${path}: ${got.text}`);
        assert.deepEqual(got, expected, path);
      }
    }
    const after = await Promise.all(
      people.map(({ who, house, records }) => read(who, house.spaces.home, records)),
    );
    assert.deepEqual(after.map(steady), before.map(steady));
    // Bea looks after nobody, and nobody chooses a folder from another device.
    for (const path of ["people", "backups"]) assert.equal((await bea.ask("GET", path)).status, 403, path);
    for (const { who } of people)
      assert.equal((await who.ask("PUT", "backups", { folder: root, days: 1, keep: 1 })).status, 403);
  });

  await t.test("what one of them does alone changes nothing for the other", async () => {
    for (const [one, other] of pairs) {
      const { home, empty } = one.house.spaces;
      const watch = async () => [
        steady(await read(other.who, other.house.spaces.home, other.records)),
        steady(await read(other.who, shared, common)),
        steady(await personal(other.who)),
      ];
      const [before, mine] = [await watch(), await read(one.who, home, one.records)];
      const moves = ["income", "expense", "refund", "transfer", "sent"];
      const kinds = await repeat(one.who, shared, empty);
      assert.deepEqual(await watch(), before);
      for (const kind of [...moves, "goals", "scenarios", "budgets", "rates", "rules", "imports"])
        assert.ok(kinds.includes(kind), `${kind} is not in ${kinds}`);
      const now = await read(one.who, home, one.records);
      const changed = [...now].filter(([name, { text }]) => mine.get(name)?.text !== text);
      assert.ok(changed.length > 20, `the own reports know it: ${changed.map(([name]) => name)}`);
    }
  });

  await t.test("the pages show nothing of the other person", async () => {
    const visit = async ([one, other]: (typeof pairs)[number]) => {
      const { page } = one.who;
      // Somebody who knows the ID can choose the space in the memory of the browser.
      await page.evaluate(`localStorage.setItem("space", "${other.house.spaces.home}")`);
      await page.open(here);
      await page.waitFor(state("signed_in"));
      await page.evaluate(countRequests);
      const chosen = await page.evaluate<string>(`document.querySelector("#space").value`);
      assert.ok([one.house.spaces.home, shared].includes(chosen), chosen);

      const names = await page.evaluate<string[]>(
        `[...document.querySelectorAll("[data-page]")].map((e) => e.dataset.page).filter((e) => e !== "columns")`,
      );
      const every = Object.fromEntries(names.map((name) => [name, one.house.pages[name] ?? name]));
      const theirs = Object.fromEntries(
        Object.entries(other.house.pages).filter(([, path]) => path.match(uuids)),
      );
      assert.ok(names.length > 45 && Object.keys(theirs).length > 10);
      for (const space of [shared, one.house.spaces.home]) {
        await chooseSpace(page, space);
        assert.deepEqual(await pagesWith(page, theirs, [other.mark]), [[]]);
        assert.equal(await search(page, other.mark), 0);
      }
      const [own = [], foreign] = await pagesWith(page, every, [one.mark, other.mark]);
      assert.ok(own.length > 20, `the own texts are on ${own}`);
      assert.deepEqual(foreign, []);
      assert.ok((await search(page, one.mark)) > 20);
    };
    await Promise.all(pairs.map(visit));
  });

  await t.test("somebody who may only look gets no file and changes nothing", async () => {
    const at = `spaces/${shared}/members/${ids.get(bea)}`;
    await anna.call("PUT", at, { role: "viewer" });
    const got = [...(await read(bea, shared, common))];
    const refused = got.filter(([, { status }]) => status !== 200);
    assert.deepEqual(refused.map(([name]) => name.replace(uuids, "*")).sort(), [
      "GET activity",
      "GET invitations",
      "GET proposals",
      "POST budget-proposal",
      "POST budgets/*/export",
      "POST transactions/export",
    ]);
    for (const [name, { status, text }] of refused) {
      assert.equal(status, 403, name);
      assert.match(text, /role_insufficient/);
    }
    const booking = bea.done.findLast(({ path }) => path === `spaces/${shared}/transactions`);
    assert.ok(booking);
    assert.equal((await bea.ask("POST", booking.path, renew(booking.body))).status, 403);
    await anna.call("PUT", at, { role: "editor" });
  });

  await t.test("a backup restored elsewhere gives the same reports", async () => {
    const asked = () =>
      Promise.all(
        people.map(async ({ who, house, records }) => [
          steady(await read(who, house.spaces.home, records)),
          steady(await read(who, shared, common)),
          await who.ask("GET", `together/${common["month"]}`),
        ]),
      );
    const before = await asked();
    await stopApp(app);
    const [data, restored, file, secret] = ["data", "restored", "all.backup", "passphrase"].map((name) =>
      join(root, name),
    ) as [string, string, string, string];
    writeFileSync(secret, passphrase, { mode: 0o600 });
    const open = ["--passphrase-file", secret];
    run("backup", "--data-dir", data, "--output", file, ...open);
    run("restore", "--input", file, "--data-dir", restored, ...open);
    assert.match(run("compare", "--data-dir", data, "--other", restored, ...open), /contain the same/);
    assert.match(run("check", "--data-dir", restored, ...open), /No problems found/);

    const again = await startApp(t, root, "0", { data: restored, remotePort });
    await new Client(again.address).call("POST", "unlock", { passphrase });
    for (const [name, { who }] of [
      ["anna", first],
      ["bea", second],
    ] as const) {
      const { status } = await who.ask("GET", "spaces");
      assert.equal(status, 401, "a session of the backup may have been ended since");
      await signIn(who.page, here, name);
    }
    assert.deepEqual(await asked(), before);
    await stopApp(again.app);
  });

  await t.test("the browsers keep nothing", async () => {
    for (const { who } of people) {
      assert.deepEqual(who.page.problems, []);
      const found = await who.page.leave([
        marks.anna,
        marks.bea,
        "Joint purse",
        ...shops,
        "cannot be reached",
      ]);
      const [control = [], ...others] = [...found.values()].reverse();
      assert.ok(control.length > 0);
      assert.deepEqual(others.flat(), []);
    }
  });
});
