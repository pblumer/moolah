# Access from other devices

Without options the program listens on 127.0.0.1 only: nothing else than this computer reaches it. This page is for people who want to use it from a phone, or together with somebody on another computer ([ADR-0016](adr/0016-remote-access.md)).

Status: tried with Caddy 2.11.9 on Linux and with certificate files in automatic tests on three systems. How Tailscale passes requests on was read in its source code (1.106.7) but not tried yet. Do not enter real financial data.

## What it is

You name one address, such as `https://moolah.example.net`. The program then opens a second door for this address, always with HTTPS. The door on the computer itself stays as it is.

| | On the computer itself | From other devices |
| --- | --- | --- |
| Set up, enter the passphrase | Yes | No. The page says that somebody has to do it on the computer |
| Sign in, record, import, share | Yes | Yes |
| Agents (MCP) | Yes | No |
| A session of the other door | Refused | Refused |

If you create an invitation, its link leads to the address for other devices.

There is only a password, no second factor. So **keep the address in a private network**. Do not forward a port of your router to it, and do not use `tailscale funnel`, which opens it to the whole internet.

## With Tailscale (recommended)

[Tailscale](https://tailscale.com) connects your own devices in a private network and gets a certificate for them. It is a program and a service of another company and needs an account there. It runs on the computer and on each device.

1. Install Tailscale on the computer and on the phone, and sign in on both.
2. In the admin console of Tailscale, on the page **DNS**, switch on MagicDNS and HTTPS certificates. The name of the computer then appears in public lists of certificates, so it should not contain anything private.
3. `tailscale status` and the admin console show the full name of the computer, such as `laptop.tail1234.ts.net`. Start the program with it:

   ```
   moolah serve --public-url https://laptop.tail1234.ts.net
   ```

4. Let Tailscale pass requests on. This stays switched on after a restart of the computer:

   ```
   tailscale serve --bg --https=443 http://127.0.0.1:7443
   ```

5. Open `https://laptop.tail1234.ts.net` on the phone.

`tailscale serve status` shows what is passed on, `tailscale serve --https=443 off` ends it. A partner needs access to this computer in Tailscale as well, by sharing it with them or as a member of your network.

## With Caddy

[Caddy](https://caddyserver.com) suits you if you have a name of your own that leads to this computer in your home network. It must run on the same computer, because it sees everything in clear text.

```
moolah.example.net {
	tls {
		protocols tls1.3
	}
	reverse_proxy 127.0.0.1:7443
}
```

```
moolah serve --public-url https://moolah.example.net
```

To get a certificate that every device trusts, Caddy has to prove that the name is yours. In a home network that the internet cannot reach, this works only over DNS, with a [module for your DNS provider](https://caddyserver.com/docs/automatic-https#dns-challenge). With `tls internal` Caddy makes a certificate itself, and you have to install its authority on each device.

Another proxy works if it passes on the original `Host`, sets `X-Forwarded-Proto` to `https`, and runs on the same computer. Never let it pass requests on to port 7420: that is the door of the computer itself.

## With certificate files

If you have a certificate and its key as files, no other program is needed:

```
moolah serve --public-url https://moolah.example.net:7443 --listen 0.0.0.0:7443 --tls-cert cert.pem --tls-key key.pem
```

- `cert.pem` contains the certificate and the intermediate ones, `key.pem` the key. The program refuses a key that other users can read, and the message names the command that helps: on Linux and macOS `chmod 600`.
- The program refuses to start with a certificate that is expired, not valid yet, for another name or not for a server.
- When the files are renewed, the program notices within a minute. If the new files do not fit, it says so and keeps the former certificate until that expires.
- Only TLS 1.3 is accepted. Whoever asks for another name does not get the certificate.
- `--listen` names an address of this computer; `0.0.0.0` means all. The firewall of the system may ask.

## On the home screen of a phone

The phone can show the page like an app, without the address line. Not tried on real phones yet.

- **iPhone and iPad:** open the address in Safari, tap *Share*, then *Add to Home Screen*.
- **Android:** open the address in Chrome, open the menu, then *Add to Home screen* or *Install*.

You may have to sign in again there, because it can have cookies of its own. Open an invitation in the browser first.

It needs a connection to the computer, as before. Without one it shows a page that says so. The device keeps only that page, your language, your theme and which space was open last. It keeps no accounts, amounts or other contents; nothing works offline.

To make an app of it, Chrome on Android sends the address, the name "Moolah", the icons and the versions of Chrome and Android to a server of Google. This is done by the browser, not by the program, and contains nothing of your data. If you do not want it, use the address as a bookmark.

## If it does not work

| What you see | Reason |
| --- | --- |
| `unknown host` | The address differs from `--public-url`, or the proxy does not pass on the original `Host` |
| `only over HTTPS` | The page was opened with `http://`, or the proxy does not set `X-Forwarded-Proto` |
| "The request was refused" when signing in | Same as above, for `Origin` |
| "Open it on the computer first" | The data is locked. Enter the passphrase on the computer |
| "Moolah cannot be reached" | The device is not in your private network, the computer sleeps, or the program is not running. Behind a proxy also: the proxy runs but the program does not |
| "Moolah did not load completely" | A file did not arrive. Load again |
| A connection error with certificate files | The certificate is expired, or the name in the address is another one. See the messages of the program |

Browsers remember for 30 days that this name is only used with HTTPS. This is true for every port of the name, so another service with `http://` under the same name can no longer be opened there.
