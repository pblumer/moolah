"""Calculates forecast.json: how a year will end, as planned and as so far. It
shares no code with the program on purpose, and follows the words of ADR-0014.

Amounts are in hundredths. Run it after a change: python3 forecast.py
"""
import collections
import json
import pathlib
import random

rng = random.Random(14)
PARENT = {"Rent": "House", "Energy": "House", "Phone": "House", "Market": "Food", "Restaurant": "Food"}
EXPENSES = ["House", "Rent", "Energy", "Food", "Market", "Restaurant", "Leisure", "Insurance", "Phone"]
INCOME = ["Wages"]
# What a person confirmed: category, months between two, day of the first one.
REPEATS = {
    "Landlord": ("Rent", 1, (2026, 1, 1), 150000),
    "Employer": ("Wages", 1, (2026, 1, 25), 620000),
    "Insurer": ("Insurance", 12, (2026, 11, 10), 90000),
    "Operator": ("Phone", 3, (2026, 2, 25), 12000),
}


def name(year, month):
    year, month = year + (month - 1) // 12, (month - 1) % 12 + 1
    return f"{year}-{month:02}"


def months_from(first, count):
    year, month = map(int, first.split("-"))
    return [name(year, month + i) for i in range(count)]


def due_in(party, month):
    """The day if the payment is due in this month. All days exist everywhere."""
    _, interval, (y, m, d), _ = REPEATS[party]
    year, at = map(int, month.split("-"))
    return f"{month}-{d:02}" if ((year - y) * 12 + at - m) % interval == 0 else None


# Two years until the middle of October 2027.
history = []
for month in months_from("2025-10", 25):
    for party, (category, _, _, amount) in REPEATS.items():
        day = due_in(party, month)
        if day and day <= "2027-10-17":
            history.append([day, category, amount, party])
    for day in (3, 9, 16, 28):
        history.append([f"{month}-{day:02}", "Market", rng.randint(9000, 19000), ""])
    for day in (12, 22):
        history.append([f"{month}-{day:02}", "Restaurant", rng.randint(2000, 9000), ""])
        history.append([f"{month}-{day:02}", "Energy", rng.randint(3000, 9000), ""])
    history.append([f"{month}-18", "Leisure", rng.randint(5000, 20000), ""])
history = sorted(h for h in history if h[0] <= "2027-10-17")

PLAN = {
    "Rent": [150000] * 12, "Energy": [20000] * 12, "Food": [70000] * 12, "Leisure": [10000] * 12,
    "Insurance": [0] * 10 + [90000, 0], "Wages": [620000] * 12,
}
JANUARY = "2027-01"


def moved(old_day, party, new_day):
    """The same payment on another day."""
    return lambda h: [new_day, *h[1:]] if h[0] == old_day and h[3] == party else h


SCENARIOS = [
    {"name": "a year with a budget", "plan": PLAN},
    {"name": "no budget", "plan": None},
    {"name": "a main category has the line", "plan": {**{k: v for k, v in PLAN.items() if k not in PARENT}, "House": [171000] * 12}},
    {"name": "more than planned", "plan": {**PLAN, "Food": [10000] * 12, "Leisure": [100] * 12, "Phone": [11000] * 12}},
    {"name": "no complete month", "plan": PLAN, "keep": lambda day: day >= "2027-09-02"},
    {"name": "neither of them", "plan": None, "keep": lambda day: day >= "2027-09-02"},
    {"name": "the last statements are missing", "plan": PLAN, "keep": lambda day: day <= "2027-08-20"},
    {"name": "a person knows better", "plan": PLAN, "keep": lambda day: day <= "2027-08-20", "complete": ["2027-08"]},
    {"name": "the next twelve months", "plan": PLAN, "first": "2027-10"},
    {"name": "the next twelve months without a budget", "plan": None, "first": "2027-10"},
    # Rent of November on the last days of October, wages of September in October
    {"name": "early and late payments", "plan": PLAN, "today": "2027-10-31", "extra": [["2027-10-31", "Rent", 150000, "Landlord"], ["2027-10-25", "Wages", 620000, "Employer"]],
     "change": moved("2027-09-25", "Employer", "2027-10-02")},
    {"name": "a late bill beside other expenses", "plan": {**{k: v for k, v in PLAN.items() if k not in PARENT}, "House": [171000] * 12}, "today": "2027-09-17",
     "keep": lambda day: day <= "2027-09-17", "change": moved("2027-08-25", "Operator", "2027-09-03")},
    {"name": "rent has not arrived", "plan": {**PLAN, "Rent": [140000] * 12}, "change": lambda h: None if h[0] == "2027-10-01" else h, "keep": lambda day: True},
]


