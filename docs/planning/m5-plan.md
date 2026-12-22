# M5 implementation plan

Status: approved by the product owner on 2026-12-21, together with [ADR-0015](../adr/0015-agents-and-mcp.md). Scope is work package M5 of the [beta program](beta-program.md).

## Outcome

A person lets an agent of their choice, such as Claude, read the finances of one space and do routine bookkeeping in it: enter a receipt, split a payment, fix a category, reverse a mistake. The agent can do only what the person allowed, within amounts and categories the person chose; what is beyond them waits for the person's approval. Every call is audited, and the person can stop the agent at any moment. No agent can move real money, because the program cannot.

## Delivery order

Eight narrow PRs. Each leaves `main` usable.

| PR | Content | Depends on |
| --- | --- | --- |
| M5.1 | Spike: MCP version, library, transport, size of the binary | ADR-0015 accepted |
| M5.2 | Agents, tokens, expiry, revocation; the agent as a principal in every service | M5.1 |
| M5.3 | Read tools over MCP, with limits against copying everything | M5.2 |
| M5.4 | Booking tools with limits per grant | M5.3 |
| M5.5 | Proposals and approvals | M5.4 |
| M5.6 | `moolah mcp` for stdio clients, and a sample agent | M5.3 |
| M5.7 | Category suggestions from a local language model | M5.2 |
| M5.8 | Measurements, attacks and gate evidence | All |

### M5.1 - Spike

- Check the official Go SDK of MCP: license, dependencies, build without CGO on the six release targets, size of the binary, support of protocol version 2026-07-28 without sessions.
- A tool that answers with the program version, served at `/mcp` on 127.0.0.1 and called by the SDK's own client in a test. Requests with an `Origin` header and without a token are refused.
- Record the result in ADR-0015: SDK pinned, or a small implementation of tools only.

Acceptance: the release builds of CI stay without CGO; the size of the binary and the licenses are recorded; the test calls the tool and is refused without a token.

Done: `internal/transport/mcpserver` with the SDK and the tool `get_version`, served at `/mcp`. `TestVersion` calls it with the SDK's client and checks that version 2026-07-28 is used without a session; `TestOlderVersions` that clients of the versions 2024-11-05 to 2025-11-25 get the same tools, without a session and only with a token. `TestRefused` checks that a missing, wrong or non-Bearer token, a cookie, a token in the URL, an `Origin` or `Sec-Fetch-Site` header and a GET are refused; `TestAgentsWithoutTokens` that the program refuses every token until M5.2, and that the host check comes first. Result in [ADR-0015](../adr/0015-agents-and-mcp.md#result-of-the-spike-m51-2026-12-21).

### M5.2 - Agents

- Tables for agents, their grants per space and their tokens; migration and triggers like those of the other tables.
- Page "Agents" in the settings: an owner creates an agent for spaces they own, chooses read, propose or book, the accounts and categories, the largest amount and the number a day, and the expiry. The token is shown once. Revoke, renew, change the grant, see the last use.
- `space.Scope` gets the agent as principal. Every service that checks a capability works unchanged; a new check rejects an agent where only a person may act (members, settings, exports, imports, budgets, approvals).
- The REST API refuses agent tokens; `/mcp` refuses sessions.
- Audit: created, changed, renewed, revoked, every call with its outcome.

Acceptance: an expired, revoked or renewed token is refused at once; an agent whose person lost the role is refused; an agent cannot reach a route of the REST API; every refusal is audited. Route test for the new pages.

Done: migration 0025 with `agent`, `agent_grant` and `agent_grant_account`; the database refuses grants for spaces the person does not own, accounts of another space, changes of a revoked agent and deletions. `internal/agent` creates, changes, renews and revokes agents, authenticates the hash of a token and gives a scope per call. `space.Scope` knows the agent: it needs the grant and the current role of the person (`AuthorizeAgent`); an agent gets at most View and Post. The 36 use cases only a person may do check `CanAsPerson`; `AuthorizeOther` keeps an agent out of a second space, which a movement between spaces would otherwise have reached through its person. `ChangeRole` exists for the test that an agent loses what its person loses; managing members follows in M6. Page "Agents" below the settings; the key is shown once together with the address of `/mcp`. Audit: `agent.created`, `.changed`, `.renewed`, `.revoked` by the person; `agent.refused`, `agent.scope` and `agent.call.<tool>` by the agent. Tests: `TestAgents` (API, REST refuses the token, renewal and revocation at `/mcp`), `TestAgentScopes` (grant and role, every person-only use case, second space), `TestAgentRecords` (triggers, expiry, audit, no token stored); `TestReviewedRoutes` lists the five new routes.

