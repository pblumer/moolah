import assert from "node:assert/strict";
import { test } from "node:test";
import { describeColumn, findTitles, type Mapping, restoreColumns, suggestColumns } from "../src/mapping.ts";

const titles = ["Datum", "Valuta", "Text", "Empfänger", "Belastung", "Gutschrift", "Saldo", "Referenz"];

test("titles are found below a heading", () => {
  assert.equal(findTitles([["Kontoauszug"], ["Konto", "CH93"], titles, ["05.01.2026", "", "Kaffee"]]), 2);
  assert.equal(findTitles([["05.01.2026", "Kaffee", "4.50"]]), -1);
  assert.equal(findTitles([]), -1);
});

test("columns are suggested once, with one kind of amount", () => {
  assert.deepEqual(suggestColumns(titles), {
    booked: 0,
    value: 1,
    texts: [2],
    counterparty: 3,
    debit: 4,
    credit: 5,
    balance: 6,
    payment_reference: 7,
  });
  assert.deepEqual(suggestColumns(["Date", "Amount", "Debit", "Date"]), { booked: 0, amount: 1, texts: [] });
  assert.deepEqual(suggestColumns(["Betrag CHF", "Originalbetrag"]), { amount: 0, texts: [] });
});

test("an earlier mapping fits a file with moved columns, or not at all", () => {
  const mapping: Mapping = {
    separator: ";",
    currency: "CHF",
    booked: { title: "Datum", number: 1 },
    amount: { title: "Betrag", number: 2 },
    texts: [{ title: "Text", number: 3 }],
  };
  assert.deepEqual(restoreColumns(mapping, [["x"], ["Text", "datum ", "Neu", "Betrag"]]), {
    titles: 1,
    chosen: { booked: 1, amount: 3, texts: [0] },
  });
  assert.equal(restoreColumns(mapping, [["Datum", "Betrag"]]), undefined);
  const numbers: Mapping = { separator: ";", currency: "CHF", booked: { number: 1 }, amount: { number: 3 } };
  assert.deepEqual(restoreColumns(numbers, [["1.2.26", "a", "5"]]), {
    titles: -1,
    chosen: { booked: 0, amount: 2, texts: [] },
  });
  assert.equal(restoreColumns(numbers, [["1.2.26", "a"]]), undefined);
});

test("columns are described by title, or by number where the title is not enough", () => {
  assert.deepEqual(describeColumn(0, [" Datum "]), { title: "Datum" });
  assert.deepEqual(describeColumn(1, ["Text", "text"]), { title: "text", number: 2 });
  assert.deepEqual(describeColumn(1, ["Text", ""]), { number: 2 });
  assert.deepEqual(describeColumn(0, ["x".repeat(100)]), { number: 1 });
  assert.deepEqual(describeColumn(4, []), { number: 5 });
});