def tens(total, n):
    """The average, rounded half up to ten francs, but never to nothing."""
    if total <= 0:
        return 0
    return max(1000, (2 * total + 1000 * n) // (2000 * n) * 1000)


def calculate(s):
    today = s.get("today", "2027-10-17")
    rows = [s["change"](h) if "change" in s else h for h in history] + s.get("extra", [])
    rows = sorted(h for h in rows if h and s.get("keep", lambda _: True)(h[0]))
    now, window = today[:7], months_from(s.get("first", JANUARY), 12)
    first, last = rows[0][0], rows[-1][0]
    recorded = {h[0][:7] for h in rows}
    past = [m for m in months_from("2024-10", 36)]  # until September 2027
    complete = [m for m in past if m in recorded and first <= f"{m}-01" and last >= f"{m}-{31 if m[5:] in ('01', '03', '05', '07', '08', '10', '12') else 28 if m[5:] == '02' else 30}"]
    newest = past.index(complete[-1]) if complete else 35
    used = [m for m in complete if past.index(m) > newest - 24]
    if len(used) < 24:
        year = [m for m in complete if past.index(m) > newest - 12]
        used = year if len(year) == 12 else used

    # What is usual: the average without recurring payments, and those when due
    usual = None
    if used:
        usual, sums = {}, collections.Counter()
        for day, category, amount, party in rows:
            if day[:7] in used:
                sums[category] += 0 if party else amount
        for category, total in sums.items():
            usual[category] = [tens(total, len(used))] * 12
        for party, (category, _, _, amount) in REPEATS.items():
            times = [amount if due_in(party, m) else 0 for m in window]
            if any(times):
                usual[category] = [a + b for a, b in zip(usual.get(category, [0] * 12), times)]
    plans = {m: {k: v[i] for k, v in s["plan"].items()} for i, m in enumerate(months_from(JANUARY, 12))} if s["plan"] else {}

    # Which due day each payment belongs to
    settled = {}
    for day, _, amount, party in rows:
        if party:
            number = lambda d: int(d[:4]) * 372 + int(d[5:7]) * 31 + int(d[8:])
            near = [due_in(party, m) for m in months_from(name(int(day[:4]), int(day[5:7]) - 2), 5) if due_in(party, m)]
            settled[party, min(near, key=lambda d: abs(number(d) - number(day)))] = day[:7]

    def whole(month, lines):
        """The month with what happened and what is still expected."""
        covers = lambda c: PARENT[c] if c not in lines and PARENT.get(c) in lines else c
        happened, extra, plan = collections.Counter(), collections.Counter(), dict(lines)
        for day, category, amount, _ in rows:
            if day[:7] == month:
                happened[covers(category)] += amount
        for party, (category, _, _, amount) in REPEATS.items():
            key, day = covers(category), due_in(party, month)
            if day and (party, day) not in settled and (month <= now or key not in lines):
                extra[key] += amount
            for (who, due), paid in settled.items():
                if who == party and key in plan and due[:7] != paid:
                    plan[key] += amount * ((paid == month) - (due[:7] == month))
        return {k: max(plan.get(k, 0), happened[k] + extra[k]) for k in {*plan, *happened, *extra}}

    lines = {k for p in plans.values() for k in p} | set(usual or {})
    show = lambda c: PARENT[c] if PARENT.get(c) in lines else c
    open_months = [m for m in window if m >= now or m not in complete and m not in s.get("complete", [])]
    can_plan = any(m in plans for m in open_months) and all(m in plans or usual for m in open_months)
    out = collections.defaultdict(lambda: {"happened": [0] * 12, "planned": [0] * 12, "usual": [0] * 12, "budget": [0] * 12})
    for i, m in enumerate(window):
        happened = collections.Counter()
        for day, category, amount, _ in rows:
            if day[:7] == m:
                happened[category] += amount
        normal = {k: v[i] for k, v in usual.items()} if usual else None
        for kind, result in (
            ("happened", happened), ("budget", plans.get(m, {})),
            ("planned", whole(m, plans.get(m, normal)) if can_plan and m in open_months else happened),
            ("usual", whole(m, normal) if usual and m in open_months else happened),
        ):
            for category, amount in result.items():
                out[show(category)][kind][i] += amount
    possible = {"happened": True, "planned": can_plan, "usual": bool(usual), "budget": all(m in plans for m in window)}
    return {
        "name": s["name"], "today": today, "first": s.get("first", ""), "complete": s.get("complete", []),
        "history": rows, "plan": s["plan"] and {k: [text(a) for a in v] for k, v in s["plan"].items()},
        "open": open_months, "months": window,
        "rows": {c: {k: [text(a) for a in v] for k, v in r.items() if possible[k]} for c, r in out.items()},
        "left": {k: text(sum(sum(r[k]) * (1 if c in INCOME else -1) for c, r in out.items())) for k in possible if possible[k]},
    }


def text(minor):
    return f"{'-' if minor < 0 else ''}{abs(minor) // 100}.{abs(minor) % 100:02}"


scenarios = [calculate(s) for s in SCENARIOS]
for s in scenarios:
    s["history"] = [[d, c, text(a), p] for d, c, a, p in s["history"]]
out = {
    "categories": [[c, PARENT.get(c, ""), "income" if c in INCOME else "expense"] for c in EXPENSES + INCOME],
    "repeats": [[p, c, i, f"{y}-{m:02}-{d:02}", text(a)] for p, (c, i, (y, m, d), a) in REPEATS.items()],
    "scenarios": scenarios,
}
pathlib.Path(__file__).with_suffix(".json").write_text(json.dumps(out, indent=None, sort_keys=True) + "\n")
