"""Writes the files of this directory. All names and payments are invented.

Needs Chromium, Ghostscript and qpdf. Run: python3 generate.py
"""
import json, os, re, subprocess, tempfile, zlib

here = os.path.dirname(os.path.abspath(__file__))
at = lambda name: os.path.join(here, name)
shops = ["Café Zürichsee, Thalwil", "Grünfeld Markt 12", "Bäckerei Überall", "Kino Écran", "Fiktiva Rail (Tickets)", "Office “Huhn & Söhne”", "Flaschenpfand"]
rows = []
for i in range(60):
    day, amount = 1 + i % 28, 730 + i * 1317
    text = f"{amount // 100:,}.{amount % 100:02}".replace(",", "'")
    rows.append([f"{day:02}.11.2026", f"{min(day + 2, 30):02}.11.2026", shops[i % 7], "" if i % 5 else f"EUR {amount // 110}.{amount % 100:02}", text + (" -" if i % 7 == 6 else "")])
json.dump(rows, open(at("expected.json"), "w"), ensure_ascii=False, indent=0)

def run(*args):
    subprocess.run(args, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

# From a browser: embedded subsets of fonts with a table for the texts
html = "<!doctype html><meta charset=utf-8><style>@page{size:A4;margin:2cm}body{font:9pt sans-serif}td,th{padding:3px 12px;text-align:left}td:nth-child(n+4){text-align:right}thead{display:table-header-group}</style><h1>Kartenabrechnung</h1><table><thead><tr><th>Datum<th>Valuta<th>Text<th>Fremdwährung<th>Betrag CHF</thead>" + "".join("<tr>" + "".join(f"<td>{c}" for c in r) for r in [[c.replace("&", "&amp;") for c in r] for r in rows]) + "</table>"
with tempfile.TemporaryDirectory() as d:
    open(d + "/a.html", "w").write(html)
    run("chromium", "--headless", "--disable-gpu", f"--user-data-dir={d}/p", "--no-pdf-header-footer", "--print-to-pdf=" + at("browser.pdf"), d + "/a.html")
run("gs", "-q", "-dBATCH", "-dNOPAUSE", "-sDEVICE=pdfwrite", "-dCompatibilityLevel=1.4", "-o", at("ghostscript.pdf"), at("browser.pdf"))
run("qpdf", "--object-streams=generate", "--linearize", at("browser.pdf"), at("objectstreams.pdf"))
run("qpdf", "--encrypt", "", "owner", "256", "--print=none", "--", at("browser.pdf"), at("restricted.pdf"))
run("qpdf", "--encrypt", "secret", "owner", "256", "--", at("browser.pdf"), at("password.pdf"))
run("qpdf", "--rotate=90", at("browser.pdf"), at("rotated.pdf"))
run("gs", "-q", "-dBATCH", "-dNOPAUSE", "-sDEVICE=pdfimage8", "-r60", "-o", at("scan.pdf"), at("browser.pdf"))
# Without the table for the texts, nobody can tell which letters are meant.
with tempfile.TemporaryDirectory() as d:
    run("qpdf", "--qdf", "--object-streams=disable", at("browser.pdf"), d + "/q.pdf")
    data = open(d + "/q.pdf", "rb").read()
    data = data.replace(b"/ToUnicode", b"/NoUnicode")
    open(d + "/r.pdf", "wb").write(data)
    run("qpdf", d + "/r.pdf", at("unreadable.pdf"))

def pdf(objects, name=None, trailer=b""):
    out, offsets = b"%PDF-1.7\n%\xe2\xe3\xcf\xd3\n", []
    for i, o in enumerate(objects, 1):
        offsets.append(len(out))
        out += b"%d 0 obj\n%s\nendobj\n" % (i, o)
    start = len(out)
    out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objects) + 1) + b"".join(b"%010d 00000 n \n" % o for o in offsets)
    out += b"trailer\n<</Size %d/Root 1 0 R%s>>\nstartxref\n%d\n%%%%EOF\n" % (len(objects) + 1, trailer, start)
    if name:
        open(at(name), "wb").write(out)
    return out

def stream(content, extra=b"", pack=True):
    if pack:
        content, extra = zlib.compress(content, 9), extra + b"/Filter/FlateDecode"
    return b"<</Length %d%s>>\nstream\n%s\nendstream" % (len(content), extra, content)

font = b"<</Type/Font/Subtype/Type1/BaseFont/Helvetica/Encoding/WinAnsiEncoding>>"
def simple(content, resources=b"", more=(), page=b"", name=None, **options):
    return pdf([b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R]/Count 1>>",
        b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F 5 0 R>>%s>>%s>>" % (resources, page),
        stream(content, **options), font, *more], name)

# By hand: a standard font that is not embedded, kerning and columns out of order
quote = lambda t: b"(" + re.sub(rb"([()\\])", rb"\\\1", t.encode("cp1252")) + b")"
content = b"BT /F 9 Tf\n"
for column, x in reversed(list(enumerate([50, 110, 170, 350, 450]))):
    for i, r in enumerate(rows):
        if r[column]:
            t = r[column]
            content += b"1 0 0 1 %d %d Tm [%s -20 %s] TJ\n" % (x, 800 - 12 * i, quote(t[:3]), quote(t[3:]))
simple(content + b"ET", name="standardfont.pdf")
simple(b"BT /F 9 Tf 1 0 0 1 50 700 Tm (Shown 10.00) Tj 3 Tr 1 0 0 1 50 650 Tm (Hidden 99.00) Tj ET", name="hidden.pdf")

