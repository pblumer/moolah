#!/usr/bin/env python3
"""Calculates the budget proposals that TestProposals expects.

It invents a household and applies the rules of ADR-0013 with fractions,
without looking at the Go code. Run it in this folder; it writes proposal.json.
"""

import json
import random
from fractions import Fraction as F

TODAY = "2026-01-15"  # in the past, so that decisions are newer than payments
FIRST = "2026-04"
RATE = F("0.95")
random.seed(7)


def month(number):
    return f"{number // 12}-{number % 12 + 1:02d}"


END = 2025 * 12 + 11  # December 2025
ALL = [END - 23 + i for i in range(24)]
PLANNED = [2026 * 12 + 3 + i for i in range(12)]


def cents(value):
    return f"{value:.2f}"


# Everything that happened in two years. Amounts are in the currency of the account.
history = []


def add(m, day, kind, category, amount, account="giro", party="", refunds=None):
    history.append({"date": f"{month(m)}-{day:02d}", "kind": kind, "category": category, "amount": cents(F(amount)),
                    "account": account, "party": party, "refunds": refunds})
    return len(history) - 1


for i, m in enumerate([*ALL, END + 1]):
    december = m % 12 == 11
    add(m, 1, "expense", "Rent", "1850", party="Landlord")
    if m > END:  # shows that nothing of December is missing
        add(m, 4, "expense", "Holidays", "3.33", "euro")
        continue
    add(m, 25, "income", "Wages", "6850", party="Employer")
    for _ in range(random.randint(4, 6)):
        add(m, random.randint(2, 28), "expense", "Food", F(random.randint(1500, 14000), 100))
    if i % 3 == 0:  # the subcategory must end up in the main category
        add(m, 12, "expense", "Market", F(random.randint(500, 3000), 100))
    add(m, 18, "expense", "Presents", F(60000 + 777 * (i // 12) if december else 3000 + 100 * (i % 12), 100))
    add(m, 4, "expense", "Holidays", F(random.randint(1000, 9000), 100), "euro")
    add(m, 9, "expense", "Phone", "3.90" if i < 12 else "4.10")
    if m % 12 == 2:
        add(m, 6, "expense", "Insurance", "842.50", party="Insurer")
    if i == 15:
        add(m, 20, "expense", "Insurance", "90", party="Other insurer")
    if i == 16:
        bought = add(m, 14, "expense", "Food", "120")
        add(m + 1, 2, "refund", "Food", "45.55", refunds=bought)
    if i == 21:
        sofa = add(m, 11, "expense", "Furniture", "3400")
        add(m + 1, 11, "refund", "Furniture", "150", refunds=sofa)
    if i == 22:
        add(m, 15, "expense", "Furniture", "49.90")
    if december:
        add(m, 31, "income", "Interest", "12.35", "savings")

REPEATS = [  # all confirmed by hand
    {"party": "Landlord", "category": "Rent", "interval": 1, "due": "2025-12-01", "amount": "1900"},
    {"party": "Insurer", "category": "Insurance", "interval": 12, "due": "2025-03-06", "amount": "850.25"},
]
PARENT = {"Market": "Food"}
INCOME = {"Wages", "Interest"}


def tens(value):
    """Half goes up, and something never becomes nothing."""
    return max(F((value / 10 + F(1, 2)).__floor__()) * 10, F(10)) if value > 0 else F(0)


def hundredths(value):
    return F((value * 100 + F(1, 2)).__floor__(), 100)


def scenario(name, months, left_out=False, season=(), gap=None):
    present = [m for m in months if m != gap]
    chosen = [m for m in present]
    values, large = {}, {}
    for index, one in enumerate(history):
        m = int(one["date"][:4]) * 12 + int(one["date"][5:7]) - 1
        if m not in chosen or one["account"] == "savings":
            continue
        amount = F(one["amount"])
        if one["account"] == "euro":
            amount = hundredths(amount * RATE)
        if one["kind"] == "refund":
            amount = -amount
        line = PARENT.get(one["category"], one["category"])
        root = index if one["refunds"] is None else one["refunds"]
        out = left_out and root == sofa
        paid = any(one["party"] == r["party"] for r in REPEATS)
        entry = values.setdefault(line, {"rest": {}, "all": {}, "out": F(0)})
        if out:
            entry["out"] += amount
        else:
            entry["all"][m] = entry["all"].get(m, F(0)) + amount
            if not paid:
                entry["rest"][m] = entry["rest"].get(m, F(0)) + amount
        if line not in INCOME and not paid:
            large.setdefault((line, root), F(0))
            large[line, root] += amount

    n = len(chosen)
    spent = sum(sum(v["all"].values()) for line, v in values.items() if line not in INCOME)
    one_offs = []
    for (line, root), amount in large.items():
        others = sum(values[line]["rest"].values()) - amount
        if left_out and root == sofa or amount > 0 and amount >= F(spent, n) / 10 and amount >= 3 * F(others, n):
            one_offs.append({"transaction": root, "amount": cents(amount), "left_out": left_out and root == sofa})
    one_offs.sort(key=lambda o: -F(o["amount"]))

    lines = {}
    for line in sorted({*values, *(r["category"] for r in REPEATS)}) if n else []:
        v = values.get(line, {"rest": {}, "all": {}, "out": F(0)})
        rest = sum(v["rest"].values())
        average = F(rest, n)
        plan = [tens(average)] * 12
        similar, trend = False, None
        if n == 24 and gap is None:
            years = [[v["rest"].get(m, F(0)) for m in months[k:k + 12]] for k in (0, 12)]
            sums = [sum(y) for y in years]
            if all(s > 0 for s in sums) and all(a >= 0 for y in years for a in y):
                shares = [[a / s for a in y] for y, s in zip(years, sums)]
                moved = sum(abs(a - b) for a, b in zip(*shares)) / 2
                similar = moved <= F(1, 5) and any(a >= F(1, 8) and b >= F(1, 8) for a, b in zip(*shares))
            if similar and line in season:
                plan = [tens((years[0][(m - months[0]) % 12] + years[1][(m - months[0]) % 12]) / 2) for m in PLANNED]
            before, recent = (sum(v["all"].get(m, F(0)) for m in months[k:k + 12]) for k in (0, 12))
            if before > 0 and abs(recent - before) >= before / 10:
                trend = [cents(before), cents(recent)]
        for r in REPEATS:
            if r["category"] == line:
                due = int(r["due"][:4]) * 12 + int(r["due"][5:7]) - 1
                plan = [a + (F(r["amount"]) if (m - due) % r["interval"] == 0 else 0) for a, m in zip(plan, PLANNED)]
        if sum(plan) > 0:
            lines[line] = {"amounts": [cents(a) for a in plan], "rest": cents(rest), "average": cents(hundredths(average)),
                           "left_out": cents(v["out"]), "season": similar, "seasonal": similar and line in season, "trend": trend}
    used = [month(m) for m in chosen]
    # What is recorded starts with the first month of the scenario.
    return {"name": name, "from": month(months[0]) if months else month(END + 1), "gap": month(gap) if gap else "", "left_out": left_out,
            "season": list(season), "months": used, "lines": lines, "one_offs": one_offs}


result = {
    "today": TODAY, "first": FIRST, "rate": str(float(RATE)), "repeats": REPEATS, "history": history,
    "scenarios": [
        scenario("nothing", []),
        scenario("three months", ALL[-3:]),
        scenario("three months without the sofa", ALL[-3:], left_out=True),
        scenario("twelve months", ALL[-12:], left_out=True, season=["Presents"]),
        scenario("two years", ALL),
        scenario("two years with a season", ALL, left_out=True, season=["Presents", "Food"]),
        scenario("a month is missing", ALL, left_out=True, season=["Presents"], gap=ALL[17]),
    ],
}
with open("proposal.json", "w", encoding="utf-8") as file:
    json.dump(result, file, indent=1)
    file.write("\n")
