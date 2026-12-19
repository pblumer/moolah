"""Writes synthetic statements and the rows expected from them.

Everything is invented. The expected values come from the list below, not from
code of the program. Run: python3 testdata/statements/generate.py
"""
import json
from decimal import Decimal as D
from pathlib import Path

HERE = Path(__file__).parent
IBAN = "CH9300762011623852957"  # the published example number
OPENING = D("5000.00")
# date, value date, amount, counterparty, text, bank reference, original amount
ROWS = [
    ("2026-01-05", "2026-01-05", D("-85.40"), "Muster Lebensmittel", "Einkauf; Filiale Beispielstadt", "R0001", None),
    ("2026-01-05", "2026-01-05", D("-4.50"), "Café Zürich", "Kaffee", "R0002", None),
    ("2026-01-05", "2026-01-05", D("-4.50"), "Café Zürich", "Kaffee", "R0003", None),
    ("2026-01-12", "2026-01-13", D("-47.55"), "Buchladen Exemple", "Livres", "R0004", (D("-50.00"), "EUR")),
    ("2026-01-25", "2026-01-25", D("6250.00"), "Beispiel AG", "Lohn Januar", "R0005", None),
    ("2026-01-30", "2026-01-31", D("-1234.05"), "Kartenfirma Muster", "Kartenrechnung", "R0006", None),
]


def total(rows):
    return sum((r[2] for r in rows), D(0))


def expect(name, rows, opening=OPENING, closing=None, **more):
    result = {"opening": f"{opening:.2f}" if opening is not None else "", "rows": []}
    result["closing"] = f"{(closing if closing is not None else opening + total(rows)):.2f}" if opening is not None else ""
    for date, value, amount, party, text, ref, original in rows:
        result["rows"].append({
            "booked": date, "value": value, "amount": f"{amount:.2f}", "counterparty": party, "text": text,
            "bank_reference": ref, "original": f"{original[0]:.2f} {original[1]}" if original else ""})
    return name, result | more


def xml(s):
    return s.replace("&", "&amp;").replace("<", "&lt;")


def camt(version, rows, collective=False):
    new = version == 8
    amt = lambda a, c="CHF": f'<Amt Ccy="{c}">{abs(a):.2f}</Amt>'
    ind = lambda a: f"<CdtDbtInd>{'DBIT' if a < 0 else 'CRDT'}</CdtDbtInd>"
    status = "<Sts><Cd>BOOK</Cd></Sts>" if new else "<Sts>BOOK</Sts>"

    def details(r, in_batch=False):
        _, _, a, party, text, ref, original = r
        role = "Cdtr" if a < 0 else "Dbtr"
        name = f"<Nm>{xml(party)}</Nm>"
        own = "" if version == 2 else amt(a) + ind(a)
        amounts = ""
        if original:
            amounts += f"<InstdAmt>{amt(*original)}</InstdAmt>"
        if version == 2 and in_batch:
            amounts += f"<TxAmt>{amt(a)}</TxAmt>"
        refs = f"<Refs><AcctSvcrRef>{ref}</AcctSvcrRef></Refs>" if in_batch else ""
        return (f"<TxDtls>{refs}{own}" + (f"<AmtDtls>{amounts}</AmtDtls>" if amounts else "")
                + f"<RltdPties><{role}>{'<Pty>' + name + '</Pty>' if new else name}</{role}></RltdPties>"
                + f"<RmtInf><Ustrd>{xml(text)}</Ustrd></RmtInf></TxDtls>")

    def entry(group):
        a = total(group)
        date, value, ref = group[0][0], group[0][1], group[0][5] if len(group) == 1 else "BATCH1"
        return (f"<Ntry>{amt(a)}{ind(a)}{status}<BookgDt><Dt>{date}</Dt></BookgDt>"
                f"<ValDt><DtTm>{value}T23:30:00-05:00</DtTm></ValDt><AcctSvcrRef>{ref}</AcctSvcrRef><NtryDtls>"
                + "".join(details(r, len(group) > 1) for r in group) + "</NtryDtls></Ntry>")

    def balance(kind, a, date):
        return f"<Bal><Tp><CdOrPrtry><Cd>{kind}</Cd></CdOrPrtry></Tp>{amt(a)}{ind(a)}<Dt><Dt>{date}</Dt></Dt></Bal>"

    groups = [rows[:3]] + [[r] for r in rows[3:]] if collective else [[r] for r in rows]
    return (f'<?xml version="1.0" encoding="UTF-8"?>\n<Document xmlns="urn:iso:std:iso:20022:tech:xsd:camt.053.001.{version:02}">'
            f"<BkToCstmrStmt><GrpHdr><MsgId>M1</MsgId></GrpHdr><Stmt><Id>S1</Id>"
            f"<FrToDt><FrDtTm>2026-01-01T00:00:00</FrDtTm><ToDtTm>2026-01-31T23:59:59</ToDtTm></FrToDt>"
            f"<Acct><Id><IBAN>{IBAN}</IBAN></Id><Ccy>CHF</Ccy></Acct>"
            + balance("OPBD", OPENING, "2026-01-01") + balance("CLBD", OPENING + total(rows), "2026-01-31")
            + "\n".join(entry(g) for g in groups) + "</Stmt></BkToCstmrStmt></Document>\n")


