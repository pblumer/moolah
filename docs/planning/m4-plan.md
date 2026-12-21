# M4 implementation plan

Status: approved by the product owner on 2026-12-20, together with [ADR-0014](../adr/0014-forecast-scenarios-goals.md). Scope is work package M4 of the [beta program](beta-program.md).

## Outcome

During the year, a person sees how it will probably end, whether an account will fall too low on the way, and how much of the money is already meant for bills and goals. They can try out changes without touching the ledger or the budget. The program points out unusual transactions and says why.

## Delivery order

Eight narrow PRs. Each leaves `main` usable.

| PR | Content | Depends on |
| --- | --- | --- |
| M4.1 | How the year will end, by category | ADR-0014 accepted |
| M4.2 | Regular transfers, card payments and the balance of each account | M4.1 |
| M4.3 | Reserves for bills that are not monthly | M4.2 |
| M4.4 | Unusual transactions | - |
| M4.5 | Scenarios | M4.2 |
| M4.6 | Saving goals | M4.3 |
| M4.7 | Trends, and forecasts compared with what happened | M4.2 |
| M4.8 | Measurements and gate evidence | All |

### M4.1 - How the year will end

- Package `internal/forecast` with a pure calculation. It gets facts and settings and returns, for each category and month, what happened and what is expected.
- Both calculations beside the plan: "as planned" and "as so far". Each number shows its parts.
- Until the end of the budget year, or the next twelve months.

Acceptance: expected values from a separate script for a year with and without a budget, in the middle of a month, with missing statements, overspent categories and a missing exchange rate. The same input gives the same result.

Done: `internal/forecast`, page in `web/src/forecast.ts`. `TestForecast` compares 13 invented situations with values that `testdata/forecast.py` calculated separately; `TestForecastInputs`, `TestForecastSources`, `TestForecastLeftOut` and `seeForecast` in the browser test check the rest.

Details that ADR-0014 left open:

- A month that has begun ends with what was planned, or with what happened plus the recurring payments that are still due, whichever is more. For months to come, a recurring payment is only added to the plan if its category has no line.
- If a recurring payment arrives in another month than the one in which it is due, the plan of both months moves with it. So rent that is paid a day early does not count twice.
- A past month is open if an account that is used regularly has no complete records for it. The person can say that nothing is missing. This choice is not stored.
- "As so far" leaves out the same one-off expenses and uses the same seasons as the proposal of the adopted budget, but always the regular accounts.

Limits: an unfinished month is not extrapolated, so early overspending shows only once it is above the plan. Transactions without a category and archived categories are not expected again; the page names them. A payment that is much too late is not recognized as the one that was due, as in M3.4. Real statements were not tried.

### M4.2 - Balance of each account

- Regular transfers between own accounts and the payment of card bills: suggested, confirmed, changed or entered by hand. Recurring payments get an account.
- The expected balance per account and for all together, with the lowest point and the day until which the account is recorded. A limit per account.

Acceptance: the changes of all accounts add up to the expected income and expenses; a card bill and a transfer count once; separate script for daily balances; browser test on a phone.

Done: regular transfers in `internal/recurring/transfer.go`, balances in `internal/forecast/balance.go`, pages in `web/src/balances.ts`, migration 0020. `TestBalances` compares 7 invented situations day by day with `testdata/balances.py` and checks that the accounts change by exactly what the forecast still expects. `TestBalancePayers`, `TestBalanceLimits`, `TestBalanceCurrencies`, `TestTransfers`, `TestRefusedTransfers` and `seeBalances` in the browser test check the rest. Every error that was introduced on purpose into the new code was found by a test.

Details that ADR-0014 left open:

