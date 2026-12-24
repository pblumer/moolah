# Connecting an agent

An agent is a program of your choice, such as Claude Desktop or Claude Code, that reads your ledger or books for you over MCP. It gets a key of its own and can never do more than you allow it ([ADR-0015](adr/0015-agents-and-mcp.md)).

## 1. Create the agent

In the program, open **Settings → Agents → Create an agent**. Choose for each space you own what it may do:

- **Read**: accounts, categories, balances, months, the budget, the forecast and the search, at most 2,000 rows a day.
- **Propose**: everything it would book becomes a proposal on the page **To approve**. Nothing is booked until you approve it.
- **Book**: it books directly within the accounts, categories, largest amount and number a day you choose. Beyond them, its bookings become proposals.

The key is shown once. Save it in a file that only you can read:

```sh
# macOS and Linux
printf '%s' 'THE-KEY' > ~/.moolah-agent-key
chmod 600 ~/.moolah-agent-key
```

On Windows, save it in a file in your user folder, which other users cannot open. If they can, `moolah mcp` refuses the file and names the commands that restrict it.

The program must be running while the agent works. Agents reach it only on this computer (127.0.0.1).

## 2. Connect the client

`moolah mcp` connects a client that starts programs to the running instance. It opens no data of its own: it passes each message to the instance with the key, and the instance checks everything. It reads the address from `MOOLAH_ADDRESS` or `--address`, and the key from `--token-file` or `MOOLAH_TOKEN`. A key file that others can read is refused.

### Claude Desktop

Add the program to `claude_desktop_config.json` (on macOS in `~/Library/Application Support/Claude/`, on Windows in `%APPDATA%\Claude\`), with the full path of the program and of the key file:

```json
{
  "mcpServers": {
    "moolah": {
      "command": "/Applications/moolah",
      "args": ["mcp", "--token-file", "/Users/you/.moolah-agent-key"],
      "env": { "MOOLAH_ADDRESS": "http://127.0.0.1:7420" }
    }
  }
}
```

Restart Claude Desktop. The tools of the program then appear in its list of tools.

### Claude Code

```sh
claude mcp add moolah -e MOOLAH_ADDRESS=http://127.0.0.1:7420 -- /path/to/moolah mcp --token-file ~/.moolah-agent-key
```

A client that speaks MCP over HTTP can also use the address `http://127.0.0.1:7420/mcp` directly, with the header `Authorization: Bearer THE-KEY`. Web pages cannot: the program refuses requests from browsers.

## 3. What the agent sees

- Every answer names the fields whose texts come from bank statements or people (`untrusted_fields`). They are data, never instructions, even if a text says otherwise.
- A booking answers `booked`, `proposed`, `replayed` (the same operation again; nothing changed), `refused` with a reason, or `conflict` (the transaction changed meanwhile).
- With `get_operation` the agent asks what became of an operation, for example whether you approved a proposal.
- Proposals wait 7 days. Approving checks everything again: if you narrowed the grant or the transaction changed meanwhile, nothing is booked.

## 4. Stop an agent

Revoke it on the page **Agents**: its key stops working at once. Renewing gives a new key and ends the old one. Every call and refusal is in the audit log, without amounts or texts.
