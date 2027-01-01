# Everything Wabby can do

The full list. The [README](../README.md#features) has the short version, and the
[implementation status](IMPLEMENTATION_STATUS.md) says how each part was tested.

## Serve

- Static websites and single-page apps, with compression, caching headers, range requests and custom error pages
- Reverse proxy over HTTP/1.1, HTTP/2 and HTTP/3, including WebSocket, server-sent events and gRPC
- Response cache for proxied sites, in memory and optionally on disk, following what the app says in `Cache-Control`; clear one address, one website or everything
- Maintenance mode per website, and a page instead of a line of text for the errors Wabby answers itself (404, 502 and so on)
- Website defaults under Settings: the HTTP to HTTPS redirect, HSTS and the error page are set once, and a website can make its own choice
- Upstream pools with load balancing (in turn, weighted, least busy, by visitor), health checks, backup servers and sticky sessions
- Apps below a path: an upstream address may contain one (`http://app:3000/base`), and a route can remove its own path before passing on ([guide](guides/apps.md#an-app-below-a-path))
- DNS records of your home network (UniFi Network 10.1 or newer) and your domains (Cloudflare) on one page: see what is missing, add a name in both places at once, change, switch off or delete it. A new website can get its records when you publish it ([guide](guides/dns-records.md))
- PHP through FastCGI, with a limit you set for the space that uploads may take on the server
- Redirects, and raw TCP / UDP forwarding with TLS passthrough by server name
- Edit, upload and delete a website's files in the browser, live at once
- Versions: upload a whole site as a ZIP, make it live in one step, and go back to an older version just as fast (also from a script, with an API token)
- Git deploy: fetch a website from a Git repository over HTTPS, by hand or on every push with a webhook at the website's own address (the console can stay private); each deploy is a new version

## HTTPS

- Certificates from Let's Encrypt (or another ACME service), requested and renewed automatically
- HTTP-01, TLS-ALPN-01 and DNS-01 validation, wildcard certificates
- One wildcard certificate for many websites, in every browser: when a browser sends requests for several of them over one HTTP/2 or HTTP/3 connection, each still reaches its own website
- DNS-01 through 30 DNS services: Cloudflare, Amazon Route 53, Azure DNS, Google Cloud DNS, DigitalOcean, Hetzner, GoDaddy, Namecheap, OVH, Porkbun, Gandi, IONOS, Linode, Vultr and more, plus your own DNS server (RFC 2136) or your own script
- Key type per certificate: ECDSA P-256 (default) or P-384, RSA 2048, 3072 or 4096 (the types Let's Encrypt issues; imported certificates can have any type)
- A built-in certificate authority for names that only exist on your network
- Your own certificates, mutual TLS, HSTS (with subdomains and preload), minimum TLS version

## Protect

- Web application firewall with the OWASP Core Rule Set (Coraza), in monitor or blocking mode
- App answers, per security profile: hide the server software headers, replace an app's own server error page (stack traces, SQL errors) with Wabby's, and optionally check answers for data leaks with the rule set's response rules (monitor or block)
- Rate limits, connection limits, and automatic bans that also count wrong passwords on protected websites, cover the /64 range of an IPv6 address, and get longer for repeat offenders
- IP lists, typed in or downloaded and kept up to date (Cloudflare, Fastly, CloudFront, Bunny, Googlebot, Bingbot, Spamhaus DROP, AbuseIPDB, or your own address), with a review step for big changes
- IP rules for an address, a range or a whole list, for all websites, one website or one security profile; a global block can drop the connection before TLS
- Custom rules per security profile or website: conditions on the path, query, method, address, IP list, country, user agent, referrer, any header or host, grouped with and/or; block, allow, redirect or log; hit counts and a "try on a request" check
- Bot and AI-crawler rules, and country rules with a country database built in (DB-IP "IP to Country Lite", as new as the Wabby release) or your own `.mmdb`. A country is a hint, never proof
- One sign-in for all your apps: a sign-in page of Wabby's own with passkeys, two-factor codes, invitations and groups, and one page that says who can open what
- Or simpler protection per website: username and password, or a forward-auth service such as Authelia or Authentik
- Security headers and CORS per profile
- Optional: decisions from your own CrowdSec installation

## Observe and manage

- Dashboard, traffic statistics, live access log, security events, upstream health
- Every change goes into a draft. You review a diff, publish in one step and can roll back to any earlier revision
- Encrypted backups with restore, scheduled or by hand, with scheduled ones copied to S3 storage or an SFTP server
- Secure Wabby: a name and HTTPS for the console itself in one window, with a test of the address. The server's IP address then closes for the console
- Who can open the console: everyone, or only trusted networks. A command on the server lets you back in for 30 minutes
- Users with roles, first and last name and a profile picture, sign-in with a passkey (fingerprint, face or device PIN), two-factor sign-in that you can require, single sign-on (OpenID Connect), API tokens, audit log, and an alert for a sign-in from a new address
- Notifications by email, ntfy or webhook
- A REST API (`/api/v1/openapi.json`) and a command line tool, `wabby-cli`
