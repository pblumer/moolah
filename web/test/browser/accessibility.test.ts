// Every page in every appearance and at three widths, the main tasks with the
// keyboard alone, and amounts and dates in both languages. What is measured is
// WCAG 2.2 AA, as far as a program can; see docs/accessibility.md for the rest.
import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, type TestContext, test } from "node:test";
import type { Account, Category, Space } from "../../src/api.ts";
import { makeCertificate, password, startApp } from "./app.ts";
import { Page } from "./browser.ts";
import { axe, looks, problemsOf, useAxe } from "./checks.ts";
import { type Client, dayOf, furnish, type Household, proposeSomething, setUp } from "./household.ts";

/** A new instance with its own data. */
async function start(
  t: TestContext,
  locale: string,
): Promise<{ address: string; owner: Client; root: string }> {
  const root = mkdtempSync(join(tmpdir(), "app-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  makeCertificate(root);
  const { address } = await startApp(t, root);
  return { address, root, owner: await setUp(address, join(root, "data"), locale) };
}

const state = (name: string) => `document.body.dataset.state === "${name}"`;
const shown = (name: string) => `document.querySelector('[data-page="${name}"]:not([hidden])')`;

/** Counts the running requests, so that a page is complete when none is left. */
const countRequests = `(() => {
  window.pending = 0;
  const send = window.fetch;
  window.fetch = async (...request) => {
    window.pending++;
    try { return await send(...request); } finally { setTimeout(() => window.pending--); }
  };
})()`;
const complete = `new Promise((done) => {
  let quiet = 0;
  const look = () => {
    quiet = window.pending ? 0 : quiet + 1;
    if (quiet > 2) done(); else setTimeout(look, 5);
  };
  look();
})`;

async function signIn(page: Page, address: string): Promise<void> {
  await page.open(address);
  await page.type("anna");
  await page.press("Tab");
  await page.type(password);
  await page.press("Enter");
  await page.waitFor(state("signed_in"));
  await page.idle();
}

async function show(page: Page, name: string, path: string): Promise<void> {
  await page.evaluate(`location.hash = "#/${path}"`);
  await page.waitFor(shown(name));
  await page.evaluate(complete);
}

const chooseSpace = (page: Page, id: string) =>
  page.evaluate(`(() => {
    const select = document.querySelector("#space");
    select.value = "${id}";
    select.dispatchEvent(new Event("change"));
  })()`);

const widths = [320, 820, 1280] as const;

/** One light and one dark appearance, each of another theme. */
const looksAt = (width: number) => {
  const first = (widths as readonly number[]).indexOf(width);
  return looks.filter((_, i) => i === 2 * first || i === (2 * first + 3) % looks.length);
};

/** What has the focus must be in view, in front, and marked. */
const problemOfFocus = `(() => {
  const e = document.activeElement;
  const { left, right, top, bottom } = e.getBoundingClientRect();
  const label = e.closest("label") ?? e;
  const inView = (x, y) => x >= 0 && y >= 0 && x < innerWidth && y < innerHeight;
  const free = [0.1, 0.3, 0.5, 0.7, 0.9].some((part) => {
    const x = left + (right - left) * part;
    const y = top + (bottom - top) * part;
    const front = inView(x, y) && document.elementFromPoint(x, y);
    return front && (label.contains(front) || front.contains(e));
  });
  const marked = [e, label].some((one) => {
    const { outlineStyle, outlineWidth } = getComputedStyle(one);
    return outlineStyle !== "none" && parseFloat(outlineWidth) >= 2;
  });
  const what = e.tagName + " " + (e.name || e.id || e.getAttribute("href") || e.textContent.slice(0, 40));
  return free ? (marked ? "" : "not marked: " + what) : "out of sight: " + what;
})()`;

/** Presses Tab through a page and compares with what can be used there. */
async function walk(page: Page, name: string): Promise<string[]> {
  const inside = `document.activeElement.closest('[data-page="${name}"]') !== null`;
  // Long lists repeat the same row.
  const expected = await page.evaluate<number>(`(() => {
    const section = ${shown(name)};
    const rows = section.querySelectorAll(".list > li:nth-child(n+4), tbody tr:nth-child(n+5)");
    for (const row of rows) row.inert = true;
    section.querySelector("h1").focus();
    const all = [...section.querySelectorAll("a[href], button, input, select, textarea, summary, [tabindex='0']")];
    const groups = new Set();
    return all.filter((e) => {
      if (!e.checkVisibility() || e.disabled || e.closest("[inert]")) return false;
      if (e.type !== "radio") return true;
      return !groups.has(e.name) && groups.add(e.name);
    }).length;
  })()`);
  const problems: string[] = [];
  const reached = new Set<number>();
  await page.evaluate("window.reached = []");
  for (let i = 0; i < 4 * expected + 4; i++) {
    await page.press("Tab");
    const [stays, index, problem] = await page.evaluate<[boolean, number, string]>(`(() => {
      const e = document.activeElement;
      if (!window.reached.includes(e)) window.reached.push(e);
      return [${inside}, window.reached.indexOf(e), ${problemOfFocus}];
    })()`);
    if (!stays) break;
    reached.add(index);
    if (problem) problems.push(problem);
  }
  await page.evaluate(
    `(() => { for (const row of document.querySelectorAll("[inert]")) row.inert = false; })()`,
  );
  // Links before the title are not after it.
  const before = await page.evaluate<number>(
    `${shown(name)}.querySelectorAll(".back, #previous-month, #previous-comparison").length`,
  );
  if (reached.size !== expected - before) problems.push(`reaches ${reached.size} of ${expected - before}`);
  return problems;
}

/** Texts of the household that must not become a title in the browser's history. */
const names = /Main account|Savings|Market|Bistro|Holiday|A new car|Family|Privat/;

async function visit(page: Page, name: string, width: number, empty: boolean): Promise<string[]> {
  const problems: string[] = [];
  const title = await page.evaluate<string>("document.title");
  if (!/^.+ – Moolah$/.test(title) || names.test(title)) problems.push(`title: ${title}`);
  if (!(await page.evaluate(`document.activeElement === ${shown(name)}.querySelector("h1")`)))
    problems.push("the title has no focus");
  // Where nothing is recorded, something leads on. Nothing unusual is just good,
  // and the activity always has who created the space.
  const leads = `[...${shown(name)}.querySelectorAll(".content :is(a, button), .hero .button")].some((e) => e.checkVisibility())`;
  if (empty && name !== "unusual" && name !== "activity" && !(await page.evaluate(leads)))
    problems.push("does not say what to do next");
  await page.evaluate(
    `(() => { for (const one of ${shown(name)}.querySelectorAll("details")) one.open = true; })()`,
  );
  await page.evaluate(complete);
  problems.push(...(await problemsOf(page)));
  // Each width has two of the six appearances, so every page is seen in all.
  // A page without anything has the same colors as a full one.
  if (!empty) problems.push(...(await axe(page, looksAt(width))));
  else if (width === 320) problems.push(...(await axe(page)));
  if (!empty && width !== 820) problems.push(...(await walk(page, name)));
  if (width === 320) {
    // People can need wider lines and letters (WCAG 1.4.12).
    const wide = await page.evaluate<number>(`(() => {
      const sheet = new CSSStyleSheet();
      sheet.replaceSync("* { line-height: 1.5 !important; letter-spacing: 0.12em !important; word-spacing: 0.16em !important }");
      document.adoptedStyleSheets = [sheet];
      const width = document.documentElement.scrollWidth;
      document.adoptedStyleSheets = [];
      return width;
    })()`);
    if (wide > width) problems.push(`${wide} pixels wide with more space between letters`);
  }
  return problems.map((problem) => `${name}${empty ? ", empty" : ""}, ${width}: ${problem}`);
}

/** Everything that is shown before somebody signs in. */
async function visitViews(page: Page, address: string, width: number): Promise<string[]> {
  const problems: string[] = [];
  await page.open(address);
  await useAxe(page);
  const views = await page.evaluate<string[]>(
    `[...document.querySelectorAll("[data-view]")].map((e) => e.dataset.view).filter((v) => v !== "signed_in")`,
  );
  assert.ok(views.length > 8);
  for (const view of views) {
    await page.evaluate(`(() => {
      for (const e of document.querySelectorAll("[data-view]")) e.hidden = e.dataset.view !== "${view}";
      document.body.dataset.state = "${view}" === "loading" ? "failed" : "${view}";
    })()`);
    const found = [...(await problemsOf(page)), ...(await axe(page, looksAt(width)))];
    problems.push(...found.map((problem) => `${view}, ${width}: ${problem}`));
  }
  await page.send("Page.navigate", { url: `${address}unreachable.html` });
  await page.waitFor(`document.title && document.readyState === "complete" && location.pathname !== "/"`);
  await useAxe(page);
  for (const value of ["light", "dark"]) {
    await page.send("Emulation.setEmulatedMedia", { features: [{ name: "prefers-color-scheme", value }] });
    problems.push(...(await axe(page)).map((problem) => `unreachable, ${value}: ${problem}`));
  }
  return problems;
}

/** Visits every page of the household, and those of a space without anything. */
async function tour(page: Page, address: string, house: Household, width: number): Promise<string[]> {
  await page.resize(width, width < 960 ? 640 : 900);
  const problems = await visitViews(page, address, width);
  await signIn(page, address);
  await useAxe(page);
  await page.evaluate(countRequests);
  const pages = await page.evaluate<string[]>(
    `[...document.querySelectorAll("[data-page]")].map((e) => e.dataset.page)`,
  );
  assert.ok(pages.length > 45);
  for (const [space, empty] of [
    ["home", false],
    ["empty", true],
  ] as const) {
    await chooseSpace(page, house.spaces[space]);
    for (const name of pages) {
      if (name === "columns") continue; // needs a file; the test with the keyboard comes there
      const path = house.pages[name] ?? name;
      if (empty && path.includes("/")) continue;
      if (empty && name === "entry") continue; // leads to the first account
      if (name === "members" && !empty) await chooseSpace(page, house.spaces.shared);
      await show(page, name, path);
      problems.push(...(await visit(page, name, width, empty)));
      if (name === "members" && !empty) await chooseSpace(page, house.spaces.home);
    }
  }
  return [...problems, ...page.problems];
}

/** Presses Tab until something has the focus. */
async function reach(page: Page, selector: string): Promise<void> {
  await page.idle();
  for (let i = 0; i < 90; i++) {
    if (await page.evaluate<boolean>(`document.activeElement.matches(${JSON.stringify(selector)})`)) return;
    await page.press("Tab");
  }
  assert.fail(`the keyboard does not reach ${selector}`);
}

/** Presses a button or link, and expects that the keyboard has a place afterwards. */
async function use(page: Page, selector: string, then: string): Promise<void> {
  await reach(page, selector);
  await page.press("Enter");
  await page.waitFor(then);
  await page.idle();
  assert.equal(
    await page.evaluate("document.activeElement === document.body"),
    false,
    `after ${selector} nothing has the focus`,
  );
}

const focus = (page: Page) =>
  page.evaluate<string>(
    "document.activeElement.name || document.activeElement.id || document.activeElement.tagName",
  );
/** Screen readers read these out, wherever the focus is. */
const spoken = (page: Page, role: "alert" | "status") =>
  page.evaluate<string>(
    `[...document.querySelectorAll("#status [role=${role}]")].filter((e) => e.checkVisibility()).map((e) => e.innerText).join(" ")`,
  );

async function mainTasks(page: Page, address: string, root: string): Promise<void> {
  // Signing in, first with a mistake
  await page.open(address);
  assert.equal(await focus(page), "login_name");
  await page.type("anna");
  await page.press("Tab");
  await page.type("wrong password");
  await page.press("Enter");
  await page.waitFor(`!document.querySelector("#message").hidden`);
  assert.equal(await spoken(page, "alert"), "Wrong name or password.");
  assert.notEqual(await focus(page), "BODY");
  await reach(page, "#sign-in [name=password]");
  await page.evaluate("document.activeElement.select()"); // Tab does this for people
  await page.type(password);
  await page.press("Enter");
  await page.waitFor(state("signed_in"));
  await page.evaluate(countRequests);
  await page.idle();
  assert.equal(await focus(page), "H1");
  await page.waitFor(`document.querySelector("#accounts a")`);

  // Recording, first with an amount that is not clear
  await use(page, "#record", `document.querySelector("#transaction-form").checkVisibility()`);
  assert.equal(await focus(page), "entry-title");
  await reach(page, "#kind-field input");
  await page.press("ArrowRight");
  assert.equal(await page.evaluate("document.activeElement.value"), "income");
  await page.evaluate(complete);
  await reach(page, "[name=part_amount]");
  await page.type("1.234");
  await reach(page, "[name=category]");
  await page.spell("Sal");
  await reach(page, "[name=account_id]");
  await page.spell("Purse");
  await page.press("Enter");
  await reach(page, "#transaction-form button[type=submit]");
  await page.press("Enter");
  await page.waitFor(`!document.querySelector("#message").hidden`);
  await page.idle();
  assert.match(await spoken(page, "alert"), /amount is not clear/);
  assert.equal(await focus(page), "part_amount");
  assert.deepEqual(
    await page.evaluate(
      "[document.activeElement.ariaInvalid, document.activeElement.getAttribute('aria-describedby')]",
    ),
    ["true", "message"],
  );
  await page.evaluate("document.activeElement.select()");
  await page.type("1234");
  assert.equal(await page.evaluate("document.activeElement.ariaInvalid"), null);
  await use(
    page,
    "#transaction-form button[type=submit]",
    `${shown("account")} && document.querySelector("#transactions li")`,
  );
  assert.equal(await focus(page), "account-heading");
  assert.equal(await spoken(page, "status"), "Saved.");
  assert.match(
    await page.evaluate<string>(`document.querySelector("#transactions li").innerText`),
    /Salary[\s\S]*1,234\.00/,
  );

  // Importing
  const statement = join(root, "statement.csv");
  writeFileSync(statement, `Date;Description;Payee;Amount\n${dayOf(1, 13)};Bread;Baker;-5.20\n`);
  await use(page, "#account-import", shown("imports"));
  await page.evaluate(complete);
  await reach(page, "#import-form [name=file]");
  await page.chooseFile("#import-form [name=file]", statement);
  await use(page, "#import-form button", `${shown("columns")} && document.querySelector("#file-rows tr")`);
  await page.evaluate(complete);
  await useAxe(page);
  assert.deepEqual(
    [...(await problemsOf(page)), ...(await axe(page, looks)), ...(await walk(page, "columns"))],
    [],
  );
  await page.evaluate(`document.querySelector('[data-page="columns"] h1').focus()`);
  await use(
    page,
    "#column-form button[type=submit]",
    `${shown("import")} && document.querySelector("#import-rows select")`,
  );
  await page.evaluate(complete);
  await reach(page, "#import-rows [name=category]");
  await page.spell("Groc");
  await page.evaluate(complete);
  await page.evaluate(`document.querySelector('[data-page="import"] h1').focus()`);
  await use(page, "#book-import", `document.querySelector("#undo-import").checkVisibility()`);
  assert.match(await spoken(page, "status"), /./);

  // Budgeting: a year with one amount
  await use(
    page,
    `#navigation a[href="#/budgets"]`,
    `${shown("budgets")} && document.querySelector("#start-budget").checkVisibility()`,
  );
  await use(page, "#start-budget button", `${shown("budget")} && document.querySelector("#plan a")`);
  await use(page, "#plan a", `document.querySelector("#line-form").checkVisibility()`);
  await reach(page, "#line-form [name=same]");
  await page.type("120");
  await use(
    page,
    "#line-form button[type=submit]",
    `${shown("budget")} && document.querySelector("#adopt").checkVisibility()`,
  );
  await use(page, "#adopt", `document.activeElement.id === "confirm-adopt"`);
  await use(page, "#confirm-adopt", `document.querySelector("#revise").checkVisibility()`);
  assert.match(await spoken(page, "status"), /./);

  // Approving what an agent proposed
  await use(page, `#navigation a[href="#/approvals"]`, `document.querySelector("#approvals > li")`);
  await use(
    page,
    "#approvals > li button:not(.secondary)",
    `document.querySelector("#approvals-empty").checkVisibility()`,
  );
  assert.equal(await focus(page), "H1");
  assert.match(await spoken(page, "status"), /./);

  // Finding and deleting; the answer is read out.
  await use(page, `#navigation a[href="#/search"]`, `document.querySelector("#found li")`);
  await reach(page, "#search-form [name=text]");
  await page.type("bike");
  await use(page, "#search-form button[type=submit]", `document.querySelectorAll("#found li").length === 1`);
  assert.equal(
    await page.evaluate(`document.querySelector("#found-count[role=status]").innerText`),
    "1 transaction found",
  );
  await use(page, "#found a", `document.querySelector("#delete").checkVisibility()`);
  await use(page, "#delete", `document.activeElement.id === "confirm-delete"`);
  await use(page, "#confirm-delete", shown("account"));

  // Signing out
  await use(page, `#navigation a[href="#/settings"]`, shown("settings"));
  await reach(page, "#sign-out");
  await page.press("Enter");
  await page.waitFor(state("signed_out"));
  assert.equal(await focus(page), "login_name");
  assert.deepEqual(page.problems, []);
}

/** Amounts, days and months as people of each region write them. */
const regions = [
  {
    region: "de-CH",
    locale: "de",
    accounts: ["CHF 1'234'567.05", "EUR 1'234.50", "¥ 150'000", "KWD 0.125"],
    row: ["02.03.2026", "-1'200.00", "Saldo 1'234'567.05"],
    month: "März 2026",
    sums: ["CHF 0.00", "CHF 1'200.00", "CHF-1'200.00"],
  },
  {
    region: "de-DE",
    locale: "de",
    accounts: ["1.234.567,05 CHF", "1.234,50 €", "150.000 ¥", "0,125 KWD"],
    row: ["02.03.2026", "-1.200,00", "Saldo 1.234.567,05"],
    month: "März 2026",
    sums: ["0,00 CHF", "1.200,00 CHF", "-1.200,00 CHF"],
  },
  {
    region: "en-GB",
    locale: "en",
    accounts: ["CHF 1,234,567.05", "€1,234.50", "JP¥150,000", "KWD 0.125"],
    row: ["2 Mar 2026", "-1,200.00", "Balance 1,234,567.05"],
    month: "March 2026",
    sums: ["CHF 0.00", "CHF 1,200.00", "-CHF 1,200.00"],
  },
  {
    region: "en-US",
    locale: "en",
    accounts: ["CHF 1,234,567.05", "€1,234.50", "¥150,000", "KWD 0.125"],
    row: ["Mar 2, 2026", "-1,200.00", "Balance 1,234,567.05"],
    month: "March 2026",
    sums: ["CHF 0.00", "CHF 1,200.00", "-CHF 1,200.00"],
  },
] as const;

const written = (page: Page, selector: string) =>
  page
    .evaluate<string[]>(`[...document.querySelectorAll('${selector}')].map((e) => e.innerText)`)
    .then((texts) => texts.map((text) => text.replace(/\s/g, " ").replaceAll("’", "'").trim()));

describe("accessibility", { concurrency: true }, () => {
  test("every page in every appearance", { timeout: 90_000 }, async (t) => {
    // German has the longer words.
    const { address, owner, root } = await start(t, "de");
    const house = await furnish(owner);
    const folder = join(root, "backups");
    mkdirSync(folder);
    await owner.call("PUT", "backups", { folder, days: 1, keep: 3 });
    const found = await Promise.all(
      widths.map(async (width) => {
        const page = await Page.launch("en-GB");
        t.after(() => page.close());
        return tour(page, address, house, width);
      }),
    );
    assert.deepEqual(found.flat(), []);
    // Together, the widths have every appearance once.
    assert.deepEqual(new Set(widths.flatMap(looksAt)), new Set(looks));
    assert.equal(looks.length, 6);
  });

  test("the main tasks with the keyboard alone", { timeout: 60_000 }, async (t) => {
    const { address, owner, root } = await start(t, "en");
    const [space] = await owner.call<Space[]>("GET", "spaces");
    assert.ok(space);
    const account = await owner.call<Account>("POST", `spaces/${space.id}/accounts`, {
      ...{ operation: randomUUID(), name: "Purse", kind: "cash", currency: "CHF" },
      ...{ institution: "", reference: "", opening_balance: "50.00", opening_date: dayOf(2, 1) },
    });
    const categories = await owner.call<Category[]>("GET", `spaces/${space.id}/categories`);
    const category = categories.find(({ type, uncategorized }) => type === "expense" && !uncategorized);
    await proposeSomething(owner, space.id, account.id, category?.id ?? "");
    const page = await Page.launch("en-GB");
    t.after(() => page.close());
    await page.resize(1280, 900);
    await mainTasks(page, address, root);
  });

  test("amounts, days and months in both languages", { timeout: 60_000 }, async (t) => {
    const { address, owner } = await start(t, "de");
    const [space] = await owner.call<Space[]>("GET", "spaces");
    assert.ok(space);
    const accounts: Account[] = [];
    for (const [name, currency, opening_balance] of [
      ["A", "CHF", "1235767.05"],
      ["B", "EUR", "1234.50"],
      ["C", "JPY", "150000"],
      ["D", "KWD", "0.125"],
    ])
      accounts.push(
        await owner.call<Account>("POST", `spaces/${space.id}/accounts`, {
          ...{ operation: randomUUID(), name, kind: "cash", currency, institution: "", reference: "" },
          ...{ opening_balance, opening_date: "2026-01-05" },
        }),
      );
    const categories = await owner.call<Category[]>("GET", `spaces/${space.id}/categories`);
    const category = categories.find(({ type, uncategorized }) => type === "expense" && !uncategorized);
    await owner.call("POST", `spaces/${space.id}/transactions`, {
      ...{ operation: randomUUID(), kind: "expense", date: "2026-03-02", account_id: accounts[0]?.id },
      ...{
        to_account_id: "",
        amount: "",
        parts: [{ category_id: category?.id, amount: "1200.00" }],
        refunds: "",
      },
    });
    const page = await Page.launch("de-CH");
    t.after(() => page.close());
    await signIn(page, address);
    const { userAgent } = (await page.send("Browser.getVersion")) as { userAgent: string };
    for (const { region, locale, ...expected } of regions) {
      await owner.call("PUT", "settings", { locale, time_zone: "Europe/Zurich" });
      await page.send("Emulation.setUserAgentOverride", { userAgent, acceptLanguage: region });
      await page.send("Page.reload");
      await page.waitFor(
        `document.documentElement.lang === "${locale}" && navigator.language === "${region}"`,
      );
      await page.waitFor(state("signed_in"));
      await page.evaluate(countRequests);
      await show(page, "overview", "overview");
      await page.waitFor(`document.querySelectorAll("#accounts li").length === 4`);
      assert.deepEqual(await written(page, "#accounts .amount"), expected.accounts, region);
      await show(page, "account", `account/${accounts[0]?.id}`);
      const row = "#transactions li:first-child";
      assert.deepEqual(await written(page, `${row} .hint:not(.balance), ${row} .amount, ${row} .balance`), [
        expected.row[1],
        expected.row[0],
        expected.row[2],
      ]);
      await show(page, "month", "month/2026-03");
      assert.deepEqual(await written(page, "#month-title"), [expected.month], region);
      assert.deepEqual(await written(page, "#month-totals div:nth-child(-n+3) dd"), expected.sums, region);
    }
    assert.deepEqual(page.problems, []);
  });
});
