# ADR-0015 — Agents, MCP and approvals

Date: 2026-12-21
Status: Accepted by the product owner on 2026-12-21. Builds on [ADR-0004](0004-spaces-and-agent-access.md), [ADR-0008](0008-authentication.md) and the [security design](../architecture/security-privacy-mcp.md).

## Context

A person wants a program of their choice, such as Claude, to read their finances and do routine bookkeeping: enter a receipt, split a payment, fix a category. Such an agent can be wrong, can be misled by a text it reads, and can be in the hands of somebody else. So it must never be able to do more than its person allowed, never act outside the space it was given, and never be able to say that something was booked when it was not.

Three facts shape the decision. MCP is the common way for agents to call tools; its version 2026-07-28 has no sessions at protocol level, and every request carries its version. The program listens only on 127.0.0.1, and its database belongs to the running instance; a second process must not write to it. And everything a person can do already goes through application services that check the space, the role, the version and the operation ID.

## Decision

**An agent is a principal of its own**
- An owner of a space creates an agent with a name, for one or more of the spaces they own. The agent belongs to that person. It is never a member and never gets a session of a person.
- Its credential is a random 256-bit token, shown once; only its SHA-256 hash is stored. It expires after 90 days unless the person chooses between 1 and 365 days. The person can revoke it at once, and can make a new token, which ends the old one.
- An agent can do at most what its person can do in the space at the moment of each call. If the person loses the role, the agent loses it too.
- Every call and every change is audited with the agent, the person it belongs to, the space, the tool and the outcome. Amounts and texts of a call are not written to the log.

**Grants per space**
- *Read*: lists, balances, reports, search, budget comparison, forecast, unusual transactions. Pages of at most 100 rows; at most 2,000 rows a day per agent and space, so that the whole ledger cannot be copied quickly. Exports, statement files and members are never readable by an agent.
- *Propose*: a transaction or a category change that a person must approve before anything is booked.
- *Book*: record, split, categorize and reverse transactions directly, but only within limits the person sets: accounts and categories allowed, the largest amount of one transaction, and how many a day. What is outside the limits becomes a proposal, as long as it is allowed at all.
- Nothing else is a tool: no imports, budgets, goals, scenarios, rules, settings, members, grants, approvals, exports, deletions or bank payments. A real payment or transfer at a bank does not exist in the program at all.

**Approvals**
- A proposal stores the exact command: tool, space, agent, operation ID, the normalized input, its hash, and the versions it refers to. It expires after 7 days.
- A person with the right to book in the space approves or refuses it on a page of its own; an agent has no tool to approve. Approving runs the stored command with the operation ID it was proposed with, and checks everything again at that moment: the grant, the role of both, the limits other than the one that made it a proposal, and the versions. If anything changed, it is refused as a conflict and nothing is booked.
- The answer to an agent always says which of these it is: `proposed`, `booked`, `refused`, `replayed` (the same operation ID with the same input, with the first answer) or `conflict`. The same operation ID with another input is refused.

**Transport**
- The instance serves MCP over Streamable HTTP at `/mcp` on 127.0.0.1, with the token in the `Authorization` header. Requests with an `Origin` header are refused, so that no web page can call it. Cookies are ignored there, and the REST API refuses agent tokens.
- `moolah mcp` is a small process for clients that only speak stdio. It reads the address and the token from its environment or a file, forwards each message to the running instance and opens no database. If the instance is not running or is locked, it answers with an error.
- Protocol version 2026-07-28 and its successors, and the older versions from 2024-11-05 to 2025-11-25 that the library supports, always without sessions; the protection lies in the token, the rights and the limits, not in the version (amended on 2026-12-21). The tools are described with JSON schemas and versioned with the program. Remote access to MCP stays off; it can only come with the remote mode of M6, with HTTPS and its own decision.

**Library**
- The official Go SDK of MCP (`github.com/modelcontextprotocol/go-sdk`), pinned, if the spike shows that its license is compatible, it builds without CGO on all platforms and it adds little to the binary. Otherwise a small implementation of the part that is needed: tools only, no resources, prompts or sampling.

**Suggestions from a language model**
- Optional and off by default. In M5 only a model that runs on the same computer and is reached on 127.0.0.1 (for example Ollama), for one thing: a category for a transaction that has none. The owner of the space switches it on and sees what is sent: date, amount, currency, counterparty, text and the names of the categories.
- The answer must name one of the categories that were sent; anything else is ignored. It is shown as a suggestion that a person confirms. A model never books and never gets more rights than a suggestion.
- A provider on another computer needs a decision of its own later.

## Result of the spike (M5.1, 2026-12-21)

- The official Go SDK v1.7.0 is used. Its license is Apache-2.0, with parts still under MIT; it brings eight modules under MIT or BSD-3-Clause (listed in `internal/notices`), none with a NOTICE file. It builds without CGO for all six release targets. The binary grows by 2.0 MB, from 31.6 to 33.7 MB.
- `/mcp` runs the SDK without sessions (`Stateless`) and with JSON answers. The SDK's own client agrees on version 2026-07-28 and gets no session ID.
- The SDK also accepts clients that only speak the versions from 2024-11-05 to 2025-11-25, without sessions here as well. Decided on 2026-12-21: these versions stay allowed, so that clients that are not yet up to date work too (`TestOlderVersions`).

## Alternatives

- **Agents as members with a role.** Simple, but a role is too coarse for amounts and categories, and a stolen token would be as strong as a person.
- **One token for the whole instance.** Cannot be limited to a space, and cannot be revoked for one client.
- **Writing directly to the database from `moolah mcp`.** Two writers, and the checks of the services could be missed. Refused by ADR-0004.
- **OAuth for agents.** Required by MCP only for remote servers. On 127.0.0.1 a token per agent is simpler and as strong; OAuth may come with the remote mode.
- **External language models in M5.** Useful, but they send financial data to a third party; this needs its own consent model and is left for later.

## Consequences and residual risks

- A token in a configuration file can be read by other programs of the same user. This fits the threat model: they could also read the browser. Expiry and revocation limit the damage.
- An agent that is allowed to book can still book something wrong within its limits, for example a wrong category. It is audited and can be reversed; the limits decide how much can go wrong.
- A text in a transaction can try to instruct an agent. The program cannot prevent what an agent does with what it reads; it can only make sure that the agent cannot do more than its grant.
- New tables for agents, grants and proposals, and a principal that is not a person. Every service check that today asks for a person must also work for an agent.
