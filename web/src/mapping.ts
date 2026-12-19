// What the columns of a text file mean: suggestions, and the mapping that the
// server uses. A person confirms every suggestion.

/** Found by its title, by its number from 1, or by both if titles are equal. */
export interface Column {
  title?: string;
  number?: number;
}

export const single = [
  "booked",
  "value",
  "amount",
  "debit",
  "credit",
  "counterparty",
  "balance",
  "bank_reference",
  "payment_reference",
  "currency_column",
  "original_amount",
  "original_currency",
] as const;
export type Role = (typeof single)[number];

export interface Mapping extends Partial<Record<Role, Column>> {
  separator: string;
  currency: string;
  dates?: string;
  decimal?: string;
  invert?: boolean;
  unique_references?: boolean;
  texts?: Column[];
}

/** Indexes of columns, from 0. */
export interface Chosen extends Partial<Record<Role, number>> {
  texts: number[];
}

// The server shortens longer cells, so they cannot be compared with the file.
const longest = 100;
const tidy = (title: string) => title.trim().toLowerCase();

const words: Record<Role | "texts", RegExp> = {
  booked:
    /^(buchungs?-?(datum|tag)|datum|booking date|date|transaktionsdatum|transaction date|einkaufsdatum)$/,
  value: /^(valuta|valutadatum|wertstellung|value date)$/,
  amount: /^(betrag|amount|umsatz)( |$)/,
  debit: /^(belastung|lastschrift|soll|debit|ausgaben?)( |$)/,
  credit: /^(gutschrift|haben|credit|einnahmen?)( |$)/,
  texts:
    /^(text|buchungstext|beschreibung|verwendungszweck|mitteilung|details|description|avisierungstext|zahlungszweck)/,
  counterparty:
    /^(empfänger|auftraggeber|begünstigte|zahlungspflichtige|händler|merchant|payee|counterparty)/,
  balance: /^(saldo|kontostand|balance)( |$)/,
  bank_reference: /^(transaktions-?(nr|nummer|id)|bankreferenz|transaction (no|id))/,
  payment_reference: /^(referenz|zahlungsreferenz|reference)/,
  currency_column: /^(währung|currency)$/,
  original_amount: /^(originalbetrag|original amount|betrag in fremdwährung)/,
  original_currency: /^(originalwährung|original currency|fremdwährung)$/,
};

/** Finds the row with the titles; -1 if there is none. */
export function findTitles(rows: readonly (readonly string[])[]): number {
  const score = (row: readonly string[]) =>
    row.filter((cell) => Object.values(words).some((word) => word.test(tidy(cell)))).length;
  const scores = rows.map(score);
  const best = Math.max(0, ...scores);
  return best < 2 ? -1 : scores.indexOf(best);
}

/** Suggests columns by their titles. Each column gets one meaning. */
export function suggestColumns(titles: readonly string[]): Chosen {
  const chosen: Chosen = { texts: [] };
  titles.forEach((title, index) => {
    const role = single.find((one) => chosen[one] === undefined && words[one].test(tidy(title)));
    if (role) chosen[role] = index;
    else if (words.texts.test(tidy(title))) chosen.texts.push(index);
  });
  // One signed amount or two columns, not both.
  if (chosen.debit === undefined || chosen.credit === undefined) {
    delete chosen.debit;
    delete chosen.credit;
  } else delete chosen.amount;
  if (chosen.original_amount === undefined || chosen.original_currency === undefined) {
    delete chosen.original_amount;
    delete chosen.original_currency;
  }
  return chosen;
}

function locate({ title, number = 0 }: Column, cells: readonly string[]): number {
  if (!title) return number - 1;
  if (tidy(cells[number - 1] ?? "") === tidy(title)) return number - 1;
  return cells.findIndex((cell) => tidy(cell) === tidy(title));
}

/** Finds the columns of an earlier mapping in a new file, or nothing if some are missing. */
export function restoreColumns(
  mapping: Mapping,
  rows: readonly (readonly string[])[],
): { titles: number; chosen: Chosen } | undefined {
  const all = [...single.flatMap((role) => mapping[role] ?? []), ...(mapping.texts ?? [])];
  const titled = all.some(({ title }) => title);
  const width = Math.max(0, ...rows.map((row) => row.length));
  const titles = titled ? rows.findIndex((row) => all.every((column) => locate(column, row) >= 0)) : -1;
  if ((titled && titles < 0) || all.some(({ number = 0 }) => !titled && number > width)) return undefined;
  const cells = rows[titles] ?? [];
  const chosen: Chosen = { texts: (mapping.texts ?? []).map((column) => locate(column, cells)) };
  for (const role of single) {
    const column = mapping[role];
    if (column) chosen[role] = locate(column, cells);
  }
  return { titles, chosen };
}

/** Describes a column for the server. Titles are better: a bank may add columns. */
export function describeColumn(index: number, titles: readonly string[]): Column {
  const title = titles[index]?.trim() ?? "";
  if (!title || (titles[index]?.length ?? 0) >= longest) return { number: index + 1 };
  const equal = titles.filter((other) => tidy(other) === tidy(title)).length;
  return equal > 1 ? { title, number: index + 1 } : { title };
}
