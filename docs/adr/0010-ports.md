# 0010: The container listens on 80 and 443

Date: 2026-12-13

Since 1.6 the console is reached on these ports too: see [0014](0014-console-address.md).

## Decision

Inside the container the engine listens on 80 and 443 (TCP, and UDP 443 for HTTP/3). The compose file maps
`"80:80"` and `"443:443"`, like most images do.

Until 0.3.2 it also listened on 8080 and 8443, the ports of releases before 0.2.7, so a compose file written for
those releases kept working. Since 0.4.0 it does not (Fahed decided, 2026-12-13): the two extra listeners looked like
a mistake on the Health page, and one clear pair of ports is easier to explain. The changelog tells people with an
old compose file to change the port lines before they update.

The engine still takes a comma-separated list of addresses (`WABBY_HTTP_ADDR`, `WABBY_HTTPS_ADDR`) and starts as long
as one of them opens; the others are logged and skipped.

## Why

The mapping `"80:8080"` surprised people and was easy to get wrong when writing the lines by hand.

## How it works without a capability

The engine runs as PUID:PGID with every capability dropped (ADR 0008). Docker (20.10 and later) lets a process in a
container bind ports below 1024 without `NET_BIND_SERVICE`, through `net.ipv4.ip_unprivileged_port_start=0` in the
container's network namespace. Where that is not the case (host networking, some other runtimes), 80 and 443 fail to
open and the engine does not start. Set `WABBY_HTTP_ADDR` and `WABBY_HTTPS_ADDR` in `.env` to ports it may open, for
example `:8080` and `:8443`.

## Given up

A compose file from before 0.2.7 stops working with 0.4.0 until its port lines are changed.
