# Putting common apps behind Wabby

Short recipes for apps people often self-host. Each one says what to set in Wabby and what to set in the app.

These recipes come from what each app documents for reverse proxies and from how Wabby works. They have not all been run against the real apps yet. If one is wrong, please open an issue.

## The steps that are the same for every app

1. **Upstreams**, add a pool with the address of the app.
   - App in Docker on the same machine, on a network Wabby shares: `http://container-name:port`.
   - App on the same machine with a published port: `http://host.docker.internal:port`.
   - App on another machine: `http://192.0.2.10:port`.
2. **Websites**, New website, type "Reverse proxy". Enter the domain and choose the pool.
3. Turn on **HTTPS** and "Send visitors from HTTP to HTTPS".
4. **Review & publish**.

What Wabby does for every proxied app without any setting:

- It sends `X-Forwarded-For`, `X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Real-IP`.
- It passes WebSocket, server-sent events and gRPC through.
- It keeps the host name the visitor used.

What you decide per app:

| Setting | Where | Default |
| --- | --- | --- |
| Largest upload | The route, "Limits and protection" | 100 MB (Settings, Engine and network) |
| Wait for the first byte | The route, "Connection to the app" | No limit |
| HSTS | Settings, Website defaults; or the website, HTTPS | Off |
| Firewall | The website, Protection | The profile you choose |
| Cache | The route | Off |

Most apps must be told that a proxy is in front of them, or they show the proxy's address for every visitor, or refuse the request. The address to trust is the one Wabby connects from. For Wabby in Docker that is the address of the `wabby` container on the network it shares with the app:

```bash
docker inspect wabby --format '{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}'
```

### An app below a path

The address of an upstream can have a path, for example `http://app:3000/base`. Wabby puts it in front of the path the
visitor asked for. With "Remove the path prefix before passing on" (the route, for a route such as `/tools`), it first takes
the route's own path away:

| Upstream address | Route | Remove the path prefix | A visitor asks for | The app gets |
| --- | --- | --- | --- | --- |
| `http://app:3000/base` | `/` | off | `/users` | `/base/users` |
| `http://app:3000/base` | `/tools` | off | `/tools/users` | `/base/tools/users` |
| `http://app:3000/base` | `/tools` | on | `/tools/users` | `/base/users` |
| `http://app:3000` | `/tools` | on | `/tools/users` | `/users` |

- **A protected part of the app needs its own policy.** Sign-in policies on routes look at the path the visitor asks for, not
  at the path the app gets. A policy on the route `/admin` does not protect the app's `/admin` when it can also be reached as
  `/tools/admin`, or through another website. Give every route that leads to it a policy of its own.
- Wabby does not change links and redirects inside the app's answers. Set the app's own "base URL" or "root path" to the
  address visitors use, or its links lead to the wrong place.
- A health check asks for exactly the path you enter. Write the whole path, for example `/base/health`.

## Nextcloud

**In Wabby**

- Pool: `http://nextcloud:80` (the Apache image) or the address of your web container.
- HTTPS: choose "Set for this website" and turn on "Tell browsers to always use HTTPS (HSTS)", or turn it on for every website under Settings, Website defaults. The default of 180 days is what Nextcloud's check asks for (`max-age=15552000`).
- Route: set "Largest upload" to the largest file you want to sync, for example 10240 MB. Leave "Wait for the first byte" at 0 (no limit), so that large uploads do not time out.
- Protection: start with a profile in monitor mode. File sync and WebDAV use requests that strict firewall rules read as attacks. Look at Security events for a few days, add exclusions, then switch to blocking.
- Cache: leave it off.

**In Nextcloud** (`config/config.php`)

```php
'trusted_domains' => ['cloud.example.com'],
'trusted_proxies' => ['172.18.0.5'],        // the address Wabby connects from
'overwriteprotocol' => 'https',
'overwrite.cli.url' => 'https://cloud.example.com',
```

The `/.well-known/carddav` and `/.well-known/caldav` addresses need no rule in Wabby. Nextcloud answers them itself once `overwriteprotocol` is set.

## Home Assistant

**In Wabby**

- Pool: `http://homeassistant:8123`, or `http://host.docker.internal:8123` when Home Assistant uses host networking.
- Nothing else. The interface uses WebSocket, which passes through.

**In Home Assistant** (`configuration.yaml`, then restart)

```yaml
http:
  use_x_forwarded_for: true
  trusted_proxies:
    - 172.18.0.5        # the address Wabby connects from
```