- Both estimates of M4.1 give a balance. What is still expected in a month is its estimate less what happened. Recurring payments in it come on their day from the account that paid last; the rest is spread evenly over the days that are not recorded.
- The rest goes to the account that paid most of the category or movement in the last twelve months, counting subcategories, but only one in the currency of the forecast and not recorded beyond the month. Otherwise to the one that paid most of everything, then to the first bank, cash or card account. If an amount fits nowhere, the page names the category.
- A payment that is late or missing goes to the first day after the records of its account, as long as its month is open.
- Regular transfers and card bills count from the first day of the current month, unless one of the transfers that settled them was recorded. A card bill pays what the card owed at the end of the month before, recorded or expected. Both sides of a transfer count once, so the total does not change.
- A card account has no limit unless somebody chooses one, because it is nearly always in debt. Bank and cash accounts warn below zero.
- The total begins on the first day on which no account is recorded, and converts each account with the rate of today.

Limits: within a month the balance is rough, so the lowest point before payday can be missed or exaggerated. Transfers and bills are only known if somebody confirms them; until then a savings account looks still. A bill is only one per card and month. Real statements were not tried.

### M4.3 - Reserves

- Per bill and in total: what to set aside each month and what should be there today, beside the actual day of payment.

Acceptance: a yearly bill appears once with its full amount in the balance and never also as a reserve; separate calculation for all intervals.

Done: `Known.Reserve` and `Service.Reserves` in `internal/recurring/reserve.go`, page in `web/src/reserves.ts`, no new table. `TestReserve` compares 649 cases for every interval, due days at the end of a month, payments on time, late, early or missing, with `testdata/reserves.py`. `TestReserves` checks that the yearly and the half-yearly bill change the balance only on their day, in full, and appear as reserves. The browser test opens the page on a phone. Every error that was introduced on purpose was found.

Details:

- Only confirmed expenses with an interval of two months or more. Income and monthly payments have no reserve.
- The amount is that of the payment, so the last one if it is newer than the decision. It is split into equal parts of whole cents; the first parts take the cents that are left.
- One part is due each month on the day of the payment, the last one on the next due day. A payment settles the due day closest to it, so one paid early starts the next period.
- If the last due day until today is not paid, but an earlier one was, the whole amount should be there and the page says that the payment is not recorded yet. A payment that was never recorded is not taken as late.
- Totals are added per currency, without conversion.

Limits: the page cannot know whether the money is really set aside. Statements that are imported late make a bill look unpaid. Two decisions about the same payment count twice.

### M4.4 - Unusual transactions

- The four kinds of the ADR with their reasons, a list, and a number on the overview. Mark as fine, or go to the transaction.

Acceptance: invented households with planted cases. Found, missed and false ones are counted and reported, not promised. The limits are chosen with other households than those that count.

Done: `internal/unusual`, migration 0021, page in `web/src/unusual.ts` and a number on the overview. `testdata/households.py` invents 30 households over two years: everyday shopping, a bakery paid the same amount several times a week, new web shops, varying bills, and planted cases in the last 90 days. The limits were chosen with the 10 households of the set "tune" and then not changed; the 20 of the set "count" give, from `testdata/report.txt`:

| Kind | Found | Missed | Pointed out for nothing |
| --- | --- | --- | --- |
| Far above the usual | 25 | 16 | 7 |
| Large, to someone new | 19 | 0 | 6 |
| Possibly twice | 14 | 4 | 0 |
| Recurring payment changed | 12 | 0 | 2 |
| Recurring payment missing | 12 | 0 | 0 |

Planted amounts far above the usual range from 2.5 to 10 times a single purchase, so many below the limit are missed on purpose. "For nothing" includes large purchases at a new shop, which the households made on purpose and which are exactly what the second kind points out. Duplicates at a bakery are missed, because it is often paid the same amount twice. These are invented households; real ones will differ. `TestRules`, `TestRecurringRules` and `TestUnusual` check the rules one by one, the reading from the ledger, the decisions and who may make them. Every error that was introduced on purpose was found, except two that change nothing: the second of a pair can never be above all earlier ones or new, and an account is never recorded beyond today.

Details:

- The ADR's fourth kind has two reasons, "changed" and "missing", which can be marked as fine separately.
- Far above the usual: at least four times the middle amount of the counterparty in two years and above all of its earlier ones, with at least three; without a counterparty, five times the category with at least six.
- Large, to someone new: no payment to the counterparty in two years, and more than twice the amount that 99% of the expenses of the year before were not above, without recurring payments, with at least 20.
- Possibly twice: same account, counterparty, category and amount within three days, unless that happened twice before with the counterparty.
- Changed: more than 10% outside the amounts of the last twelve payments. Missing: seven days after the due day, if the account that paid last is recorded until then.
- Only expenses; a transfer, refund or income is never pointed out. A finding is marked as fine for its kind; if the same transaction is found for another reason, it shows again.

