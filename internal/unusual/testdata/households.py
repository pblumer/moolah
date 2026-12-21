"""Invents households with planted unusual transactions, for TestHouseholds.

Run it in this folder: python3 households.py. It writes households.json.gz.
The limits in unusual.go were chosen with the households of the set "tune";
only those of the set "count" are reported. Everything is invented.
"""

import datetime
import gzip
import json
import math
import random

TODAY = datetime.date(2097, 6, 30)
START = TODAY - datetime.timedelta(days=760)
WINDOW = TODAY - datetime.timedelta(days=89)


def days():
    d = START
    while d <= TODAY:
        yield d
        d += datetime.timedelta(days=1)


def on(month_start, day):
    """A day of a month, or its last day."""
    for d in (day, 30, 29, 28):
        try:
            return month_start.replace(day=d)
        except ValueError:
            continue


def months():
    m = START.replace(day=1)
    while m <= TODAY:
        yield m
        m = (m + datetime.timedelta(days=32)).replace(day=1)


def household(name, part, seed):
    r = random.Random(seed)
    moves, known, planted, n = [], [], [], [0]

    def add(date, account, counterparty, category, minor, income=False):
        n[0] += 1
        one = {"id": f"{name}-{n[0]}", "date": str(date), "income": income, "account": account,
               "counterparty": counterparty, "category": category, "amount": max(1, int(minor))}
        moves.append(one)
        return one

    def money(median, spread):
        return round(median * math.exp(r.gauss(0, spread)) * 100)

    # Income, ignored by the search.
    for m in months():
        add(on(m, 25), "giro", "Employer", "Wages", 650000 + r.randrange(-5000, 5000), income=True)

    # Confirmed recurring payments: (party, category, interval, day, amount, wobble)
    contracts = [("Landlord", "Rent", 1, 1, r.choice([140000, 185000, 210000]), 0.0),
                 ("Phone", "Phone", 1, 12, r.choice([4900, 6500]), 0.04),
                 ("Stream", "Leisure", 1, 17, 1890, 0.0),
                 ("Insurer", "Insurance", 12, r.randint(3, 25), r.choice([84250, 120000]), 0.0),
                 ("Power", "Energy", 3, 20, r.choice([18000, 24000]), r.choice([0.05, 0.12]))]
    change_party = r.choice(["Landlord", "Phone", "Stream"]) if r.random() < 0.7 else None
    missing_party = r.choice(["Phone", "Stream", "Landlord"]) if r.random() < 0.6 else None
    for party, category, interval, day, amount, wobble in contracts:
        paid, base, first = [], amount, None
        for i, m in enumerate(months()):
            if i % interval:
                continue
            date = on(m, day) + datetime.timedelta(days=r.randint(-2, 2) if party != "Landlord" else 0)
            if date > TODAY:
                continue
            first = first or date
            value = base * math.exp(r.gauss(0, wobble)) if wobble else base
            if party == change_party and WINDOW + datetime.timedelta(days=20) <= date and base == amount:
                base = round(amount * r.uniform(1.2, 1.6))
                value = base
                kind_change = True
            else:
                kind_change = False
            if party == missing_party and WINDOW + datetime.timedelta(days=10) <= date <= TODAY - datetime.timedelta(days=20) \
                    and not any(p["kind"] == "missing" for p in planted):
                planted.append({"kind": "missing", "subject": f"{name}-{party}/{on(m, day)}"})
                continue
            one = add(date, "giro", party, category, value)
            paid.append(one["id"])
            if kind_change:
                planted.append({"kind": "changed", "subject": one["id"]})
        known.append({"id": f"{name}-{party}", "counterparty": party, "category": category, "interval": interval,
                      "due": str(on(START.replace(day=1), day)), "amount": amount, "payments": paid})

    # Everyday spending.
    shops = [f"Shop {i}" for i in range(r.randint(3, 5))]
    places = [f"Restaurant {i}" for i in range(r.randint(4, 8))]
    online = 0
    for d in days():
        for s in shops:
            if r.random() < 0.35:
                add(d, r.choice(["giro", "card"]), s, "Food", money(55, 0.5))
        if r.random() < 0.5:
            add(d, "card", "Bakery", "Food", r.choice([450, 450, 450, 680]))
        if r.random() < 0.07:
            add(d, "card", r.choice(places), "Eating out", money(70, 0.4))
        if r.random() < 0.05:
            online += 1
            add(d, "card", f"Web shop {online}", "Household", money(60, 0.7))
        if r.random() < 0.03:
            add(d, "card", r.choice(["Hardware", "Clothes", "Pharmacy"]), "Household", money(80, 0.6))
        if r.random() < 0.04:
            add(d, "giro", "", "Fees", money(8, 0.5))
        if r.random() < 0.02:
            add(d, "card", "", "Other", money(40, 0.8))
        if d.month == 11 and d.day == 28:
            add(d, "card", "Toy store", "Gifts", money(250, 0.4))

    # Planted cases, in the window or before it, which must not count.
    window = [m for m in moves if not m["income"] and str(WINDOW) <= m["date"]]
    for _ in range(r.randint(1, 3)):
        source = r.choice([m for m in window if m["counterparty"] in shops + places + ["Hardware", "Clothes", "Pharmacy"]])
        one = add(datetime.date.fromisoformat(source["date"]) + datetime.timedelta(days=r.randint(0, 20)), source["account"],
                  source["counterparty"], source["category"], source["amount"] * r.uniform(2.5, 10))
        if one["date"] <= str(TODAY):
            planted.append({"kind": "high", "subject": one["id"]})
        else:
            moves.pop()
    for _ in range(r.randint(0, 2)):
        date = WINDOW + datetime.timedelta(days=r.randint(0, 89))
        one = add(date, "card", r.choice(["Travel agency", "Electronics online", "Unknown merchant", "Jewellery"]) + f" {n[0]}",
                  r.choice(["Leisure", "Household"]), money(1200, 0.6))
        planted.append({"kind": "new", "subject": one["id"]})
    for _ in range(r.randint(0, 2)):
        source = r.choice(window)
        date = datetime.date.fromisoformat(source["date"]) + datetime.timedelta(days=r.randint(0, 2))
        if date <= TODAY:
            one = add(date, source["account"], source["counterparty"], source["category"], source["amount"])
            planted.append({"kind": "duplicate", "subject": one["id"]})
    # Before the window: never reported.
    old = r.choice([m for m in moves if not m["income"] and m["date"] < str(WINDOW - datetime.timedelta(days=30))])
    add(datetime.date.fromisoformat(old["date"]), old["account"], old["counterparty"], old["category"], old["amount"])
    # A large purchase that is fine, at a new place.
    if r.random() < 0.4:
        add(WINDOW + datetime.timedelta(days=r.randint(0, 89)), "giro", f"Furniture {seed}", "Household", money(1500, 0.3))

    moves.sort(key=lambda m: (m["date"], int(m["id"].rsplit("-", 1)[1])))
    last = {a: max(m["date"] for m in moves if m["account"] == a) for a in ("giro", "card")}
    return {"name": name, "set": part, "today": str(TODAY), "last_days": last, "movements": moves, "known": known, "planted": planted}


HOUSEHOLDS = [household(f"tune{i}", "tune", 100 + i) for i in range(10)] + [household(f"count{i}", "count", 900 + i) for i in range(20)]
# Movements as [id, date, income, account, counterparty, category, amount], and
# compressed with a fixed time, so that the same households give the same file.
for h in HOUSEHOLDS:
    h["movements"] = [[m["id"], m["date"], m["income"], m["account"], m["counterparty"], m["category"], m["amount"]] for m in h["movements"]]
content = ("[\n" + ",\n".join(json.dumps(h, separators=(",", ":")) for h in HOUSEHOLDS) + "\n]\n").encode()
with open("households.json.gz", "wb") as f:
    f.write(gzip.compress(content, 9, mtime=0))
print(sum(len(h["movements"]) for h in HOUSEHOLDS), "movements,", sum(len(h["planted"]) for h in HOUSEHOLDS), "planted")
