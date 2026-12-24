// Pages to import statements: choose a file, say what its columns mean, decide
// about the rows, book. Texts of a file are untrusted and only shown as text.

import {
  type Account,
  ApiError,
  api,
  type BalanceComparison,
  type FileColumns,
  type FilePart,
  type Import,
  type ImportReview,
  type ImportRow,
  type Reconciliation,
  type RowAction,
  type RowChoice,
  type RowResult,
  type Rule,
  type Transaction,
} from "./api.ts";
import {
  allowChanges,
  belongsTo,
  day,
  field,
  focusRow,
  item,
  load,
  moment,
  money,
  phrase,
  setMessage,
  setText,
  spaceId,
  text,
} from "./content.ts";
import { labelLine } from "./labels.ts";
import {
  type Chosen,
  describeColumn,
  findTitles,
  type Mapping,
  restoreColumns,
  single,
  suggestColumns,
} from "./mapping.ts";
import { accountName, categoryName, loadNames, type Names } from "./names.ts";
import { askAgain, attempt, find, onClick, onSubmit, render, run, showSaved, value } from "./page.ts";
import { go, onPage } from "./pages.ts";
import { categoryOptions, explain, proposeRule } from "./rules.ts";
import { currentSpace, mayPost, mayPrepare, onForget } from "./spaces.ts";

const maxBytes = 20 * 2 ** 20;

/** The file stays in this page only, until another one is chosen. */
interface Source {
  space: string;
  account: Account;
  file: string;
  part: number;
  columns?: FileColumns;
  mapping?: Mapping | undefined;
  /** The import that was made from it last. */
  draft?: string;
}
let source: Source | undefined;

// Choosing a file

const form = find<HTMLFormElement>("#import-form");
const list = find<HTMLElement>("#imports");
const partSelect = field(form, "part");

function showParts(parts: FilePart[]): void {
  find<HTMLElement>("#import-part").hidden = partSelect.disabled = parts.length === 0;
  partSelect.replaceChildren(
    ...parts.map(({ part, account_ending, currency, rows }) => {
      const option = phrase("option", "import.part_option", {
        part,
        ending: account_ending || "–",
        currency,
        rows,
      }) as HTMLOptionElement;
      option.value = String(part);
      return option;
    }),
  );
}
form.addEventListener("change", (event) => {
  if (event.target !== partSelect) showParts([]);
});

function period({ statements }: Import): string {
  const days = statements.flatMap(({ from, to }) => [from, to].filter((one) => one !== undefined)).toSorted();
  const [first = "", last = ""] = [days[0], days.at(-1)];
  return first === last ? first && day(first) : `${day(first)} – ${day(last)}`;
}

onPage("imports", async (accountId) => {
  form.reset();
  showParts([]);
  list.replaceChildren();
  find<HTMLElement>("#no-imports").hidden = true;
  find<HTMLElement>("#import-needs-account").hidden = true;
  allowChanges();
  const loaded = await load((space) => Promise.all([api.accounts(space), api.imports(space)]));
  if (!loaded) return;
  const [accounts, imports] = loaded;
  const select = field(form, "account_id");
  const open = accounts.filter(({ closed }) => !closed);
  select.replaceChildren(...open.map(({ id, name }) => new Option(name, id)));
  if (open.some(({ id }) => id === accountId)) select.value = accountId;
  find<HTMLElement>("#import-needs-account").hidden = open.length > 0;
  form.hidden ||= open.length === 0;
  list.replaceChildren(
    ...imports.map((one) => {
      const entry = item(`import/${one.id}`, accounts.find(({ id }) => id === one.account_id)?.name ?? "");
      const about = text("span", "", "hint");
      about.append(
        phrase("span", `import.${one.state}`),
        ` · ${[period(one), moment(one.created_at)].filter(Boolean).join(" · ")} · `,
        phrase("span", "import.row_count", { count: one.row_count }),
      );
      if (one.original_size > 0) about.append(" · ", phrase("span", "original.kept", kilobytes(one)));
      entry.append(about);
      return entry;
    }),
  );
  find<HTMLElement>("#no-imports").hidden = imports.length > 0;
  render();
});

const kilobytes = ({ original_size }: Import) => ({ size: Math.ceil(original_size / 1024) });