The search reads two years and the recurring payments each time; with 100,000 entries it may take up to one second (measured), and the overview shows its number when it is ready.

Limits: the rules know nothing about a counterparty that is written differently in two statements. A late statement can hide a missing payment, and a confirmed payment that is entered by hand without payments is never reported as missing.

### M4.5 - Scenarios

- Create, change, copy and delete; compare with the forecast by month, year end and lowest balance; make a budget draft of it.

Acceptance: ledger, budgets and recurring payments are the same before and after, byte by byte; the difference of both results equals the sum of the changes, calculated separately.

Done: `internal/forecast/scenario.go`, migration 0022, routes under `/scenarios` and the pages in `web/src/scenarios.ts`, linked from the forecast and the budgets. `TestScenario` adds a scenario with a one-off amount, a regular amount, a recurring payment that becomes dearer, another salary and an amount after the twelve months. It compares the tables of the ledger, budgets, recurring payments, transfers and limits before and after adding, comparing, changing, copying and deleting: they are the same, row by row. In each month, what is left changes by exactly the amounts calculated by hand in the test, and the balance of all accounts at the end by their sum. Without the scenario, the result equals the forecast.

Details:

- Four kinds of change: an amount once; an amount each month from one month to another; another whole amount of a category from one month on, never less than what already happened in a month; another amount, or an end, for a confirmed recurring payment. Amounts are in the currency of the space and go in the direction of the category; a negative one means less.
- Changes apply only to months that are still open, like every estimate. Both estimates, as planned and as so far, are compared; the balance is that of all accounts together.
- Both results are calculated from the same facts, which are read once.
- The draft starts a new revision of the budget in force for the twelve months and adds what the scenario changes as planned, never below zero. Somebody still has to adopt it. It fails while the budget already has a draft.
- Viewers see and compare; reviewers, editors and owners create, change, delete and make drafts, as decided.

The comparison calculates the forecast and the balances twice; with 100,000 entries its limit is two seconds, like the forecast (measured).

Limits: a payment in another currency than the space keeps its amount. A change to a category that has a main category with a budget line goes to that line. A copy starts with the changes on the page, not with what is stored.

### M4.6 - Saving goals

- Goals with a whole account or with assigned amounts, progress, amount per month, and what is left of the money after reserves and goals.

Acceptance: assigning changes no balance, expense or net worth; amounts assigned twice are refused or named; browser test in both languages.

Done: `internal/goal`, migration 0023, routes under `/goals` and the pages in `web/src/goals.ts`, linked from the budgets. `TestGoal` adds goals with a whole account and with amounts by hand, changes and deletes them, and compares the tables of the ledger, budgets and recurring payments row by row, the net worth and the month with its expenses before and after: all the same. A second goal on the same whole account, an assigned amount from an account that counts as a whole, and a whole account that has amounts assigned are refused (`goal_account_taken`), also by the database. More assigned than an account has is named with both amounts. The browser test adds a goal by hand on a phone in both languages and checks that no balance changed.

Details:

- A goal has a name, an amount, a currency and, if wanted, a day. It counts a bank or cash account in its currency, or amounts of such accounts; never a card.
- Saved is the balance at the end of today, or what is assigned. Missing never goes below zero. Per month is what is missing divided by the months until the month of the day, at least one, rounded up to the cent, so that the months reach the goal.
- What is left of the money: the balance of all bank, cash and card accounts in the currency of the space, less what should be set aside today for bills that are not monthly (M4.3), less what goals count. Accounts in other currencies are named, not converted.
- Whether the forecast leaves that much: the average of what is left in the open months of the twelve from this one, as planned if possible, else as so far, compared with what all goals need per month.
- Everybody sees goals; owners and editors change them, as decided. Each change is audited.