For M5.4: writes by an agent are still recorded with its person as author (`created_by`, audit), and the operation fingerprint names the person; the largest amount is in the currency of the space only. (Done in M5.4: the audit and the operation name the agent; `created_by` stays the person.)

### M5.3 - Read tools

- `list_spaces`, `list_accounts`, `list_categories`, `get_balances`, `search_transactions`, `get_month`, `get_budget_comparison`, `get_forecast`, `list_unusual`, `list_recurring`. Inputs and outputs have JSON schemas; amounts are decimal strings with their currency, never numbers.
- Pages of at most 100 rows; at most 2,000 rows a day per agent and space, then a clear error until the next day. Texts that came from banks are marked as such in the output, so that an agent can tell data from instructions.
- Errors name a code and never reveal whether something exists in another space.

Acceptance: every tool in a space without a grant answers the same as for something that does not exist; IDs of another space, aggregates and search find nothing there; the daily limit stops a loop that pages through 100,000 entries; the outputs agree with the REST API for the same request.

Done: eleven read tools in `internal/transport/httpserver/mcptools.go`; besides the ten above `list_budgets`, because the comparison needs the ID of a budget. Each tool runs the handler of the REST route for the same request with the scope of the agent, so both answer alike by construction; around it come the page, the daily limit, the audit of every call and the list `untrusted_fields` of the fields whose texts come from bank statements or people. Lists that the REST API returns whole are cut into pages of 100 with a cursor; the search pages itself; reports of one space (month, comparison, forecast, balances, unusual, recurring) are returned whole and count all their rows. Migration 0026 counts the rows per agent, space and day (UTC); a page that would exceed 2,000 is refused whole with `read_limit`. A space without grant gives `space_not_found`, like an unknown one. Tests: `TestReadTools` compares every tool with the REST API, tries each in a space without grant and in an unknown one, and searches with every account and category of a space without grant; `TestReadLimit` pages through the search until the limit stops it; `TestCountReads`, `TestPage`. The loop through 100,000 entries is measured with M5.8.

### M5.4 - Booking tools

- `record_transaction` (with several parts, so also a split), `categorize_transaction`, `reverse_transaction`. Every call needs an operation ID; the expected version where something is changed.
- The limits of the grant are checked in the application service, not in the adapter: allowed accounts and categories, the largest amount (converted with the rate of the day if the account has another currency; without a rate it is beyond the limit), and the number a day.
- Answers: `booked`, `replayed`, `refused` with a reason, `conflict`.

Acceptance: each limit refuses one step above it and allows the step at it; the same operation ID with the same input books once, with another input it is refused; two calls at the same time with the same ID book once; a refused call changes no table (compared row by row).

Done: `record_transaction`, `categorize_transaction` and `reverse_transaction` in `internal/transport/httpserver/mcpbook.go` run the REST handlers with the scope of the agent and answer `booked`, `replayed`, `refused` with a reason (`level`, `kind`, `account`, `category`, `amount`, `rate`, `per_day`, `operation`) or `conflict`. The ledger service checks every booking of an agent through `agent.Service.Allow` with the grant as it is at that moment; "Not categorized" is no category and always allowed. The largest amount applies to each posting on an account, converted into the currency of the space with the rate of the day of the transaction. Migration 0027 counts the bookings per agent, space and UTC day inside the transaction of the booking, so a repeated or refused call counts nothing. Correcting, posting journal entries and reversing single entries are now for people only; agents reverse whole transactions with the version. The operation ID includes the agent, and the audit names the agent as actor; entries still name the person in `created_by`. Tests: `TestAgentLimits` (each limit at and one step beyond, all tables compared row by row except the audit, the agent and its reads), `TestAgentOperations` (eight calls at the same time, repeat, other input), `TestBookingTools` (answers of the tools).