function readFile(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.addEventListener("load", () => resolve(String(reader.result).split(",")[1] ?? ""));
    reader.addEventListener("error", () => reject(new ApiError("file_unreadable")));
    reader.readAsDataURL(file);
  });
}

onSubmit(form, async () => {
  const file = field<HTMLInputElement>(form, "file").files?.[0];
  const space = spaceId();
  const account = (await api.accounts(space)).find(({ id }) => id === value(form, "account_id"));
  if (!account) throw new ApiError("account_not_found");
  if (!file) throw new ApiError("file_unreadable");
  if (file.size > maxBytes) throw new ApiError("file_too_large");
  source = { space, account, file: await readFile(file), part: Number(partSelect.value) };
  try {
    await prepare(source);
  } catch (error) {
    if (!(error instanceof ApiError)) throw error;
    if (error.details.accounts) showParts(error.details.accounts);
    if (error.code !== "mapping_invalid") throw error;
    // It is a text file. Suggest what was used for the last one.
    source.columns = await api.fileColumns(space, source.file, "");
    const last = (await api.imports(space)).find((one) => one.account_id === account.id && one.mapping);
    source.mapping = last?.mapping;
    await go("columns");
  }
});

/** Makes a draft of the file. It replaces the last one made from the same file. */
async function prepare(from: Source, mapping?: Mapping): Promise<void> {
  const review = await api.prepareImport(from.space, {
    operation: crypto.randomUUID(),
    account_id: from.account.id,
    file: from.file,
    mapping,
    part: from.part,
  });
  const replaced = from.draft;
  from.draft = review.id;
  from.mapping = mapping;
  if (replaced) {
    try {
      const old = await api.import(from.space, replaced);
      if (old.state === "draft") await api.discardImport(from.space, old);
    } catch (error) {
      // Somebody else changed or removed it. Then it is not ours to delete.
      if (!(error instanceof ApiError)) throw error;
    }
  }
  await go(`import/${review.id}`);
}

// The meaning of the columns

const columnForm = find<HTMLFormElement>("#column-form");
const table = find<HTMLTableElement>("#file-rows table");
const textColumns = find<HTMLElement>("#text-columns");
const shownRows = 6;

const check = (name: string) => field<HTMLInputElement>(columnForm, name);
const cells = (): string[][] => source?.columns?.rows.map((row) => row.cells) ?? [];
const titleRow = () => Number(field(columnForm, "titles").value);

/** Shows the rows and offers their columns. */
function offerColumns(titles: number, chosen: Chosen): void {
  const all = cells();
  const first = Math.max(titles, 0);
  const width = Math.max(...all.slice(first).map((row) => row.length));
  const names = all[titles] ?? [];
  const label = (index: number) =>
    `${index + 1}: ${names[index]?.trim() || all[titles + 1]?.[index]?.trim() || "–"}`;

  const titleSelect = field(columnForm, "titles");
  const none = phrase("option", "columns.no_titles") as HTMLOptionElement;
  none.value = "-1";
  titleSelect.replaceChildren(
    none,
    ...all.map((row, index) => {
      const content = row.filter((cell) => cell.trim()).join(" · ");
      return new Option(`${index + 1}: ${content.slice(0, 80)}`, String(index));
    }),
  );
  titleSelect.value = String(titles);

  const head = document.createElement("tr");
  for (let index = 0; index < width; index++) {
    const cell = text("th", String(index + 1));
    cell.setAttribute("scope", "col");
    head.append(cell);
  }
  table.replaceChildren(
    head,
    ...all.slice(first, first + shownRows).map((row, index) => {
      const line = document.createElement("tr");
      if (index === 0 && titles >= 0) line.className = "titles";
      line.append(...Array.from({ length: width }, (_, column) => text("td", row[column] ?? "")));
      return line;
    }),
  );

  for (const role of single) {
    const select = field(columnForm, role);
    const options = Array.from({ length: width }, (_, index) => new Option(label(index), String(index)));
    const empty = phrase("option", "columns.none") as HTMLOptionElement;
    empty.value = "";
    select.replaceChildren(empty, ...options);
    select.value = String(chosen[role] ?? "");
  }
  textColumns.replaceChildren(
    ...Array.from({ length: width }, (_, index) => {
      const entry = document.createElement("label");
      entry.className = "check";
      const box = document.createElement("input");
      box.type = "checkbox";
      box.name = "texts";
      box.value = String(index);
      box.checked = chosen.texts.includes(index);
      entry.append(box, text("span", label(index)));
      return entry;
    }),
  );
  const pair = chosen.debit !== undefined;
  for (const radio of columnForm.querySelectorAll<HTMLInputElement>("[name=amounts]"))
    radio.checked = (radio.value === "two") === pair;
  describeColumns();
}

