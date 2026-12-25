# M6 implementation plan

Status: approved by the product owner on 2026-12-22, together with [ADR-0016](../adr/0016-remote-access.md) and [ADR-0017](../adr/0017-people-and-invitations.md). Scope is work package M6 of the [beta program](beta-program.md).

## Outcome

Two people use one instance, each from their own device. They share the household and keep the rest private. The program can be installed on a phone like an app, works with a keyboard and a screen reader, and makes its backups by itself. There are executables whose origin can be checked, for every system on which they were tried.

## What exists already

| Area | Exists | Missing |
| --- | --- | --- |
| People and roles | Four roles, checks in every use case, tests for each route and role | Joining, leaving, changing roles, own password; everybody can change the defaults of the instance |
| Other devices | Pages for a width of 320 pixels | Any access from another device |
| Reports | Each space by itself | A view over the own spaces |
| Backups | Encrypted, verified, restored on another computer; automatic only before a migration | Regular ones; so far the program has to be stopped |
| Audit | Every change is recorded | A page that shows it |
| Statement files | Off by default, deleting one or all | Deleting after a time |
| Accessibility | Labels, size of targets and contrast are tested | Keyboard, screen reader, checks against a standard |
| Executables | Six built, three launched in CI | Checksums, proof of origin, list of components, release build, the other three systems |

## Delivery order

Eleven narrow PRs. Each leaves `main` usable.

| PR | Content | Depends on |
| --- | --- | --- |
| M6.1 | Administrator, own password, sessions | ADR-0017 accepted |
| M6.2 | Invitations and members | M6.1 |
| M6.3 | View over several spaces | Plan approved |
| M6.4 | Access from other devices | ADR-0016 accepted, M6.1 |
| M6.5 | Installing on a phone | M6.4 |
| M6.6 | Accessibility and languages | M6.2, M6.3 |
| M6.7 | Regular backups and checks of the data | M6.1 |
| M6.8 | Activity page and keeping statement files for a time | M6.2 |
| M6.9 | Access rights on Windows, logs | Plan approved |
| M6.10 | Release builds | Plan approved |
| M6.11 | Trial with two people and gate evidence | All |

### M6.1 - Administrator, own password, sessions

- Migration: the administrator, blocked people, and the description of a session. In an existing instance the person who was created first becomes the administrator.
- Settings: change the own password, list and end own sessions. For the administrator: defaults for new people, list of people, block, unblock, hand over.

Acceptance: only the administrator changes the defaults, and has no access to a space of others (route test with this role as well); a blocked person and their agents are refused with the next request; a changed password ends all other sessions; the instance always has exactly one administrator who is not blocked.

Done: migration 0030 with `administrator`, `person_state` (last sign-in, block) and the ID and browser of a session; an existing instance gets the person created first as administrator. The rules are in `internal/identity/people.go`; every right of the administrator is checked in the transaction of the change. The defaults have a route of their own, `PUT /api/v1/defaults`; `PUT /api/v1/settings` takes only language and time zone. Blocking ends the sessions and revokes the agents for good; after unblocking, the person signs in again and creates new agents. Somebody who is blocked learns it only with the right password. Changing the password counts wrong attempts like the sign-in. Pages "Password and devices" for everybody and "Administration" for the administrator. Tests: `TestAdministrator`, `TestOneAdministrator` (decisions at the same time), `TestChangePassword`, `TestSessions`, `TestPeople` (routes, an agent before and after the block, no access to spaces), `TestMigratePeople`; the browser test changes the password and blocks an invented second person. The page with a real second person is tested with M6.2.

### M6.2 - Invitations and members

- Invitations, joining and members as decided in ADR-0017; pages for the owner and for the person who opens a link.
- The notice before joining who can see what.

Acceptance: a link works once, also when opened twice at the same time; expired, withdrawn and invented links give the same answer; the right of the inviting person is checked again when somebody joins; an account without an invitation is impossible; the last owner can neither leave nor be demoted, also with two requests at the same time; a removed member, their agents and proposals reach nothing. The browser test invites a second person, who joins on a phone screen, records something, and does not find the private space of the first.

