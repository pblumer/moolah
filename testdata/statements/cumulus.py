"""Writes a synthetic bill of the Cumulus credit card and the rows expected from it.

Everything is invented; only the layout and the fixed words are those of real
bills. Run: python3 testdata/statements/cumulus.py
"""
import json
from decimal import Decimal as D
from pathlib import Path

HERE = Path(__file__).parent
# Widths of Helvetica for what is aligned to the right
WIDTH = {"'": 191, ".": 278, " ": 278, "-": 333}
SIZE = 8
CARD = "9999 99XX XXXX 1234 Cumulus Kreditkarte, Alex Muster"
# date, value date, shop and place, category, amount in francs, before conversion
ROWS = [
    ("2026-01-16", "2026-01-17", "Muster Lebensmittel, Beispielstadt CH", "Lebensmittel", D("85.40"), None),
    ("2026-01-16", "2026-01-17", "Café Zürich, Zürich CH", "Restaurant", D("4.50"), None),
    ("2026-01-16", "2026-01-17", "Café Zürich, Zürich CH", "Restaurant", D("4.50"), None),
    ("2026-01-20", "2026-01-21", "Librairie Exemple, Lyon FR", "Bücher", D("47.55"), (D("50.00"), "EUR")),
    ("2026-01-25", "2026-01-25", "Möbel Muster AG, Bern CH", "Möbel", D("1234.05"), None),
    ("2026-01-28", "2026-01-29", "Muster Lebensmittel, Beispielstadt CH", "Lebensmittel", D("-12.30"), None),
    ("2026-02-12", "2026-02-13", "Example Software, Example City US", "Computersoftware", D("19.20"), (D("21.62"), "USD")),
]
BEFORE, PAID = D("1310.00"), D("1310.00")


def day(iso, year=2):
    return f"{iso[8:]}.{iso[5:7]}.{iso[:4][-year:]}"


def money(a):
    return f"{abs(a):,.2f}".replace(",", "'")


class Page:
    def __init__(self):
        self.parts = []

    def text(self, x, y, text):
        raw = text.encode("cp1252").replace(b"\\", b"\\\\").replace(b"(", b"\\(").replace(b")", b"\\)")
        self.parts.append(b"BT /F %d Tf %.1f %.1f Td (%s) Tj ET" % (SIZE, x, y, raw))

    def right(self, x, y, text):
        self.text(x - sum(WIDTH.get(c, 556) for c in text) * SIZE / 1000, y, text)

    def total(self, y, a):
        self.right(571, y, money(a))
        if a < 0:
            self.text(574.5, y, "-")

    def titles(self, y):
        for x, text in ((67, "Datum"), (101, "Valuta"), (135, "Details"), (402, "Währung"), (495, "Betrag"), (527, "Betrag in CHF")):
            self.text(x, y, text)

    def row(self, y, r):
        date, value, shop, category, amount, original = r
        self.text(67, y, day(date))
        self.text(101, y, day(value))
        self.text(135, y, shop)
        self.total(y, amount)
        self.text(135, y - 10, category)
        if original:
            self.text(405, y, original[1])
            self.right(514, y, money(original[0]))
            self.text(135, y - 20, f"Umrechnungskurs {amount / original[0]:.7f} vom {day(date)}")
            self.text(405, y - 20, "CHF")
            self.right(514, y - 20, money(amount))
        return y - (36 if original else 26)

    def footer(self, number):
        self.text(67, 39.8, f"Seite {number}/3")
        self.text(388, 39.8, "Einzug der Forderung durch")
        self.text(388, 29.2, "Viseca Payment Services SA")