function describeColumns(): void {
  const pair = value(columnForm, "amounts") === "two";
  find<HTMLElement>("#one-amount").hidden = pair;
  find<HTMLElement>("#two-amounts").hidden = !pair;
  for (const name of ["amount", "invert"]) check(name).disabled = pair;
  for (const name of ["debit", "credit"]) check(name).disabled = !pair;
  check("unique_references").disabled = !field(columnForm, "bank_reference").value;
  render();
}

/** Suggests the columns by their titles, or as for the last file of the account. */
function suggest(mapping?: Mapping): void {
  const rows = cells();
  const restored = mapping && restoreColumns(mapping, rows);
  for (const name of ["dates", "decimal"] as const)
    field(columnForm, name).value = restored ? (mapping[name] ?? "") : "";
  check("invert").checked = Boolean(restored && mapping.invert);
  check("unique_references").checked = Boolean(restored && mapping.unique_references);
  field(columnForm, "separator").value = source?.columns?.separator ?? ";";
  const titles = findTitles(rows);
  if (restored) offerColumns(restored.titles, restored.chosen);
  else offerColumns(titles, suggestColumns(rows[titles] ?? []));
}

onPage("columns", async () => {
  if (!source?.columns || source.space !== currentSpace()?.id) {
    await go("imports");
    return;
  }
  suggest(source.mapping);
});

columnForm.addEventListener("change", (event) => {
  const name = (event.target as HTMLInputElement).name;
  if (name === "titles") offerColumns(titleRow(), suggestColumns(cells()[titleRow()] ?? []));
  else if (name === "separator")
    void run(async () => {
      if (!source) return;
      const separator = field(columnForm, "separator");
      try {
        source.columns = await api.fileColumns(source.space, source.file, separator.value);
      } catch (error) {
        separator.value = source.columns?.separator ?? ";";
        throw error;
      }
      suggest();
    });
  else describeColumns();
});

function readMapping(currency: string): Mapping {
  const names = cells()[titleRow()] ?? [];
  const column = (index: string) => describeColumn(Number(index), names);
  const mapping: Mapping = {
    separator: value(columnForm, "separator"),
    currency,
    dates: value(columnForm, "dates"),
    decimal: value(columnForm, "decimal"),
    texts: new FormData(columnForm).getAll("texts").map((index) => column(String(index))),
    invert: !check("invert").disabled && check("invert").checked,
    unique_references: !check("unique_references").disabled && check("unique_references").checked,
  };
  for (const role of single) {
    const index = value(columnForm, role); // empty if disabled
    if (index) mapping[role] = column(index);
  }
  return mapping;
}

onSubmit(columnForm, async () => {
  if (!source) throw new ApiError("import_not_found");
  try {
    await prepare(source, readMapping(source.account.currency));
  } catch (error) {
    if (error instanceof ApiError && /^mapping_(dates|decimal|invalid)$/.test(error.code))
      find<HTMLDetailsElement>("#more-columns").open = true;
    throw error;
  }
});

// Deciding about the rows

const body = find<HTMLElement>("#import-body");
const rowList = find<HTMLElement>("#import-rows");
const filter = find<HTMLFormElement>("#row-filter");
const changedSince = find<HTMLElement>("#changed-since");

/** The import on the page, with choices that are not stored yet. */
interface Opened {
  space: string;
  review: ImportReview;
  names: Names;
  rules: Rule[];
  waiting: Map<number, RowChoice>;
  saving?: Promise<void> | undefined;
  next: number;
  operation: string;
}
let opened: Opened | undefined;

const mayChange = () => opened?.review.state === "draft" && mayPrepare(currentSpace());