form = lambda body, names: stream(body, b"/Type/XObject/Subtype/Form/BBox[0 0 595 842]/Matrix[1 0 0 1 0 -100]/Resources<</Font<</F 5 0 R>>/XObject<<%s>>>>" % names)
simple(b"BT /F 9 Tf 1 0 0 1 50 700 Tm (Page 10.00) Tj ET /A Do", b"/XObject<</A 6 0 R>>", [form(b"BT /F 9 Tf 1 0 0 1 50 700 Tm (Form 20.00) Tj ET /B Do", b"/B 7 0 R"), form(b"BT /F 9 Tf 1 0 0 1 50 700 Tm (Inner 30.00) Tj ET", b"")], name="forms.pdf")
simple(b"BT /F 9 Tf 1 0 0 1 50 700 Tm (Shown 10.00) Tj 1 1 1 rg 1 0 0 1 50 650 Tm (White 99.00) Tj 0 g 1 0 0 1 900 600 Tm (Outside 99.00) Tj ET", name="white.pdf")
simple(b"BT /F 9 Tf 0 1 -1 0 300 100 Tm (Turned 10.00) Tj ET", name="turned.pdf")

# Hostile files
os.makedirs(at("hostile"), exist_ok=True)
H = lambda name: "hostile/" + name
big = zlib.compress(b" " * (300 << 20), 9)
simple(b" " * (300 << 20), name=H("bomb.pdf"))
def raw(content, filters, name, more=()):
    return pdf([b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R]/Count 1>>", b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F 5 0 R>>>>>>",
        b"<</Length %d/Filter[%s]>>\nstream\n%s\nendstream" % (len(content), filters, content), font, *more], name)
raw(zlib.compress(big, 9), b"/FlateDecode/FlateDecode", H("bomb-twice.pdf"))
simple(b"BT /F 9 Tf " + b"(aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa) Tj " * 2_000_000 + b"ET", name=H("text-bomb.pdf"))
simple(b"[" * 5_000_000, name=H("nested-arrays.pdf"))
simple(b"BT /F 9 Tf <41424", name=H("open-hex.pdf"), pack=False)
simple(b"Q " * 1000 + b"BT (no font) Tj ET ) ] >> ' \"", name=H("unbalanced.pdf"))
simple(b"q " * 5_000_000, name=H("deep-states.pdf"))
form = lambda body, names: stream(body, b"/Type/XObject/Subtype/Form/BBox[0 0 595 842]/Resources<</Font<</F 5 0 R>>/XObject<<%s>>>>" % names)
simple(b"/A Do", b"/XObject<</A 6 0 R>>", [form(b"/A Do", b"/A 6 0 R")], name=H("form-loop.pdf"))
forms = [form(b"/A Do " * 10, b"/A %d 0 R" % (7 + i)) for i in range(12)] + [form(b"BT /F 9 Tf (x) Tj ET", b"")]
simple(b"/A Do", b"/XObject<</A 6 0 R>>", forms, name=H("form-tree.pdf"))
pdf([b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[2 0 R 2 0 R]/Count 2>>"], H("page-loop.pdf"))
pdf([b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R]/Count 2000000000>>", b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 9 9]>>"], H("many-pages.pdf"))
pdf([b"<</Type/Catalog/Pages 3 0 R>>", b"2 0 R", b"4 0 R", b"3 0 R"], H("reference-loop.pdf"))
open(at(H("huge-size.pdf")), "wb").write(simple(b"").replace(b"/Size 6", b"/Size 99999999999"))
open(at(H("huge-table.pdf")), "wb").write(simple(b"").replace(b"xref\n0 6", b"xref\n0 99999999999"))
x = stream(b"\0" * 64, b"/Type/XRef/Size 4000000000/Index[0 4000000000]/W[1 2000000000 2]/Root 1 0 R")
open(at(H("huge-index.pdf")), "wb").write(b"%PDF-1.7\n1 0 obj\n" + x + b"\nendobj\nstartxref\n9\n%%EOF\n")
open(at(H("previous-loop.pdf")), "wb").write(re.sub(rb"/Root 1 0 R", lambda m: b"/Root 1 0 R/Prev %d" % simple(b"").rfind(b"xref\n0"), simple(b"")))
cmap = b"begincmap 1 begincodespacerange <00000000> <ffffffff> endcodespacerange 1 beginbfrange <00000000> <ffffffff> <0041> endbfrange 1 begincidrange <00000000> <ffffffff> 0 endcidrange endcmap"
objects = [b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R]/Count 1>>", b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</Font<</F 5 0 R>>>>>>",
    stream(b"BT /F 9 Tf <0000000100000002> Tj ET"), b"<</Type/Font/Subtype/Type0/BaseFont/X/Encoding 6 0 R/ToUnicode 6 0 R/DescendantFonts[7 0 R]>>", stream(cmap, b"/Type/CMap/CMapName/X"),
    b"<</Type/Font/Subtype/CIDFontType2/BaseFont/X/CIDSystemInfo<</Registry(A)/Ordering(B)/Supplement 0>>/W[0 2000000000 500]/FontDescriptor<</Type/FontDescriptor/FontName/X/Flags 4/FontBBox[0 0 9 9]>>>>"]
pdf(objects, H("huge-ranges.pdf"))
pdf([b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R]/Count 1>>", b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 595 842]/Contents 4 0 R/Resources<</XObject<</A 5 0 R>>>>>>",
    stream(b"/A Do"), stream(b"", b"/Type/XObject/Subtype/Image/Width 2000000000/Height 2000000000/BitsPerComponent 8/ColorSpace/DeviceRGB")], H("huge-image.pdf"))
raw(zlib.compress(b"\x02" * 1000), b"/FlateDecode", H("predictor.pdf"))