def pdf(pages):
    count = len(pages)
    objects = [b"<</Type/Catalog/Pages 2 0 R>>",
               b"<</Type/Pages/Count %d/Kids[%s]>>" % (count, b" ".join(b"%d 0 R" % (4 + 2 * i) for i in range(count))),
               b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>"]
    for i, p in enumerate(pages):
        content = b"\n".join(p.parts)
        objects.append(b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Resources<</Font<</F 3 0 R>>>>/Contents %d 0 R>>" % (5 + 2 * i))
        objects.append(b"<</Length %d>>stream\n%s\nendstream" % (len(content), content))
    out, places = b"%PDF-1.4\n", []
    for i, o in enumerate(objects):
        places.append(len(out))
        out += b"%d 0 obj\n%s\nendobj\n" % (i + 1, o)
    start = len(out)
    out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objects) + 1) + b"".join(b"%010d 00000 n \n" % x for x in places)
    return out + b"trailer <</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n" % (len(objects) + 1, start)


spent = sum(r[4] for r in ROWS)
due = BEFORE - PAID + spent

one = Page()
one.text(388, 750, "Migros Bank AG")
one.text(67, 620, "Alex Muster")
for i, (label, content) in enumerate((("Abrechnung vom", "14.02.2026"), ("Globallimite", "CHF 5'000"), ("Zahlbar bis", "06.03.2026"),
                                      ("Kartenkontonummer", "9999 9999 9999 9999"), ("Kontoinhaber", "Alex Muster"),
                                      ("Fälliger Betrag", money(due)), ("Fälliger Mindestzahlungsbetrag", "50.00"))):
    one.text(388, 530 - 12 * i, label)
    one.text(520, 530 - 12 * i, content)
one.titles(430)
one.text(101, 410, "14.01.26")
one.text(135, 410, "Totalbetrag letzte Abrechnung")
one.total(410, BEFORE)
one.text(67, 394, day("2026-01-17"))
one.text(101, 394, day("2026-01-16"))
one.text(135, 394, "Ihre Zahlung - Danke")
one.total(394, -PAID)
one.text(67, 376, CARD)
one.text(67, 364, "Kartenlimite CHF 5'000")
y = 346
for r in ROWS[:4]:
    y = one.row(y, r)
part = sum(r[4] for r in ROWS[:4])
one.text(135, y, "Zwischensumme Karte")
one.total(y, part)
one.text(135, y - 14, "Zwischensumme Total")
one.total(y - 14, BEFORE - PAID + part)
one.footer(1)

two = Page()
two.titles(760)
two.text(135, 740, "Übertrag Total")
two.total(740, BEFORE - PAID + part)
two.text(67, 724, CARD)
two.text(135, 708, "Übertrag Karte")
two.total(708, part)
y = 690
for r in ROWS[4:]:
    y = two.row(y, r)
for label, a in (("Total Karte Cumulus Kreditkarte 9999 99XX XXXX 1234", spent), ("Total Rechnungsbetrag zu unseren Gunsten", due),
                 ("Fälliger Mindestzahlungsbetrag", D("50.00"))):
    two.text(135, y, label)
    two.total(y, a)
    y -= 16
two.footer(2)

three = Page()
three.text(67, 760, "Bitte prüfen Sie die Abrechnung innert 30 Tagen. Zinsen 99.99")
three.footer(3)
(HERE / "cumulus.pdf").write_bytes(pdf([one, two, three]))

rows = [{"booked": "2026-01-16", "amount": f"{PAID:.2f}", "counterparty": "", "text": "Ihre Zahlung - Danke, 17.01.26", "original": ""}]
for date, value, shop, category, amount, original in ROWS:
    rows.append({"booked": value, "amount": f"{-amount:.2f}", "counterparty": shop.rsplit(", ", 1)[0],
                 "text": ", ".join([shop] + ([day(date)] if date != value else []) + [category]),
                 "original": f"{-original[0]:.2f} {original[1]}" if original else ""})
(HERE / "cumulus.json").write_text(json.dumps({"opening": f"{-BEFORE:.2f}", "closing": f"{-due:.2f}", "rows": rows},
                                              indent=2, ensure_ascii=False) + "\n", "utf-8")
