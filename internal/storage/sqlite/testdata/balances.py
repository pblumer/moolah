"""Calculates balances.json: the expected balance of each account, day by day,
as planned. It shares no code with the program on purpose, and follows the
words of ADR-0014 and the M4 plan.

Amounts are in hundredths. Run it after a change: python3 balances.py
"""
import datetime
import json
import pathlib
import random

rng = random.Random(42)
ACCOUNTS = {"Giro": "bank", "Card": "card", "Savings": "bank"}
OPENING = {"Giro": 1000000, "Card": 0, "Savings": 2000000}
CATEGORIES = {"Rent": "expense", "Insurance": "expense", "Market": "expense", "Restaurant": "expense", "Wages": "income"}
# What a person confirmed: category, months between two, first day, amount.
REPEATS = {
    "Landlord": ("Rent", 1, "2025-10-01", 150000),
    "Employer": ("Wages", 1, "2025-10-25", 620000),
    "Insurer": ("Insurance", 12, "2025-11-10", 90000),
}
SAVING = 50000  # from Giro to Savings on the 26th; the card bill is paid from Giro on the 20th
PLAN = {"Rent": [150000] * 12, "Wages": [620000] * 12, "Insurance": [0] * 10 + [90000, 0], "Market": [60000] * 12, "Restaurant": [12000] * 12}


def day(text):
    return datetime.date.fromisoformat(text)


def months(first, count):
    y, m = map(int, first.split("-"))
    return [f"{y + (m - 1 + i) // 12}-{(m - 1 + i) % 12 + 1:02}" for i in range(count)]


