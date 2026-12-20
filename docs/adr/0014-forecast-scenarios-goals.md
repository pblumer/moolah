# ADR-0014 — Forecast, reserves, scenarios and saving goals

Date: 2026-12-20
Status: Accepted by the product owner on 2026-12-20. Builds on [ADR-0005](0005-annual-budget-and-import.md) and [ADR-0013](0013-annual-budget.md).

## Context

A person wants to know how the year will end, whether an account will run dry on the way, and what a change would mean. All of this is about numbers that do not exist yet. Three things can go wrong: an estimate gets mistaken for a fact, an estimate looks more exact than it is, or planned money counts twice.

Three facts shape the decision. Statements are imported late, so the ledger often ends weeks before today. Card purchases leave the bank account only when the bill is paid. And with one or two years of history, a probability such as "80% likely" would be invented.

## Decision

**General**
- Forecasts, reserves, scenarios and goals never create, change or delete a transaction and never change an adopted budget. They are stored apart from the ledger.
- Everything is calculated locally and without AI. The same data, settings, day and program version give the same result.
- Facts and estimates are told apart in words, not only by color. Every estimate shows where it comes from.

**What is expected in a month that is not over**

Two calculations stand side by side:

1. *As planned.* The adopted budget. What was already spent in the month counts, and the rest of the plan is still expected. If more than planned was spent, nothing more is expected in this category, but recurring payments that are still due are added.
2. *As so far.* The calculation of the proposal from ADR-0013: confirmed recurring payments in the months in which they are due, and the average of the complete months for everything else. One-off expenses that the person left out of the last proposal stay out.

- If there is no adopted budget for a month, only the second one is available. If there is no complete month, only the first one. Without both, there is no forecast.
- The two results are the range. No probabilities and no error bars.
- A past month that is not recorded completely counts as open, with the same rules as a month to come. It is never treated as a month without spending.

Example: groceries are planned with 600 a month. From January to September 5,900 were spent, in October 250 so far. As planned, the year ends with 5,900 + 600 + 600 + 600 = 7,700. As so far, the average is rounded to 660, and the year ends with 5,900 + 3 × 660 = 7,880. The plan was 7,200.

**Balance of an account**
- It starts with the recorded balance on the last day that is recorded for this account. This day is always shown.
- Recurring payments are expected on their day and from the account that paid last. Everything else is spread evenly over the rest of the month, on the account that paid most of this category in the last twelve months.
- People can enter regular transfers between own accounts, for example to a savings account, and say from which account and on which day a card bill is paid. Both are suggested from earlier transfers. A card bill is expected to be what the card owed at the end of the month before.
- If a balance is expected to fall below a limit (zero unless changed), the page says so with the day and what leads to it. This is information, not advice.
- Each account stays in its own currency. The view of all accounts converts with the last known rate and names what has none.

**Reserves**
- For every confirmed payment that comes less often than monthly, the page shows what would have to be set aside each month, and how much should be there today.
- This is a view beside the cash flow. A yearly bill still appears with its full amount on the day it is due.

**Scenarios**
- A scenario is a named list of changes to the forecast: a one-off amount, a regular amount from one month to another, another amount for a category, or another amount or end for a recurring payment.
- Only the changes are stored. Each time, they are applied to the current forecast, and both results are shown side by side.
- "Make a draft of it" is a separate step. It makes a budget draft, which somebody still has to adopt.

**Saving goals**
- A goal has a name, an amount, a currency and, if wanted, a day. It counts either the whole balance of one account or amounts that the person assigns by hand.
- Assigning is not a transaction and not an expense. An account cannot be used as a whole and by hand at the same time. If more is assigned than the account has, the page says so.
- The page shows what is missing, how much per month that is until the day, and whether the forecast leaves that much.

**Unusual transactions**
- Four kinds, each with its reason in numbers: an amount far above the usual one for the same counterparty or category, a large payment to a new counterparty, a possible duplicate, and a recurring payment that changed or did not arrive.
- Only transactions of the last 90 days are looked at. A person marks one as fine, and it does not come back for this reason. Nothing is blocked, changed or sent.

**Keeping a forecast**
- A person can keep a forecast with its day, settings and results. Later, the page compares it with what happened. This is the only honest statement about how good the forecasts are.

**Access**
- Everybody with access to a space sees forecasts and goals. Reviewers can prepare scenarios. Owners and editors change goals, regular transfers and limits, decide about unusual transactions and keep forecasts.

## Alternatives

- **Only one calculation.** Easier to read. But the plan alone hides that somebody spends more each month, and the past alone does not know about the planned holiday.
- **Statistical model with probabilities.** Needs several years of data, is hard to explain and looks more certain than it is.
- **Always start from today's balance.** Wrong as soon as statements are missing, and nobody would notice.
- **Goals as own accounts in the ledger.** Exact, but each assignment would be a transaction, and balances would no longer agree with the bank.
- **Scenarios as copies of all data.** Would become outdated with the next import.

## Consequences

- The forecast depends on confirmed recurring payments and recent statements. If they are missing, it says so and is of little use.
- The balance within a month is rough, because nobody knows on which day groceries are bought. The low point before payday can be missed or exaggerated.
- People have to learn two numbers instead of one. The page explains the difference in one sentence.
- Recurring payments need an account, which those entered by hand do not have yet.
