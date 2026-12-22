# Installing Wabby

The [README](../../README.md#quick-start) has the four steps. This page explains the two files and the choices around them.

## What you need

- A Linux server with Docker and the Compose plugin (`linux/amd64` or `linux/arm64`). For a first look, any machine
  with Docker will do.
- Ports 80 and 443 free on that server. The console uses 8090.
- For public certificates: a domain name that points to the server.

## The compose file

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

## Settings

Everything else is set in the web interface and applies without a restart: session length, lockout, upload size, retention, alerts, backups, the Let's Encrypt account, single sign-on. Engine options (trusted proxies, HTTP/3, limits, access log) are part of the configuration you publish.

`.env` only has a few optional lines:

| Variable | Meaning |
| --- | --- |
| `WABBY_ADMIN_PASSWORD_FILE`, `WABBY_ADMIN_USERNAME_FILE` | A file to read the administrator's password or name from. See [Docker secrets](#docker-secrets). |
| `WABBY_PUBLIC_HTTP_PORT`, `WABBY_PUBLIC_HTTPS_PORT` | Only when you map other host ports than 80 and 443: the ports visitors use, so redirects and links in the console are right. |
| `WABBY_TRUSTED_PROXIES` | Address ranges of a reverse proxy in front of the console, so it reads the right visitor address. |
| `WABBY_LOG_LEVEL` | `debug`, `info`, `warn` or `error` for `docker logs`. |

## Docker secrets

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

## Ports of old versions

Inside the container Wabby listens on 80 and 443, so the port lines read `"80:80"`, `"443:443"` and `"443:443/udp"`. A
compose file from before 0.2.7 has `"80:8080"` and `"443:8443"` instead. Those old ports are closed since 0.4.0: change the
lines before you update, or your websites stop answering.
