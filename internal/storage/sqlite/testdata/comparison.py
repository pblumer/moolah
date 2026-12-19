"""Calculates comparison.json: a budget from April and what really happened. It
shares no code with the program on purpose.

Amounts are in hundredths. Run it after a change: python3 comparison.py
"""
import collections
import json
import pathlib
import random
from fractions import Fraction

rng = random.Random(13)
MONTHS = [f"2026-{m:02}" for m in range(4, 13)] + [f"2027-{m:02}" for m in range(1, 4)]
# Subcategories name their main category.
CATEGORIES = {
    "Housing": ("expense", ""), "Energy": ("expense", "Housing"), "Repairs": ("expense", "Housing"),
    "Food": ("expense", ""), "Groceries": ("expense", "Food"), "Restaurant": ("expense", "Food"),
    "Leisure": ("expense", ""), "Car": ("expense", ""),
    "Salary": ("income", ""), "Interest": ("income", ""),
}
# Housing covers its subcategories. Of Food, only one subcategory has a line.
LINES = {
    "Housing": [185000] * 12,
    "Groceries": [60000 + 101 * i for i in range(12)],
    "Car": [0, 0, 90000] * 4,
    "Salary": [612345] * 11 + [900001],
    "sent": [40000] * 12,
}
CURRENCY = {"Bank": "CHF", "Card": "CHF", "Euro": "EUR", "Dollar": "USD"}
# Francs for one euro. There is none before May 10 and never one for dollars.
RATES = {"2026-05-10": "0.95", "2026-09-01": "0.9312", "2027-01-15": "1.004"}

steps = []


def day(month):
    return f"{month}-{rng.randint(1, 28):02}"


def add(kind, date, account, **more):
    steps.append({"kind": kind, "date": date, "account": account, **more})
    return len(steps) - 1


for i, month in enumerate(MONTHS):
    add("income", f"{month}-25", "Bank", parts={"Salary": 612345})
    add("expense", f"{month}-01", "Bank", parts={"Housing": 170000})
    if i % 3 == 0:
        add("expense", day(month), "Bank", parts={"Energy": rng.randint(5000, 30000), "Repairs": rng.randint(1, 9000)})
    for _ in range(3):
        add("expense", day(month), "Card", parts={"Groceries": rng.randint(2000, 25000), "Leisure": rng.randint(1, 5000)})
    add("expense", day(month), "Card", parts={"Restaurant": rng.randint(2000, 9999)})
    # Neither income nor expenses
    add("transfer", f"{month}-28", "Bank", to="Card", amount=rng.randint(10000, 90000))
    add("exchange", day(month), "Bank", to="Euro", amount=50000, to_amount=rng.randint(48000, 55000))
    for _ in range(3):
        add("expense", day(month), "Euro", parts={"Food": rng.randint(1, 5000), "Groceries": rng.randint(1, 5000)})
    add("income", day(month), "Euro", parts={"Interest": rng.randint(1, 99)})
    if i % 2:
        add("sent", day(month), "Bank", amount=rng.randint(30000, 60000))
    if i % 4 == 1:
        add("received", day(month), "Euro", amount=rng.randint(100, 9000))
    if i in (2, 7):
        add("expense", day(month), "Dollar", parts={"Leisure": rng.randint(100, 9000)})
# Refunds: in a later month, one of more than the month spent on it otherwise.
big = add("expense", "2026-06-10", "Card", parts={"Leisure": 250000, "Groceries": 1000})
add("refund", "2026-08-03", "Card", parts={"Leisure": 249999}, refunds=big)
# Outside of the budget
add("expense", "2026-03-31", "Bank", parts={"Groceries": 77777})
add("expense", "2027-04-01", "Bank", parts={"Groceries": 88888})


def francs(minor, account, date):
    currency = CURRENCY[account]
    if currency == "CHF":
        return minor
    known = [d for d in sorted(RATES) if d <= date] if currency == "EUR" else []
    if not known:
        return None
    exact = minor * Fraction(RATES[known[-1]])
    return int(exact + Fraction(1, 2)) if exact > 0 else -int(-exact + Fraction(1, 2))


def line_of(category):
    parent = CATEGORIES[category][1] if category in CATEGORIES else ""
    return parent if category not in LINES and parent in LINES else category


actual = collections.defaultdict(lambda: [0] * 12)
missing = collections.defaultdict(lambda: [0] * 12)
for s in steps:
    if s["date"][:7] not in MONTHS or s["kind"] in ("transfer", "exchange"):
        continue
    at = MONTHS.index(s["date"][:7])
    sign = -1 if s["kind"] == "refund" else 1
    parts = s["parts"] if "parts" in s else {s["kind"]: s["amount"]}
    for category, minor in parts.items():
        value = francs(sign * minor, s["account"], s["date"])
        if value is None:
            side = {"expense": "expenses"}.get(CATEGORIES[category][0], "income") if category in CATEGORIES else category
            missing[CURRENCY[s["account"]], side][at] += sign * minor
        else:
            actual[line_of(category)][at] += value


def text(minor):
    return f"{'-' if minor < 0 else ''}{abs(minor) // 100}.{abs(minor) % 100:02}"


def values(planned, real):
    return [text(planned), text(real), text(real - planned)]


months = {}
for i, month in enumerate(MONTHS):
    rows, totals = {}, collections.defaultdict(lambda: [0] * 4)
    for key in sorted(set(LINES) | set(actual)):
        planned = LINES.get(key, [0] * 12)
        numbers = [planned[i], actual[key][i], sum(planned[: i + 1]), sum(actual[key][: i + 1])]
        if key not in LINES and not any(actual[key][: i + 1]):
            continue
        rows[key] = {"budgeted": key in LINES, "month": values(*numbers[:2]), "to_date": values(*numbers[2:])}
        side = {"expense": "expenses"}.get(CATEGORIES[key][0], "income") if key in CATEGORIES else key
        for n, number in enumerate(numbers):
            totals[side][n] += number
            totals["left"][n] += number if side in ("income", "received") else -number
    for side in ("income", "expenses", "sent", "received", "left"):
        totals[side]
    lacking = {}
    for (currency, side), by_month in missing.items():
        if any(by_month[: i + 1]):
            lacking.setdefault(currency, {})[side] = [text(by_month[i]), text(sum(by_month[: i + 1]))]
    months[month] = {
        "rows": rows,
        "totals": {k: {"month": values(*v[:2]), "to_date": values(*v[2:])} for k, v in totals.items()},
        "missing": lacking,
    }

for s in steps:
    for key in ("amount", "to_amount"):
        if key in s:
            s[key] = text(s[key])
    if "parts" in s:
        s["parts"] = {k: text(v) for k, v in s["parts"].items()}
out = {
    "first": MONTHS[0], "accounts": CURRENCY, "rates": RATES,
    "categories": {k: {"type": t, "parent": p} for k, (t, p) in CATEGORIES.items()},
    "lines": {k: [text(a) for a in v] for k, v in LINES.items()},
    "steps": steps, "months": months,
}
pathlib.Path(__file__).with_suffix(".json").write_text(json.dumps(out, indent=1, sort_keys=True) + "\n")