/** Stores the choices in the order in which they were made. */
async function save(target: Opened): Promise<void> {
  // Without a request, saving would end before it is remembered, and then it
  // would never start again.
  if (target.waiting.size === 0 && !target.saving) return;
  target.saving ??= (async () => {
    try {
      while (target.waiting.size > 0) {
        const choices = [...target.waiting.values()];
        target.waiting.clear();
        try {
          target.review = await api.chooseRows(target.space, target.review, choices);
        } catch (error) {
          if (error instanceof ApiError && error.code === "network") {
            // The page still shows them, so they must not get lost.
            for (const one of choices)
              if (!target.waiting.has(one.number)) target.waiting.set(one.number, one);
          } else if (target === opened) await show(target.review.id, rowList.childElementCount);
          throw error;
        }
        if (target === opened) describeImport(target);
        // Another choice can be made while the balances are loading.
        if (target === opened && target.waiting.size === 0) await showBalances(target);
      }
    } finally {
      target.saving = undefined;
    }
  })();
  return target.saving;
}

const results: RowResult[] = ["book", "connect", "undecided", "present", "skip", "faulty"];

function describeImport({ space, review, names }: Opened): void {
  const draft = review.state === "draft";
  setText("#import-account", accountName(names, review.account_id));
  const about = find<HTMLElement>("#import-about");
  about.replaceChildren(phrase("span", `import.${review.state}`));
  if (period(review)) about.append(` · ${period(review)}`);
  if (review.account_ending)
    about.append(" · ", phrase("span", "account.number", { digits: review.account_ending }));
  find<HTMLElement>("#import-sums").replaceChildren(
    ...results
      .filter((result) => review.results[result])
      .map((result) => {
        const group = document.createElement("div");
        const key = draft || result === "present" || result === "faulty" ? result : `${result}_done`;
        group.append(phrase("dt", `import.result_${key}`), text("dd", String(review.results[result])));
        return group;
      }),
  );

  const notes = find<HTMLElement>("#import-notes");
  notes.replaceChildren();
  const note = (...content: Node[]) => {
    const entry = text("p", "", "notice");
    entry.append(...content);
    notes.append(entry);
  };
  if (draft && review.booked_as) {
    const link = phrase("a", "import.same_file_link") as HTMLAnchorElement;
    link.href = `#/import/${encodeURIComponent(review.booked_as)}`;
    note(phrase("span", "import.same_file"), document.createTextNode(" "), link);
  }
  for (const problem of new Set(review.statements.flatMap(({ problems }) => problems ?? [])))
    note(phrase("span", `row.${problem}`));
  const ignored = review.statements.flatMap((one) => one.ignored ?? []);
  if (ignored.length > 0) {
    const lines = ignored.slice(0, 20).join(", ") + (ignored.length > 20 ? " …" : "");
    notes.append(phrase("p", "import.ignored", { lines }));
  }

  const { book = 0, connect = 0, undecided = 0 } = review.results;
  const mine = mayPost(currentSpace());
  if (draft && undecided > 0) note(phrase("span", "import.undecided", { count: undecided }));
  else if (draft && book + connect === 0) note(phrase("span", "import.nothing"));
  else if (draft && !mine) note(phrase("span", "import.review_only"));
  const visible = (selector: string, shown: boolean) => {
    find<HTMLElement>(selector).hidden = !shown;
  };
  visible("#book-import", draft && mine && undecided === 0 && book + connect > 0);
  const button = find<HTMLElement>("#book-import");
  button.dataset["i18n"] = "import.book";
  button.dataset["i18nValues"] = JSON.stringify({ count: book + connect });
  visible("#accept-suggestions", mayChange() && review.suggested > 0);
  find<HTMLElement>("#accept-suggestions").dataset["i18nValues"] = JSON.stringify({
    count: review.suggested,
  });
  visible("#to-inbox", review.state === "booked");
  visible("#show-uncertain", draft && undecided > 0);
  visible("#discard-import", draft && mayPrepare(currentSpace()));
  visible("#change-columns", draft && source?.draft === review.id && source.columns !== undefined);
  visible("#undo-import", review.state === "booked" && mine);
  visible("#kept-file", review.original_size > 0);
  find<HTMLElement>("#kept-file-about").replaceChildren(phrase("span", "original.kept", kilobytes(review)));
  setMessage(
    "#kept-file-until",
    review.original_until ? "original.until" : "",
    review.original_until ? { date: day(review.original_until) } : {},
  );
  find<HTMLAnchorElement>("#get-original").href = api.originalAddress(space, review);
  for (const selector of ["#get-original", "#delete-original"]) visible(selector, mine);
  for (const selector of ["#confirm-discard", "#confirm-undo", "#confirm-original"]) visible(selector, false);

  for (const radio of filter.querySelectorAll("input")) {
    const count = radio.value ? (review.states[radio.value as ImportRow["state"]] ?? 0) : review.row_count;
    const label = radio.closest("label");
    if (!label) continue;
    label.hidden = count === 0 && !radio.checked;
    const number = label.querySelector(".count");
    if (number) number.textContent = String(count);
  }
  render();
}

