# ADR-0008 — Password sign-in, sessions and first owner

Date: 2026-12-18
Status: Accepted by the product owner on 2026-12-18 (password first, passkeys later). Parameters below are implementation details.

## Context

Several people will use one instance, so each needs an identity of their own. The passphrase of ADR-0007 unlocks the database when the program starts; it does not identify anybody. Even on loopback, other programs and users of the same computer can reach the port.

## Options

- **Password:** works on every device and address, including a home network reached by IP address. Can be phished or guessed.
- **Passkey:** resists phishing and guessing. Bound to a host name, not an IP address, and needs HTTPS except on localhost. Moving to another host name would invalidate it.

## Decision

Password first. Passkeys may be added later as an additional credential of the same person.

- **Storage:** Argon2id with 64 MiB, 3 passes and 4 lanes (the second recommended option of RFC 9106), a random salt, and parameters stored with each hash. At most two calculations run at once, which bounds memory.
- **Rules:** 12 to 256 characters, no composition rules.
- **Setup and first owner:** if there is no data or no owner, the program creates a random setup link, valid for 30 minutes and for one successful use. The setup assistant chooses the passphrase, confirms the recovery key and creates the owner; the data directory gets its content only when all of it succeeded. A terminal shows it. Without a terminal it goes to a private file in the data directory, because standard output often ends in a log. The token is in the URL fragment, which browsers do not send to servers.
- **Unlocking:** an instance that is still locked accepts the passphrase from any page of its own. If it has no owner, whoever unlocked it may create one.
- **Sessions:** random 256-bit token in an `HttpOnly`, `SameSite=Strict` cookie; only its SHA-256 hash is stored. Ends after 1 hour without use or 12 hours in total. Every sign-in creates a new token and ends the one the browser had. A person can end all their sessions.
- **Requests:** changes require an `Origin` header equal to the address of the instance, and JSON. Routes require a session unless they are on an explicit public list.
- **Guessing:** 5 attempts per name, then one every 30 seconds; 20 attempts in total, then one every 3 seconds. Unknown names cost the same time and give the same answer.
- **Forgotten password:** the `password` command sets a new one, authorized by the passphrase, and ends that person's sessions.
- **Audit:** owner creation, sign-in, refused sign-in, sign-out and password reset. Names typed in refused attempts are not recorded, because people type passwords into the wrong field.

## Consequences and residual risks

- The cookie cannot be marked `Secure` while the program serves HTTP on loopback, because Safari would drop it. Remote access must set it together with HTTPS.
- Browsers share cookies between ports of the same host. Another web server on the same computer can therefore receive the session cookie if the person opens it in the same browser. The remote mode with its own host name avoids this.
- Limits are kept in memory and start again with the program. Someone who keeps guessing a name can delay that person's sign-in, but not end an existing session.
- Whoever has the passphrase can reset any password. This fits the threat model: the passphrase already opens all data.