Without this Home Assistant answers "400 Bad Request" to every proxied request.

## Jellyfin

**In Wabby**

- Pool: `http://jellyfin:8096`.
- Route: "Wait for the first byte" can stay at the default.
- Cache: leave it off. Video is sent in ranges and Jellyfin sets its own cache headers for images.

**In Jellyfin**

- Dashboard, Networking, "Known proxies": the address Wabby connects from.

## Vaultwarden

**In Wabby**

- Pool: `http://vaultwarden:80`.
- HTTPS is required: the web vault does not work over plain HTTP.
- Live sync uses WebSocket on the same port (Vaultwarden 1.29 and later), so no second route is needed.
- Consider "Sign-in protection" or an IP rule on the path `/admin`.

**In Vaultwarden**

- Set the environment variable `DOMAIN=https://vault.example.com`.

## Immich

**In Wabby**

- Pool: `http://immich-server:2283`.
- Route: "Largest upload" as large as your biggest video, for example 51200 MB. Leave "Wait for the first byte" at 0 (no limit).

**In Immich**

- Nothing is required. Set the external domain under Administration, Settings, Server so that shared links use it.

## A PHP app without its own web server (WordPress with PHP-FPM and others)

Use a website of type "PHP" instead of a reverse proxy. Wabby serves the files and passes `.php` requests to PHP-FPM.

- The PHP-FPM container and Wabby must see the same files. Mount the folder in both.
- "The same folder, as the PHP container sees it" is the path inside the PHP container, for example `/var/www/html`.

For WordPress, add to `wp-config.php` so it knows the visitor used HTTPS:

```php
if (($_SERVER['HTTP_X_FORWARDED_PROTO'] ?? '') === 'https') {
    $_SERVER['HTTPS'] = 'on';
}
```

## When to turn on the cache

The cache keeps answers of the app and serves them again without asking the app. It is in memory, and also on disk when you switch that on under Settings, Cache (then it survives a restart or an update).

- Good for: public websites, blogs, documentation, images and other files that are the same for every visitor.
- Leave off for: apps where people sign in (everything above). Wabby never keeps answers that set a cookie, are marked private or belong to a signed-in request, so the cache would do little there anyway.
- `X-Cache: HIT` or `MISS` in the response shows what happened.
- Publishing keeps the cached answers of websites it does not change, and drops those of a website it changes.
- To remove answers at once: "Clear cache" in a website's actions menu, or Settings, Cache for one address or everything.

## When something does not work

| What you see | Usual cause |
| --- | --- |
| 502 Bad Gateway or 503 Service Unavailable | The pool address is wrong, the app is not running, or it is not on a network Wabby can reach. Upstreams and Health checks show the server as down, with the reason. |
| 504 Gateway Timeout | The app needs longer than the limit you set in "Wait for the first byte". |
| 413 Content Too Large | Raise "Largest upload" on the route. |
| 403 with a request ID | The firewall blocked it. Look up the ID under Security events. |
| The app shows Wabby's address for every visitor | The app does not trust the proxy yet. See the app's section above. |
| Redirect loop | The app does not know the visitor used HTTPS. Set its "overwrite protocol" or public address setting. |

## Gitea and Forgejo

Tried with Gitea 28.5. In the browser everything works, also with the profile Strict. Git over HTTPS needs two exceptions
in the firewall of a security profile of its own, because the addresses end in `.git` and Git sends its own kind of data:

| Rule | Why it stops Git |
| --- | --- |
| 930130 | `/name/project.git/` looks like a search for a forgotten Git folder |
| 920420 | `application/x-git-upload-pack-request` is not in the list of allowed content types |

Behind Wabby's [sign-in page](sign-in-page.md), Git cannot show a page. List the projects that Git should reach under
"Paths without a sign-in", for example `/jane/demo.git`, and `/api/v1` for apps that use a token. Gitea protects both itself.
To let Gitea take the name from Wabby, set `ENABLE_REVERSE_PROXY_AUTHENTICATION = true` (section `service`) and
`REVERSE_PROXY_AUTHENTICATION_USER = Remote-User` (section `security`), and make sure that Gitea can be reached only through Wabby.

## Grafana

Tried with Grafana 13.4 and the profile Strict, live updates included. Behind Wabby's sign-in page, these settings let Grafana
take the name from Wabby (section `auth.proxy`): `enabled = true`, `header_name = Remote-User`, `header_property = username`,
`headers = Name:Remote-Name Email:Remote-Email`. Make sure that Grafana can be reached only through Wabby.
