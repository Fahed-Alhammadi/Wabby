<h1 align="center">
  <a href="https://fahed-alhammadi.github.io/Wabby/"><img src="docs/assets/header.webp" alt="Wabby: Serve. Route. Protect." width="100%"></a>
</h1>

<p align="center">
  <b>The front door of your own server.</b><br>
  Web server, reverse proxy and security gateway in one container, set up in the browser.
</p>

<p align="center">
  <a href="https://github.com/Fahed-Alhammadi/Wabby/releases/latest"><img src="https://img.shields.io/github/v/release/Fahed-Alhammadi/Wabby?label=release&color=2563EB" alt="Latest release"></a>
  <a href="https://github.com/Fahed-Alhammadi/Wabby/actions/workflows/ci.yaml"><img src="https://github.com/Fahed-Alhammadi/Wabby/actions/workflows/ci.yaml/badge.svg?branch=main" alt="CI status"></a>
  <a href="https://github.com/Fahed-Alhammadi/Wabby/pkgs/container/wabby"><img src="https://img.shields.io/badge/image-amd64%20%7C%20arm64-7C3AED?logo=docker&logoColor=white" alt="Container image for amd64 and arm64"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-0D9F6E" alt="MIT License"></a>
</p>

<p align="center">
  <a href="#quick-start"><b>Quick start</b></a> ·
  <a href="https://fahed-alhammadi.github.io/Wabby/">Website</a> ·
  <a href="docs/README.md">Documentation</a> ·
  <a href="CHANGELOG.md">What's new</a> ·
  <a href="SUPPORT.md">Get help</a>
</p>

---

You have a server at home or somewhere else, with a few websites and apps on it. Wabby stands in front of all of them: it
serves the websites, sends every domain to the right app, gets the HTTPS certificates, and keeps out what does not belong
there. You start one container, open the console in a browser, and set everything up there. There are no configuration
files to write.

## Contents