The overview reads the balances, the reserves and the forecast; its limit is two seconds like the forecast (measured).

Limits: a goal in another currency than the space is not in the totals. The forecast's average already contains bills in the month they are due, so it can look better or worse in a single month than the reserves suggest.

### M4.7 - Trends and kept forecasts

- A category, or all income and expenses, over the last two years, with the same month of the year before.
- Keep a forecast and compare it later with what happened.

Acceptance: sums agree with the monthly reports; a kept forecast does not change when transactions or the program change.

Done: `Trend` in `internal/forecast/trend.go`, keeping and comparing in `internal/forecast/kept.go`, migration 0024, pages in `web/src/trends.ts` and `web/src/kept.ts`. `TestTrend` compares every month and the month a year before with the monthly report, including subcategories, a month without a rate and categories of other spaces. `TestKeptForecast` keeps a forecast, adds transactions, a new category and a new budget revision, and checks that the stored text stays byte for byte the same; it also reads a kept forecast written by hand in the first format, as an older program would have. The browser test checks the trend against the monthly reports and keeps a forecast on a phone.

Details:

- A trend has 24 months up to the current one, each beside the same month a year before, and the twelve months before the current one beside the twelve before them. Only the amounts of the monthly reports in the currency of the space; no average and no line through the months. A category includes its subcategories. The current month is marked as not over.
- Keeping calculates the forecast on the server with the day of the server, so that nobody keeps a forecast that knew what came after. It is written with a format number, the version of the program, the method, the settings, the months, all rows and totals, and the accounts that decide whether a month is complete. It is never calculated again; a later program reads each older format. Without the explanation of what is usual and without the due payments, to keep it small. At most 120 per space.
- The comparison counts months that were open when the forecast was kept and are over and recorded completely now. A person can say that nothing is missing, as in the forecast. What happened comes from the monthly reports in the currency of the forecast; a main category stands for its subcategories as in the forecast, and categories that the forecast did not have get their own line.
- Everybody sees trends and kept forecasts; owners and editors keep and delete them, as decided. Each is audited.

Limits: a trend in another currency than that of the space is not possible. Late statements change what happened in a month, and therefore the comparison; the kept forecast itself does not change. The difference is shown in money, not in percent, because a percent of a small category says little.

### M4.8 - Measurements and gate evidence

With 100,000 entries on the CI runner: forecast within 2 seconds, comparison of a scenario within 3 seconds, unusual transactions within 1 second. How far the forecasts are from the actual year is measured in invented households and reported. Updated threat model, user texts and export where useful.

Done: `TestAccuracy` in `internal/storage/sqlite/accuracy_test.go`, `make accuracy`, a text on the forecast page about what a forecast cannot know, and the evidence below.

How far the forecasts were from the year: five invented households pay and earn for three years. At the turn of the third year, each adopts the budget proposal as it is. Forecasts are kept on 1 February, 1 May, 1 September and 1 November, and compared with what happened in the rest of the year. Each household lives through its year eight times with different chance; the table has the middle miss and, in brackets, the largest. A miss of income and expenses is in percent of what happened in the whole year, because the forecast says how the year will end; what is left is in francs.

