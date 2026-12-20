"""Calculates reserves without the Go code, for TestReserve.

Run it in this folder: python3 reserves.py. It writes reserves.json.
"""

import calendar
import datetime
import json


def date(text):
    return datetime.date.fromisoformat(text)


def due_days(due, interval, around):
    """The due days of a schedule within some years of a day."""
    day, start = due.day, due.year * 12 + due.month - 1
    out = []
    for months in range(around.year * 12 - 60, around.year * 12 + 60):
        if (months - start) % interval == 0:
            year, month = divmod(months, 12)
            out.append(datetime.date(year, month + 1, min(day, calendar.monthrange(year, month + 1)[1])))
    return out


def reserve(case):
    interval, due, today = case["interval"], date(case["due"]), date(case["today"])
    if interval < 2:
        return None
    days = due_days(due, interval, today)
    settled = {}
    for paid in map(date, case["paid"]):
        closest = min(days, key=lambda d: abs((d - paid).days))
        settled.setdefault(closest, paid)
    until = max(i for i, d in enumerate(days) if d <= today)
    late = days[until] not in settled and (days[until] == today or any(d in settled for d in days[:until]))
    nxt = until if late else next(i for i in range(until + 1, len(days)) if days[i] not in settled)
    previous = days[nxt - 1]
    # One part a month on the day of the payment, the last on the next due day.
    months = 0
    for d in due_days(due, 1, today):
        if previous < d <= today:
            months += 1
    months = min(months, interval)
    base, rest = divmod(case["amount"], interval)
    parts = [base + (1 if i < rest else 0) for i in range(interval)]
    return {"previous": str(previous), "next": str(days[nxt]), "monthly": parts[0], "months": months, "now": sum(parts[:months])}


def regular(due, interval, until, shift=0):
    """Payments on every due day until a day, moved by some days."""
    return [str(d + datetime.timedelta(days=shift)) for d in due_days(date(due), interval, date(until)) if date("2095-06-01") <= d <= date(until)]


CASES = [
    {"name": "monthly is no reserve", "interval": 1, "due": "2096-01-15", "amount": 5000, "today": "2097-03-01", "paid": regular("2096-01-15", 1, "2097-02-28")},
]
for interval in (2, 3, 6, 12):
    for due in ("2096-01-01", "2096-03-15", "2096-01-31"):
        for today in ("2097-03-01", "2097-03-15", "2097-03-14", "2097-04-30", "2097-05-30", "2097-06-30", "2097-07-30", "2097-12-31", "2098-01-31"):
            last = str(date(today) - datetime.timedelta(days=1))
            CASES += [
                {"name": f"{interval} months from {due}, paid on time, {today}", "interval": interval, "due": due, "amount": 120001, "today": today,
                 "paid": regular(due, interval, last)},
                {"name": f"{interval} months from {due}, paid until today, {today}", "interval": interval, "due": due, "amount": 99999, "today": today,
                 "paid": regular(due, interval, today, 0)},
                {"name": f"{interval} months from {due}, paid 4 days late, {today}", "interval": interval, "due": due, "amount": 7, "today": today,
                 "paid": [p for p in regular(due, interval, today, 4) if p <= today]},
                {"name": f"{interval} months from {due}, paid 6 days early, {today}", "interval": interval, "due": due, "amount": 240000, "today": today,
                 "paid": regular(due, interval, str(date(today) + datetime.timedelta(days=6)), -6)},
                {"name": f"{interval} months from {due}, the last one missing, {today}", "interval": interval, "due": due, "amount": 30000, "today": today,
                 "paid": regular(due, interval, last)[:-1]},
                {"name": f"{interval} months from {due}, nothing recorded, {today}", "interval": interval, "due": due, "amount": 30000, "today": today,
                 "paid": []},
            ]
for case in CASES:
    case["expected"] = reserve(case)
with open("reserves.json", "w") as f:
    f.write("[\n" + ",\n".join(json.dumps(c) for c in CASES) + "\n]\n")
print(len(CASES), "cases")
