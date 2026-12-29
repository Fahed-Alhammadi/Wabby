# Installing Wabby

The [README](../../README.md#quick-start) has the four steps. This page explains the two files, how the console gets a secure address, and how you get back in when it does not open.

## What you need

- A Linux server with Docker and the Compose plugin (`linux/amd64` or `linux/arm64`). For a first look, any machine
  with Docker will do.
- Ports 80 and 443 free on that server. Wabby needs no other port.
- For public certificates: a domain name that points to the server.

## The compose file

```yaml
services:
  wabby:
    image: ghcr.io/fahed-alhammadi/wabby:latest
    ports:
      - "80:80"                     # HTTP, and the web interface until it has an address of its own
      - "443:443"                   # HTTPS
      - "443:443/udp"               # HTTP/3
      # - "8090:8090"               # the web interface on a port of its own, for when port 80 cannot be used
    env_file: .env
    volumes:
      - wabby-data:/data            # settings, certificates, backups, logs
      - wabby-sites:/sites          # website files uploaded through Wabby
      # - /path/to/website:/mounts/website:ro
```

(The real file also sets the restart policy and the hardening flags: `no-new-privileges`, all capabilities dropped except the three needed at startup to switch to `PUID:PGID`.)

- **Your own folders:** to serve a folder that already exists on the server, add it under `/mounts/`, read-only. It then appears in the folder picker.
- **Console only for you:** see [Who can open the console](#who-can-open-the-console).
- **Your own network:** Security → IP rules → Add rule, "Always allow" for your LAN or VPN range. Switch on "Also skip the firewall" if the firewall blocks your own work there (for example deleting a file whose name ends in `.db`). Without the switch, allowed addresses still go through the firewall.
- **Extra ports** for TCP / UDP forwarding are added as more lines under `ports`.

## The first start

After `docker compose up -d`, open `http://YOUR_SERVER_IP` and sign in with the name and password from `.env`. Use the IP
address, not a name (`hostname -I` on the server shows it). On the server itself, `http://localhost` works too. If you gave port
80 another number in the compose file, add it: `http://YOUR_SERVER_IP:8080`.

> [!IMPORTANT]
> This page is plain HTTP: others on the network can read what you type, also your password. It stays open until you close it as
> described below. Many routers already forward port 80, and then the internet can reach the sign-in page too. Do the next
> section first, and forward port 80 only after that if you can.

Passkeys do not work at an IP address, and single sign-on usually does not either. The first administrator comes only from `.env`: nobody can create an
account from the outside.

## A secure address for the console

**Secure Wabby** gives the console a name and HTTPS of its own, in one window. You need no other proxy for it. Passkeys need it too.

1. Choose a name that no website uses, such as `wabby.example.com`, and point it at this server: at your DNS service, or in your
   router if it is only for your own network.
2. Open the console as an administrator. Under **Getting started**, or **Settings → Secure address**, choose **Set up**.
3. Enter the name and choose the certificate:
   - **Let's Encrypt, through DNS.** Best at home, because no port has to be open. Wabby needs a key for your DNS service. The page
     is not encrypted yet, so use a key that is only for this domain if your DNS service has such keys.
   - **Let's Encrypt, through port 80.** For a server that the internet can reach.
   - **Wabby's own certificate.** Works at once and without a public domain. Each device shows a warning until it trusts Wabby's
     certificate authority (HTTPS → Internal CA).
   - **A certificate you have**, imported into Wabby. You renew it yourself.
4. Select **Publish and test**. Wabby looks at the name, the certificate, the address and the sign-in page. The test comes from the
   server itself, so it cannot see whether your router lets others in, and its answer about the name is only advice.
5. **Open the new address and sign in there as an administrator.** On a new installation this closes the IP address: it then
   answers "not found". Until you do this, it stays open.
6. Change your password there, because it was sent without encryption before. Add a passkey if you like.

Good to know:

- **Leave the line for port 80 in the compose file.** It leads people who type the name without `https://` to the secure address,
  answers Let's Encrypt, and is the way back in.
- If your router sends port 443 to this server, everybody on the internet can see the sign-in page at that name. If only you need
  it, see [Who can open the console](#who-can-open-the-console).
- Wabby makes an ordinary website that leads to the console. IP rules and a security profile work on it. Only the firewall of
  the profile is off, because the console's forms look like attacks to it.
- The IP address opens again by itself, with a message to you, when no name at which an administrator signed in leads to the console any
  more: you deleted or switched off the website, or its certificate is gone. An expired certificate does not open it. Behind trusted
  proxies Wabby cannot always tell; use [the command](#the-way-back-in) then.
- **Settings → Secure address → Keep the IP address open** keeps `http://YOUR_SERVER_IP` open beside the name, without encryption.

### Changing the name

Open **Secure Wabby** again, choose **Change**, and enter the new name. Both names work until you remove the old one: sign in at the
new name, then choose **Remove** next to the old one under Settings → Secure address, and publish. IP rules of the old website are copied to
the new one when you publish the new name, and not kept in step after that. Passkeys belong to a name, so add new ones.

Sessions at the old name end when it stops leading to the console. After that, only an administrator can use the old name for another website.

### Using a certificate of your own later

If you started with Wabby's own certificate, open **Secure Wabby** at the secure address, choose **Change**, **Next** and **A certificate you have**, and
import it. After publishing, browsers get your certificate, also when Wabby's own one ends later. If this server does not know who issued
it, the review warns you: browsers that already opened the console may refuse it, and on a new installation the IP address opens again until you signed in with it.

If you use single sign-on, tell your provider the new return address first. Wabby shows it and asks before it changes the public address.

## Who can open the console

**Settings → Secure address** has the choice between everyone and **Only trusted networks**, such as `192.0.2.0/24` for a home network or VPN.
Everybody else is refused, at the name, at the IP address and on port 8090. This is only about the console; your websites stay open.

- Wabby does not save a list without your own address. It checks only the address you use now. If your devices use both IPv4 and IPv6, or a VPN,
  add those networks too.
- **Docker may hide the addresses of visitors** and show its own gateway instead, for example with rootless Docker or some IPv6 setups. Some
  routers do the same. A list would then protect nothing, so Wabby does not save one from there and says why. This check finds
  the usual cases, not every one: if a router puts an address of your own network in for strangers, a list may let them in.
- The list also holds for API tokens and for `wabby-cli`, also inside the container. Only the health check and the signed
  webhook for Git deploys are left out.
- An SSH tunnel to port 8090 is refused while there is a list, because behind Docker it looks like the gateway.
- The list belongs to this server. It is not in a backup.

**With a proxy or CDN in front of Wabby**, the list depends on what that proxy says about its visitors:

- **Enter the proxy first, then set the list.** Wabby notices a proxy that is not entered by the headers it adds, does not save a list through
  it, and refuses everybody who comes through it while there is a list. **A proxy that adds no such header cannot be noticed**, for example nginx with
  only `proxy_pass`. The page then shows the proxy's address as yours, and a list with it lets in everybody who comes through that proxy. So check that the
  address on the page is the one of your own device.
- Two proxies in a row: enter both. When the inner one uses a header of its own, such as `X-Real-IP`, let it add to `X-Forwarded-For` too. Wabby
  compares the two, and otherwise cannot always notice that the outer one is missing.
- Under Settings → Engine and network, enter each proxy of your own by its single address. Together with a list, Wabby does not accept a range in
  a private network such as `172.16.0.0/12`, or in a network that Wabby itself is in: it also has other machines and Docker's gateways, and strangers
  can arrive from those. The published ranges of a CDN are fine. Over IPv6 Docker networks can have public addresses. Wabby does not know such a network when
  it is not in it, so enter single addresses there too.
- The proxy must always **overwrite** the header with the visitor's address (`X-Forwarded-For`, or the one you set), not only pass it on. One that lets
  through what the visitor wrote lets everybody in. Caddy and HAProxy, for example, do not set `X-Real-IP` by themselves.
- Open the console once through each proxy, at best before you set the list. The page Secure address says which proxy it came through. If Wabby
  refuses you there because it cannot see your address, the proxy does not set the header.
- The proxies are saved with the list. **A later change of them counts for the console only after an administrator approves it** on
  the same page. Approve a new proxy before you open the console through it. An IP list of a CDN that updates itself needs a new
  approval after each change.
- A proxy on the server itself often arrives with the address of Docker's gateway. Wabby asks before it uses one, because strangers whose
  address Docker hides arrive from there too.

**Require a passkey or two-factor code** on the same page asks every account for a second step. Have everyone set up their codes first:
whoever signs in first with the password of an account without codes sets them up. Single sign-on is left to your provider.

## The way back in

When the console does not open any more, whatever the reason, use this command on the server:

```bash
docker exec wabby wabby console open
```

For 30 minutes the console opens at `http://YOUR_SERVER_IP`. Type `http://` and the IP address, not the name: browsers remember
that the name uses HTTPS. IP rules, bans, trusted networks and sign-in locks do not hold for the console in this time, and Wabby
sends a message that the command was used. You still sign in with your password and your two-factor code. Your websites notice nothing.

- **Password forgotten,** or an account that only had a passkey or single sign-on: set a new password. This also removes the passkeys and
  two-factor codes of that user.

  ```bash
  docker exec -it wabby wabby-console reset-password admin
  ```

- **Close it earlier:** `docker exec wabby wabby console close`.
- **"Wabby cannot read how its console may be opened":** the file `access.json` is damaged. Delete it and start Wabby again. This also removes
  the list of trusted networks, so set that up again.

  ```bash
  docker exec wabby wabby-entrypoint rm /data/console/access.json
  docker restart wabby
  ```

## When the engine cannot start

The engine is the part that serves your websites. When it stops, Wabby starts it again, at most 30 seconds later. After the fourth failure in
a row, port 80 answers between the tries: a new installation opens the console at `http://YOUR_SERVER_IP`, so that you can repair what is wrong. Every other
name gets a short 503. On an installation from before 1.6 everything gets 503, unless you use the command above or keep the IP address open.
Your connection may drop for a moment at each new try.

- `docker logs wabby` says why it stops. Another program on port 443, for example, has to be ended first.
- **If the last configuration is the reason,** choose **Start without the websites** in the red bar of the console. All websites are then off. Go
  back to an earlier revision under Configuration history, or choose **Try again**. This holds for one start only, but the
  websites stay off until somebody acts. After a restore in this state, choose Try again too.
- While the engine is away, IP rules with a typed range for all websites hold for the console on port 80. IP lists and bans do not.
- An engine that hangs without stopping, or a port 80 that cannot be opened at all, is not covered by this. Restart the
  container, or use [port 8090](#port-8090).
- **With host networking** (`network_mode: host`) Wabby may not open ports below 1024, so nothing answers on ports 80 and 443. Set
  `WABBY_HTTP_ADDR=:8080` and `WABBY_HTTPS_ADDR=:8443` in `.env`, or other free ports, and `WABBY_PUBLIC_HTTP_PORT` and `WABBY_PUBLIC_HTTPS_PORT` to the ports visitors use.
  The first setup is then at `http://YOUR_SERVER_IP:8080`. The console is also at `http://YOUR_SERVER_IP:8090`, open to your network.

## Installations from before 1.6

The ways to the console stay the same with the update as long as you keep your compose file: it stays on port 8090, and port 80 at the IP address stays closed.
Wabby never opens it by itself on such an installation, only with the command or the switch "Keep the IP address open". Everybody signs in to
the console once more.

Make a backup before the update: Wabby 1.5 cannot open the data afterwards. Going back needs new volumes and that backup.

**If a website of Wabby leads to the console** through the server's own address, such as `http://host.docker.internal:8090`, change the server in its pool
to `http://127.0.0.1:8090` and publish. You can do this before the update or after it, and everything else on the website can stay. The port is always 8090,
whatever port your compose file opens.

**If another proxy of yours stands between that website and the console**, or you leave the address as it is, an administrator must be the first to sign in
there after the update, once at each name that you use. Wabby then knows the address. Until then it refuses other people there. The pool must have the console as its only
server, and for this first sign-in the website must have no other routes, no changed headers, no rules that redirect and no access policy that asks another
server. Wabby says what is in the way. You can add it again afterwards.

When the same server also leads to other apps, for example an nginx that chooses them by the name, only the website at whose name an administrator signed in
counts as the console. Operators can go on to change the others, but not the pool. Give the console a pool of its own if they need to.

If other people have the role Operator, look at the routes and access policies of **every** website that leads to the console once, also of one to `http://127.0.0.1:8090`: before 1.6 they
could change these, and use the console with them in your name. Look at the streams under **TCP / UDP** too: an app behind a TCP stream can get the console's cookies
over plain HTTP. From 1.6 on only administrators can change all of these, except for UDP streams.

Simpler than all this is a [secure address](#a-secure-address-for-the-console), which needs no pool.

If you want to do without port 8090:

1. Set up [a secure address](#a-secure-address-for-the-console) and sign in there.
2. Put a `#` in front of the `8090:8090` line in `docker-compose.yaml` and run `docker compose up -d`.
3. Keep the command from [The way back in](#the-way-back-in) somewhere you find it.

## Port 8090

The console also has a port of its own, 8090, in plain HTTP. New installations do not open it. It helps when port 80 cannot be used, or when a proxy of
your own leads to the console. To open it, remove the `#` in front of the line in `docker-compose.yaml` and run `docker compose up -d`. Do not
open it to the internet. To limit it to the server itself, write:

```yaml
      - "127.0.0.1:8090:8090"
```

Then reach it through an SSH tunnel and open `http://localhost:8090`:

```bash
ssh -L 8090:127.0.0.1:8090 YOUR_SERVER
```

A firewall on the server such as `ufw` often does not stop ports that Docker opens, so set the limit in this line.

## Another reverse proxy in front of the console

There are two ways. In both the proxy must keep the `Host` header, or signing in is refused.

- **Through ports 80 and 443, like a website.** Set up the secure address, and enter the proxy under Settings → Engine and network →
  Proxies in front of Wabby, then publish. It must send `X-Forwarded-For` and `X-Forwarded-Proto`.
- **Straight to port 8090.** Open that port for the proxy, and enter the address it connects from as `WABBY_TRUSTED_PROXIES` in `.env`.
  Without it, the console takes everyone for the proxy and does not know that HTTPS was used.

Enter only that proxy, by its single address: the console believes what a trusted address says about its visitors.

## Moving to a new server

This also works for a fresh start on the same server.

1. **On the old server:** Backups → **Back up now**, with the website files. Verify the backup, then download it. Keep its passphrase.
2. Stop the old Wabby with `docker compose down`. **Do not add `-v`**: the old volumes are your safety net.
3. **On the new server:** install Wabby as in the [README](../../README.md#quick-start), in a new folder. On the same server, give the folder
   another name: Docker names the volumes after it, so the old ones stay as they are. The new version must not be older than the
   one that made the backup. Copy the lines for your own folders into the new compose file.
4. Open `http://YOUR_SERVER_IP`, sign in with the password from the new `.env`, and choose Backups → **Upload a backup**. Then **Restore** it. Wabby
   restarts by itself.
5. **Sign in again with the password from the backup.** The one in the new `.env` no longer counts.
6. Point your names at the new server if its address changed. Then sign in at the console's own name: this closes the IP address.
   Until then it stays open.
7. Set the trusted networks again if you had any. They are not in the backup.

When everything works for some days, you can delete the old volumes.

## Settings

Everything else is set in the web interface and applies without a restart: session length, lockout, upload size, retention, alerts, backups, the Let's Encrypt account, single sign-on. Engine options (trusted proxies, HTTP/3, limits, access log) are part of the configuration you publish.

`.env` only has a few optional lines:

| Variable | Meaning |
| --- | --- |
| `WABBY_ADMIN_PASSWORD_FILE`, `WABBY_ADMIN_USERNAME_FILE` | A file to read the administrator's password or name from. See [Docker secrets](#docker-secrets). |
| `WABBY_PUBLIC_HTTP_PORT`, `WABBY_PUBLIC_HTTPS_PORT` | Only when you map other host ports than 80 and 443: the ports visitors use, so redirects and links in the console are right. |
| `WABBY_TRUSTED_PROXIES` | Only for a reverse proxy that uses port 8090 of the console: its address, so the console reads the right visitor address. Proxies in front of ports 80 and 443 are entered in the web interface. |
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
