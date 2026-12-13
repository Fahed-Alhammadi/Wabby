# 0010: The container listens on 80 and 443

Date: 2026-12-13

## Decision

Inside the container the engine listens on 80 and 443 (TCP, and UDP 443 for HTTP/3). The compose file maps
`"80:80"` and `"443:443"`, like most images do.

It also keeps listening on 8080 and 8443, the ports of releases before 0.2.7, so a compose file written for those
releases keeps working after an update. The engine takes a comma-separated list of addresses and starts as long as
one of them opens; the others are logged and skipped.

## Why

The mapping `"80:8080"` surprised people and was easy to get wrong when writing the lines by hand.

## How it works without a capability

The engine runs as PUID:PGID with every capability dropped (ADR 0008). Docker (20.10 and later) lets a process in a
container bind ports below 1024 without `NET_BIND_SERVICE`, through `net.ipv4.ip_unprivileged_port_start=0` in the
container's network namespace. Where that is not the case (host networking, some other runtimes), 80 and 443 fail to
open, the engine logs it and serves on 8080 and 8443 as before.

## Given up

Two extra ports are open inside the container. They are not reachable unless a port line maps them.
