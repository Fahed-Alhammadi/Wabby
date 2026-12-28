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
- **Console only for you:** see [A secure address for the console](#a-secure-address-for-the-console).
- **Your own network:** Security → IP rules → Add rule, "Always allow" for your LAN or VPN range. Switch on "Also skip the firewall" if the firewall blocks your own work there (for example deleting a file whose name ends in `.db`). Without the switch, allowed addresses still go through the firewall.
- **Extra ports** for TCP / UDP forwarding are added as more lines under `ports`.

## A secure address for the console

Port 8090 is plain HTTP. That is fine for the first start on your own network, but do not open it to the internet. Give the
console a name with HTTPS instead; Wabby does this itself, and passkeys need it.

1. Point a name such as `wabby.example.com` at this server. Ports 80 and 443 must reach Wabby.
2. Open the console at `http://YOUR_SERVER:8090` as an administrator, click your name, and choose **Set up a secure address**
   under Passkeys. The button is there while the console is open by IP address or over plain HTTP.
3. Enter the name, choose the certificate, and select **Create the website**, then **Review & publish**.
4. Open the new address and sign in there. Add a passkey if you like.

Wabby makes a website that leads straight to the console, so you need no upstream and no `WABBY_TRUSTED_PROXIES`, and the
console still sees each visitor's real address. Everyone who can reach that name sees the sign-in page: if only you need it,
add IP rules or a security profile to the website. The firewall of a security profile is off for this website, because the
console's forms look like attacks to it. The rest of the profile applies.

**Keep port 8090 as the way back in**, for the day the name, the certificate or the website does not work. When the new
address works, limit the port to the server itself in `docker-compose.yaml` and run `docker compose up -d`:

```yaml
      - "127.0.0.1:8090:8090"
```

From then on, reach it through an SSH tunnel and open `http://localhost:8090`:

```bash
ssh -L 8090:127.0.0.1:8090 YOUR_SERVER
```

To reach it from your own network or VPN as well, put the server's address there instead of `127.0.0.1`. A firewall on the
server such as `ufw` often does not stop ports that Docker opens, so set the limit in this line.

**Another reverse proxy in front of the console?** Send it to port 8090, let it keep the host name and set
`X-Forwarded-For` and `X-Forwarded-Proto`, and enter the address it connects from as `WABBY_TRUSTED_PROXIES` in `.env`.
Without it, the console takes everyone for the proxy and does not know that HTTPS was used. Enter only that proxy: the
console believes what a trusted address says about its visitors.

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