// Comparing with the balances of the bank

const balances = find<HTMLElement>("#import-balances");
const balanceList = find<HTMLElement>("#balance-list");
let comparing = 0;

async function showBalances(target: Opened): Promise<void> {
  comparing++;
  const mine = comparing;
  const periods = await api.reconcile(target.space, target.review.id);
  if (target !== opened || mine !== comparing) return;
  balances.hidden = periods.length === 0;
  find<HTMLElement>("#balance-draft").hidden = target.review.state !== "draft";
  balanceList.replaceChildren(...periods.flatMap((one) => describeBalances(target, one)));
  render();
}

function describeBalances(target: Opened, one: Reconciliation): HTMLElement[] {
  const { names, review } = target;
  const currency = names.accounts.get(review.account_id)?.currency ?? "";
  // No line break after the sign
  const shown = (amount: string) => money(amount, currency).replace("-", "-\u2060");
  const out: HTMLElement[] = [];
  const compare = (key: string, date: string, balance?: BalanceComparison) => {
    if (!balance) return;
    const equal = !/[1-9]/.test(balance.difference);
    const line = phrase("p", equal ? `balance.${key}_equal` : `balance.${key}_differs`, {
      date: day(date),
      bank: shown(balance.bank),
      ledger: shown(balance.ledger),
      difference: shown(balance.difference),
    });
    line.className = equal ? "equal" : "notice";
    out.push(line);
  };
  compare("opening", one.from, one.opening);
  const suggested = one.suggested_opening;
  if (suggested && mayPost(currentSpace())) {
    const { replaces } = suggested;
    const zero = !/[1-9]/.test(suggested.amount);
    const key = !replaces
      ? "balance.record_opening"
      : zero
        ? "balance.delete_opening"
        : "balance.move_opening";
    const button = phrase("button", key, {
      date: day(suggested.date),
      amount: shown(suggested.amount),
    }) as HTMLButtonElement;
    button.type = "button";
    button.className = "secondary";
    const operation = crypto.randomUUID();
    button.addEventListener(
      "click",
      () =>
        void run(async () => {
          const content = {
            operation,
            kind: "opening" as const,
            date: suggested.date,
            account_id: review.account_id,
            to_account_id: "",
            amount: suggested.amount,
            parts: [],
            refunds: "",
          };
          if (replaces && zero) await api.deleteTransaction(target.space, replaces, operation);
          else if (replaces) await api.correct(target.space, replaces, content);
          else await api.record(target.space, content);
          if (target === opened) await showBalances(target);
          showSaved("settings.saved");
        }),
    );
    out.push(button);
  }
  if (one.later_opening) out.push(phrase("p", "balance.gap", { date: day(one.later_opening.date) }));
  compare("closing", one.to, one.closing);
  const differs = /[1-9]/.test(one.closing?.difference ?? "");
  if (differs && one.left_out > 0) out.push(phrase("p", "balance.left_out", { count: one.left_out }));
  for (const [key, changes] of [
    ["balance.unconfirmed", one.unconfirmed],
    ["balance.changed", one.changed],
  ] as const) {
    if (changes.length === 0) continue;
    const entries = document.createElement("ul");
    entries.append(
      ...changes.map(({ transaction, change }) => {
        const entry = document.createElement("li");
        const link = text("a", aboutTransaction(names, transaction)) as HTMLAnchorElement;
        link.href = `#/transaction/${transaction.id}`;
        entry.append(link, ` (${shown(change)})`);
        return entry;
      }),
    );
    out.push(phrase("p", key), entries);
  }
  return out;
}

/** An existing transaction in a few words, with a link. */
function known(names: Names, key: string, one: Transaction, values = {}): HTMLElement {
  const entry = text("p", "", "hint");
  const link = document.createElement("a");
  link.href = `#/transaction/${one.id}`;
  link.textContent = aboutTransaction(names, one);
  entry.append(phrase("span", key, values), " ", link);
  return entry;
}