Done: migration 0031 with `invitation`, and triggers that refuse an invitation by anybody but an owner, a second use, and a space without an owner. The rules are in `internal/space/member.go`; creating an account with an invitation is `Join` in `internal/identity`, one transaction with the private space, the membership and the session. The two ways that only tests used to add people are gone. Decided while implementing: an owner who is blocked does not count as the last owner, because nobody could look after the space; losing the role of owner or being blocked ends the own open invitations for good, also when the role comes back; removing a member deletes the grants of their agents for this space, so that joining again does not bring them back. The page says that a link works only on this computer until M6.4. Tests: `TestLinks` (one answer for every link that does not work), `TestLinkOnce` (four at the same moment), `TestLastOwner` (two owners at the same moment), `TestOldScope`, `TestJoinIsLimited`, `TestJoin`, `TestInvitation`, `TestRemovedMember`, the route test with the new routes; the browser test runs a second browser of phone size for the invited person, who joins, records, is blocked, removed, joins again and leaves.

### M6.3 - View over several spaces

- A page for the signed-in person alone: net worth and the month over the spaces they choose, in one currency with the rates of each space. It names the spaces that are included and those that are not.
- A movement between two included spaces cancels out; one to a space that is not included stays visible as such. Nothing is stored except the choice of spaces.
- Only reading, only for people: agents and exports do not get it.

Acceptance: the sums agree with a separately calculated fixture with a movement between spaces, two currencies and a missing rate; after losing access to a space its amounts are gone with the next request; no member of one space can see that another is included.

Done: `internal/together` with `GET /api/v1/together/{month}` and `PUT /api/v1/together`; migration 0032 stores the chosen spaces and the currency, and a choice ends with the membership. The page "My spaces together" appears with two spaces or more and shows all of them until somebody chooses. Decided while implementing: a movement cancels out only if both sides are linked and have the same amount in the same month; otherwise both stay visible, because hiding them would hide the difference. Both sides are taken out with the rate of their own space, so different rates leave nothing behind. Categories are not added up, because every space has its own; from each space a button leads to its overview. The audit entry of a choice names no space. Tests: `TestTogether` against sums calculated by hand (three spaces, movements in two currencies, two rates for the same currency, one missing), `TestTogetherSides` (other day, month and amount, corrected, no longer linked), `TestTogetherAccess`, `TestTogetherRoutes`, browser test.

### M6.4 - Access from other devices

- First a short trial of `tailscale serve` and Caddy in front of the program; the result goes to ADR-0016.
- The second listener with a public name, own cookie, certificate files, limits and refusals as decided there.
- Instructions for both ways, and for starting the program with the computer on the three systems.

Acceptance: tests with a certificate made for the test: no other name, no HTTP, no old TLS, no expired certificate, no key file that others can read; setup, passphrase, backup and `/mcp` are not reachable there; the cookie of one door is refused at the other; a renewed certificate is used without a restart; guessing at the remote door does not delay the local one. Without the options the program listens on 127.0.0.1 only, which the launch test checks on three systems.

Done: `internal/transport/httpserver/door.go` and `certificate.go`, options `--public-url`, `--proxy-port`, `--listen`, `--tls-cert`, `--tls-key`; migration 0033 stores the door of a session. The trial with Caddy and what was read about Tailscale are in ADR-0016. All public routes were reviewed for the remote door: setup, first owner and passphrase answer `only_on_computer`; `/mcp` and `/healthz` do not exist there; signing in, the state, the list of currencies and the two routes of an invitation remain. Found by this review and changed for both doors: the limits on guessing told which login names exist. Invitation links now lead to the address for other devices, and a person sees which of their sessions came in there. Instructions: [Access from other devices](../remote-access.md) and [Starting with the computer](../autostart.md). Tests: `TestRemoteHasLess`, `TestLockedRemote`, `TestRemoteNames`, `TestSessionsOfOneDoor`, `TestRemoteGuesses`, `TestRefusedCertificates`, `TestHTTPS` (TLS 1.2, other names, plain HTTP, renewed, broken and expired certificate), `TestRemoteNeedsHTTPS`, `TestConnectionLimit`, `TestDoors`; launch tests `TestOnlyThisComputer` and `TestOtherDevices` on three systems; in the browser test the second person joins over HTTPS, and a phone waits until the data is unlocked. Not done: Tailscale with an account, a real phone, and starting with the computer over a real restart; these belong to the trial by hand in M6.11.