- [Why Wabby](#why-wabby)
- [Quick start](#quick-start)
- [Features](#features)
- [How it works](#how-it-works)
- [Updating](#updating) and [backups](#backup-and-restore)
- [Documentation](#documentation)
- [Screenshots](#screenshots)
- [Development](#development)
- [Security](#security), [support](#support), [contributing](#contributing) and [license](#license)

## Why Wabby

- **One place for the whole front door.** Web server, proxy, certificates, firewall and sign-in, instead of four tools
  with four configurations.
- **You see a change before it is live.** Everything you do collects in a draft. You review the difference, publish in one
  step, and can go back to any earlier revision.
- **Its own engine, written in Go.** Not a front end for Nginx, Caddy or Traefik. If the console stops, your websites go on.
- **Careful by default.** No root, no Linux capabilities, secrets encrypted on disk, and no telemetry.
- **Honest about what is tested.** The [implementation status](docs/IMPLEMENTATION_STATUS.md) names the test behind each
  feature, and says so where something was never tried for real.

## Quick start

You need Docker with the Compose plugin.

```bash
mkdir wabby && cd wabby
curl -fsSLO https://raw.githubusercontent.com/Fahed-Alhammadi/Wabby/v1.7.1/docker-compose.yaml
curl -fsSL -o .env https://raw.githubusercontent.com/Fahed-Alhammadi/Wabby/v1.7.1/.env.example
```

Open `.env` and choose your own administrator password, 12 characters or more. Wabby does not start with the example
password. Then:

```bash
docker compose up -d
```

Open `http://YOUR_SERVER_IP` in a browser, with the IP address and not a name, and sign in. **Getting started** begins with
**Secure Wabby**: one window that gives the console a name and HTTPS of its own. Sign in once at the new address, and the
console closes at the IP address. Wabby makes its own keys on the first start, so there is nothing else to generate.

> [!IMPORTANT]
> Until then the console is open at the IP address, without encryption. If your router already sends port 80 to this server,
> the internet can reach the sign-in page too, so do this first. [Installing Wabby](docs/guides/install.md) explains it, with
> the way back in, Docker secrets and the optional settings.

## Features

### Serve

<img src="docs/assets/serve.webp" alt="The list of websites with their domains, HTTPS state, security profile and requests" width="100%">

- Static websites, single-page apps and PHP, with compression, HTTP/2 and HTTP/3
- Files edited and uploaded in the browser, and versions you can switch back to
- Deploys from Git on every push, at the website's own address, so the console can stay private
- Maintenance mode and your own error pages

### Route

<img src="docs/assets/route.webp" alt="Upstream pools with their servers and health: one pool has one of two servers up" width="100%">

- Reverse proxy with WebSocket, server-sent events and gRPC
- Load balancing with health checks, backup servers and sticky sessions
- Response cache in memory and on disk
- Redirects, and TCP and UDP forwarding
- DNS records of your home network (UniFi) and your domains (Cloudflare) on one page

### Protect

<img src="docs/assets/protect.webp" alt="One page with the websites and who can open each, and the people who may sign in" width="100%">

- Certificates from Let's Encrypt, requested and renewed by themselves, with wildcards through 30 DNS services, or from a
  built-in authority for names on your own network
- A web application firewall with the OWASP Core Rule Set, and your own rules
- Rate limits, IP lists that stay up to date, bot and country rules, and bans that grow for repeat offenders
- **One sign-in for all your apps**, with passkeys, two-factor codes and groups, or Authelia and Authentik if you use them

### Keep an eye on it

<img src="docs/assets/watch.webp" alt="Security events: blocked requests with the rule that matched, the country and the website" width="100%">

- Live access log, traffic figures and security events that name the rule that matched
- Encrypted backups on a schedule, copied to S3 storage or an SFTP server
- Users with roles, passkeys, single sign-on, an audit log, and alerts by email, ntfy or webhook
- A name and HTTPS for the console itself, open to everyone or only to networks you trust
- A REST API and a command line tool

[**See the full list of features**](docs/features.md)

## How it works

```mermaid
flowchart LR
    visitor(["Visitors"]) -- "80, 443" --> engine
    you(["You"]) -- "80, 443" --> engine
    subgraph container ["One container"]
        engine["<b>wabby-engine</b><br>serves, proxies, HTTPS, firewall"]
        console["<b>wabby-console</b><br>web interface, API, database, certificates"]
        engine -- "the console's own name<br>over a private socket" --> console
        console == "checked configuration<br>over a private socket" ==> engine
    end
    engine --> files["Your websites"]
    engine --> apps["Your apps"]
```

Two separate programs share one container. The console checks every configuration and hands it to the engine as a whole. The
engine checks it again, and keeps the last one that worked. **If the console stops, your websites keep running**, and after a
restart the engine is back before the console is. If the engine cannot start, a new installation opens the console on port 80,
so that you can repair it.

Wabby contacts only what you set up: the certificate authority, your DNS provider, notification channels, the place for
backup copies, IP lists you download, UniFi and Cloudflare for their DNS records, your Git repositories, and services for sign-in or CrowdSec if you use them.

## Updating

Make a backup, read the [changelog](CHANGELOG.md), and then:

```bash
docker compose pull && docker compose up -d
```

A section marked **Before you update** needs something from you. Your websites are away for a few seconds while the
container restarts. To stay on one version, write it in the compose file: `ghcr.io/fahed-alhammadi/wabby:1.7.1`.

## Backup and restore

**Backups** in the console writes one encrypted file with the settings, the certificates and, if you like, the website files.
Let Wabby do it on a schedule and copy it to S3 storage or a NAS: a backup on the same disk does not survive that disk.

A backup opens only with its passphrase, so keep that somewhere else. To move to a new server, install Wabby there, upload the
newest backup and restore it ([the steps](docs/guides/install.md#moving-to-a-new-server)).

## Documentation

| | |
| --- | --- |
| [Installing Wabby](docs/guides/install.md) | The two files, an address for the console, the way back in, Docker secrets |
| [Everyday use](docs/guides/using-wabby.md) | Websites, certificates, passkeys, the command line, a lost password |
| [App guides](docs/guides/apps.md) | Nextcloud, Home Assistant, Jellyfin, Vaultwarden, Immich, Gitea, Grafana, PHP apps |
| [One sign-in for all your apps](docs/guides/sign-in-page.md) | Setting it up, people and groups, phone apps |
| [DNS records](docs/guides/dns-records.md) | The names of your home network (UniFi) and your domains (Cloudflare) |
| [Behind a CDN](docs/guides/behind-a-cdn.md) | Cloudflare and others: the visitor's address, and protected websites |
| [All features](docs/features.md) · [What is tested](docs/IMPLEMENTATION_STATUS.md) · [Design decisions](docs/adr/README.md) | For the details |

## Screenshots

<details>
<summary><b>Show more of the console</b></summary>

| | |
| --- | --- |
| ![Secure Wabby: a name and HTTPS for the console](screenshots/web/39-secure-wabby.webp) | ![Who can open the console](screenshots/web/40-secure-address.webp) |
| ![The sign-in page in front of an app](screenshots/web/35-visitor-sign-in.webp) | ![New website wizard](screenshots/web/03-new-website.webp) |
| ![Shield overview](screenshots/web/09-shield.webp) | ![Custom rules, with how often each matched](screenshots/web/31-custom-rules.webp) |
| ![IP lists, typed in or downloaded](screenshots/web/30-ip-lists.webp) | ![Security profiles](screenshots/web/10-security-profiles.webp) |
| ![Request a certificate in one window](screenshots/web/24-request-certificate.webp) | ![Certificates](screenshots/web/08-certificates.webp) |
| ![Insights](screenshots/web/12-insights.webp) | ![Configuration history](screenshots/web/15-revisions.webp) |
| ![Backups](screenshots/web/16-backups.webp) | ![Settings](screenshots/web/17-settings.webp) |

</details>

The pictures come from Wabby 1.7 with sample websites. More are in [`screenshots/web`](screenshots/web).

## Development

Go for the engine and the console, React and TypeScript for the web interface. The image is about 55 MB to download.

```bash
make && make test
```

[CONTRIBUTING.md](CONTRIBUTING.md) has the setup, the checks and a map of the code. Wabby stands on the work of others, above
all [Coraza](https://github.com/corazawaf/coraza) and the [OWASP Core Rule Set](https://coreruleset.org/),
[lego](https://github.com/go-acme/lego), [quic-go](https://github.com/quic-go/quic-go),
[go-webauthn](https://github.com/go-webauthn/webauthn) and [SQLite in Go](https://gitlab.com/cznic/sqlite).

## Security

Found a weak spot? Please [report it privately](https://github.com/Fahed-Alhammadi/Wabby/security/advisories/new), not in an
issue. [SECURITY.md](SECURITY.md) says what happens then, what Wabby protects against, and what it does not.

## Support

Questions and problems go to [GitHub Issues](https://github.com/Fahed-Alhammadi/Wabby/issues). [SUPPORT.md](SUPPORT.md) has a
few things to look at first, which often solve it.

## Contributing

Bug reports, ideas and pull requests are welcome. Start with [CONTRIBUTING.md](CONTRIBUTING.md), and please keep to the
[code of conduct](CODE_OF_CONDUCT.md).

## License

Wabby is free and open source under the [MIT License](LICENSE), and comes without warranty of any kind. The libraries, fonts
and data it is built with keep their own licenses; their notices are in [NOTICE](NOTICE).

---

© 2026 Fahed Alhammadi. All rights reserved.
