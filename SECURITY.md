# Security

## Reporting a vulnerability

Please do not open a public issue for a security problem.

Report it privately through GitHub: **Security → Report a vulnerability** on the [Wabby repository](https://github.com/fahed-alhammadi/wabby/security/advisories/new). Include the version (Settings → About Wabby), what you did, what happened and what you expected.

You will get an answer within a few days. Please give a reasonable time for a fix before publishing details.

Only the latest release receives security fixes.

## What Wabby is built to protect

| Area | How |
| --- | --- |
| The public engine | Runs as a non-root user with no Linux capabilities, `no-new-privileges`, and no shell access to the host. It listens on unprivileged ports inside the container. |
| Control of the engine | Only over a Unix socket inside the container, with a random token (file mode 0600). The socket is never a network port. |
| A broken configuration | Every configuration is validated by the console and again by the engine. If the engine refuses it, the running one stays. The last good configuration is kept on disk. |
| Secrets at rest | Certificate keys, DNS tokens, notification passwords, the OIDC client secret and the backup passphrase are encrypted with AES-256-GCM. The master key is created on first start (`/data/console/master.key`, mode 0600). The API never returns a stored secret. |
| Passwords | Argon2id. At least 12 characters. The example password from `.env.example` is refused. |
| Sign-in | Lockout after repeated failures (per account and per address), optional two-factor (TOTP) with recovery codes, optional OpenID Connect. Sessions are random tokens stored as hashes; cookies are `HttpOnly`, `SameSite=Strict`, and `Secure` whenever the request arrived over HTTPS. |
| Cross-site requests | Every change needs the session's CSRF token and a same-origin request. API tokens are sent as a bearer header and are not affected by cookies. |
| Files | Uploads and ZIP archives are confined to the website's folder: no path traversal, no symlinks leaving it, size and entry limits. The engine serves only from the folders it was started with. |
| Requests to upstreams | TLS certificates of upstreams are verified by default. Headers a visitor could forge (`X-Forwarded-*`, identity headers of forward-auth) are removed and set by Wabby. `X-Forwarded-For` from a client is believed only from the trusted proxies you list. |
| Logs | Query strings, cookies and `Authorization` headers are never written to the access log or to security events. |
| Backups | Always encrypted with a passphrase (scrypt and AES-256-GCM). A backup that fails its integrity check is not restored. |
| Supply | No telemetry and no update checks. Release images carry an SBOM and build provenance. |

## What it does not protect against

- **A compromised host or Docker daemon.** Whoever is root on the host can read the volumes, including the master key.
- **Code execution inside the engine.** The engine and the console are separate programs, but they share one container and one user. An attacker who can run code in the engine can read the console's files, including the key that seals stored secrets. Keep Wabby up to date.

- **A compromised administrator account.** An administrator can change everything, export certificates if allowed, and restore backups. Use two-factor sign-in.
- **Application bugs behind the proxy.** The firewall (OWASP Core Rule Set) catches common attack patterns. It is a layer, not a guarantee, and it can be bypassed by an attacker who studies it. Keep the apps behind Wabby patched.
- **Large distributed attacks.** Rate limits and bans help against a single noisy source. They do not replace a network-level DDoS service.
- **Bot rules** match the user agent a client claims. A client that lies passes them.
- **The console on the open internet without HTTPS.** Over plain HTTP the session cookie can be read on the network. Keep the console on your LAN or VPN, or put it behind HTTPS (Wabby can proxy its own console).

## Hardening checklist

- Bind the console port to `127.0.0.1` or a private address.
- Turn on two-factor sign-in for every administrator.
- Give API tokens the lowest role that does the job, and an expiry.
- Schedule backups and copy them to another machine. Keep the passphrase somewhere else.
- Start new apps with the *Monitor* profile, then move to *Balanced*.
- If Wabby is behind another proxy or a CDN, list its addresses under Settings → Engine and network. Leave the list empty otherwise.
