# Security Policy

Wabby stands between the internet and your apps and holds your certificates, so security reports get priority.
Thank you for helping keep Wabby and its users safe.

## Supported versions

Only the latest release gets security fixes. Please update before you report, and check that the problem still
exists there.

| Product | Supported | Where to get it |
|---|---|---|
| Wabby (container image) | Latest release | `ghcr.io/fahed-alhammadi/wabby:latest`, notes in [CHANGELOG.md](CHANGELOG.md) |

Update with `docker compose pull && docker compose up -d`.

## Reporting a vulnerability

**Please don't open a public issue for security problems.**

Report it privately through GitHub:
[**Report a vulnerability**](https://github.com/Fahed-Alhammadi/Wabby/security/advisories/new)
(Security tab → *Report a vulnerability*). Only the maintainer can see it.

Please include:

- the version (Settings → About Wabby, and at start in `docker logs wabby`);
- what an attacker can do, and what access they need (none, network access to a website, network access to the
  console, a console account and its role);
- steps to reproduce, ideally against a fresh test container;
- any proof-of-concept code or requests.

Please **don't** include real passwords, tokens, certificate keys, server addresses or backups. Test only against
servers you own.

## What happens next

- You get an answer within a few days, saying whether the report is confirmed.
- Confirmed issues are fixed in a new release, usually together with a GitHub security advisory. Fixes are listed in
  [CHANGELOG.md](CHANGELOG.md), with a **Before you update** note when administrators must act.
- With your permission, you're credited in the advisory.
- Please keep the details private until a fixed release is out.

## Scope

In scope:

- the engine: request handling, routing, the reverse proxy and its cache, TLS, the firewall and the other
  protection rules (a request that gets past a rule that should stop it, or reaches another website's content);
- the console: API, sign-in (passwords, passkeys, two-factor codes, single sign-on, sessions, API tokens, lockout), roles,
  file uploads, versions and Git deploy, backups and restore;
- the web interface served by the console;
- who can open the console: the server's IP address after it was closed, `wabby console open`, and the list of trusted networks;
- the sign-in page for visitors: signing in, invitations, groups, and reaching an app or the console without the right to;
- the control channel between console and engine;
- how secrets are stored (certificate keys, DNS credentials, notification passwords);
- the container image and its start-up script (`docker/entrypoint.sh`);
- the workflows in this repository that build and publish the image.

Out of scope:

- problems that need an administrator account to harm the same server (administrators already control it);
- servers that ignore the setup advice below, for example the console on the internet over plain HTTP, or
  trusted proxies set to a range that includes untrusted clients;
- the apps you put behind Wabby, your DNS provider, your operating system and your Docker installation;
- getting past bot rules by sending a different user agent, or past the firewall with an attack it has no rule
  for (see *What it does not protect against*);
- denial of service through sheer traffic volume;
- reports from automated scanners without a working example.

## What Wabby is built to protect

| Area | How |
| --- | --- |
| The public engine | Runs as a non-root user with no Linux capabilities, `no-new-privileges`, and no shell access to the host. |
| Control of the engine | Only over a Unix socket inside the container, with a random token (file mode 0600). The socket is never a network port. |
| A broken configuration | Every configuration is validated by the console and again by the engine. If the engine refuses it, the running one stays. The last good configuration is kept on disk. |
| Secrets at rest | Certificate keys, DNS tokens, notification passwords, the OIDC client secret and the backup passphrase are encrypted with AES-256-GCM. The master key is created on first start (`/data/console/master.key`, mode 0600). The API never returns a stored secret. A Git token or CrowdSec key goes only to the server it was entered for: on another server it must be entered again, and a redirect is not followed. Errors of DNS services are stored and sent without the credentials. Only administrators see the full address of a webhook, an ntfy topic or an own DNS script. |
| Passwords | Argon2id. At least 12 characters. The example password from `.env.example` is refused. |
| Sign-in | Lockout after repeated failures (per account and per address, over IPv6 per /64). A browser that signed in before has a count of its own, so strangers cannot lock its owner out. Optional two-factor (TOTP) with recovery codes, optional passkeys (WebAuthn, checked on the device with fingerprint, face or PIN, bound to the address of the console, only over HTTPS), optional OpenID Connect. An administrator can require a second factor for administrators or for everyone; a session without it can do nothing but set it up. A sign-in from an address the account has not used in 90 days sends an alert. Sessions are random tokens stored as hashes; cookies are `HttpOnly`, `SameSite=Strict`, and `Secure` whenever the request arrived over HTTPS. |
| The sign-in page for visitors | Visitors are not console users: other tables, other sessions, and a socket that leads to nothing of the console. A ticket signed by the console signs a browser in at one website: for one minute, once, and only in the browser that asked. Each website has a cookie of its own that no app sees. What a visitor may open is checked at every request, and only an administrator can change the page. Passwords as for the console; five wrong tries lock the account for that address, and wrong ones count towards a ban. |
| One app against another | On websites behind the sign-in page, writes and WebSockets that a page of another address starts are refused, and answers are cached only when the app marks them for everyone. `Remote-User` and its relatives are removed from what visitors send, wherever the same app is reached. |
| The way to the console | A new installation is set up over plain HTTP at the server's IP address. That closes when an administrator has signed in at the console's own name over HTTPS. Only an IP address or `localhost` leads to the console there, never an unknown name, so a website that points its own name at the server gets nothing. A session made over plain HTTP does not count over HTTPS. A session counts only at the name where it was made and ends when that name stops leading to the console. No website or sign-in service gets its cookie. Only an administrator can change a website that leads to the console, with its pools, access policies and files, or use a name for something else that led there in 1.6 or later. Error pages that somebody wrote never show at an address of the console, and at other websites they run without the rights of the website. The console can be limited to trusted networks; then only proxies that an administrator approved may say where a visitor is. A proxy in front that is not entered is noticed only by the headers it adds. |
| Cross-site requests | Every change needs the session's CSRF token and a same-origin request. API tokens are sent as a bearer header and are not affected by cookies. |
| Files | Uploads and ZIP archives are confined to the website's folder: no path traversal, no symlinks leaving it, size and entry limits. The engine serves only from the folders it was started with. |
| Requests to upstreams | TLS certificates of upstreams are verified by default. Headers a visitor could forge (`X-Forwarded-*`, identity headers of forward-auth) are removed and set by Wabby. `X-Forwarded-For` from a client is believed only from the trusted proxies you list. |
| Logs | Query strings, cookies and `Authorization` headers are never written to the access log or to security events. |
| Backups | Always encrypted with a passphrase (scrypt and AES-256-GCM). A backup that fails its integrity check is not restored. Copies at another place are the same encrypted files. The key of an SFTP server must be accepted once; with another key nothing is sent. Stored passwords and keys are used only for the server they were entered for. |
| Supply | No telemetry and no update checks. Release images carry an SBOM and build provenance. |

## What it does not protect against

- **A compromised host or Docker daemon.** Whoever is root on the host can read the volumes, including the master key.
- **Code execution inside the engine.** The engine and the console are separate programs, but they share one container and one user. An attacker who can run code in the engine can read the console's files, including the key that seals stored secrets. Keep Wabby up to date.
- **A compromised administrator account.** An administrator can change everything, export certificates if allowed, and restore backups. Use two-factor sign-in. The Account page asks for the password again before it changes your email address, password or codes. That stops a quick change at an unlocked screen, not somebody who works with an open administrator session.
- **An account whose password is known and that has no two-factor codes yet.** With required two-factor sign-in, whoever signs in first with that password sets up the codes. This is also true for an account with a passkey: signing in with the passkey satisfies the rule, but the password still works until codes are set up. Have everyone set theirs up before you turn the rule on.
- **Application bugs behind the proxy.** The firewall (OWASP Core Rule Set) catches common attack patterns. With "Check answers for data leaks" it also looks at what apps send back, but only answers up to its limit and never streams or downloads. Partial answers are not checked either: a visitor who asks for a byte range gets it unchecked if the app answers with only that part (status 206). It is a layer, not a guarantee, and it can be bypassed by an attacker who studies it. Keep the apps behind Wabby patched.
- **Large distributed attacks.** Rate limits and bans help against a single noisy source. They do not replace a network-level DDoS service. Uploads to PHP websites are stored first and share a space of 4 GB (a setting), of which one visitor gets a quarter unless the route allows larger uploads. When it is full, uploads that would need more than 15 minutes at their present speed to send again what they hold are ended with 503 to make room. Everything else goes on, and new uploads above 64 KB are refused until there is room. Attackers can still fill the space, but they have to keep sending: by calculation between 2.4 and 4.8 MB a second for 4 GB. Pages keep working.
- **Open connections after signing out.** Signing a visitor out ends the next request, not a WebSocket or download that is already running.
- **An app behind the sign-in page that can also be reached another way.** Whoever reaches it directly can claim to be anybody with `Remote-User`. Let only Wabby reach it.
- **Bot rules** match the user agent a client claims. A client that lies passes them.
- **The firewall does not inspect requests to Wabby's own console.** On a website that leads to the console, the firewall of its security profile is off, because the console's forms look like attacks to it. The console checks its own input, sign-in and request origin; rate limits, IP rules and sign-in protection on that website still apply.
- **The console over plain HTTP.** At the server's IP address and on port 8090, the password and the session cookie can be read on the network. The IP address is open during the first setup, for 30 minutes after `wabby console open`, with "Keep the IP address open", and on new installations also while the engine cannot start. If the router forwards port 80, the internet can reach the sign-in page too. Finish [Secure Wabby](docs/guides/install.md#a-secure-address-for-the-console) soon, and change your password afterwards.
- **Blocks on addresses, for the console on port 80 while the engine is away.** IP rules with a typed range for all websites hold there. IP lists and bans do not. `wabby console open` skips all of them.
- **Many strangers at that moment.** Somebody with very many unrelated addresses, or anybody where Docker hides visitors behind its gateway, can make signing in take several tries while the engine is failing. People who are signed in stay connected.
- **Trusted networks when addresses are hidden.** Wabby refuses a list when it sees its own gateway instead of you. That is a sign and not a proof: if a router puts an address of your network in for strangers, the list lets them in. Passwords and two-factor codes still count.
- **Operators.** Wabby asks the servers of a website whether they lead to the console, and refuses an operator who sets that up. An operator with a server of their own can still show the console's sign-in page through it, because such a server can hide where it leads. Sign in only at the names you know. When an administrator does sign in through such an address, Wabby takes it for a way to the console, writes that to the audit log, and leaves changes to administrators. A list of trusted networks refuses these ways, unless this server is an approved proxy. Operators could change websites that lead to port 8090 before 1.6: look at their routes once after the update.
- **The address of a deploy webhook in the logs.** Its last part is made from the webhook secret and cannot be turned back into it. Whoever reads the access log or the security events sees it. It starts nothing: every delivery needs the signature or the secret itself.
- **A Git token that can read more than one repository.** An operator can change the path of the address on the same server, and Wabby then fetches that repository with the stored token. Use a token that can read only the one repository of the website.
- **TCP forwarding.** Browsers send the cookies of a name to every port. Over plain HTTP, such as at the server's IP address, an app behind a forwarded TCP port gets the console's cookies from whoever opens it there. Only administrators can forward TCP ports. Forward one only to a server you trust, and look once at the streams that operators made before 1.6, also those not yet published: they stay.
- **Another app at the same address, on another port.** Browsers do not keep cookies apart by port. An app that you open at the same name or IP address as the console, without a website of Wabby in between, gets the console's cookies too. Give the console a name of its own.
- **A shared computer.** For 90 days a cookie remembers that somebody signed in to the console in this browser. Another person at the same browser can find out with it which account that was. It gives no more tries and opens nothing.

## Running Wabby safely

Wabby is self-hosted, so the administrator's setup matters as much as the code:

- **Finish Secure Wabby before the internet can reach port 80.** It gives the console a name with HTTPS and closes the
  server's IP address after your first sign-in there (Settings → Secure address).
- **Limit who can open the console** if only you need it: "Only trusted networks" on the same page. If a proxy is in front
  of Wabby, enter it by its single address.
- **If you open port 8090, keep it private.** Bind it to `127.0.0.1` or a private address (`"127.0.0.1:8090:8090"` in
  `docker-compose.yaml`) and reach it through a VPN or an SSH tunnel.
- **Set a long, unique `WABBY_ADMIN_PASSWORD`** in `.env` before the first start.
- **Protect the Docker access of the server.** Whoever can use `docker exec` can open the console and set a new password.
- **Turn on two-factor sign-in** for every administrator, or sign in with a passkey. A passkey cannot be given away to a fake sign-in page.
- **Keep the hardened container settings** from `docker-compose.yaml` (`cap_drop: [ALL]`, the three `cap_add`
  capabilities, `no-new-privileges`), and never mount the Docker socket.
- **Give API tokens the lowest role that does the job**, and an expiry.
- **List trusted proxies only if there is one.** If Wabby is behind another proxy or a CDN, enter its addresses
  under Settings → Engine and network. Leave the list empty otherwise.
- **Start new apps with the *Monitor* profile**, then move to *Balanced*.
- **Schedule backups and have Wabby copy them to another machine** (Settings, Scheduled backups). Keep the passphrase somewhere else. Give the account at the other place access to its own folder or bucket only.
- **Keep Wabby updated**, and read the changelog before you update.
- **Keep `.env` and backups private.** `.env` holds the administrator password; a backup holds your certificate keys.
