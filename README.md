# Wabby

**Serve. Route. Protect.**

Wabby is a self-hosted web server, reverse proxy and security gateway with a web interface. You start it with Docker Compose, open the console in a browser, and set up websites, HTTPS and protection from there. No configuration files to write.

It is its own engine, written in Go. It is not a front end for Nginx, Caddy or Traefik.

[Website](https://fahed-alhammadi.github.io/Wabby/) · [Screenshots](#screenshots) · [Install](#install) · [Known limitations](#known-limitations)

![The Wabby dashboard](screenshots/web/01-dashboard.png)

## What it does

**Serve**
- Static websites and single-page apps, with compression, caching headers, range requests and custom error pages
- Reverse proxy over HTTP/1.1, HTTP/2 and HTTP/3, including WebSocket, server-sent events and gRPC
- Response cache for proxied sites, in memory, following what the app says in `Cache-Control`
- Maintenance mode per website, and a page instead of a line of text when the app behind it is down
- Upstream pools with load balancing (in turn, weighted, least busy, by visitor), health checks, backup servers and sticky sessions
- PHP through FastCGI, redirects, and raw TCP / UDP forwarding with TLS passthrough by server name
- Upload files or a ZIP in the browser; every upload can become a release you can switch back from
- Deploy a website from a Git repository, by hand or with a webhook

**HTTPS**
- Certificates from Let's Encrypt (or another ACME service), requested and renewed automatically
- HTTP-01, TLS-ALPN-01 and DNS-01 validation, wildcard certificates
- DNS-01 through 30 DNS services: Cloudflare, Amazon Route 53, Azure DNS, Google Cloud DNS, DigitalOcean, Hetzner, GoDaddy, Namecheap, OVH, Porkbun, Gandi, IONOS, Linode, Vultr and more, plus your own DNS server (RFC 2136) or your own script
- Key type per certificate: ECDSA P-256 (default) or P-384, RSA 2048, 3072 or 4096
- A built-in certificate authority for names that only exist on your network
- Your own certificates, mutual TLS, HSTS (with subdomains and preload), minimum TLS version

**Protect**
- Web application firewall with the OWASP Core Rule Set (Coraza), in monitor or blocking mode
- Rate limits, connection limits, automatic bans
- IP allow and block lists, country rules (with your own country database), bot and AI-crawler rules
- Sign-in protection in front of any website: username and password, or a forward-auth service such as Authelia or Authentik
- Security headers and CORS per profile
- Optional: decisions from your own CrowdSec installation

**Observe and manage**
- Dashboard, traffic statistics, live access log, security events, upstream health
- Every change goes into a draft. You review a diff, publish in one step and can roll back to any earlier revision
- Encrypted backups with restore, scheduled or by hand
- Users with roles, two-factor sign-in, single sign-on (OpenID Connect), API tokens, audit log
- Notifications by email, ntfy or webhook
- Import from Nginx Proxy Manager, Traefik and Caddy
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
      - "80:8080"                   # HTTP
      - "443:8443"                  # HTTPS
      - "443:8443/udp"              # HTTP/3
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
- **Extra ports** for TCP / UDP forwarding are added as more lines under `ports`.

### Settings

Everything else is set in the web interface and applies without a restart: session length, lockout, upload size, retention, alerts, backups, the Let's Encrypt account, single sign-on. Engine options (trusted proxies, HTTP/3, limits, access log) are part of the configuration you publish.

`.env` only has two optional lines:

| Variable | Meaning |
| --- | --- |
| `WABBY_TRUSTED_PROXIES` | Address ranges of a reverse proxy in front of the console, so it reads the right visitor address. |
| `WABBY_LOG_LEVEL` | `debug`, `info`, `warn` or `error` for `docker logs`. |

## Everyday use

- **A website:** Websites → New website. Choose files, a single-page app, a reverse proxy or PHP, enter the domain, choose HTTPS and a security profile. Then **Review & publish**.
- **Protection:** start a new app with the *Monitor* profile, look at Security events for a few days, then switch to *Balanced*. A false alarm can be excluded from the event itself.
- **Updates:** `docker compose pull && docker compose up -d`. Make a backup first (Backups → Back up now). Websites are away for a few seconds while the container restarts.
- **Forgot the password:**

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

## Guides

- [Putting common apps behind Wabby](docs/guides/apps.md): Nextcloud, Home Assistant, Jellyfin, Vaultwarden, Immich and PHP apps.

## Screenshots

| | |
| --- | --- |
| ![Websites](screenshots/web/02-websites.png) | ![New website wizard](screenshots/web/03-new-website.png) |
| ![Shield overview](screenshots/web/09-shield.png) | ![Security events](screenshots/web/11-security-events.png) |
| ![Insights](screenshots/web/12-insights.png) | ![Certificates](screenshots/web/08-certificates.png) |
| ![Revisions](screenshots/web/15-revisions.png) | ![Settings](screenshots/web/17-settings.png) |

More are in [`screenshots/web`](screenshots/web).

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
docs/                 architecture decisions and the implementation status
tests/                container smoke test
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
```

To run Wabby on your machine without Docker (data goes to `./.dev`):

```bash
WABBY_ADMIN_PASSWORD='YOUR_OWN_LONG_PASSWORD' make run
```

The console is then at `http://127.0.0.1:8090`, websites at ports 8080 and 8443. The password is only needed the first time.

To work on the web interface with live reload, keep that running and start `pnpm dev` in `web/` (it forwards `/api` to `http://127.0.0.1:8090`; set `WABBY_DEV_API` for another address).

## Known limitations

Wabby is at version 0.1. It is tested (see [docs/IMPLEMENTATION_STATUS.md](docs/IMPLEMENTATION_STATUS.md)), but it has not run in production for long. Treat it that way.

- **Not yet tried against the real services:** issuing from Let's Encrypt, DNS-01 through any of the DNS services and email delivery are implemented with the libraries above and covered up to the network boundary, but have not been run against the real services yet. Use the Let's Encrypt *staging* directory for your first certificate.
- **DNS providers:** the 30 in the list. Each one is built from its fields in the tests, but none has added a record at the real service yet. A provider that is missing can be reached through the "Own script" entry.
- **Key types:** Let's Encrypt does not issue for ECDSA P-521 or RSA above 4096 bits, so Wabby does not offer them. Imported certificates can have any key type.
- **Git deploy** copies files that are ready to serve. It does not run a build (no `npm run build`).
- **One engine.** No clustering or shared state between several engines.
- **The cache** lives in memory. It is empty after a restart and after every publish, it is not shared between engines, and there is no button to clear a single address. Answers larger than 8 MB are not kept.
- **App guides** are written from each app's documentation. Not every one has been run against the real app.
- **Country rules** need a country database (`.mmdb`) that you upload yourself. None is bundled.
- **The firewall** inspects request headers and bodies, not responses.
- **Request headers with an underscore in the name are dropped** (as Nginx does), because apps read `X_Forwarded_User` and `X-Forwarded-User` as the same header.
- **No Kubernetes, no Docker label discovery.** Routes are created in the console, by import or through the API.
- **No Windows code signing or native packages.** Wabby ships as container images.

## Security

Please report vulnerabilities privately; see [SECURITY.md](SECURITY.md). That file also describes what Wabby protects against and what it does not.

## Contributing

Issues and pull requests are welcome. Before a pull request, run `make test lint`. Changes to the configuration schema, trust boundaries or certificate handling need a short decision record in `docs/adr/`.

## License

MIT. See [LICENSE](LICENSE). Third-party notices are in [NOTICE](NOTICE).

© 2026 Fahed Alhammadi. All rights reserved.
