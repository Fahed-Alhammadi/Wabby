<p align="center"><img src="Website/favicon.svg" alt="" width="88"></p>

<h1 align="center">Wabby</h1>

<p align="center"><strong>Serve. Route. Protect.</strong><br>A self-hosted web server, reverse proxy and security gateway with a web interface.</p>

<p align="center">
  <a href="CHANGELOG.md"><img src="https://img.shields.io/github/v/release/Fahed-Alhammadi/Wabby?label=release&color=2563EB" alt="Latest release"></a>
  <a href="https://github.com/Fahed-Alhammadi/Wabby/actions/workflows/ci.yaml"><img src="https://github.com/Fahed-Alhammadi/Wabby/actions/workflows/ci.yaml/badge.svg?branch=main" alt="CI status"></a>
  <a href="https://github.com/Fahed-Alhammadi/Wabby/actions/workflows/container.yaml"><img src="https://github.com/Fahed-Alhammadi/Wabby/actions/workflows/container.yaml/badge.svg" alt="Container build status"></a>
  <a href="https://github.com/Fahed-Alhammadi/Wabby/pkgs/container/wabby"><img src="https://img.shields.io/badge/GHCR-wabby-2563EB?logo=docker&logoColor=white" alt="GitHub Container Registry"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-0B1220" alt="MIT License"></a>
</p>

<p align="center">
  <a href="https://fahed-alhammadi.github.io/Wabby/">Website</a> ·
  <a href="#install">Install</a> ·
  <a href="#features">Features</a> ·
  <a href="docs/guides/apps.md">App guides</a> ·
  <a href="CHANGELOG.md">What's new</a> ·
  <a href="SECURITY.md">Security</a>
</p>

<p align="center"><img src="screenshots/web/01-dashboard.png" alt="The Wabby dashboard: traffic, certificates, upstream health and recent security events." width="860"></p>

Wabby puts your websites and apps online from your own server. You start it with Docker Compose, open the
console in a browser, and set up websites, HTTPS and protection from there. There are no configuration files
to write.

> **Status:** version 1.0. It is tested (see [the implementation status](docs/IMPLEMENTATION_STATUS.md)) and runs
> on the author's own server. Read [Known limitations](#known-limitations) for what has not been tried yet.

## Why Wabby

- **One place for the whole front door.** Web server, reverse proxy, certificates and firewall in one container,
  instead of four tools with four configurations.
- **Its own engine.** Written in Go. It is not a front end for Nginx, Caddy or Traefik.
- **Changes you can review.** Every change goes into a draft. You see the difference, publish in one step and
  can roll back to any earlier revision.
- **Safe by default.** Runs without root and without Linux capabilities. Secrets are encrypted on disk.
- **No telemetry, no tracking.** Free and open source under the MIT License.

## Contents