function aboutTransaction(names: Names, one: Transaction): string {
  const about = one.to_account_id
    ? `${accountName(names, one.account_id)} → ${accountName(names, one.to_account_id)}`
    : one.parts.map((part) => categoryName(names, part.category_id)).join(", ");
  return [day(one.date), about, labelLine(one.labels)?.textContent].filter(Boolean).join(" · ");
}

function showRow({ names, review, rules }: Opened, row: ImportRow): HTMLLIElement {
  const entry = document.createElement("li");
  entry.dataset["number"] = String(row.number);
  const about = [
    text("span", row.booked ? day(row.booked) : "–", "hint"),
    text("span", row.amount ? money(row.amount.amount, row.amount.currency) : "–", "amount"),
    text("strong", row.counterparty || row.text || "–"),
  ];
  entry.append(...about);
  const more = [
    row.counterparty && row.text,
    row.payment_reference,
    row.original && money(row.original.amount, row.original.currency),
  ].filter(Boolean);
  if (more.length > 0) entry.append(text("p", more.join(" · "), "hint"));

  const state = document.createElement("p");
  state.className = `state ${row.state}`;
  state.append(phrase("strong", `import.state_${row.state}`));
  if (row.reason) state.append(" ", phrase("span", `row.${row.reason}`));
  for (const code of [...row.problems, ...row.notes]) state.append(" ", phrase("span", `row.${code}`));
  if (row.state === "faulty")
    state.append(" ", phrase("span", "import.position", { position: row.position }));
  if (row.state !== "new" || row.notes.length > 0) entry.append(state);
  if (row.match) entry.append(known(names, "row.match", row.match));
  if (review.state === "draft")
    for (const one of row.candidates) entry.append(known(names, "row.candidate", one));
  if (review.state === "draft")
    for (const { account_id, date, transaction } of row.counterparts) {
      const account = accountName(names, account_id);
      if (transaction) entry.append(known(names, "row.counterpart", transaction, { account }));
      else {
        const line = text("p", "", "hint");
        line.append(phrase("span", "row.counterpart_draft", { account, date: day(date) }));
        entry.append(line);
      }
    }

  const why = text("div", "", "why");
  if (review.state === "draft" && row.suggestion && !row.category_chosen) {
    why.append(...explain(names, rules, row.suggestion));
    entry.append(why);
  }

  if (mayChange() && row.state !== "faulty") entry.append(decide(names, row, why));
  else if (review.state !== "draft") {
    const result = row.released ? "released" : row.action === "skip" ? "skip_done" : `${row.action}_done`;
    const line = document.createElement("p");
    if (row.transaction_id) {
      const link = phrase("a", `import.result_${result}`) as HTMLAnchorElement;
      link.href = `#/transaction/${row.transaction_id}`;
      line.append(link);
    } else if (row.state === "new" || row.state === "uncertain")
      line.append(phrase("span", "import.result_skip_done"));
    if (line.hasChildNodes()) entry.append(line);
  }
  belongsTo(entry, about);
  return entry;
}

/** Accounts from or to which the row can be a transfer, the likely ones first. */
function transferAccounts(names: Names, row: ImportRow): Account[] {
  const likely = new Set(row.counterparts.map(({ account_id }) => account_id));
  return [...names.accounts.values()]
    .filter(
      ({ id, currency, closed }) =>
        id !== opened?.review.account_id && currency === row.amount?.currency && !closed,
    )
    .toSorted((a, b) => Number(likely.has(b.id)) - Number(likely.has(a.id)));
}