### M6.5 - Installing on a phone

- Manifest and icons. A service worker that stores only the page "not reachable" and the program files, never an answer of the API.
- The page says plainly that the device needs a connection to the instance.
- A script that does not arrive leaves the page at "Loading…" (seen in M6.4). Over a network this happens; the page has to say so and offer to load again.

Acceptance: Chrome reports the page as installable over HTTPS; a test searches the stored files of the browser after a session and finds no financial data; after an update of the program the new files are used; without a connection the page explains it. Installing on an iPhone and an Android phone is tried by hand in M6.11.

Done: the manifest comes from `internal/transport/httpserver/manifest.go` with the name from `internal/branding`; icons in `web/static/icons`, made with `make icons`; service worker `web/worker/sw.ts`, page `web/static/unreachable.html`, and `web/src/reload.ts` for a page that did not load completely. Decided while implementing: the service worker keeps only the page "not reachable" and not the program files. They would not help without a connection, and after an update old and new files could be mixed. A computer that sleeps does not refuse a connection but stays silent, so the page appears after ten seconds; it also appears when only the proxy answers. After a failed start the link of an invitation is not lost. If the first answer of the API was missing, the page used to go on with empty lists of currencies; now it offers to load again. Found while preparing: Chrome on Android sends the address and the icons to a server of Google when a person installs the page; the instructions say so. Instructions: [Access from other devices](../remote-access.md#on-the-home-screen-of-a-phone). Tests: `TestManifest`, `TestRoutes`, `web/test/page.test.ts`; `unreachable.test.ts` in the browser (lost, silent and changed files, no answer, only a proxy); the browser test asks Chrome whether the page can be installed over HTTPS and searches all files of the browser after a session for texts of accounts and transactions. Not tried: real phones, and downloads inside the installed page on an iPhone (M6.11).

### M6.6 - Accessibility and languages

- Target: WCAG 2.2 level AA. An automatic check of every page in every theme with axe-core, which is used only in tests; the license is reviewed like that of every component.
- The browser test walks through the main tasks with the keyboard alone: sign in, record, import, budget, approve. Focus, messages and tables are announced.
- Empty pages say what to do next. Amounts, dates and months in German and English with several currencies are compared with fixed expectations. Tablet width is tested in addition to phone and desktop.

Acceptance: no finding of the automatic check without a written reason; the main tasks work without a mouse; a list of what was tried by hand with a screen reader, and what was not.

Done: [Accessibility and languages](../accessibility.md) lists what is checked, the five exceptions with their reasons, and what nobody tried. `web/test/browser/accessibility.test.ts` visits all pages of an invented household (`household.ts`) and of an empty space at three widths, does the main tasks with the keyboard, and compares amounts and dates in four regions. axe-core 4.14.1 (MPL-2.0) is a tool for tests only; a new test reviews the licenses of all npm packages. Found and corrected: on a phone two estimates of five digits ran into each other; after most actions, and when deleting asks again, the focus was lost; every page had the same title; rows had buttons with the same name that did not say to which row they belong; tables that scroll could not be reached with the keyboard; the number of the unusual transactions of the last space stayed on the overview of an empty one; "-0.00" in saving goals; a text too weak in front of the mountains; days had no mark for the focus. Decided while implementing: the title of the tab never contains a name, because browsers keep it in their history. Not tried: any screen reader. What Chrome hands over to one was read on 15 pages; one task with a real device belongs to M6.11.

### M6.7 - Regular backups and checks of the data

- The administrator chooses a folder, how often and how many to keep. The running program makes the backup, verifies it and removes the oldest of its own beyond that number, never another file. A failed or overdue backup is shown to the administrator.
- "Back up now" on the page, without stopping the program. Backups made before a migration get a limit, too.
- `moolah check` examines the database, the balance of every entry and all references, and changes nothing.
- `moolah compare` tells whether two data directories contain the same: accounts, entries, adopted budgets and audit. The gate needs this, and a person can check a restored backup with it.
- An update with data of every earlier schema since M1, from stored synthetic data directories.

Acceptance: a backup while others are booking is complete and consistent; a full disk, a missing folder and an ended program leave the last good backups untouched; restored elsewhere, `compare` finds no difference, and finds each one that a test makes.

Done: migration 0034 with the plan and a list of the own files; `internal/backup` decides when, where and how many, `internal/instance` writes and verifies; page "Backups" for the administrator and a notice on their overview; commands `moolah check` and `moolah compare`; instructions in [Backups](../backups.md). Decided while implementing: only files in the own list are deleted, and only while they have the size they were written with; if none of the earlier backups is in the folder, the program stops instead of writing, because the place of a disk can exist without the disk; a restored instance forgets plan and list, so that two copies never look after the same files; the folder can be chosen only on the computer itself, other devices see whether all is well; a backup is due four hours early, so that somebody who starts the program at about the same time every day gets one every day. Of the backups before an update the newest three stay, and an update that fails without changing anything leaves none. `compare` reads all tables, not only the four that were planned. The data of every schema from 4 to 33 was recorded with the program of that time (`test/history`); all 30 are updated without a lost or changed field. Tests: `TestSchedule`, `TestFailuresKeepBackups`, `TestLostFolder`, `TestForeignFiles`, `TestInterrupted`, `TestBackupWhileBooking`, `TestKillDuringBackup` (killed processes on three systems), `TestMigrationBackups`, `TestEveryEarlierSchema`, `TestExamine` (breaks each rule), `TestCompare` (changes each field of each table), `TestBackups`, launch test `TestUpdate` with an encrypted data directory from the end of M1, browser test. A full disk was tried by hand, under the folder and under the data. Measured with 100,000 entries: a backup of 151 MB takes 6 seconds, recording a transaction meanwhile at most 16 ms, `check` 10 seconds. Not tried: a power failure, a disk pulled out while writing, network drives.

### M6.8 - Activity page and keeping statement files for a time

- The owner of a space sees who did what in it, people and agents, in words and by pages, without the content of other spaces. Everybody sees their own sign-ins.
- For kept statement files: until deleted, or for 3, 12 or 24 months after booking. Downloads are recorded.

Acceptance: the route test covers the new page in every role; each kind of audit entry has a text in both languages, which a test checks; files are deleted on the day and not earlier; the page says that earlier backups still contain them.

Done: migration 0035 with an index and `keep_months`; `internal/activity` with the list of all kinds, `GET /api/v1/spaces/{space}/activity` for owners and `GET /api/v1/activity` for the own account; page "Activity" below the settings of the space, and a list on the page "Password and devices". Decided while implementing: writing a kind that is not in the list fails, so that no entry can be without a text. The own list also has refused sign-ins with the own name, and changes outside of spaces, not only sign-ins; the browser is named as long as the session exists. A correction is one line and not two, and a booking by an agent is not told a second time as a call. Calls of agents and refusals that follow each other are put together with their number; of everything else each time is shown. The months count from the day of booking where the person who booked lives, and apply to all files of the space, also to those kept before and after keeping was switched off; the page says so next to the choice. A draft of the same file delays the deletion. The program deletes when it is unlocked and every 15 minutes. `TestMigrateFormat` was replaced by two cases in `TestImportTriggers`, because `TestEveryEarlierSchema` updates such data with the program of that time. Tests: `TestSpaceActivity`, `TestActivityPages` (many entries at the same time, new ones meanwhile), `TestActivityUsesIndex`, `TestPersonActivity`, `TestActivity`, `TestKeptUntil` (ends of months, time zones), `TestDeleteExpired` (a second before the day and on it), `TestExpiredFiles` (the program with an invented clock, closed and running), i18n test, browser test, accessibility tour. Measured with 100,000 entries: a page of the activity takes 2 ms.

### M6.9 - Access rights on Windows, logs

- The data directory, secret files and backups get access rights for the user only on Windows, and wider ones are refused like on the other systems.
- A test runs the main tasks with marked texts, amounts, names and secrets, and searches the output of the program for them. A test fails for a new outgoing connection in the code, which so far was searched by hand.

Acceptance: both on the three systems of CI; an existing data directory on Windows gets the rights with the next start.

Done: `internal/privatefile` creates files and checks files and directories on all systems; on Windows a list of its own takes the place of the inherited rights. Decided while implementing: administrators and the system keep access on Windows, as root has it elsewhere and as in every user profile; without them, nobody could easily open a backup after Windows was installed again. A data directory that never had rights of its own gets them silently, also for each file in it, because on Windows a file can be opened without access to its directory; if somebody shares it afterwards, the program refuses to start and names the command. A disk without access rights is refused for the data, but not for backups. In a network folder nothing is set, because the user could lose access; there the data directory is not checked, secret files are. `TestOutput` found one flaw: `moolah mcp` wrote messages that the instance refused into the log of the client, including their content. Now only the client gets that text. `internal/connections` lists what could connect elsewhere: `moolah mcp` and the language model, both only to this computer, the start of the own program to read a PDF, and the unused client in the library for agents. Tests on three systems: `TestCreate`, `TestRead`, `TestFilesArePrivate`, `TestAcquireRefuses`, `TestRefusedCertificates`, `TestUpdate` (data from the end of M1, shared with everybody on Windows), `TestOutput`, `TestNoNewConnection`, `TestPages`; on Windows also `TestDirectory`, `TestCommandForFile` (runs the commands from the message), `TestOtherOwner`, `TestWithoutList`, `TestDiskWithoutRights` (a disk with FAT). Not tried: a second real user on Windows, and network folders.

### M6.10 - Release builds

- A workflow of its own, started by hand or by a tag, builds the six executables, `SHA256SUMS`, and a list of components (SBOM) in a common format, and has GitHub confirm the origin (artifact attestation). It creates a draft only. Publishing is always done by the product owner.
- Built twice in different folders, the files have to be identical.
- The launch test runs on all six targets in this workflow. In every PR it stays with three, because macOS runners are scarce.
- Instructions for installing, checking the origin, updating, going back and removing, also for the warnings of macOS and Windows about unsigned programs.

Acceptance: a trial run creates the draft with all files; each target was launched or is named as untested; a changed file fails the check that the instructions describe.

Done: `.github/workflows/release.yml`; `internal/release` completes `make release` with `SHA256SUMS` and the list of components in the format CycloneDX 1.6, which `internal/components` writes. Instructions: [Installing, updating and removing](../install.md), and [Making a release](../releasing.md) for the product owner. Decided while implementing: the list is made by code of our own, because tools for this see neither SQLite nor the fonts inside the program; the executables no longer contain the state of the repository, because a tag added later would change them, only version and commit; the Go version is exactly that of `go.mod`; the job that may write runs nothing from the repository; a failed launch stops the release, a missing computer does not; the workflow refuses a version that exists. Checking the origin with the program of GitHub needs an account there, so the instructions also have a way without one. Tests: `TestDocument`, `TestDocumentRefuses`, `TestSQLite` (the version in the list is the real one), `TestExamine`, `TestSums`; the list was checked once against the official schema. A run on a branch, without confirming the origin and without a draft, built identical files on two computers of GitHub with different processors, and all six targets were launched; a build of the same commit on the computer of the product owner gave the same files, too. The commands for checksums and for removing the mark of a download were tried on macOS (both processors) and Windows (both processors), and going back after a change of the data with the versions before and after migration 0035. The trial run from `main` on 2026-12-24 created the draft `v0.7.0-trial.1` with all files after launching all six; a changed copy was refused by its checksum and by the check of the origin, in the workflow and after downloading the draft; the page that confirms the origin shows the checksums without an account, also while the release is a draft. Nothing was published. Not tried: the warnings of macOS and Windows about unsigned programs, which do not appear on computers of GitHub, and Smart App Control.

### M6.11 - Trial with two people and gate evidence

- An automatic run: two people with two browsers over HTTPS, one shared and two private spaces, every kind of report, search and export tried across the border; then a backup, a restore and a comparison.
- By hand, with invented data and a list to follow: two real devices of the product owner, one of them a phone, including installing and one task with a screen reader.
- Measured with 100,000 entries in each of three spaces: the view over several spaces within 1 second, the activity page within 300 ms, a backup without noticeable delay for others (a booking within 1 second).
- Updated threat model and user texts.

Automatic part done (2026-12-25); the part by hand is open, with [a list to follow](m6-trial.md). `web/test/browser/trial.test.ts` starts the finished program: Anna on a wide screen and Bea on a phone, both through the door for other devices, except for the setup and their agents, furnish their private spaces with something of each kind, and use the shared one at the same time. Then:

- Both get the same answer to every report of the shared space. What is read with `GET` comes from the description of the API, so a new report cannot be forgotten; the eight that calculate or export with `POST` are listed in the test.
- No answer to one contains a text or an ID of the other, except the person and the shared space.
- Every report, search and export of the other person's spaces gets the answer for a space that does not exist, and their records in a space of one's own the answer for a record that does not exist. The same holds when somebody repeats all they did with a record of the other person in each place, 90 attempts for each.
- Whatever one of them records alone, from each kind of transaction to budgets and rates, changes no answer to the other, apart from the time when they last used the program. This finds a sum that counts too much without naming anything.
- No page shows anything of the other person, also when somebody types in the addresses with their IDs. With the role to read there is no export.
- A backup is restored into another folder; `moolah compare` finds no difference, `moolah check` no problem, and both people get the same reports from the restored instance. The activity is left out there, because the test itself adds exports to it; `compare` covers it. Afterwards no file of the two browsers contains what they saw.

Tried against three programs with a flaw made on purpose (goals of all spaces listed, a budget found by its ID in every space, movements of all spaces added up): the test found each. The third one only after it recorded every kind of transaction and not just an expense.

Found and corrected: a restored backup kept the sessions it contained, so a device that was signed out since, for example a lost phone, would have been signed in again. Now everybody signs in again after restoring (`TestRestoredSignsOut`). What else comes back with a backup is in the [instructions](../backups.md#restoring).

Measured with 100,000 entries in each of three spaces (`TestMeasureSpaces`), on the computer of the product owner:

| Task | Time | Limit |
| --- | --- | --- |
| Three spaces together | 366 ms | 1 s |
| Activity of a space | 2 ms | 300 ms |
| Recording by another person during a backup | at most 22 ms, 9 ms without | 1 s |
| The backup itself, 580 MB | 23 s | none |
| `check` | 34 s | none |

## Exit gate

The gate is not passed before the trial by hand.

| Gate requirement | Planned evidence |
| --- | --- |
| Two people share only the intended space using two reachable devices | M6.2, M6.4, `trial.test.ts`; open: two real devices, parts B to D of the trial by hand |
| Unauthorized access to accounts, reports and exports denied | `TestSpaceRoutes`, `TestRemoteHasLess`, `trial.test.ts` |
| Smoke tests of the single executable for each supported system | M6.10, all six launched in the trial release |
| Clean backup restored elsewhere, ledger and budget compared | `TestCompare`, `trial.test.ts`; open: once by a person, part H |
| Accessibility and locale tests, documented limits | M6.6, [Accessibility and languages](../accessibility.md); open: one task with a screen reader, part E |

## Not in M6

- MCP from other computers, OAuth, language models on other computers.
- Passkeys and a second factor.
- Working without a connection, and synchronization (after beta).
- Certificates made or fetched by the program.
- Signing with paid certificates of Apple and Microsoft, packages for app stores or package managers, and updates by the program itself. The program does not ask any server for new versions.
- A key for each space; deleting a person.
- Statement layouts of further banks. These belong to M2 and wait for structure reports of real files.

## Risks

- **The network is a new boundary.** Until now a mistake was reachable only from the computer itself. Therefore a door of its own that offers less, off by default, and a review of all public routes in M6.4.
- **Getting HTTPS is work.** If the instructions are too difficult, people give up or look for shortcuts. The trial by hand shows whether they are good enough.
- **A wrong picture of privacy.** People can think that nobody can read their private space. The notice before joining says who can.
- **Automatic backups on the same disk** protect against mistakes, not against losing the computer. The page says so when the folder is on the same disk as the data, where this can be recognized.
- **Automatic checks find only a part** of the problems with accessibility. The rest needs people.

## Decided on 2026-12-22

| Decision | Result |
| --- | --- |
| ADR-0016: how other devices reach the program | A door of its own; HTTPS through a proxy on the same computer, or with certificate files; none made by the program |
| ADR-0016: setup and passphrase from other devices | No, only on the computer itself |
| ADR-0016: MCP from other computers | Not in M6 |
| ADR-0017: how people join | Only by the link of an owner of a shared space, once and within 7 days |
| ADR-0017: administrator | The person who set up the instance; no access to spaces of others |
| Signing for macOS and Windows | Not in M6: checksums and confirmed origin instead; the instructions explain the warnings |
| Standard for accessibility | WCAG 2.2 level AA |
