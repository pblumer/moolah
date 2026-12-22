# ADR-0017 — People, invitations and the administrator

Date: 2026-12-22
Status: Accepted by the product owner on 2026-12-22. Builds on [ADR-0004](0004-spaces-and-agent-access.md), [ADR-0007](0007-sqlite-driver-and-encryption.md) and [ADR-0008](0008-authentication.md).

## Context

Spaces, roles and their checks exist since M1, but only tests can add a second person. Two questions are open: how somebody joins, and who decides about the instance as a whole, such as its defaults and backups. So far everybody who can sign in may change the defaults.

One fact limits what can be promised: all data is in one database under one passphrase. Whoever knows the passphrase can read everything and reset any password, whatever the roles say.

## Decision

**Invitations**
- The owner of a shared space creates an invitation for one role in this space. The program shows a link once; the owner passes it on themselves. Nothing is sent.
- The link contains a random 256-bit token in the fragment, stored only as a hash. It works once and for 7 days, and can be withdrawn. It names the space only after the token was checked.
- Whoever opens it either signs in and joins, or creates an account first: name, password and settings, with a private space of their own. Creating an account and joining is one step; it either happens completely or not at all.
- Without an invitation nobody can create an account.
- Before joining, the page says who can see what: the members see all of the shared space including its past; nobody sees the private space in the program; the person with the passphrase and the backups can technically read everything.

**Members**
- Every member sees the members of a space and their roles. Owners change roles and remove members; everybody can leave. The last owner can do neither; first somebody else has to become an owner.
- A removed member loses access with the next request, and so do their agents. Open invitations by them and open proposals of their agents in this space end. What they recorded stays, with their name.

**Administrator**
- The person who set up the instance is its administrator. They can change the defaults for new people, see names and last sign-in of the people, block and unblock a person, and make backups. They can hand the task to somebody else.
- This gives no access to any space. Blocking ends sessions and agents; it deletes nothing.
- Everybody changes their own password with the old one, which ends their other sessions. A forgotten password is still set with the `password` command and the passphrase.

## Alternatives

- **The administrator creates accounts with a first password.** Somebody else then knows the password. Refused.
- **Several administrators.** Not needed for a household; can be added.
- **A key for each space**, so that not even the person with the passphrase can read a private space. This is what the synchronization after beta needs anyway (S2). It changes the storage, backups, search and reports, and is too large for M6.
- **Deleting a person with their data.** Entries in shared spaces belong to all members, so only a private space could go. Left for later; blocking is enough for the beta.

## Consequences and residual risks

- People who share an instance have to trust the person who runs it. The program says so before somebody joins; it cannot prevent it.
- A link can be intercepted or forwarded. It gives only the role in one space, works once, and the owner sees who joined.
- Somebody who was removed keeps what they saw, exported or wrote down.
