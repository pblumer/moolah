# Development

Status: M2.6. The program has a setup assistant, an encrypted data directory with backup and restore, password sign-in and financial spaces, accounts and categories, and transactions with corrections, a monthly summary, movements between spaces, several currencies with exchange rates entered by hand, and notes, counterparties, tags and a search. A command describes the structure of statement files. CAMT.053 and CSV statements can be imported, reviewed, booked and undone; payments between own accounts are recognized, balances are compared, and rules suggest categories. Do not enter or import real financial data.

## Requirements

To build: Go (version in `go.mod`), Node.js 24 or later with npm, and make. The race detector also needs a C compiler. The finished executable needs none of these.

## Commands

| Command | Effect |
| --- | --- |
| `make build` | Compile the frontend and build `bin/moolah` |
| `./bin/moolah` | Start on `http://127.0.0.1:7420/`; the first time, open the setup link it shows; stop with Ctrl+C |
| `./bin/moolah init` | Create the encrypted data directory in the terminal instead |
| `./bin/moolah serve --port 0` | Start on a free port and print the address |
| `./bin/moolah structure --input FILE` | Describe how a statement file is built, without its content |
| `./bin/moolah version` | Show version, commit and platform |
| `make measure` | Times of lists, search and reports with 100,000 entries, and of what grows with the instance with three such spaces; fails above 300 ms, or above the targets of the plans for imports, proposals, comparisons and exports |
| `make check` | Formatting, static analysis, vulnerability scan, all tests and the smoke test |
| `make history` | Store an invented household as the program writes it now, for testing later updates; see [Migrations](#migrations) |
| `make browser` | Test the pages in Chrome or Chromium, also for [accessibility](accessibility.md); set `BROWSER` if it is not found |
| `make icons` | Make the PNG icons again after changing `web/static/icon.svg` or `web/icons/full.svg`; needs `rsvg-convert` |
| `make notices` | Update the license notices after reviewing a changed dependency |
| `make smoke` | Launch the built executable without PATH in an empty directory |
| `make release` | Cross-compile all targets into `bin/release/`, with `SHA256SUMS` and a list of the components; the same commit always gives the same files, see [releasing.md](releasing.md) |
| `npm --prefix web run format` | Format the frontend |

Without options the server accepts loopback connections only. For other devices see [remote-access.md](remote-access.md); to try that door here, use `--public-url https://moolah.example.net --listen 127.0.0.1:7443` with a certificate you made, as `makeCertificate` in the browser test does.

## Structure

- `cmd/moolah`: command line.
- `internal/app`: from no data or locked to open.
- `internal/ledger`: accounts and balanced entries that never change, only get reversed.
- `internal/money`: exact amounts and rates. `Rate.Convert` is the only place that rounds.
- `internal/components`: the list of all components in the executable with their licenses, and its description in the format CycloneDX. Only tests and the release build use it.
- `internal/notices`: the texts of these licenses. Its test fails for components nobody reviewed.
- `internal/release`: the last step of `make release`. It refuses executables that nobody else could build again.
- `internal/space`: private and shared spaces, roles, members and invitations (ADR-0017), and the only place that grants access to them.
- `internal/together`: the sums over several spaces, for one person alone.
- `internal/settings`: supported languages, time zones and currencies.
- `internal/importer`: turns CAMT.053 and CSV files into rows with exact amounts.
- `internal/charset`: text encodings of files.
- `internal/activity`: who did what, read from the audit trail, and the list of all its kinds.
- `internal/structure`: masked description of statement files.
- `internal/identity`: people, passwords, sessions, limits on guessing, and the administrator of the instance (ADR-0017).
- `internal/agent`: agents of a person, their tokens and grants per space, and the scope of each call (ADR-0015).
- `internal/vault`: passphrase, recovery key and encryption of keys and backups.
- `internal/storage/sqlite`: encrypted database and migrations.
- `internal/instance`: data directory, setup, writing and restoring one backup.
- `internal/backup`: when backups are made, where, how many stay, and what went wrong.
- `internal/branding`: the only definition of the product name. The executable name is also set in the Makefile and the workflows.
- `internal/transport/httpserver`: UI delivery, Host validation and security headers. `door.go` has what differs between the computer itself and other devices (ADR-0016), `certificate.go` the certificate files.
- `internal/privatefile`: creates files that only the user can access, and refuses secret files and data directories that others can access. Use it for every new file outside of the data directory.
- `internal/connections`: only tests. They fail when something new in the program or its pages could connect to another computer.
- `internal/transport/mcpserver`: tools for agents over MCP at `/mcp` (ADR-0015). Only a Bearer token of an agent counts; cookies do not, and requests from web pages are refused.
- `web`: TypeScript, styles and the `en`/`de` catalogs. `web/dist` is generated and embedded.
- `test/smoke`: tests a finished executable.
- `test/household`: records an invented household over the API of a running program.
- `test/history`: stores that household as a finished executable writes it.

Development-only npm packages are TypeScript, Biome (lint and format), the Node.js type definitions, and axe-core (MPL-2.0), which checks accessibility in the browser tests and is never shipped. `web/test/licenses.test.ts` fails for packages nobody reviewed. There is no bundler and no JavaScript runtime dependency. Go modules used by the program are the SQLite driver, age, the MCP SDK with its dependencies, and `golang.org/x/crypto` (Argon2id), `x/sys` and `x/term`. `internal/components` lists them all.

## Data directory

| System | Default |
| --- | --- |
| Linux | `$XDG_DATA_HOME/moolah` or `~/.local/share/moolah` |
| macOS | `~/Library/Application Support/Moolah` |
| Windows | `%LOCALAPPDATA%\Moolah` |

Use `--data-dir` to choose another one. Only one process can use it at a time, so stop the server before `backup`, `check`, `compare` or `passphrase`. Backups, restoring and checking are described in [backups.md](backups.md).

```sh
moolah passphrase             # change it
moolah passphrase --recovery  # set a new one after forgetting it
```

- Without a terminal, use `--passphrase-file`, `--new-passphrase-file` and `--recovery-key-file`. These files must be readable by you only and are as sensitive as the data. `init` without a terminal prints the recovery key to standard output, where logs may capture it.
- Only you may have access to the data directory. On Linux and macOS the program refuses one that others can enter (`chmod 700`). On Windows it takes away the access of other users at the first start with a directory, and refuses it if somebody gives them access later; the message names the command that helps. Administrators and the system keep access there, as root has it elsewhere. A disk without access rights, such as a USB stick with FAT or exFAT, is refused as a place for the data, but not for backups. In a network folder the program does not check anything on Windows, because the other computer decides about access.

## Setup and sign-in

On the first start the program shows a setup link. It works once and for 30 minutes; restart the program to get a new one. If standard output is not a terminal, the link is in the file `setup-link` in the data directory. The assistant chooses the passphrase, shows the recovery key and creates your account. Nothing is stored before the last step. If you leave the page earlier, open the link again and start over; the earlier recovery key is then useless.

Later, the browser asks for the passphrase after each start. For unattended starts use `serve --passphrase-file`.

```sh
moolah password --login anna   # set a new password after forgetting it; asks for the passphrase
```

The passphrase unlocks the data when the program starts. The password identifies a person in the browser. See [ADR-0008](adr/0008-authentication.md) for sessions, limits and known risks.

In `internal/transport/httpserver/api.go`, register a route with `private` unless strangers may use it, and a public one with `onComputer` unless it has to work from other devices. Tests compare the public routes with fixed lists for both doors. Use `a.identity()`, never `a.app.Identity()`: each door has its own sessions and limits.

## Output and connections

What the program writes to standard output and standard error often ends in the log of the system or of another program. Never write what people entered, amounts, names or secrets there, nor answers that could repeat them. `TestOutput` in `test/smoke` records the household, repeats one request of each kind with every value replaced by something wrong, breaks the data so that errors are written down, runs the other commands, and searches the output for every text that was sent or received. Paths of files and addresses of this computer are allowed. None of these requests may end with status 500 before the data is broken.

`TestNoNewConnection` in `internal/connections` lists every place that names a client for connections or starts another program, in this code and in the libraries, for the three systems. If it fails, look at the new place before you add it to the list, and update the threat model if it is in this code. It recognizes names of the standard library and of the library for agents; a new library with a client of its own under another name is found through the names it uses itself.

## Migrations

Files in `internal/storage/sqlite/migrations` are numbered without gaps. Never change one after it was released: the program compares checksums and refuses to start. Each file runs in one transaction with foreign keys checked at its end.

Before you add one, run `make history` with the program as it is, and check in `internal/instance/testdata/history/schema-NN.db.gz`. `TestEveryEarlierSchema` fails without it. It updates the data of every schema since M1, each written by the program of that time, and compares every field before and after. If a migration changes something on purpose, the test has to say so. Extend `test/household` when there is something new to record, with the schema from which on it exists.

A new table is compared by `moolah compare` without further work; if it only says how the instance is used, add it to `notCompared` in `compare.go`. A rule that the triggers of a new table enforce belongs to `contentChecks` in `examine.go`, too; `TestExamine` has to break it.

## Platforms

CI builds Linux, macOS and Windows for amd64 and arm64. It runs the Go tests and launches the binary on linux/amd64, darwin/arm64 and windows/amd64. The workflow for releases launches all six; until then the other three are built but not verified.

## Test data

See the [test data policy](../testdata/README.md).

## Structure reports

Parsers need the layout of real statements, but real statements must not be shared. `moolah structure --input FILE --output report.txt` runs locally, needs no data directory and sends nothing. It reads CSV, XML and PDF files up to 20 MB.

Letters become `x`, digits `9`. Only words of the list in `internal/structure/mask.go` (column titles, currencies) and names and codes of ISO 20022 stay readable. Still visible are the number of rows, the number of digits up to four, punctuation, and which currencies occur. Read the report before you pass it on. If a column title was masked, name it separately. Never commit a report; write synthetic fixtures with the same structure.

For a PDF file, the report shows the positions of the texts in points. It leaves out the right edge of a masked text and the left edge of a number with five or more digits in a row, because the width could help to guess them. Pages 7 and later are left out, except for the last three.

Add only generic column titles to the list, never names. `FuzzMask` and `TestSecretsInEveryCell` check that nothing else gets through.

## Reading PDF files

`internal/pdftext` turns a PDF file into lines of words with positions, see [ADR-0012](adr/0012-pdf-text.md). `Read` starts this executable again with the hidden command `read-pdf`; `main` and the `TestMain` of every package that reads PDF files call `pdftext.RunIfAsked` first. Nothing but this package may call the library.

The other process gets only the file, ends after 10 seconds or above 256 MB, and its answer is checked. Files with a missing or damaged part are refused, because the library would leave it out without telling. A page is turned so that most of its letters run from left to right; `Turned` counts the others. White, covered or outside text is read like any other.

`DAMAGED=1500 go test -run TestDamaged -v ./internal/pdftext` tries more damaged files. Do this before updating the library. The files in `testdata/pdf` come from `spikes/0012-pdf/testdata/generate.py`.

## Budgets

`internal/budget` has the rules of [ADR-0013](adr/0013-annual-budget.md). A budget is a period of a space; its content stands in revisions. Saving replaces all lines of a draft and needs the version that was read. Adopted and archived revisions never change, which triggers enforce, too. Over the API, budgets work since M3.1.

The pages are in `web/src/budget.ts`. The browser only sends twelve exact amounts per line; how they were distributed is not stored. The comparison (`internal/budget/compare.go`) asks for the monthly reports in the currency of the budget and adds them up, so there is only one calculation of what happened. `testdata/comparison.py` calculates its test data separately.

`web/src/plan.ts` divides without loss: what cannot be divided goes to the first chosen months.

## Recurring payments

`internal/recurring` looks at the expenses and income of the last three years that have a counterparty and a category. `detect` is a pure function. It tries every interval, starting with a month, and takes one of the newest payments as the one that was on time:

- At least three payments are near the schedule, or two for yearly ones. "Near" is 5 days for monthly up to 21 days for yearly payments.
- At most a third of the dates is missing, never more than one in a row, and at most one other payment comes with four that fit.
- With different amounts it is stricter, because visits to a shop can look regular, too.
- If all payments of a counterparty together do not fit, those with equal amounts are tried for themselves.
- A series has ended 45 days after a missed date. An account without new entries does not count as missing for half a year, because statements are imported late.

`TestDetect` counts right, missed and wrong proposals in invented households. The limits were chosen with other households than those. If a change moves the numbers, compare them, then write them down in the test and in the M3 plan.

A decision keeps the transactions behind it (`recurring_payment`). `match` recognizes a series by them, also after a new price, name or category. If none of them is left, the same counterparty, category, currency and interval decide. So a rejected candidate does not come back until somebody deletes the decision. The amount of a confirmed payment never changes by itself; the page shows a different last amount.

## Budget proposal

`Propose` in `internal/budget` collects all facts first (`facts`) and then only calculates, without the clock or chance. The day comes from the browser. So the same data and settings give the same result, and `Fingerprint` names it. To make a draft, the server calculates again and refuses if the fingerprint is another one.

1. `Records.Cover` in `internal/ledger/history.go` decides whether a month is complete for an account: statements state all of its days, or something is recorded until its first day, in it and after it. A month that is not complete is never used by itself.
2. `rows` adds up the parts of the used months by line. Payments that belong to a confirmed recurring payment are left out here and placed in the months in which they are due.
3. `findOneOffs`, `average`, `seasonal` and `twoYears` do the rest. They use whole numbers only.

Increase `method` if the same data gives another result than before. Old proposals stay as they were stored (`budget_proposal`).

To change the expected values, edit `testdata/proposal.py` and run it in its folder. It must not copy from the Go code.

`TestSeasonal` counts how often chance looks like a season: 48 of 2000 times with very uneven spending, else at most twice. Presents in December and heating costs are always recognized.

## Forecast

`Year` in `internal/forecast` collects facts and then only calculates, like the proposal. `budget.Usual` gives it what is usual, so there is one definition of the average. `estimate` has the rule for a month that is open; it runs once with the lines of the budget and once with the usual ones. Categories are put together only after that, because budget and history can have lines on different levels.

`Known.Dates` in `internal/recurring` says which payment settled which due day. Increase `method` if the same data gives another result than before. To change the expected values, edit `testdata/forecast.py` and run it in its folder. It must not copy from the Go code.

## Balances

`Balances` in `internal/forecast/balance.go` first calculates the forecast, then puts what is still expected on days and accounts (`place`) and goes from day to day (`simulate`), because a card bill depends on the balance at the end of the month before. Transfers come from `recurring.Transfers`, which finds them with the same detection as recurring payments: the account the money comes from stands for the counterparty. To change the expected values, edit `testdata/balances.py` and run it in its folder.

## Reserves

`Known.Reserve` in `internal/recurring/reserve.go` calculates one reserve without the database, so most cases are tested in `TestReserve`. To change them, edit `testdata/reserves.py` and run it in its folder.

## Unusual transactions

`Find` in `internal/unusual` works without the database. To change a limit, choose it with `go test -v -run TestHouseholds ./internal/unusual`, which lists every mistake, looking only at the households of the set "tune"; then write the report with `UPDATE=1` and say in the PR how the set "count" changed. To change the households, edit `testdata/households.py` and run it in its folder.

## Scenarios

`facts.apply` in `internal/forecast/scenario.go` changes the estimate of an open month, and `rescheduled` changes the recurring payments for the balances. `Compare` reads the facts once and calculates twice. A new kind of change needs a case in `TestScenario` whose effect is calculated by hand, and the tables in `planner.dump` must stay the same.

## Saving goals

`internal/goal` calculates progress without the database apart from its `Store`. That an account counts only once is checked by the service and again in `placeGoal` in the same transaction, with the unique index `goal_whole` behind it. `TestGoal` must keep comparing the ledger with `planner.dump`.

## Trends and kept forecasts

`Trend` reads only `MonthIn`, so it cannot disagree with the monthly report. A kept forecast is written by `writeKept` as JSON with `format` 1 and read by `readKept`. Never change what a field of an existing format means: add a new format and keep reading the old ones. `keptByHand` in `kept_test.go` is such an old one and must keep working.

## Accuracy of forecasts

`TestAccuracy` in `internal/storage/sqlite/accuracy_test.go` lets invented households live through a year and compares kept forecasts with it; `make accuracy` prints the table. Under the race detector, as in `make test`, each household lives through its year once instead of eight times. Each household has a `limit` for the miss of its expenses. If a change makes forecasts worse, do not raise the limit without saying why in the PR; if it makes them better, lower it and update the table in the M4 plan.

## Export

`Effects` in `internal/ledger/export.go` turns each entry into rows, and `internal/export` writes them as CSV. Every text from a person or a bank has to go through `harmless`; only numbers, days, IDs and words of the program do not. Add a new text column to `TestExportFormulas`.

The column titles and the words in `kind`, `status` and `type` are a format that people may build on. Add columns at the end, and do not rename any.

## Statement parsers

`internal/importer` returns rows, balances and codes for problems. A row with a problem cannot be booked as it is; a remark is only information. Errors concern the whole file and never quote it. Positive amounts raise the balance of the account, so a card purchase is negative.

PDF files need a layout that the program knows, at the moment only `cumulus.go`. A layout must check the rows with the totals of the file and refuse what it does not understand.

CAMT.053 is supported in the versions 001.02, 001.04 and 001.08; others are refused by name. Only booked entries can be booked. A collective entry becomes one row per part if the parts add up to it, otherwise one row for the total. If the file has an opening and a closing balance, they are compared with the rows.

For CSV, a `Profile` names the columns by title or number. Date order and decimal separator are taken from the file only if a single choice fits all rows, or if all fitting choices give the same result; otherwise the person has to choose. `1,234` is therefore never guessed. Lines with neither an amount nor a date are listed as ignored. The encoding is recognized: byte order mark, valid UTF-8, or else Windows-1252.

Limits: 20 MB, 20,000 rows, 200 columns, 10,000 bytes per field, 40 levels and 500,000 elements per XML entry, no document types. Texts are cut after 500 characters, with a remark. Of an account number only the last four characters are kept.

`testdata/statements/generate.py` writes the fixtures and their expected rows without code of the program. Add a message version or a bank only together with a fixture.

## Imports

`internal/ledger/statement.go` decides, `internal/storage/sqlite/statement.go` stores. `ImportContent.review` is a pure function: it compares the rows with earlier lines and with transactions that have no line yet, and gives every row a state, a reason and an action. The same function runs for the page and again inside of the booking transaction.

The token of a review covers states and decisions of all rows. Every change of a draft names the token that the person saw; if it is no longer right, nothing happens and the answer is `changed_meanwhile`.

The pages are in `web/src/imports.ts`. A CSV file first gets an answer with its first rows (`POST /imports/columns`, nothing is stored), then the person confirms what the columns mean. `web/src/mapping.ts` suggests this by the titles, or takes it from the last import of the account that still exists; there is no separate store. Titles are preferred to numbers, so that moved columns are found. The file stays in the memory of the page. Changing the columns makes a new draft and discards the old one with its decisions; after reloading the page, the file has to be chosen again.

If `keep_originals` is set for the space, `CreateImport` also stores the file in the table `original`, once per space and fingerprint. Triggers check the setting and delete the file with its last import. The download has a fixed name and type, so that a browser never shows the content of a file as a page of the program. It is recorded in the audit trail before the file is given out.

`keep_months` of the space says for how long after booking files stay, for all files of the space. `KeptUntil` in `internal/ledger/original.go` counts the months from the day of the last booking in the time zone of the person who booked; there is no day as long as a draft of the same file exists. `internal/app` calls `DeleteExpired` when the instance opens and every 15 minutes.

## Audit trail and activity

Every change writes its entry in the same transaction, with `event` in `internal/storage/sqlite/identity.go`. A new kind needs a line in `internal/activity/kinds.go`, or writing it fails, and a text `done.<action>` in both languages, or the i18n test fails. Entries contain IDs only, never amounts or texts.

`internal/activity` reads the trail for the owners of a space and for each person. `internal/storage/sqlite/activity.go` looks up names as they are today, and leaves out what another entry says already. `web/src/activity.ts` puts the kinds into words.

Decisions are stored one after the other while the person goes on. Booking waits for them.

A row can be booked as a transfer (`transfer_id`) or connected to an expense or income of another account, which then becomes a transfer. `merged_id` names that version and `restored_id` the one that undoing made, so that neither counts as a correction by a person.

`internal/ledger/rule.go` suggests categories, counterparties and tags. `suggest` is a pure function: it takes a payment, the rules of the space and how often each counterparty had which category. The review of an import contains the suggestions, so `Review.Token` changes with them. `category_chosen` in `statement_row` says that a person decided. `Service.Inbox` and `Service.Categorize` do the same for booked transactions in the categories with `uncategorized`.

`internal/ledger/reconcile.go` compares the balances of a file with the ledger, for drafts as if they were booked. It only reads; the page records an opening balance through the usual route after a click. Statements that continue each other count as one period, and at most the newest 24 periods are compared.

Rows are never changed. A row with a transaction that was not released is a statement line. Undoing releases the lines and reverses what the import created.

A booking runs thousands of statements in one transaction. `prepared` keeps them compiled, because SQLite compiles all triggers of a table with each statement. `make measure` checks 5,000 rows (preview 5 s, booking 10 s) and the largest possible file.

## Ledger rules

The application checks every entry, and database triggers check it again when it is sealed. Every command carries an operation ID (a UUID from the client); repeating it returns the first result. A migration that rebuilds a ledger table must create its triggers again; `TestTriggersExist` notices if one is missing.

People see accounts (bank, cash, card) and categories; both are rows in `account`, and `kind` tells them apart. The type and currency follow from the kind and never change. An opening balance is an ordinary entry against the opening account of the space, committed together with the new account. Names and the closed state carry a version; a change with an old version is refused. Closed accounts take no entries.

Amounts travel as decimal strings. The browser reads several notations (`web/src/amount.ts`) and refuses an amount with more decimals than its currency has, such as 1.234 in CHF, because it could mean thousands.

A transaction is what a person sees; `entry.transaction_id` joins its versions. A correction adds a reversal on the old date and a new entry, a deletion only the reversal, so the sums of every day are right. Lists show the current version. In the entries of the forms, the first posting always belongs to the account. Refunds point to their expense and may not exceed it in any category; this is checked after every change of either one.

A movement between spaces has one entry per space against its clearing account. `movement_link` is the only table that knows both spaces; `Store.Link` is internal, and the service asks for access to the other space before it reads or returns anything from there. `TestOneSideOfAMovement` compares every field that a person with access to one side receives.

Reports (`internal/ledger/report.go`) convert other currencies posting by posting and keep what has no rate apart. `TestConvertedMonth` has results calculated by hand, and `TestRandomCurrencies` compares with a model that uses fractions.

`testdata/household.py` calculates the expected values of `TestHousehold` without using code of the program. Run it again after changing a step.

## Interface

Every page has a band with its title and the content below. Wide screens show the navigation and the accounts beside the pages, phones have the navigation at the bottom.

Each person chooses a theme (`mountains`, `ledger` or `colors`) and light, dark or like the device. `PUT /api/v1/appearance` stores it, and the browser remembers it for the sign-in page. `web/static/style.css` uses cascade layers: the layer `theme` holds everything that makes up the look (colors, fonts, corners, the kind of chart), the other layers only use these values. Do not write a color anywhere else.

To add a theme, set all values under `[data-theme="..."]`, add the name to `settings.Themes`, the API description, the settings page and the catalogs. `web/test/themes.test.ts` checks that every theme sets the same values and that texts have a contrast of at least 4.5:1, light and dark.

### Without a connection

`web/worker/sw.ts` is the service worker. It only handles the opening of a page: if the program does not answer within ten seconds, or only a proxy does, it shows `web/static/unreachable.html`. That page, its style and `reload.js` are the only files it keeps. They are renewed with every page that is opened, and everything else always comes from the program, so an update needs no version numbers.

`web/src/reload.ts` is loaded apart from the other scripts and imports nothing, so it works when one of them is missing. The hint in the page appears after ten seconds even without any script. Because the catalogs may be missing, these texts are in the pages themselves, in every language, inside `every-language`. `web/test/browser/unreachable.test.ts` puts a proxy in front of the program that loses files, stays silent or delivers a new version.

The fonts Figtree, Outfit, Archivo and Rubik are part of the program (`web/static/fonts`, SIL Open Font License); nothing is loaded from the internet. `TestNotices` puts their licenses into the notices.

Charts turn amounts into numbers only to place lines and bars. Texts beside them are formatted from the exact decimal strings.

## Adding a route

1. Register it in `internal/transport/httpserver/api.go`. Use `a.space` for everything that belongs to a space; the handler then gets a `space.Scope`, which storage functions require.
2. Add a request to `spaceCases` in `spaces_test.go`. The test tries it as owner, editor, viewer and stranger, and signed out.
3. Describe it in [`docs/api/openapi.json`](api/openapi.json). A test compares the description with the registered routes.

## Labels, search and speed

- A note, counterparty or tag changes nothing in the books, so changing it adds a revision of the labels instead of a reversal. The last revision counts; the history shows all. A name keeps the spelling of its first use in a space, and upper and lower case make no difference.
- The other side of a movement between spaces never gets the labels.
- The search covers the current space, only current versions, and takes a limit for the amount in any currency without converting. The page keeps the filters out of its address, because browsers store that in their history.
- Each posting repeats the day of its entry, so that one index is enough for a balance. A trigger compares the two.
- SQLite does not know how the values are spread. Where it chose badly, a `+` before a column rules out its index and `CROSS JOIN` fixes the order of the tables. Run `make measure` after changing such a query.

## Adding a page

- Give it a `data-page` and an `h1` with `tabindex="-1"`. If the heading is a name, say with `data-tab` what the tab is called; names do not belong into the history of the browser.
- `accessibility.test.ts` visits every `data-page` by itself. If the page needs an ID, add its address to `pages` in `web/test/browser/household.ts`, and something to show.
- If nothing is recorded, the page says what to do next, with a link.
- In lists, call `belongsTo`, so that a screen reader says to which row a button belongs. Areas that scroll sideways get the class `scroller` and a name.

## Test speed

`make test` runs every package under the race detector, which makes tests several times slower; the job «Check and build» in CI has 15 minutes, the others 10. To stay within them:

- Tests in `internal/storage/sqlite` and `internal/transport/httpserver` call `t.Parallel()`; each has its own database. A test that depends on the clock or on state of the whole package, such as `TestRateLimitResponse` or `TestImport`, which reads the log, runs alone and says why.
- Under the race detector (`raceDetector` in `internal/storage/sqlite/race_test.go`), random tests take a quarter of their rounds (`rounds`), and tests that measure quality or volume skip (`withoutRace`). The launch jobs on Linux, macOS and Windows run all tests in full without the race detector.
- Tests of volume or quality (`newVolumeStore`, `newVolumePlanner`) use a database that does not wait for the disk after each commit (`synchronous=OFF`). On Windows that wait made the package take more than seven minutes. The app and every other test keep `synchronous=FULL`; `TestSynchronous` checks both.
- The launch jobs list the 20 slowest tests on each system in the step «Slowest tests on this system»; look there first when a job gets close to its limit.
- The browser tests have a job of their own, and run in three steps, because each needs several browsers at once. A new file has to be added to `test:browser` in `web/package.json`; `web/test/page.test.ts` checks this.
- `trial.test.ts` takes the reports it asks for from `docs/api/openapi.json`, and what it tries with foreign records from what `furnish` in `web/test/browser/household.ts` does. So a new `GET` route is covered by itself; a new route that calculates with `POST` goes to `calculations`, and something new that people can record goes to `furnish`.
- Do not raise a time limit in CI to make a slow test pass; make the test faster or say in the PR why it cannot be.
