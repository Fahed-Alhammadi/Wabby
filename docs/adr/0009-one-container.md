# 0009. One container runs both programs

**Status:** accepted (13 December 2026). Supersedes the "two images" part of [0001](0001-two-processes.md).

## Context
Wabby first shipped as two images, `wabby-engine` and `wabby-console`, with five volumes, three of them shared. That kept the console's data out of the container that faces the internet. It also made the compose file long and unlike a normal self-hosted app: two services to update, and every mounted website folder had to be listed twice.

## Decision
One image, `ghcr.io/fahed-alhammadi/wabby`, and one compose service, `wabby`.

- The engine and the console stay two programs and two processes. Nothing in [0001](0001-two-processes.md) about what each one knows or does changes, and they still talk only over the control socket ([0002](0002-control-channel.md)), which is now a plain folder inside the container (`/run/wabby`) instead of a volume.
- `wabby` (`cmd/wabby`, `internal/launcher`) is what the container runs. It starts both programs, starts either one again when it stops (after 1 second, doubling up to 30 seconds) and leaves the other alone. On `docker stop` it passes the signal on and waits for both.
- The administrator's credentials from `.env` are in no process environment after start. `wabby` starts itself again without them and gives them to the console alone, on a pipe, at every start of the console. The entrypoint removes them for health checks and `docker exec`. (A process can read the starting environment of every other process of the same user, so leaving them out of the engine's own environment would not be enough.)
- `wabby` is process 1 and collects every finished child process.
- Two volumes: `wabby-data` at `/data` (console database, engine state, logs) and `wabby-sites` at `/sites`.
- The console listens on 8090 inside the container, because the engine has 8080.
- The health check (`wabby healthcheck`) asks both programs.
- The entrypoint and the wrapper commands of [0008](0008-container-user.md) are unchanged; there is one more wrapper, `wabby`.

## Consequences
- A shorter compose file, one image to build and release, and a mounted folder is listed once.
- A crash or hang of the console still does not affect traffic. A crashed console is started again; a hung one is not noticed by `wabby` and needs a restart of the container.
- Updating the image restarts the engine too: websites are away for a few seconds during an update. With two images, a console-only update did not touch traffic.
- Both programs run as the same user in the same container. Code execution in the engine can now reach the console's files, including the key that seals secrets. This is the protection given up, and SECURITY.md says so.
- The image is about 105 MB instead of 45 MB + 75 MB.

## Tested by
`internal/launcher` tests (only the stopped program is started again; a program that ignores the stop signal is ended after the wait). `tests/smoke.sh`: both processes run as `PUID` with no capabilities, the administrator's credentials are in no process environment (process 1, engine, console, `docker exec`), websites are served while the console is frozen and after it is ended, the console comes back without the engine restarting, and websites are served again after the container restarts.
