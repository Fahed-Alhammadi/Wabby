# 0002. The control channel is a Unix socket with full-snapshot apply

**Status:** accepted

## Context
The console must tell the engine what to serve. Options were a TCP port with mutual TLS, a shared configuration file the engine watches, or a Unix socket.

## Decision
HTTP with JSON over a Unix socket in a volume both containers mount (`/run/wabby/control.sock`), plus a random bearer token stored next to it (mode 0600).

- The console always sends the **whole** configuration (a snapshot), never a patch.
- The engine validates the snapshot, builds everything new next to the running state, and switches atomically. If any step fails, nothing changes and the error goes back to the console.
- The same channel carries status, recent requests, security events, statistics and ban management, all pulled by the console.

## Why
- A Unix socket cannot be reached from the network, whatever the firewall or compose file says.
- Snapshots make "what is running" a single value with a hash. There is no order of operations to get wrong and no drift.
- Pulling means the engine never needs an address of the console.

## Consequences
- Engine and console must share a volume, so they run on the same host.
- A snapshot contains private keys. It only travels over the socket and is stored by the engine with mode 0600.
- Applying is O(size of the configuration). Fine for thousands of sites; not designed for hundreds of thousands.