def last_day(month):
    y, m = map(int, month.split("-"))
    return (datetime.date(y + m // 12, m % 12 + 1, 1) - datetime.timedelta(days=1)).isoformat()


# History: [date, kind, account, category or other account, amount, counterparty]
history = []
card_owed = 0
for month in months("2025-10", 25):
    for party, (category, interval, first, amount) in REPEATS.items():
        if (int(month[:4]) * 12 + int(month[5:]) - int(first[:4]) * 12 - int(first[5:7])) % interval == 0:
            history.append([f"{month}-{first[8:]}", "income" if category == "Wages" else "expense", "Giro", category, amount, party])
    if card_owed:
        history.append([f"{month}-20", "transfer", "Giro", "Card", card_owed, ""])
    card_owed = 0
    for d in (3, 9, 16, 28):
        amount = rng.randint(9000, 19000)
        history.append([f"{month}-{d:02}", "expense", "Card", "Market", amount, ""])
        card_owed += amount
    for d in (12, 22):
        history.append([f"{month}-{d:02}", "expense", "Giro", "Restaurant", rng.randint(2000, 9000), ""])
    history.append([f"{month}-26", "transfer", "Giro", "Savings", SAVING, ""])
history.sort(key=lambda h: (h[0], h[1], h[2], h[3]))


def moved(old, kind, new):
    """The same entry on another day."""
    return lambda h: [new, *h[1:]] if h[0] == old and h[1] == kind and h[3] != "Card" else h


SCENARIOS = [
    {"name": "a card statement is missing", "today": "2027-10-17", "until": {"Giro": "2027-10-15", "Card": "2027-10-05", "Savings": "2027-10-15"}},
    {"name": "the card is recorded until yesterday", "today": "2027-10-17", "until": {"Giro": "2027-10-15", "Card": "2027-10-16", "Savings": "2027-10-15"}},
    {"name": "a transfer was early", "today": "2027-10-24", "until": {"Giro": "2027-10-23", "Card": "2027-10-05", "Savings": "2027-10-23"},
     "change": moved("2027-10-26", "transfer", "2027-10-22")},
    {"name": "rent has not arrived", "today": "2027-10-17", "until": {"Giro": "2027-10-15", "Card": "2027-10-05", "Savings": "2027-10-15"},
     "change": lambda h: None if h[0] == "2027-10-01" and h[3] == "Rent" else h},
    {"name": "rent paid early", "today": "2027-10-17", "until": {"Giro": "2027-10-15", "Card": "2027-10-05", "Savings": "2027-10-15"},
     "change": lambda h: ["2027-09-29", *h[1:]] if h[0] == "2027-10-01" and h[3] == "Rent" else h},
    # September is open, and the account that pays restaurants is recorded beyond it.
    {"name": "the card ends on the 29th", "today": "2027-10-17", "until": {"Giro": "2027-10-15", "Card": "2027-09-29", "Savings": "2027-10-15"},
     "extra": [["2027-09-29", "expense", "Card", "Market", 1000, ""]]},
    {"name": "more than planned", "today": "2027-10-17", "until": {"Giro": "2027-10-15", "Card": "2027-10-05", "Savings": "2027-10-15"},
     "plan": {**PLAN, "Restaurant": [1000] * 12}},
]


def touches(h, account):
    return h[2] == account or h[1] == "transfer" and h[3] == account


def change(h, account):
    """What an entry does to the balance of an account."""
    if h[1] == "transfer":
        return -h[4] if h[2] == account else h[4]
    return h[4] if h[1] == "income" else -h[4]


def calculate(s):
    plan, today = s.get("plan", PLAN), s["today"]
    rows = [s["change"](h) if "change" in s else h for h in history]
    rows = [h for h in rows if h] + s.get("extra", [])
    rows = [h for h in rows if all(h[0] <= s["until"][a] for a in ACCOUNTS if touches(h, a))]
    rows.sort(key=lambda h: (h[0], h[1], h[2], h[3]))
    year = months("2027-01", 12)
    start, end = day("2027-01-01"), day("2027-12-31")
    n = (end - start).days + 1
    index = lambda d: (day(d) - start).days
    recorded = {a: max(h[0] for h in rows if touches(h, a)) for a in ACCOUNTS}
    balance_at = lambda a, d: OPENING[a] + sum(change(h, a) for h in rows if touches(h, a) and h[0] <= d)
    first = {a: max(0, index(recorded[a]) + 1) for a in ACCOUNTS}
    delta = {a: [0] * n for a in ACCOUNTS}
    now = today[:7]
    # A past month is open if Giro or Card has no record after its end.
    open_months = [m for m in year if m >= now or any(recorded[a] < last_day(m) for a in ("Giro", "Card"))]

    # Who paid most of each category in the last year
    year_ago = (day(today) - datetime.timedelta(days=365)).isoformat()
    paid = {}
    for h in rows:
        if h[1] in ("expense", "income") and year_ago <= h[0] <= today:
            paid.setdefault(h[3], {}).setdefault(h[2], 0)
            paid[h[3]][h[2]] += h[4]
    ranked = lambda p: sorted(p, key=lambda a: (-p[a], list(ACCOUNTS).index(a)))
    everybody = {}
    for p in paid.values():
        for a, amount in p.items():
            everybody[a] = everybody.get(a, 0) + amount

    def payer(category, month):
        """The first that paid most and is not recorded until the end of the month."""
        candidates = ranked(paid.get(category, {})) + ranked(everybody) + [a for a in ACCOUNTS if ACCOUNTS[a] == "bank"] + ["Card"]
        for a in candidates:
            if first[a] <= index(last_day(month)):
                return a, max(index(f"{month}-01"), first[a])
        return candidates[0], first[candidates[0]]

    # A due day is paid by a payment of the counterparty within five days. The
    # plan moves with a payment into another month.
    moves = {}
    for party, (category, interval, first_day, amount) in REPEATS.items():
        for m in year:
            due = f"{m}-{first_day[8:]}"
            if (int(m[:4]) * 12 + int(m[5:]) - int(first_day[:4]) * 12 - int(first_day[5:7])) % interval:
                continue
            for h in rows:
                if h[5] == party and abs((day(h[0]) - day(due)).days) <= 5 and h[0][:7] != m:
                    moves[category, m] = moves.get((category, m), 0) - amount
                    if h[0][:7] in year:
                        moves[category, h[0][:7]] = moves.get((category, h[0][:7]), 0) + amount

    def dues(party, month):
        category, interval, first_day, amount = REPEATS[party]
        due = f"{month}-{first_day[8:]}"
        if (int(month[:4]) * 12 + int(month[5:]) - int(first_day[:4]) * 12 - int(first_day[5:7])) % interval:
            return None
        if any(h[5] == party and abs((day(h[0]) - day(due)).days) <= 5 for h in rows):
            return None
        return due

    for category in CATEGORIES:
        sign = 1 if CATEGORIES[category] == "income" else -1
        for m in open_months:
            i = year.index(m)
            happened = sum(h[4] for h in rows if h[3] == category and h[0][:7] == m)
            due = [(party, d) for party in REPEATS if REPEATS[party][0] == category for d in [dues(party, m)] if d]
            expected = sum(REPEATS[p][3] for p, _ in due)
            planned = plan[category][i] + moves.get((category, m), 0)
            whole = max(planned, happened + expected) if m <= now else planned
            rest = whole - happened
            for party, d in due:  # all of them were paid from Giro before
                delta["Giro"][max(index(d), first["Giro"])] += sign * REPEATS[party][3]
                rest -= REPEATS[party][3]
            if rest == 0:
                continue
            a, begin = payer(category, m)
            days = list(range(begin, max(begin, index(last_day(m))) + 1))
            q, r = divmod(abs(rest), len(days))
            for k, d in enumerate(days):
                part = q + (k < r)
                delta[a][d] += sign * (part if rest > 0 else -part)

    # Regular transfers and card bills from the current month on
    legs = {a: {} for a in ACCOUNTS}
    for m in open_months:
        for target, d in (("Savings", f"{m}-26"), ("Card", f"{m}-20")):
            if any(h[1] == "transfer" and h[3] == target and abs((day(h[0]) - day(d)).days) <= 5 for h in rows):
                continue
            for a, sign in (("Giro", -1), (target, 1)):
                legs[a].setdefault(max(index(d), first[a]), []).append((target, d, sign))
    balances = {a: [0] * n for a in ACCOUNTS}
    bills = {}
    running = {a: balance_at(a, recorded[a]) for a in ACCOUNTS}
    for d in range(n):
        for a in ACCOUNTS:  # in this order, like the accounts of the space
            if d < first[a]:
                balances[a][d] = running[a]
                continue
            for target, due, sign in legs[a].get(d, []):
                amount = SAVING
                if target == "Card":
                    if due not in bills:
                        before = (day(due[:7] + "-01") - datetime.timedelta(days=1)).isoformat()
                        owed = balances["Card"][index(before)] if index(before) >= first["Card"] else balance_at("Card", before)
                        bills[due] = max(0, -owed)
                    amount = bills[due]
                running[a] += sign * amount
            running[a] += delta[a][d]
            balances[a][d] = running[a]
    total_first = max(first.values())
    return {
        "name": s["name"], "today": today, "until": s["until"], "plan": {k: [text(a) for a in v] for k, v in plan.items()},
        "history": [[h[0], h[1], h[2], h[3], text(h[4]), h[5]] for h in rows],
        "accounts": {a: {"recorded": recorded[a], "start": text(balance_at(a, recorded[a])), "first": (start + datetime.timedelta(days=first[a])).isoformat(),
                         "days": [text(b) for b in balances[a][first[a]:]]} for a in ACCOUNTS},
        "total": {"first": (start + datetime.timedelta(days=total_first)).isoformat(),
                  "days": [text(sum(balances[a][d] for a in ACCOUNTS)) for d in range(total_first, n)]},
    }


def text(minor):
    return f"{'-' if minor < 0 else ''}{abs(minor) // 100}.{abs(minor) % 100:02}"


out = {
    "accounts": [[a, k, text(OPENING[a])] for a, k in ACCOUNTS.items()],
    "categories": [[c, t] for c, t in CATEGORIES.items()],
    "repeats": [[p, c, i, f, text(a)] for p, (c, i, f, a) in REPEATS.items()],
    "saving": text(SAVING),
    "scenarios": [calculate(s) for s in SCENARIOS],
}
pathlib.Path(__file__).with_suffix(".json").write_text(json.dumps(out, indent=None, sort_keys=True) + "\n")