### M5.5 - Proposals and approvals

- `propose_transaction` and `propose_categorization`, and booking beyond a limit that the grant allows as a proposal. `get_operation` tells an agent what became of its operation.
- A proposal stores the tool, space, agent, operation ID, normalized input, its hash and the versions. It expires after 7 days.
- Page "To approve" with the exact content, who proposed it and why; approve or refuse. Approving checks everything again and books with the stored operation ID.
- No tool approves. An approval cannot be reused for another input.

Acceptance: approve, refuse, expired, approved after the grant was narrowed (refused), approved after the transaction changed (conflict), approved twice (booked once), input changed after the proposal (refused); the agent sees the right state each time. The browser test approves a proposal on a phone.

Done, first part (the page and the browser test follow in a second PR): `propose_transaction`, `propose_categorization` and `get_operation` in `internal/transport/httpserver/mcpbook.go`; `record_transaction`, `categorize_transaction` and `reverse_transaction` answer `proposed` instead of refusing when the booking is beyond an account, category, amount, rate or the number a day, and always for an agent whose grant is to propose. Migration 0028 adds `proposal` (exact command, hash of the operation, the limits it was beyond, the reason of the agent, expiry after 7 days, decision) and `agent_operation`, so that an agent asks only about its own operations; the state is derived: booked once the operation is in the operation table, else refused, expired or proposed. People list, approve and refuse proposals at `/api/v1/spaces/{space}/proposals`, naming the hash of what they saw. Approving runs the stored command in the ledger service with the operation ID of the proposal, after checking the grant, the role of the agent's person and every limit except those that made it a proposal (`agent.Service.Beyond`); the store marks it approved in the same transaction, only while open and not expired. Approved bookings do not count for the daily limit of the agent: it counts what an agent books by itself. Tests: `TestAgentProposals` (approved, refused, expired, grant narrowed or reduced to read, transaction changed, approved by eight at once, other input, the store's own check), `TestProposalTools` (the state an agent sees at each step), `TestSpaceRoutes` (roles and other spaces for the three routes).

Done, second part: page "To approve" (`web/src/approvals.ts`), in the navigation and below "More" on a phone. It shows each open proposal from the stored command: the agent, the transaction with date, account, categories, amounts, counterparty, note and tags, or the transaction to categorize or reverse; the limits it is beyond; the reason of the agent; until when it waits. All texts are inserted as text. Approve and refuse send the hash of the proposal, then the page shows what became of it, also after a refusal by the server. Below come the last 20 decided ones. The browser test creates an agent that proposes, lets it propose over `/mcp` as a program without an Origin, approves on a phone screen of 320 pixels in German and English, and then asks `get_operation`, which answers booked. M5.5 is done.

### M5.6 - stdio and a sample agent

- `moolah mcp` reads the address and the token from the environment or a file with private permissions, forwards messages to the instance and opens no database.
- A sample agent in the tests: it reads the fixture statements of `testdata/statements`, records only the transactions its grant allows, proposes the others, and then reads the committed state back. It runs against a real instance through `moolah mcp`.
- Instructions for Claude Desktop and Claude Code in the documentation.

Acceptance: the sample agent books exactly the allowed fixture transactions and proposes the rest; after approval it sees them booked; with a revoked token it gets nothing; the launch test on three systems starts `moolah mcp`.

Done: `moolah mcp` (`cmd/moolah/mcp.go`) reads messages from stdin, one per line, posts each to `/mcp` of the instance with the key of the agent and writes the answers to stdout; it opens no database. The address comes from `MOOLAH_ADDRESS` or `--address` and must be on this computer; the key from `--token-file`, refused if others can read it, or `MOOLAH_TOKEN`. It sets the HTTP headers that MCP 2026-07-28 asks for besides the body (`MCP-Protocol-Version` from the message, `Mcp-Method`, `Mcp-Name`), and for older clients the version negotiated by `initialize`. A refused key is answered as an error of each request and said on stderr. `TestSampleAgent` in `test/smoke` starts a real instance and the agent through `moolah mcp` with the official client, checks that version 2026-07-28 is used, records the six rows of `camt-02.xml` with the category it guesses: the three expenses for groceries up to 100 on its account are booked, the others proposed; the person approves them, the agent sees all booked and reads the balance back; after revoking, it gets nothing. The launch jobs on Linux, macOS and Windows run it. `TestMCPEndpoint` and `TestForward` check addresses, headers, versions, notifications and refused keys. Instructions for Claude Desktop and Claude Code: [Connecting an agent](../agents.md).

