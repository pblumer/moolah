# ADR-0016 — Access from other devices

Date: 2026-12-22
Status: Accepted by the product owner on 2026-12-22. Builds on [ADR-0003](0003-staged-local-first.md), [ADR-0007](0007-sqlite-driver-and-encryption.md), [ADR-0008](0008-authentication.md) and the [security design](../architecture/security-privacy-mcp.md).

## Context

The program listens only on 127.0.0.1. A phone, a tablet or the computer of a partner cannot reach it, so two people cannot share a space in practice. The accepted architecture asks for a server mode that is chosen explicitly, uses HTTPS and requires a sign-in.

HTTPS needs a certificate that every device trusts. That is the hard part at home: a public certificate needs a name on the internet, and a certificate the program makes itself is not trusted by any phone. Without a trusted certificate, browsers show warnings, which people learn to ignore, and do not offer to install the page as an app.

The program opens no connection to other computers. Fetching a certificate by itself would end that.

## Decision

**Off by default, and a door of its own**
- Without options, nothing changes: 127.0.0.1 only, over HTTP.
- Remote access is a second listener with a port of its own. The local one stays as it is. Which door a request came through decides what it may do, never a header that somebody can write.
- The remote listener accepts exactly one public name, such as `https://moolah.example.net`, in `Host` and `Origin`. Every other name is refused.

**Two ways to HTTPS, both with a certificate from elsewhere**
- *Behind a proxy (recommended):* the remote listener stays on 127.0.0.1, and a program that provides HTTPS passes requests on to it: for example `tailscale serve`, which gets a certificate for devices of one's own private network, or Caddy. The address and port of the program itself are never open on the network.
- *Directly:* `--listen ADDRESS:PORT` with `--tls-cert` and `--tls-key`. TLS 1.3 only. A renewed certificate file is read without a restart, because a restart locks the data. A missing, expired or unsuitable certificate, or a key file that others can read, stops the start with a clear message.
- There is no option for HTTP on another address than 127.0.0.1.

**What the remote door does not offer**
- Setup, creating the first owner and entering the passphrase: only on the computer itself. A locked instance shows on other devices that somebody has to unlock it there. For a computer without a screen the passphrase file of `serve` remains.
- MCP. Agents stay on the computer of the instance (ADR-0015). Remote MCP asks for OAuth and gets a decision of its own if it is needed.
- Backups for download, because they contain the data of everybody.

**Sessions and limits**
- The cookie of the remote door is `Secure`, has the prefix `__Host-` and works only there; a session of one door is not accepted at the other. `Strict-Transport-Security` is sent for the public name only, without subdomains.
- The limits on guessing apply to both doors. For the remote door they are counted separately, so that somebody on the network cannot delay the sign-in at the computer itself. The number of open connections is limited.
- Each session records the door and a coarse description of the browser. A person sees their sessions and can end each one.

## Alternatives

- **The program makes its own certificate authority**, and people install it on each device. Works without any other program or name. But installing an authority is several steps on each phone, each system does it differently, and whoever gets the key of the authority can imitate other websites to those devices. Not in M6; it can be added later without changing the rest.
- **A certificate from Let's Encrypt, fetched by the program.** Needs a public name and outgoing connections, and publishes the name in public logs. A proxy can do this for those who want it.
- **HTTP in the home network.** Passwords and finances readable by every device in the network. Refused.
- **A relay on the internet.** Belongs to the synchronization after beta.

## Consequences and residual risks

- The recommended way needs a second program that is not ours, and for Tailscale an account with that provider. This applies only to people who want access from other devices; the program alone stays complete on one computer.
- A proxy sees everything in clear text, so it has to run on the same computer.
- Password only, no second factor. Passkeys become possible with HTTPS (ADR-0008) and are left for later. Until then the documentation advises a private network and against opening the port to the internet.
- To check in the spike (M6.4): whether `tailscale serve` and Caddy pass on the original `Host`, and what each does with `Origin`. If one does not, the documentation says how to set it, or does not recommend it.

## Result of the trial (M6.4, 2026-12-23)

- **Caddy 2.11.9**, tried in front of the program: passes on `Host`, `Origin` and cookies unchanged, replaces forged `X-Forwarded-*`, and sets `X-Forwarded-Proto`. A site without HTTPS passes requests on as well, with `http` there. It accepts TLS 1.2 unless told otherwise.
- **Tailscale 1.106.7**, read in its source code (`ipn/ipnlocal/serve.go`), not tried, because it needs an account: passes on `Host` to an address and port (not to a Unix socket), and sets `X-Forwarded-Proto` only for HTTPS. `Origin` is not touched. The trial with real devices belongs to M6.11.
- Both can therefore be recommended without special settings. A proxy that was set up without HTTPS would have let passwords cross the network in clear text. So the remote door refuses, behind a proxy, every request without `X-Forwarded-Proto: https`. The header only ever refuses; it opens nothing.

Details decided while implementing:

- The administrator sees at the remote door whether the regular backups are in order, but not where they are. Choosing the folder and "Back up now" work only on the computer itself (M6.7).
- `--public-url` switches the remote door on; `--proxy-port` (7443) is its port behind a proxy. The address needs a name with a dot, not an IP address.
- At the remote door, an instance that is not set up, has no owner or is locked gives one answer, `closed`, so the network does not learn which.
- `Strict-Transport-Security` lasts 30 days from the last visit. Longer would only make it harder to stop using the address, and browsers apply it to all ports of the name.
- Every name, invented or not, has the same limit on guessing. Before, the limits told which names exist. Only one password is checked at a time for the remote door, so one of the two places stays free for the computer itself.