/** The fields to decide about a row. */
function decide(names: Names, row: ImportRow, why: HTMLElement): HTMLElement {
  const area = text("div", "", "pair");
  const labelled = (key: string, select: HTMLSelectElement) => {
    const label = document.createElement("label");
    label.append(phrase("span", key), select);
    return label;
  };
  const option = (key: string, value: string, values = {}) => {
    const one = phrase("option", key, values) as HTMLOptionElement;
    one.value = value;
    return one;
  };
  const action = document.createElement("select");
  action.name = "action";
  const suggested = { new: "book", present: "skip", uncertain: "", faulty: "skip" }[row.state];
  if (!suggested) action.append(option("import.decide", ""));
  action.append(
    option("import.book_row", "book"),
    option("import.skip_row", "skip"),
    ...row.candidates.map((one) =>
      option("import.connect_row", `connect ${one.id}`, { transaction: aboutTransaction(names, one) }),
    ),
    ...row.counterparts.flatMap(({ account_id, transaction }) =>
      transaction
        ? option("import.merge_row", `connect ${transaction.id}`, {
            account: accountName(names, account_id),
            transaction: aboutTransaction(names, transaction),
          })
        : [],
    ),
    ...transferAccounts(names, row).map(({ id, name }) =>
      option(
        row.amount?.amount.startsWith("-") ? "import.transfer_to" : "import.transfer_from",
        `book ${id}`,
        {
          account: name,
        },
      ),
    ),
  );
  const target = row.action === "connect" ? row.connect_id : row.transfer_account_id;
  action.value = [row.action, target].filter(Boolean).join(" ");

  const category = document.createElement("select");
  category.name = "category";
  const type = row.amount?.amount.startsWith("-") ? "expense" : "income";
  category.append(option("import.uncategorized", ""), ...categoryOptions(names, type, row.category_id));
  category.value = row.category_id ?? "";
  // Otherwise a rule decides, also if it changes before booking.
  let chosen = row.category_chosen;
  const categoryField = labelled("field.category", category);
  const button = (key: string, values = {}) => {
    const one = phrase("button", key, values) as HTMLButtonElement;
    one.type = "button";
    one.className = "secondary";
    return one;
  };
  const suggestion = row.suggestion;
  const guess = suggestion && !suggestion.by_rule ? suggestion.category_id : undefined;
  const accept = guess ? button("import.accept", { category: categoryName(names, guess) }) : undefined;
  accept?.addEventListener("click", () => {
    category.value = guess ?? "";
    category.dispatchEvent(new Event("change", { bubbles: true }));
    category.focus();
  });
  const propose = button("rule.propose");
  propose.addEventListener("click", () => {
    const target = opened;
    if (!target) return;
    const rule = {
      counterparty: row.counterparty.slice(0, 100),
      text: row.counterparty ? "" : row.text.slice(0, 100),
      category_id: category.value,
    };
    void run(async () => {
      await save(target);
      await proposeRule(rule, `import/${target.review.id}`);
    });
  });
  const describe = () => {
    const book = action.value === "book";
    categoryField.hidden = !book;
    why.hidden = chosen || (!book && action.value !== "");
    if (accept) accept.hidden = chosen || !book;
    propose.hidden = !(book && chosen && category.value && mayPost(currentSpace()));
  };
  describe();

  area.addEventListener("change", (event) => {
    const target = opened;
    if (!target) return;
    if (event.target === category) chosen = true;
    describe();
    const [wanted = "", other = ""] = action.value.split(" ");
    const transfer = wanted === "book" && other !== "";
    target.waiting.set(row.number, {
      number: row.number,
      action: (action.value === suggested ? "" : wanted) as RowAction,
      category_id: transfer || !chosen ? "" : category.value,
      category_chosen: chosen && !transfer,
      transaction_id: wanted === "connect" ? other : "",
      transfer_account_id: transfer ? other : "",
    });
    // Two rows cannot have the same transaction, so a choice can end another one.
    const connecting = row.action === "connect" || wanted === "connect";
    row.action = wanted as RowAction;
    void attempt(async () => {
      await save(target);
      if (connecting && target === opened) await showRows(target, rowList.childElementCount);
    });
  });
  area.append(labelled("import.action", action), categoryField, ...(accept ? [accept] : []), propose);
  return area;
}

/** Shows at least so many rows of the chosen state again, or adds a page. */
async function showRows(target: Opened, count = 0, add = false): Promise<void> {
  const state = value(filter, "state");
  const rows: ImportRow[] = [];
  let next = add ? target.next : 0;
  do {
    const page = await api.importRows(target.space, target.review.id, next, state);
    rows.push(...page.rows);
    next = page.next ?? 0;
  } while (next && rows.length < count);
  if (target !== opened || state !== value(filter, "state")) return;
  target.next = next;
  const active = document.activeElement as HTMLSelectElement | null;
  const focused = active?.closest<HTMLElement>("#import-rows li")?.dataset["number"];
  const entries = rows.map((row) => showRow(target, row));
  const before = rowList.childElementCount;
  if (add) rowList.append(...entries);
  else rowList.replaceChildren(...entries);
  find<HTMLElement>("#more-rows").hidden = !next;
  if (focused)
    rowList.querySelector<HTMLElement>(`[data-number="${focused}"] [name=${active?.name}]`)?.focus();
  render();
  if (add) focusRow(rowList, before);
}

