"""Calculates household.json. It shares no code with the program on purpose.

Amounts are cents. Run it after changing a step: python3 household.py
"""
import collections
import json
import pathlib

E, I, T, R = "expense", "income", "transfer", "refund"
# name of the transaction, kind, day, account, then the parts or the other account
steps = [
    ("o1", "opening", "2025-11-30", "Bank", 500000),
    ("o2", "opening", "2025-11-30", "Card", -32045),
    ("o3", "opening", "2025-11-30", "Cash", 8000),
    ("s1", I, "2025-12-23", "Bank", {"Salary": 612345}),
    ("e1", E, "2025-12-01", "Bank", {"Housing": 185000}),
    ("e2", E, "2025-12-05", "Card", {"Groceries": 8735, "Household": 2490}),
    ("e3", E, "2025-12-06", "Cash", {"Leisure": 2350}),
    ("t1", T, "2025-12-07", "Bank", "Cash", 20000),
    ("p1", T, "2025-12-10", "Bank", "Card", 32045),
    ("e4", E, "2025-12-13", "Card", {"Gifts and donations": 15990, "Clothing": 7995, "Groceries": 5}),
    ("e5", E, "2025-12-31", "Cash", {"Leisure": 4400, "Transport": 1120}),
    ("r1", R, "2026-01-03", "Card", {"Clothing": 7995}, "e4"),
    ("e6", E, "2026-01-02", "Bank", {"Housing": 185000}),
    ("e7", E, "2026-01-02", "Bank", {"Insurance": 43260, "Health": 38870}),
    ("p2", T, "2026-01-10", "Bank", "Card", 35215),
    ("e8", E, "2026-01-15", "Card", {"Groceries": 11111}),
    ("s2", I, "2026-01-23", "Bank", {"Salary": 612345, "Other": 5000}),
    ("i1", I, "2026-01-31", "Bank", {"Interest and dividends": 1}),
    ("e9", E, "2026-01-31", "Bank", {"Fees": 500}),
    # Corrections: another month, account, amount, split and opening balance.
    ("e5", E, "2026-01-01", "Cash", {"Leisure": 4400, "Transport": 1120}),
    ("e8", E, "2026-01-15", "Bank", {"Groceries": 11111}),
    ("s2", I, "2026-01-23", "Bank", {"Salary": 617345}),
    ("e7", E, "2026-01-02", "Bank", {"Insurance": 43260, "Health": 30000, "Other": 8870}),
    ("o3", "opening", "2025-11-30", "Cash", 9550),
    ("r2", R, "2026-01-20", "Cash", {"Groceries": 1235}, "e2"),
    ("r2", R, "2026-01-20", "Cash", {"Groceries": 1335}, "e2"),
    ("e9", "delete"),
    ("x1", E, "2026-01-30", "Cash", {"Other": 99999}),
    ("x1", "delete"),
]

final = {}
for name, *rest in steps:
    if rest == ["delete"]:
        del final[name]
    else:
        final[name] = rest

balances = collections.Counter()
months = {m: {"income": 0, "expenses": 0, "categories": collections.Counter()} for m in ("2025-11", "2025-12", "2026-01")}
at_new_year = collections.Counter()
for kind, day, account, what, *more in final.values():
    effect = collections.Counter()
    month = months[day[:7]]
    if kind == "opening":
        effect[account] = what
    elif kind == T:
        effect[account], effect[what] = -more[0], more[0]
    else:
        total = sum(what.values())
        effect[account] = -total if kind == E else total
        side = "income" if kind == I else "expenses"
        for category, cents in what.items():
            cents = -cents if kind == R else cents
            month[side] += cents
            month["categories"][side + "/" + category] += cents
    for name, cents in effect.items():
        balances[name] += cents
        if day < "2026-01-01":
            at_new_year[name] += cents


def text(cents):
    sign = "-" if cents < 0 else ""
    return f"{sign}{abs(cents) // 100}.{abs(cents) % 100:02d}"


def step(name, kind, day="", account="", what=None, *more):
    out = {"name": name, "kind": kind, "date": day, "account": account}
    if kind == "opening":
        out["amount"] = text(what)
    elif kind == T:
        out["to"], out["amount"] = what, text(more[0])
    elif kind != "delete":
        out["parts"] = [{"category": c, "amount": text(a)} for c, a in what.items()]
        if more:
            out["refunds"] = more[0]
    return out


result = {
    "steps": [step(*s) for s in steps],
    "balances": {k: text(v) for k, v in balances.items()},
    "balances_2025": {k: text(v) for k, v in at_new_year.items()},
    "months": {
        m: {"income": text(v["income"]), "expenses": text(v["expenses"]), "net": text(v["income"] - v["expenses"]),
            "categories": {k: text(c) for k, c in sorted(v["categories"].items()) if c}}
        for m, v in months.items()
    },
}
pathlib.Path(__file__).with_name("household.json").write_text(json.dumps(result, indent=1) + "\n")