- [Features](#features)
- [How it is built](#how-it-is-built)
- [Install](#install)
- [Everyday use](#everyday-use)
- [Updating](#updating)
- [Backup and restore](#backup-and-restore)
- [Guides](#guides)
- [Screenshots](#screenshots)
- [Tech stack](#tech-stack)
- [Project structure](#project-structure)
- [Build from source](#build-from-source)
- [Known limitations](#known-limitations)
- [Security](#security)
- [Support](#support)
- [Contributing](#contributing)
- [License](#license)

## Features

**Serve**
- Static websites and single-page apps, with compression, caching headers, range requests and custom error pages
- Reverse proxy over HTTP/1.1, HTTP/2 and HTTP/3, including WebSocket, server-sent events and gRPC
- Response cache for proxied sites, in memory and optionally on disk, following what the app says in `Cache-Control`; clear one address, one website or everything
- Maintenance mode per website, and a page instead of a line of text for the errors Wabby answers itself (404, 502 and so on)
- Website defaults under Settings: the HTTP to HTTPS redirect, HSTS and the error page are set once, and a website can make its own choice
- Upstream pools with load balancing (in turn, weighted, least busy, by visitor), health checks, backup servers and sticky sessions
- PHP through FastCGI, redirects, and raw TCP / UDP forwarding with TLS passthrough by server name
- Edit, upload and delete a website's files in the browser, live at once
- Versions: upload a whole site as a ZIP, make it live in one step, and go back to an older version just as fast (also from a script, with an API token)
- Git deploy: fetch a website from a Git repository over HTTPS, by hand or on every push with a webhook; each deploy is a new version

**HTTPS**
- Certificates from Let's Encrypt (or another ACME service), requested and renewed automatically
- HTTP-01, TLS-ALPN-01 and DNS-01 validation, wildcard certificates
- DNS-01 through 30 DNS services: Cloudflare, Amazon Route 53, Azure DNS, Google Cloud DNS, DigitalOcean, Hetzner, GoDaddy, Namecheap, OVH, Porkbun, Gandi, IONOS, Linode, Vultr and more, plus your own DNS server (RFC 2136) or your own script
- Key type per certificate: ECDSA P-256 (default) or P-384, RSA 2048, 3072 or 4096
- A built-in certificate authority for names that only exist on your network
- Your own certificates, mutual TLS, HSTS (with subdomains and preload), minimum TLS version

**Protect**
- Web application firewall with the OWASP Core Rule Set (Coraza), in monitor or blocking mode
- App answers, per security profile: hide the server software headers, replace an app's own server error page (stack traces, SQL errors) with Wabby's, and optionally check answers for data leaks with the rule set's response rules (monitor or block)
- Rate limits, connection limits, automatic bans
- IP allow and block lists, country rules (with your own country database), bot and AI-crawler rules
- Sign-in protection in front of any website: username and password, or a forward-auth service such as Authelia or Authentik
- Security headers and CORS per profile
- Optional: decisions from your own CrowdSec installation

**Observe and manage**
- Dashboard, traffic statistics, live access log, security events, upstream health
- Every change goes into a draft. You review a diff, publish in one step and can roll back to any earlier revision
- Encrypted backups with restore, scheduled or by hand
- Users with roles, first and last name and a profile picture, sign-in with a passkey (fingerprint, face or device PIN), two-factor sign-in, single sign-on (OpenID Connect), API tokens, audit log
- Notifications by email, ntfy or webhook
- A REST API (`/api/v1/openapi.json`) and a command line tool, `wabby-cli`

## How it is built

Wabby is one container that runs two separate programs:

| Program | Job |
| --- | --- |
| `wabby-engine` | The public side: listens on ports 80 and 443, serves, proxies, terminates TLS, runs the firewall. |
| `wabby-console` | The web interface and API, the database, certificates, backups and statistics. |

The console sends the engine a complete, validated configuration over a private Unix socket inside the container. That socket is never on the network.

The engine keeps the last configuration that worked. **If the console crashes or hangs, your websites keep running.** A crashed console is started again by itself; a hung one needs `docker restart wabby`. When the container restarts, the engine starts with that last good configuration right away, before the console is ready.

No telemetry. Wabby does not contact anything on its own except the certificate authority you chose, your DNS provider for DNS-01, and the notification channels you set up.

## Install

You need Docker with the Compose plugin on a Linux server (or any machine for a first look).

1. Get the two short files:

   ```bash
   mkdir wabby && cd wabby
   curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/Wabby/main/docker-compose.yaml
   curl -fsSL -o .env https://raw.githubusercontent.com/Fahed-Alhammadi/Wabby/main/.env.example
   ```

2. Edit `.env`. Set your own administrator password (12 characters or more). Wabby does not start with the example password.

   ```env
   PUID=1000
   PGID=1000
   WABBY_ADMIN_USERNAME=admin
   WABBY_ADMIN_PASSWORD=YOUR_OWN_LONG_PASSWORD
   ```

3. Start it:

   ```bash
   docker compose up -d
   ```

4. Open `http://YOUR_SERVER:8090`, sign in, and follow **Getting started**.

Wabby creates its own keys on first start. There are no secrets to generate by hand.

### The compose file

```yaml
services:
  wabby:
    image: ghcr.io/fahed-alhammadi/wabby:latest
    ports:
      - "80:80"                     # HTTP
      - "443:443"                   # HTTPS
      - "443:443/udp"               # HTTP/3
      - "8090:8090"                 # the web interface
    env_file: .env
    volumes:
      - wabby-data:/data            # settings, certificates, backups, logs
      - wabby-sites:/sites          # website files uploaded through Wabby
      # - /path/to/website:/mounts/website:ro
```

(The real file also sets the restart policy and the hardening flags: `no-new-privileges`, all capabilities dropped except the three needed at startup to switch to `PUID:PGID`.)

- **Your own folders:** to serve a folder that already exists on the server, add it under `/mounts/`, read-only. It then appears in the folder picker.
- **Console only for you:** change its port line to `"127.0.0.1:8090:8090"` and reach it through an SSH tunnel or a VPN. Do not expose the console to the internet without HTTPS in front of it.
- **Console behind Wabby itself:** add a reverse proxy to `http://127.0.0.1:8090`, set `WABBY_TRUSTED_PROXIES=127.0.0.1/32` in `.env`, then change the port line to `"127.0.0.1:8090:8090"`. Wabby notices that the website leads to its own console and turns the firewall off for it (the console's forms look like attacks to a firewall); the rest of the security profile still applies, and publishing says so. Add an IP rule or sign-in protection if the name is reachable from the internet.
- **Your own network:** Security → IP rules → Add rule, "Always allow" for your LAN or VPN range. Switch on "Also skip the firewall" if the firewall blocks your own work there (for example deleting a file whose name ends in `.db`). Without the switch, allowed addresses still go through the firewall.
- **Extra ports** for TCP / UDP forwarding are added as more lines under `ports`.

### Settings

Everything else is set in the web interface and applies without a restart: session length, lockout, upload size, retention, alerts, backups, the Let's Encrypt account, single sign-on. Engine options (trusted proxies, HTTP/3, limits, access log) are part of the configuration you publish.

`.env` only has a few optional lines:

| Variable | Meaning |
| --- | --- |
| `WABBY_ADMIN_PASSWORD_FILE`, `WABBY_ADMIN_USERNAME_FILE` | A file to read the administrator's password or name from. See [Docker secrets](#docker-secrets). |
| `WABBY_PUBLIC_HTTP_PORT`, `WABBY_PUBLIC_HTTPS_PORT` | Only when you map other host ports than 80 and 443: the ports visitors use, so redirects and links in the console are right. |
| `WABBY_TRUSTED_PROXIES` | Address ranges of a reverse proxy in front of the console, so it reads the right visitor address. |
| `WABBY_LOG_LEVEL` | `debug`, `info`, `warn` or `error` for `docker logs`. |

### Docker secrets

To keep the administrator's password out of `.env`, put it in a file and tell Wabby where the file is:

```yaml
services:
  wabby:
    environment:
      WABBY_ADMIN_PASSWORD_FILE: /run/secrets/wabby_admin_password
    secrets:
      - wabby_admin_password

secrets:
  wabby_admin_password:
    file: ./wabby_admin_password.txt
```

- Remove `WABBY_ADMIN_PASSWORD` from `.env`. Wabby refuses to start when both are set.
- The file holds the password on one line. It must be readable by root or by `PUID:PGID`, for example
  `chmod 600` and owned by the `PUID` user.
- `WABBY_ADMIN_USERNAME_FILE` works the same way for the name.
- The password is only used to create the first administrator. After that, change it in the console.

## Everyday use

- **A website:** Websites → New website. Choose files, a single-page app, a reverse proxy or PHP, enter the domain, choose HTTPS and a security profile. Then **Review & publish**.
- **A certificate:** HTTPS → Certificates → Request certificate. One window asks for the domains, who issues it and, for a wildcard, the DNS provider. A website with HTTPS gets its certificate by itself.
- **Several websites at once:** the Websites list has the security profile as a dropdown in every row. Change it there, then publish once.
- **Protection:** start a new app with the *Monitor* profile, look at Security events for a few days, then switch to *Balanced*. A false alarm can be excluded from the event itself.
- **Sign in with a passkey:** open the console over HTTPS, go to your name → Account → Passkeys → Add a passkey. If you open it by IP address or plain HTTP, the same card has "Set up a secure address": Wabby makes a website with a name and a certificate that opens the console itself. From then on the sign-in page has "Sign in with a passkey". See [Known limitations](#known-limitations) for where passkeys work.
- **Behind a CDN:** Settings → Engine and network → Proxies in front of Wabby. Enter the CDN's address ranges and, if it has one, its header with the visitor's address. Websites behind different CDNs: add each CDN with its own header under *CDNs with a header of their own*. See the [guide](docs/guides/behind-a-cdn.md).
- **Forgot the password:** this also turns off two-factor sign-in and removes the passkeys of that user.

  ```bash
  docker exec -it wabby wabby-console reset-password admin
  ```

- **Command line:** create an API token under Settings → API tokens, then:

  ```bash
  export WABBY_URL=http://YOUR_SERVER:8090 WABBY_TOKEN=YOUR_API_TOKEN
  wabby-cli status
  wabby-cli config export wabby.json
  wabby-cli config apply wabby.json --publish
  ```

## Updating

```bash
docker compose pull
docker compose up -d
```

Make a backup first (Backups, Back up now) and read [CHANGELOG.md](CHANGELOG.md): a section marked
**Before you update** needs an action from you. Websites are away for a few seconds while the container restarts.
To stay on one version, write it in the compose file: `ghcr.io/fahed-alhammadi/wabby:1.0.1`.

**Ports.** Inside the container Wabby listens on 80 and 443, so the port lines read `"80:80"`, `"443:443"` and
`"443:443/udp"`. A compose file from before 0.2.7 has `"80:8080"` and `"443:8443"` instead. Those old ports are
closed since 0.4.0: change the lines before you update, or your websites stop answering.

## Backup and restore

- **Backups** (in the console) writes one encrypted file with the settings, certificates and, if you choose,
  the website files. Run it by hand or on a schedule, and copy the file to another machine.
- A backup is always protected with a passphrase. Without the passphrase it cannot be restored, so keep it
  somewhere else than the backup.
- **Restore** on the same page takes the file and the passphrase. A file that fails its integrity check is refused.

## Guides

- [Wabby behind Cloudflare or another CDN](docs/guides/behind-a-cdn.md): the trusted proxy addresses and the header with the visitor's address, also for several CDNs on one server, so logs, rate limits and bans see the visitor and not the CDN.
- [Putting common apps behind Wabby](docs/guides/apps.md): Nextcloud, Home Assistant, Jellyfin, Vaultwarden, Immich and PHP apps.

## Screenshots

| | |
| --- | --- |
| ![Websites](screenshots/web/02-websites.png) | ![New website wizard](screenshots/web/03-new-website.png) |
| ![Shield overview](screenshots/web/09-shield.png) | ![Security events](screenshots/web/11-security-events.png) |
| ![Request a certificate in one window](screenshots/web/24-request-certificate.png) | ![Certificates](screenshots/web/08-certificates.png) |
| ![Upstream pools and their health](screenshots/web/07-upstreams.png) | ![Insights](screenshots/web/12-insights.png) |
| ![Revisions](screenshots/web/15-revisions.png) | ![Settings](screenshots/web/17-settings.png) |
| ![Passkeys on the Account page](screenshots/web/28-passkeys.png) | ![Sign-in page with the passkey button](screenshots/web/20-sign-in.png) |

More are in [`screenshots/web`](screenshots/web). They were taken from Wabby 0.9.0 running on a test machine with sample websites. The visitor countries in them come from a made-up test database, because local test traffic has no country.

## Tech stack

- **Engine and console:** Go, standard library `net/http` and `crypto/tls`
- **Libraries:** [lego](https://github.com/go-acme/lego) (ACME), [quic-go](https://github.com/quic-go/quic-go) (HTTP/3), [Coraza](https://github.com/corazawaf/coraza) with the [OWASP Core Rule Set](https://coreruleset.org/) (firewall), [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) (database, no C compiler needed), [maxminddb-golang](https://github.com/oschwald/maxminddb-golang) (country lookup)
- **Web interface:** React, TypeScript, Vite, Tailwind CSS, TanStack Query, ECharts; built into the console binary
- **Image:** Alpine, about 105 MB

License notices for these are in [NOTICE](NOTICE).

## Project structure

```
cmd/wabby             what the container runs: starts the engine and the console and keeps both running
cmd/wabby-engine      the public engine
cmd/wabby-console     the console (API and web interface)
cmd/wabby-cli         command line tool for the API
internal/config       the configuration the engine runs (types and validation)
internal/control      the private control channel between console and engine
internal/engine       listeners, routing, static files, proxy, TLS, Shield, streams
internal/launcher     runs the two programs side by side (used by cmd/wabby)
internal/manager      database, sign-in, drafts and revisions, certificates, files, backups, statistics
web/                  the web interface (React)
docker/               the Dockerfile and the entrypoint
docs/                 architecture decisions, app guides and the implementation status
tests/                container smoke test, browser tests of the console (tests/web), screenshot script (tests/screenshots)
scripts/              run-local.sh: engine and console without Docker
Website/              the project website (GitHub Pages)
screenshots/          screenshots used here and on the website
```

## Build from source

You need Go 1.27, Node.js 24 with pnpm, and Docker for the images.

```bash
make            # web interface, then the programs into ./bin
make test       # go vet and all tests with the race detector
make lint       # gofmt, shellcheck, TypeScript
make image      # the container image
make smoke      # container smoke test
make web-test   # browser tests of the console (needs Google Chrome)
```

To run Wabby on your machine without Docker (data goes to `./.dev`):

```bash
WABBY_ADMIN_PASSWORD='YOUR_OWN_LONG_PASSWORD' make run
```

The console is then at `http://127.0.0.1:8090`, websites at ports 8080 and 8443. The password is only needed the first time.

To work on the web interface with live reload, keep that running and start `pnpm dev` in `web/` (it forwards `/api` to `http://127.0.0.1:8090`; set `WABBY_DEV_API` for another address).

## Known limitations

Wabby is at version 1.0. It is tested (see [docs/IMPLEMENTATION_STATUS.md](docs/IMPLEMENTATION_STATUS.md)) and runs on the author's own server, but not yet on many others.

- **Tried against the real services in part:** on the author's server, Let's Encrypt issued certificates through HTTP-01 and through DNS-01 at Cloudflare (with a wildcard), and renewed them automatically. The other DNS services and email delivery are covered up to the network boundary, but have not been run against the real services yet.
- **DNS providers:** the 30 in the list. Each one is built from its fields in the tests, but none has added a record at the real service yet. A provider that is missing can be reached through the "Own script" entry.
- **Passkeys** need the console opened over HTTPS and by a name (or on `localhost`). Browsers refuse them over plain HTTP and for an IP address, so `http://YOUR_SERVER:8090` cannot use them; the "Set up a secure address" wizard gives the console a name with HTTPS (you need a DNS name pointing at the server). A passkey belongs to the address it was made at. If the console moves to another name, sign in with the password and add a new passkey. Tested with a software authenticator, Chrome's built-in test authenticator, and a real device on the author's server.
- **Key types:** Let's Encrypt does not issue for ECDSA P-521 or RSA above 4096 bits, so Wabby does not offer them. Imported certificates can have any key type.
- **Wabby never runs a build** (no `npm install`, no `npm run build`): it would run inside the gateway. Git deploy copies files that are ready to serve, so commit the built folder (for example `dist`), or upload the build as a ZIP. Git deploy was run against a real GitHub repository; its webhook has been tested with a local Git server, not yet with GitHub sending it. A script or CI job can send it with an API token (`POST /api/v1/sites/{id}/releases?activate=1`).
- **One engine.** No clustering or shared state between several engines.
- **The cache** is not shared between engines. Without the disk level it is empty after a restart.
- **App guides** are written from each app's documentation. Not every one has been run against the real app.
- **Country rules** use the country database in the image (DB-IP "IP to Country Lite"), which is as new as the Wabby release. It is a free edition with reduced accuracy; upload another `.mmdb` database under Security profiles, Countries to use that instead. A country is a hint, never proof.
- **Checking answers** (off by default) holds each HTML, JSON, XML or text answer until all of it has arrived, up to a limit (1 MB by default), so pages start to show a little later. Larger answers, streams, downloads, partial answers and answers compressed other than with gzip pass unchecked. Tested with made-up leaking answers and with real apps on the author's server.
- **Request headers with an underscore in the name are dropped** (as Nginx does), because apps read `X_Forwarded_User` and `X-Forwarded-User` as the same header.
- **No Kubernetes, no Docker label discovery.** Routes are created in the console, by import or through the API.
- **No Windows code signing or native packages.** Wabby ships as container images.

## Security

Please report vulnerabilities privately; see [SECURITY.md](SECURITY.md). That file also describes what Wabby protects against and what it does not.

## Support

- Questions and problems: [GitHub Issues](https://github.com/Fahed-Alhammadi/Wabby/issues). Say which version you run (Settings, About Wabby) and what you did.
- Security problems: not as an issue. See [SECURITY.md](SECURITY.md).

## Contributing

Issues and pull requests are welcome. Before a pull request, run `make test lint`. Changes to the configuration schema, trust boundaries or certificate handling need a short decision record in `docs/adr/`.

## License

Wabby is released under the [MIT License](LICENSE). The software is provided "as is", without warranty of any kind.

The libraries Wabby is built with keep their own licenses; their notices are in [NOTICE](NOTICE). The web
interface bundles the Inter and JetBrains Mono typefaces, both licensed under the SIL Open Font License 1.1, and the country flags of country-flag-icons (MIT License).

---

© 2026 Fahed Alhammadi. All rights reserved.