async function show(id: string, count = 0): Promise<void> {
  const names = await loadNames();
  const loaded = await load((space) => Promise.all([api.import(space, id), api.rules(space)]));
  if (!names || !loaded) return;
  const [review, rules] = loaded;
  opened = {
    space: spaceId(),
    review,
    names,
    rules,
    waiting: new Map(),
    next: 0,
    operation: crypto.randomUUID(),
  };
  describeImport(opened);
  await Promise.all([showRows(opened, count), showBalances(opened)]);
  body.hidden = false;
}

function forgetImport(): void {
  opened = undefined;
  body.hidden = true;
  changedSince.hidden = true;
  filter.reset();
  for (const selector of ["#import-account", "#import-about", "#import-sums", "#import-notes"])
    find<HTMLElement>(selector).replaceChildren();
  rowList.replaceChildren();
  balanceList.replaceChildren();
  balances.hidden = true;
  changedSince.replaceChildren();
}

onPage("import", async (id) => {
  forgetImport();
  await show(id);
});

filter.addEventListener("change", () => {
  const target = opened;
  if (target)
    void attempt(async () => {
      await save(target);
      await showRows(target);
    });
});
onClick("#more-rows", async () => {
  if (opened) await showRows(opened, 0, true);
});
onClick("#show-uncertain", async () => {
  const radio = filter.querySelector<HTMLInputElement>("[value=uncertain]");
  if (!opened || !radio) return;
  radio.checked = true;
  await save(opened);
  await showRows(opened);
  rowList.querySelector("select")?.focus();
});

/** Runs a step for the whole import, after all choices are stored. */
async function step(action: (target: Opened) => Promise<unknown>): Promise<void> {
  const target = opened;
  if (!target) return;
  await save(target);
  try {
    await action(target);
  } catch (error) {
    if (error instanceof ApiError && error.code === "changed_meanwhile") await show(target.review.id);
    throw error;
  }
}

onClick("#accept-suggestions", () =>
  step(async (target) => {
    target.review = await api.acceptSuggestions(target.space, target.review);
    if (target !== opened) return;
    describeImport(target);
    await showRows(target, rowList.childElementCount);
  }),
);

onClick("#book-import", () =>
  step(async ({ space, review, operation }) => {
    await api.bookImport(space, review, operation);
    if (source?.draft === review.id) source = undefined;
    filter.reset();
    await show(review.id);
    showSaved("import.was_booked");
  }),
);

for (const [ask, confirm] of [
  ["#discard-import", "#confirm-discard"],
  ["#undo-import", "#confirm-undo"],
  ["#delete-original", "#confirm-original"],
] as const)
  onClick(ask, async () => {
    find<HTMLElement>(ask).hidden = true;
    askAgain(find(confirm));
  });

onClick("#confirm-discard", () =>
  step(async ({ space, review }) => {
    await api.discardImport(space, review);
    if (source?.draft === review.id) source = undefined;
    await go("imports");
    showSaved("import.was_discarded");
  }),
);

onClick("#confirm-original", () =>
  step(async ({ space, review }) => {
    await api.deleteOriginal(space, review);
    await show(review.id);
    showSaved("original.was_deleted");
  }),
);

onClick("#confirm-undo", () =>
  step(async ({ space, review, operation }) => {
    try {
      await api.undoImport(space, review, operation);
    } catch (error) {
      if (error instanceof ApiError && error.details.transactions) {
        changedSince.replaceChildren(
          ...error.details.transactions.map((id, index) => {
            const entry = item(`transaction/${id}`, "");
            entry.querySelector("a")?.append(phrase("span", "import.changed", { number: index + 1 }));
            return entry;
          }),
        );
        changedSince.hidden = false;
      }
      throw error;
    }
    await show(review.id);
    showSaved("import.was_undone");
  }),
);

onForget(() => {
  source = undefined;
  form.reset();
  field(form, "account_id").replaceChildren();
  showParts([]);
  list.replaceChildren();
  table.replaceChildren();
  textColumns.replaceChildren();
  for (const select of columnForm.querySelectorAll(
    "select:not([name=separator], [name=dates], [name=decimal])",
  ))
    select.replaceChildren();
  forgetImport();
});
