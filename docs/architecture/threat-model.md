# Threat model

Status: describes the program as of M5.2 (2026-12-21). Written by its developers, not an independent audit. Update it with every change to a boundary below.

## What is protected

Financial data, the passphrase and recovery key, passwords and sessions, backups, and the correctness of the records. Since M1.3 the program can store accounts and transactions.

## Assumptions

- The operating system, the browser and the person's user account are not compromised. Malware running as the same user can read the passphrase while it is typed and the data while it is unlocked. Nothing here prevents that.
- The program listens on 127.0.0.1 only. There is no option for another address.
- The owner keeps the recovery key away from the computer.

## Boundaries

1. Browser to program: HTTP on loopback. Other users, programs and websites can try to reach the port.
2. Program to disk: data directory and backups.
3. Person to data: the passphrase unlocks all data; a password identifies one person.
4. Source code to executable: dependencies and build.
5. Agent to data: a program with a token of its own calls `/mcp` (ADR-0015).

## Threats

| Threat | Protection today | Evidence | Remaining risk |
| --- | --- | --- | --- |
| Stolen disk, copied data directory or backup | Encryption at rest, keys protected by passphrase and recovery key (ADR-0007) | Tests in `internal/vault`, `internal/instance`, `internal/storage/sqlite` | A weak passphrase can be guessed offline. The length is checked, not the quality |
| Another user of the computer reads files | Private file modes; secret files with wider access are refused | Instance and command tests on Linux and macOS | Access rights are not checked on Windows |
| Another local user or program calls the port | Session required on every route not on the public list; setup needs the one-time link; attempts are limited | API tests compare the public routes with a fixed list | Can see whether the instance is set up and locked, and can delay sign-in or unlocking by guessing |
| Another program takes the port first and imitates the page | None. The program fails to start if its port is taken | - | Check that the program started before typing the passphrase |
| Website attacks the port (CSRF, DNS rebinding) | Exact `Origin` and `Host`, JSON only, `SameSite=Strict` cookie | API and server tests | Browser defects |
| Injected script (XSS) | Strict content security policy, no inline code, texts set as text, cookie hidden from scripts | Server tests, browser test | Names, notes and tags are the only foreign text so far; texts of statements are covered by the browser test |
| A signed-in person reaches a space of somebody else | One decision per request; storage accepts only its result. Unknown and foreign spaces give the same answer | A test runs every space route with every role and a stranger; new routes fail without a case | Routes outside of spaces need a manual review. Whoever knows the passphrase can reset passwords and so reach all spaces |
| A movement between spaces reveals the other space | The other side is read only with access to its space; otherwise only its existence and reversal are shown | `TestOneSideOfAMovement` compares all fields; the route test covers links and suggestions | Amount and date can be guessed from the own side, and the person who recorded it is visible there |
| The search or a note reveals something | The search runs only in the space of the request and looks up accounts there; labels stay on the own side of a movement; suggestions come from one space; search terms are not in the page address or the log | Route test, `TestLabels`, `TestLabelsOfMovements`, `TestSearch`, `TestOneSideOfAMovement` | Everybody with access to a space reads all its notes, also earlier ones in the history. A note cannot be removed from there |
| A wrong or missing exchange rate distorts a report | Rates change only reports, never the ledger; nothing is converted without a rate; reports list the rates used and warn when they are missing or old; corrections keep the earlier rate | Property tests of the conversion, `TestConvertedMonth`, `TestRates` | Rates are entered by hand and not checked for plausibility; everybody who may post in a space can change its reports this way |
| A structure report of a statement reveals its content | Only words of a fixed list and ISO 20022 names stay readable, everything else becomes a pattern; errors never quote the file; nothing is sent | `TestSecretsInEveryCell`, `TestCAMT`, `FuzzMask` | Shows the number of rows, the size of small amounts, currencies and punctuation. The person must read it before passing it on |
| A malicious or damaged statement file | Limits for size, rows, columns, fields, depth and elements; no document types, entities or external references; invisible and control characters removed; unclear dates, numbers and directions are reported | `TestRefusedXML`, `TestRefusedCSV`, `TestInference`, `FuzzCAMT`, `FuzzCSV` | Texts are shown as text only, also in lists of choices (browser test with markup and instructions). They can still mislead a person |
| An upload misuses the program | The file is part of a JSON request, so session, role, origin and content type are checked before anything is read; one file at a time, at most 20 MB; other routes keep their limit of 16 KB | `TestRefusedUploads`, route test | A signed-in person can fill the disk with drafts |
| An import counts payments twice or hides some | Drafts count nowhere; every row has a state and a decision; booking compares again inside of its transaction and refuses if anything changed; everything is booked or nothing; one line per account and transaction | `TestDuplicates`, `TestRandomOverlaps`, `TestSimultaneousImports`, `TestKillDuringImport`, `TestImportTriggers` | Files without references that begin or end in the middle of a day, see ADR-0011. Not tried with real statements |
| A rule or a suggestion books something wrong or reveals something | Rules only fill in a draft that a person reviews and books; a decision of a person comes first; booked transactions change only when a person saves; patterns are no regular expressions; rules and counts stay in their space | `TestRules`, `TestRefusedRules`, `TestFrequentCategory`, `TestInbox`, `TestRuleTriggers`, `TestSpaceRoutes` | A bank text can be made to fit a rule, so a payment can get a wrong category. The earlier content of a changed rule is not kept |
| A payment between own accounts counts as an expense, or two different payments become one | Only suggested, within the space; a person decides; the former version stays visible and comes back with undo; differences to the bank are shown, never balanced | `TestMonthsInAnyOrder`, `TestMerge`, `TestCounterparts`, `TestReconcile`, `TestTransferTriggers` | A person can confirm a wrong suggestion. Other currencies are not recognized |
| A proposed recurring payment is wrong or triggers something | Only a person confirms; nothing creates a transaction or leaves the program; candidates and decisions stay in their space | `TestDetect`, `TestRecurring`, `TestRefusedRecurring`, `TestRecurringTriggers`, route test | Some proposals are wrong, and somebody can confirm one |
| An exported file runs formulas in a spreadsheet, or contains too much | An apostrophe in front of everything that could start a formula, also behind other separators; only owners and editors; only one space; each export is in the audit trail, and without that entry there is no file | `TestExportFormulas`, `TestExportRefusals`, `TestExportedTransactions`, route test, browser test | The file is not encrypted and leaves the control of the program. Not tried with real spreadsheet programs |
| A proposed budget is wrong, or believed too much | Calculated locally and the same each time; every line shows its reasons; incomplete months, missing rates and skipped categories are named; only a draft, which a person adopts; replacing a draft has to name its current version | `TestProposals`, `TestProposalMonths`, `TestProposalStatements`, `TestStartProposed`, browser test | Average spending of the past can be a bad plan; a month can look complete although a payment is missing |
| A budget in force changes unnoticed, or the comparison hides something | Only drafts can change, and the database refuses the rest; adopting needs an owner or editor and archives the former version; each step is in the audit trail; spending without a plan and amounts without a rate have their own lines | `TestBudgetRevisions`, `TestBudgetTriggers`, `TestBudgetTogether`, `TestComparison`, route test | A transaction recorded or corrected later changes the actual amounts of past months. Editors can adopt without asking anybody |
| A forecast is taken for a fact | Two estimates beside each other and the actual amounts, in words; what each is based on, incomplete months, missing rates and skipped categories are named; it only reads and stores nothing | `TestForecast`, `TestForecastInputs`, `TestForecastSources`, route test, browser test; `TestAccuracy` measures how far kept forecasts were from the year in invented households, and the page says what a forecast cannot know | The future differs from the plan and from the average: in the invented households a few percent of the year for regular spending, much more for irregular income or a change nobody planned. Not measured with real data. Somebody can call a month complete although it is not |
| Somebody relies on an expected balance | The page says it is rough within a month and an estimate; it names the last recorded day of each account, what has no rate and what fits on no account; a limit only points something out | `TestBalances`, `TestBalancePayers`, `TestBalanceLimits`, `TestBalanceCurrencies`, browser test | A payment that nobody confirmed or a day that is wrong changes the low point |
| A hint is taken for a verdict, or an absent hint for safety | Each hint gives its reason in numbers; the page says that many are fine and nothing is blocked; the counts of found, missed and false hints are published as invented, not promised | `TestHouseholds`, `TestRules`, `TestUnusual`, browser test | Real households differ from the invented ones |
| Money that is set aside for a goal is taken for spent, or counts twice | Assigning is no transaction and changes no balance or expense; an account counts as a whole for one goal or by hand, refused in the service and the database; more assigned than an account has is named | `TestGoal`, browser test | None known |
| A simulation is taken for what happened, or changes it | A scenario stores only its changes; nothing touches the ledger, a budget or a recurring payment; a draft from it still has to be adopted; the page says that it is an estimate | `TestScenario` compares the tables row by row, route test | None known |
| A kept forecast is changed afterwards, or made with knowledge of what came after, so that forecasts look better than they are | The server calculates it with its own day; it is stored once and never calculated again or changed, only deleted by owners and editors with an audit entry; the comparison takes only months that are over and recorded | `TestKeptForecast`, route test | Somebody can delete a forecast that turned out badly; the audit trail shows it |
| Somebody hides a transaction by marking it as fine | Only owners and editors may, it is audited, and it applies to one kind and transaction only | `TestUnusual`, route test | None known |
| A reserve is taken for money that is set aside | The page says it is only a view and not advice; the bill still counts in full on its day in the balances | `TestReserves`, `TestReserve`, browser test | A late statement makes a paid bill look due |
| A regular transfer moves money | It is only a decision that the forecast uses; nothing is posted or sent | `TestTransfers`, `TestRefusedTransfers`, triggers in migration 0020 | None known |
| A reviewer books something | The role may only prepare imports and drafts of budgets; checked by route and use case | Route test, `TestRefusedImports` | - |
| A malicious PDF file | Read by a separate process that gets only the file: no keys, no environment, ended after 10 seconds or above 256 MB; its answer is checked; missing or damaged parts, unknown letters and scans are refused (ADR-0012) | `internal/pdftext`: `TestHostile`, `TestDamaged`, `TestEnds`, `TestAnswer`; launch test on three systems | Only used by `moolah structure` so far. The operating system does not shut the process off from files and network. White or covered text is read. The library depends on one person |
| A kept statement file reveals more than its rows | Off unless the owner of the space switches it on; stored encrypted in the database; only owners and editors download it, only as a download and never shown as a page; can be deleted one by one or all at once, which the audit trail records | `TestOriginals`, `TestOriginalTriggers`, `TestOriginal`, `TestSpaceRoutes` | A downloaded copy is no longer protected. Earlier backups keep a deleted file, and its encrypted remains stay in the database file until they are overwritten. Downloads are not recorded |
| Statement texts leak | They are only in the rows and notes of the space, never in errors, logs or the audit trail | `TestImport`, `TestRefusedUploads`, `TestImportTriggers` | Discarded drafts remain in earlier backups. The text of a booked row cannot be removed |
| An agent does more than its person allowed, or acts in another space | An agent is a principal of its own; its token is random, shown once and stored as a hash; it expires, and renewing or revoking ends it at once. Each call gets a scope that needs both the grant and the current role of the person; an agent never gets Prepare or Manage, everything only a person may do checks that, and a movement can never reach a second space. The REST API refuses agent tokens, `/mcp` refuses sessions and web pages. Refusals and calls are audited without amounts or texts | `TestAgents`, `TestAgentScopes`, `TestAgentRecords`, `TestRefused`, `TestOlderVersions` | So far the only tool is `get_version`; reading and booking come with M5.3 and M5.4. A stolen token works until it expires or is revoked. Unknown tokens are audited without a limit on attempts |
| A web page or another program uses `/mcp` | `Origin` and `Sec-Fetch-Site` are refused, only a Bearer token counts, the host check applies, at most 1 MB per request, no sessions on the server | `TestRefused`, `TestAgentsWithoutTokens` | Any local program that holds a token can call |
| Guessed password or stolen session | Argon2id, rate limits, expiry, sign-out everywhere | Identity tests | No second factor. Limits restart with the program. Another web server on the same host name can receive the cookie |
| Setup link leaks | Fragment is not sent to servers, removed from the address bar, 30 minutes, one use, private file without a terminal | Browser, API and smoke tests | Visible in the terminal and possibly to the browser's extensions |
| Interrupted setup, write or migration | Setup appears in one step; transactions; backup before each migration | Crash tests with killed processes on three systems | Power failure is untested |
| Defect or retry records money wrongly or twice | Balance checked by application and database; entries cannot change, corrections keep every version; operation IDs; one transaction with the audit event | Property, concurrency and crash tests in `internal/storage/sqlite`, and totals calculated by a separate script | Somebody with the key can change the database directly |
| Full account or card numbers leak | Never requested; at most four characters are accepted by application and database | `TestRefusedAccounts`, `TestCategories` | Somebody can type a number into a name |
| Changed database or backup file | Encrypted backup detects changes; integrity check for the database | Vault and spike tests | Someone with write access can restore an older state unnoticed |
| Lost passphrase or device | Recovery key, backup and restore on another computer | Smoke test | If both secrets are lost, so is the data. Backups are started by hand |
| Excessive requests | Body and header limits, timeouts, at most two password calculations at once | API and server tests | No limit for connections. A search through 100,000 entries stays below 300 ms, but a signed-in person can repeat it at will. The same goes for a budget proposal and a forecast, which take longer. Exports are made one at a time |
| Malicious or vulnerable dependency | Few and pinned dependencies, govulncheck and npm audit in CI, actions pinned by hash, license test | CI | Executables are not signed. The encryption module has no known independent audit |
| Data leaves the computer | The code opens no outgoing connection; no telemetry. The pages may only call the program itself (content security policy) | Code review for M0.6, searched again for M3.7 and M4.8; server tests for the policy | Not enforced by a test |

## Test structure

Each later area starts with tests for what must be refused, next to the feature:

| From | Refusals to test |
| --- | --- |
| M1 | Access to another space by identifier, sum, search and error message; changes to posted entries; overflow and mixed currencies |
| M2 | Oversized, malformed and malicious files; texts in statements used as markup or instructions; repeated imports |
| M3 | Formulas in exported spreadsheets; exports across spaces |
| M5 | Expired, revoked, replayed and altered approvals; prompt injection; bulk reading by agents |
| M6 | Remote access without HTTPS or sign-in; invitations used twice |

## Required before real financial data

- Space isolation and its tests (M1).
- Signed or otherwise verifiable downloads.
- Access rights of the data directory on Windows.
- Regular backups that do not depend on memory, and a tested restore by a user.
- An independent review of the encryption and sign-in code, or a clear notice that there was none.
