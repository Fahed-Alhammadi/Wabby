# 0008. Containers start as root and drop to PUID:PGID

**Status:** accepted

## Context
Files Wabby writes (website files, backups, logs) should belong to a user the owner of the server chooses, as with most self-hosted images. Compose `user:` cannot do this alone: named volumes are created owned by root, so a non-root process could not write to them.

## Decision
- Both images start as root. The entrypoint creates Wabby's own folders, gives them to `PUID:PGID` (default 1000:1000) and then replaces itself with the program running as that user with **no** capabilities (`setpriv --inh-caps=-all`).
- The compose file drops all capabilities except `CHOWN`, `SETUID` and `SETGID`, which only this first step uses, and sets `no-new-privileges`.
- The engine listened on 8080 and 8443 inside the container until 0.2.6, so that no capability to bind low ports was needed. Since 0.2.7 it listens on 80 and 443, still without a capability, and since 0.4.0 only there: see ADR 0010.
- Folders mounted under `/mounts` belong to the user and are never chowned.
- The commands in the image (`wabby-engine`, `wabby-console`, `wabby-cli`) are wrappers that go through the same entrypoint, so health checks and `docker exec` also run as `PUID:PGID`. Without this, a root process with no capabilities could not open files owned by `PUID`.
- Started with compose `user:`, the entrypoint changes nothing and runs the program directly.

## Tested by
`tests/smoke.sh`: the main process has the expected user id and an empty capability set, health checks pass, and `reset-password` works through `docker exec`.