### M5.7 - Category suggestions from a local model

- Off by default. The owner of a space enters the address of a model on 127.0.0.1; other addresses are refused. The page lists what is sent.
- For a transaction without a category: date, amount, currency, counterparty, text and the names of the categories. The answer must be one of the sent categories, by its number in the list; anything else is ignored. It is a suggestion in the inbox, never a booking.
- Time limit and size limit for the answer; the program works the same when the model is missing.

Acceptance: a fake model in the test that answers with instructions, unknown categories, too much text, too late, or nothing at all: each time no booking and no other category than one that was sent. A transaction text that tries to instruct the model cannot reach a category of another space. No request leaves 127.0.0.1.

Done: the owner names a model in the settings of the space (`model_address`, `model_name`; table `space_model`, migration 0029; only `http://127.0.0.1:PORT`). Under «Without a category» a person who may post asks it about one transaction (`POST /api/v1/spaces/{space}/inbox/{transaction}/model`); agents cannot. `internal/localmodel` speaks `/v1/chat/completions` (Ollama, llama.cpp, LM Studio): the instructions, the numbered names of the open categories of the transaction's kind, and the transaction as JSON (date, amount, currency, counterparty, text, each text at most 300 characters). Its connections can only reach 127.0.0.1 (checked when dialling), use no proxy and follow no redirect; one question at a time, 30 seconds, 64 KiB. Only an answer that is the number of one of the categories counts; it preselects the category, and a person saves. Each question is audited (`model.asked`) without content. Tests: `TestModelSuggestions` (instructions, unknown numbers, an ID of another space, too much, nothing, an error, a missing model; no booking, the inbox unchanged, only categories of this space and of the right kind; nothing of another space or any ID sent; roles), `TestAnswers` (also too late), `TestNowhereElse` (redirect, missing model, another computer), `TestLoopbackOnly`, `TestAddress`, `TestPick`; the browser test sets a fake model, asks it in the inbox and switches it off. Instructions: [Category suggestions from a local language model](../local-model.md).

### M5.8 - Measurements and gate evidence

With 100,000 entries on the CI runner: a read tool within 300 ms, a booking within 300 ms, the daily limit within 1 second of the first refused page. Attacks from the security design as tests: payload substitution, replay, approval after a change, an agent of another person, a token in a URL or with a browser origin. Updated threat model and user texts.

Done: `TestMeasureAgents` in `internal/transport/httpserver/measure_test.go` calls the tools through the whole server, as an agent does, in a space with 100,000 entries; `make measure` runs it after `TestMeasure`, one package after the other. The filling moved to `FillForMeasure`, which, like the test, exists only in builds with the tag `measure`. `TestAttacks` in `internal/transport/httpserver/attacks_test.go` plays the attacks against the whole server: the hash of another proposal, another payload with the same operation, a replay, approval after the grant was narrowed, an agent of another person (it cannot be granted a space of others and gets `space_not_found` there), and the key in the URL, the path, a cookie, with a browser origin, with another scheme or at the REST API; a request with the right key is the control. Nothing is booked twice.

Found and fixed: a booking in a space with 100,000 entries took 582 ms. Without statistics, SQLite read all entries of the space to find the entries of one transaction, its refunds, and to check that no refund exceeds its expense. Writing `+space_id` keeps the condition but makes it use the index for the transaction (`internal/storage/sqlite/ledger.go`). A booking takes 8 ms now; showing a transaction and recording one by a person are faster, too.

## Exit gate evidence

All tests named here run in CI on Linux, macOS (arm64) and Windows (amd64), except the browser test and the measurements, which run on Linux only. Their data is invented.