| Household | Kept on | Months | Expenses as planned | Expenses as so far | Income as planned | Income as so far | Left as planned (CHF) | Left as so far (CHF) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| steady | 2096-02-01 | 11 | 0.7 % (2.0 %) | 0.7 % (2.0 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 256 (715) | 256 (715) |
| steady | 2096-05-01 | 8 | 0.4 % (1.4 %) | 0.5 % (1.4 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 148 (502) | 171 (502) |
| steady | 2096-09-01 | 4 | 0.5 % (0.8 %) | 0.3 % (0.8 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 195 (290) | 122 (290) |
| steady | 2096-11-01 | 2 | 0.2 % (0.4 %) | 0.2 % (0.2 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 86 (129) | 64 (89) |
| seasonal | 2096-02-01 | 11 | 1.1 % (2.4 %) | 1.1 % (2.4 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 482 (1053) | 482 (1053) |
| seasonal | 2096-05-01 | 8 | 1.1 % (2.9 %) | 1.3 % (2.7 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 472 (1278) | 552 (1198) |
| seasonal | 2096-09-01 | 4 | 0.4 % (1.3 %) | 0.3 % (1.5 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 156 (555) | 120 (635) |
| seasonal | 2096-11-01 | 2 | 0.2 % (1.2 %) | 0.1 % (1.3 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 74 (491) | 64 (531) |
| rising | 2096-02-01 | 11 | 7.4 % (7.7 %) | 7.4 % (7.8 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 2924 (3087) | 2924 (3121) |
| rising | 2096-05-01 | 8 | 6.6 % (6.6 %) | 6.1 % (6.6 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 2617 (2651) | 2422 (2651) |
| rising | 2096-09-01 | 4 | 3.2 % (3.9 %) | 2.5 % (3.2 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 1282 (1553) | 1002 (1273) |
| rising | 2096-11-01 | 2 | 1.5 % (1.8 %) | 1.1 % (1.3 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 613 (733) | 453 (517) |
| self-employed | 2096-02-01 | 11 | 0.9 % (1.6 %) | 1.1 % (1.6 %) | 17.1 % (86.2 %) | 23.2 % (85.3 %) | 9677 (33151) | 11893 (30841) |
| self-employed | 2096-05-01 | 8 | 0.9 % (1.6 %) | 1.1 % (1.6 %) | 23.4 % (71.3 %) | 26.1 % (75.0 %) | 14687 (25186) | 15102 (26546) |
| self-employed | 2096-09-01 | 4 | 2.4 % (3.0 %) | 2.6 % (3.1 %) | 18.3 % (53.5 %) | 18.8 % (49.1 %) | 8760 (21856) | 9219 (21136) |
| self-employed | 2096-11-01 | 2 | 1.1 % (1.4 %) | 1.1 % (1.4 %) | 13.8 % (28.8 %) | 7.4 % (26.5 %) | 5794 (10975) | 5478 (11955) |
| one-offs | 2096-02-01 | 11 | 3.0 % (5.7 %) | 3.3 % (5.7 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 1212 (2356) | 1322 (2351) |
| one-offs | 2096-05-01 | 8 | 4.5 % (7.4 %) | 4.7 % (7.6 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 1818 (3095) | 1898 (3175) |
| one-offs | 2096-09-01 | 4 | 2.4 % (3.8 %) | 3.9 % (4.8 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 938 (1513) | 1609 (1913) |
| one-offs | 2096-11-01 | 2 | 1.3 % (1.9 %) | 1.3 % (1.6 %) | 0.0 % (0.0 %) | 0.0 % (0.0 %) | 498 (737) | 528 (637) |

- **steady**: salary, rent, insurance, phone every month; groceries and leisure vary.
- **seasonal**: also heating in winter, holidays in July, gifts and a thirteenth salary in December. The person chooses that these lines follow the last two years.
- **rising**: from April of the third year a dearer flat and dearer groceries, which nobody put into the plan.
- **self-employed**: none to three invoices a month of varying size, and taxes every quarter.
- **one-offs**: a large repair in each year, in a different month. The proposal keeps the earlier ones in the average, because nobody left them out.

What it shows: regular households are within a few percent of their year, and later forecasts are closer. A change that is not planned, like the new flat, stays wrong until the person changes the plan; "as so far" catches up only slowly, because it averages two years. Irregular income cannot be forecast: the middle miss is about a fifth of the year's income, the largest more than four fifths. Each household has a limit for the expenses (`limit` in the test), so a change that makes forecasts worse fails.

The test also checks that what happened, as the comparison of the kept forecast says, is exactly the sum of the invented payments of the compared months. Because the chance has fixed seeds, the table is the same on every computer.

Limits: one account in francs, no transfers, card bills, late statements, confirmed recurring payments or scenarios; the households are invented and simple. How far forecasts are from real years is not known yet. A person can measure it for their own data with kept forecasts.

## Exit gate evidence

All tests named here ran in CI run 50840690743 for PR #47, on Linux, macOS (arm64) and Windows (amd64), except the browser test and the measurements, which ran on Linux only. Their data is invented.

| Gate requirement | Evidence |
| --- | --- |
| Forecasts are reproducible from recorded assumptions and cutoff | `TestForecast` calculates 13 situations with a fixed day and compares them with `testdata/forecast.py`; `TestBalances` the same for 7 with `testdata/balances.py`. A kept forecast stores its settings, day, method and program version and stays byte for byte the same (`TestKeptForecast`); the server's own day is used for keeping |
| Changed inputs change the forecast | `TestForecastInputs` (new transactions, months called complete, recurring payments, a closed category, a payment without a rate), `TestForecastSources` (budgets in force and drafts, payments of other spaces), `TestBalancePayers`, `TestTransfers`; `TestScenario` checks that each change moves what is left by exactly its amount |
| A simulation never changes actual values | `TestScenario` and `TestGoal` compare the tables of the ledger, budgets, recurring payments, transfers and limits row by row before and after; the browser test checks the balances after adding a goal |
| Missing history and exchange rates are visible | `TestForecast` (incomplete months, a missing rate, skipped categories), `TestBalanceCurrencies`, `TestTrend` (a month without a rate), `TestKeptForecast` (incomplete months are not compared) |
| Unusual transactions are explained and can be dismissed | `TestHouseholds` in `internal/unusual` with 30 invented households (M4.4), `TestUnusual`, the browser test |
| Limits of accuracy are explained, no advice and no payments | `TestAccuracy` and the table in M4.8; each page with an estimate says it is no advice, the forecast page names what it cannot know; all texts were read again for M4.8. The code opens no outgoing connection (searched again for M4.8); a regular transfer or a goal posts and sends nothing (`TestTransfers`, `TestGoal`) |
| No access from other spaces or roles | `TestSpaceRoutes` for every route of M4, `TestScenario`, `TestGoal`, `TestKeptForecast` |

Measured on the CI runner with 100,000 entries (`make measure`, same run). The value is the middle one of five, and the one that counts for the limit:

| Task | Time | Limit |
| --- | --- | --- |
| Forecast of the year | 1115 ms | 2 s |
| Balances of all accounts | 1395 ms | 2 s |
| Comparison of a scenario | 1389 ms | 2 s |
| Saving goals | 1370 ms | 2 s |
| Trend of all income and expenses | 616 ms | 2 s |
| Kept forecast compared | 560 ms | 2 s |
| Unusual transactions | 442 ms | 1 s |
| Reserves | 250 ms | 300 ms |

The measurement calls the services directly, without HTTP and browser. The plan allowed 3 seconds for the comparison of a scenario; the test holds it to 2.

Limits that remain after M4:

- No real statements were tried for forecasts, balances, unusual transactions or goals. How far forecasts are from real years is not known; kept forecasts let a person find out.
- Forecasts continue the past and the plan; a change nobody planned and irregular income are not foreseen (see M4.8).
- Within a month, an expected balance is rough. Transfers and card bills count only when somebody confirms them.
- Unusual transactions look at 90 days and miss what is unusual only over a longer time.
- A goal or a trend in another currency than the space is not in the totals.

## Not in M4

- Probabilities, AI, messages by e-mail or push.
- Budgets over several years, investments, loans with interest.
- A common view of several spaces (M6). A goal and a forecast belong to one space.
- Agent access (M5).

## Risks

- **Old statements.** If an account is recorded until October, its forecast starts in October. The page shows the day and asks for newer statements.
- **Few confirmed payments.** Without them, "as so far" is an average, and the balance misses the large bills.
- **Cash.** Withdrawals are transfers. Without a regular one, a cash account would fall below zero; the page names this instead of warning.
- **Too many hints.** If most unusual transactions are fine, people stop looking. Better few kinds and high limits.

## Decided on 2026-12-20

| Decision | Result |
| --- | --- |
| ADR-0014 as a whole | Accepted |
| What is expected for the rest of the year | Two calculations side by side: as planned, and as so far |
| How a goal is filled | Whole account, or amounts assigned by hand; never a transaction |
| Who may do what | Reviewers prepare scenarios; owners and editors do the rest |
| Order | Forecast first, then unusual transactions, scenarios and goals |
