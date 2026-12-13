# 0004. Which libraries are used, and what is written in-house

**Status:** accepted

## Rule
Wabby is its own engine. It does not embed, fork or drive Nginx, Caddy, Traefik, OpenResty or Apache. Cryptography and protocols are never written from scratch.

## Used
| Need | Choice | Why |
| --- | --- | --- |
| HTTP/1.1, HTTP/2, TLS | Go standard library | Maintained by the Go team, memory safe, widely deployed |
| HTTP/3 | quic-go | The established QUIC implementation for Go |
| ACME | lego | Mature, all challenge types, many DNS providers available later |
| Web application firewall | Coraza with the OWASP Core Rule Set | The rules are the value; writing our own would be worse |
| Database | modernc.org/sqlite | Pure Go, so images build without a C toolchain and stay small |
| Country lookup | maxminddb-golang | Reads the common `.mmdb` format. Since 0.5.0 the image carries DB-IP "IP to Country Lite" (CC BY 4.0, Fahed asked); an uploaded database replaces it |
| Passwords and keys | golang.org/x/crypto (Argon2id, scrypt) and the standard library (AES-GCM) | Standard primitives |

## Written in-house
Routing, the static file server, the reverse proxy with load balancing and health checks, rate limiting, bot / IP / country rules, forward-auth, the TCP / UDP forwarder, the FastCGI client, statistics, the configuration model, and the importers. These are the product, and each is small enough to test fully.

## Consequences
- Updates of the libraries above are security-relevant and are tracked by Dependabot.
- A DNS provider beyond Cloudflare is a small addition, because lego already has it.
