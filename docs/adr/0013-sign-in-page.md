# 0013: A sign-in page of Wabby's own

Date: 2026-12-22

## Decision

Wabby can ask for a sign-in in front of any website with a page of its own, at one address for all of them. Until now
it had the browser's password window and questions to an outside service. Both stay.

**Who does what.** The console keeps the accounts (visitors) and serves the page. The engine checks every request by
itself. A visitor without a cookie is sent to the page with a random value left in their browser. After signing in, the
console sends them back with a ticket: signed with Ed25519, for one host, one minute, one use, and tied to that
random value. The engine turns it into a cookie of its own for that host.

**The cookie says who, the engine knows what.** The console pushes a list of visitors and groups to the engine
(`PUT /v1/visitors`), without any secret, as it does with IP rules. At every request the engine looks the visitor up and
compares their groups with the policy of the route. So a changed group counts at once, one cookie is enough for
several policies on a website, and signed-in people keep working while the console is away. The engine keeps the list
and its cookie key in the state folder.

**Ending a sign-in.** Every cookie and ticket carries the moment of the sign-in, which a renewal never changes. The
list says from which moment on sign-ins of a visitor count and which sessions ended.

**Visitors are not console users.** They share no table and no session. The page listens on a socket of its own
(`signin.sock`) with a router of its own, and the website of the type `signin` can reach only that one.

**Apps are kept apart.** Each host has its own cookie, taken out before the app sees the request. Writes and WebSockets
from pages of other addresses are refused, because all apps of a domain are one site for a browser. `Remote-User`
and its relatives are removed from what a visitor sends wherever the same app is reached.

**A policy on a route holds for every spelling of its path.** Servers read paths in different ways, so on websites with
a policy the engine refuses a path that some server could take for a route with another policy
(`internal/engine/pathguard.go`). This is for every kind of policy.

**Only an administrator touches the page.** Its website has one route and nothing else, and what operators can set (error
pages, headers, redirect rules of the shared profile) does not reach it.

## Considered

- **One cookie for the domain**, as Authelia does: simpler, but each app receives a cookie that opens all the others.
- **Asking the console at every request**: ending a sign-in is easy, but every app stops with the console.
- **Groups inside the cookie**: the engine would know nobody, but a changed group would break pages that are open.
- **A sign-in on each website's own address**: no extra name, but one passkey per app.

## Consequences

- The engine now knows names, email addresses and groups of visitors.
- Passkeys belong to the sign-in address. Changing it means new ones.
- A connection that is already open (a WebSocket, a download) is checked again only when it is made again.
- An older Wabby refuses a configuration with a policy of the new kind.