| Gate requirement | Evidence |
| --- | --- |
| Denied, approved, replayed, expired and conflict flows show no way around the checks | `TestAgentProposals` (store: replay, another payload, a wrong hash, approved, refused, expired, narrowed grant, a changed transaction, eight approvals at once book once), `TestAgentLimits`, `TestBookingTools`, `TestProposalTools`, `TestAttacks`; the store refuses a second decision and an expired approval itself (`proposal_fixed`, `approveProposal`) |
| Negative tests for other spaces and for copying many rows | `TestReadTools` (every tool in a space without grant and in an unknown one, with every account and category of another space), `TestReadLimit`, `TestAttacks` (an agent of another person), `TestSpaceRoutes` for the new routes, `TestModelSuggestions` (nothing of another space reaches the model); with 100,000 entries the limit stops copying after 20 pages, the refused page in milliseconds |
| A sample agent records only allowed fixture transactions and sees committed state | `TestSampleAgent` through `moolah mcp` on all three systems (M5.6) |
| No real bank transaction is exposed | The tools are only those of ADR-0015 (`TestReadTools` checks the list of all 18); none pays, transfers or trades, and an agent's booking only records. The code opens no connection except to 127.0.0.1 (searched for M5.8; `TestMCPEndpoint`, `TestLoopbackOnly`) |
| Authenticated remote MCP strictly opt-in | `/mcp` only on 127.0.0.1 with a Bearer key; browsers are refused (`TestRefused`, `TestAttacks`). Remote access needs M6 and its own decision |
| Optional AI adapter: minimal data, no silent upload, no authority; prompt injection and leakage tested | Off by default, only a model on 127.0.0.1 named by the owner; only the number of a sent category counts and only preselects (`TestModelSuggestions`, `TestAnswers`, `TestNowhereElse`, M5.7) |

Measured with 100,000 entries (`make measure`; the middle of five calls through the whole server) on the CI runner in run 51116480878 for PR #59, and locally on 2026-12-22:

| Tool | CI runner | Locally | Limit |
| --- | --- | --- | --- |
| `list_accounts` | 118 ms | 191 ms | 300 ms |
| `get_balances` | 61 ms | 98 ms | 300 ms |
| `get_month` | 20 ms | 33 ms | 300 ms |
| `search_transactions` | 10 ms | 21 ms | 300 ms |
| `search_transactions` with a text | 96 ms | 158 ms | 300 ms |
| `record_transaction` | 5 ms | 8 ms (582 ms before the fix) | 300 ms |
| The first page refused by the daily limit | 5 ms | 8 ms | 1 s |

Limits: the measurement is one agent alone; the program answers one booking at a time anyway. Proposals are not measured separately; they use the same checks. What an agent does with the data it may read cannot be controlled by the program.

## Not in M5

- Remote access to MCP, OAuth, and agents on another computer (M6).
- Tools for imports, budgets, goals, scenarios, rules, exports, members or settings.
- Language models on other computers, and any use of a model other than a category suggestion.
- Agents that act in several spaces with one call.

## Risks

- **Instructions in data.** A text from a bank or a receipt can tell an agent to do something. The program cannot stop an agent from following it; it can make sure the agent cannot do more than its grant, and mark which texts came from outside.
- **Too generous grants.** If people allow everything, the limits protect nothing. The page starts with read only and small limits, and says what each choice allows.
- **Approval fatigue.** If every receipt needs an approval, people approve without reading. Limits that fit everyday purchases, and the exact content on the approval page.
- **The library moves fast.** MCP changed its core in 2026. The SDK is pinned, and the tools are a thin layer over the services, so a change of library touches only the adapter.

## Decided on 2026-12-21

| Decision | Result |
| --- | --- |
| ADR-0015 as a whole | Accepted |
| Library | Official Go SDK v1.7.0, confirmed by the spike |
| Who creates an agent | Owners of the space only |
| What an agent may do in M5 | Read, propose, and book within limits; no other tools |
| Language model | In M5 only a local one, only for category suggestions; external providers later |
| Older MCP protocol versions | Allowed from 2024-11-05, without sessions, decided after the spike |