def dmy(d):
    return f"{d[8:]}.{d[5:7]}.{d[:4]}"


def swiss(a):
    return f"{a:,.2f}".replace(",", "'")


def german(a):
    return f"{a:,.2f}".replace(",", "x").replace(".", ",").replace("x", ".")


def quote(s):
    return '"' + s.replace('"', '""') + '"'


def running(rows):
    b = OPENING
    for r in rows:
        b += r[2]
        yield r, b


def write(name, text, encoding="utf-8"):
    (HERE / name).write_bytes(text.encode(encoding))


expected = []
PLAIN = [r[:6] + (None,) for r in ROWS]  # these files have no column for the original amount

for v in (2, 4, 8):
    write(f"camt-{v:02}.xml", camt(v, ROWS))
    expected.append(expect(f"camt-{v:02}.xml", ROWS, account_ending="2957"))
    write(f"camt-{v:02}-collective.xml", camt(v, ROWS, True))
    # All parts carry the dates of their entry, which are equal here.
    expected.append(expect(f"camt-{v:02}-collective.xml", ROWS, account_ending="2957"))

# One signed amount, newest row first, lines above and below, Windows-1252.
lines = ["Kontoauszug;;;;;;", f"Konto;{IBAN};;;;;", "", "Datum;Valuta;Text;Empfänger;Betrag;Saldo;Referenz"]
lines += [f"{dmy(r[0])};{dmy(r[1])};{quote(r[4])};{r[3]};{swiss(r[2])};{swiss(b)};{r[5]}" for r, b in reversed(list(running(ROWS)))]
lines += ["Alle Angaben ohne Gewähr;;;;;;"]
write("signed.csv", "\r\n".join(lines) + "\r\n", "cp1252")
col = lambda t: {"title": t}
texts = {"booked": col("Datum"), "value": col("Valuta"), "texts": [col("Text")], "counterparty": col("Empfänger"), "bank_reference": col("Referenz")}
expected.append(expect("signed.csv", PLAIN[::-1], OPENING, OPENING + total(ROWS), ignored=[1, 2, 4, 11],
                       profile={"separator": ";", "currency": "CHF", "amount": col("Betrag"), "balance": col("Saldo")} | texts))

# Two columns, decimal comma, balance only in the last row of a day, UTF-8 with mark.
lines = ["Datum\tValuta\tText\tEmpfänger\tBelastung\tGutschrift\tSaldo\tReferenz"]
days = list(running(ROWS))
for i, (r, b) in enumerate(days):
    last = i + 1 == len(days) or days[i + 1][0][0] != r[0]
    debit, credit = ("", german(r[2])) if r[2] > 0 else (german(-r[2]), "")
    lines.append("\t".join([dmy(r[0]), dmy(r[1]), r[4], r[3], debit, credit, german(b) if last else "", r[5]]))
write("two-columns.csv", "\n".join(lines) + "\n", "utf-8-sig")
expected.append(expect("two-columns.csv", PLAIN, ignored=[1],
                       profile={"separator": "\t", "currency": "CHF", "debit": col("Belastung"), "credit": col("Gutschrift"), "balance": col("Saldo")} | texts))

# Card: purchases without a sign, American dates, no titles, text over two lines.
card = [r for r in ROWS if r[2] < 0]
lines = []
for r in card:
    o = r[6] or (None, "")
    lines.append(",".join([f"{r[0][5:7]}/{r[0][8:]}/{r[0][:4]}", quote(r[4] + "\nZeile \"2\""), quote(r[3]), quote(f"{-r[2]:,.2f}"),
                           f"{-o[0]:.2f}" if o[0] else "", o[1]]))
write("card.csv", "\n".join(lines) + "\n", "utf-16")
num = lambda n: {"number": n}
expected.append(expect("card.csv", [(r[0], "", r[2], r[3], r[4] + ' Zeile "2"', "", r[6]) for r in card], None,
                       profile={"separator": ",", "currency": "CHF", "invert": True, "booked": num(1), "texts": [num(2)], "counterparty": num(3),
                                "amount": num(4), "original_amount": num(5), "original_currency": num(6)}))

(HERE / "expected.json").write_text(json.dumps(dict(expected), indent=2, ensure_ascii=False) + "\n", "utf-8")
