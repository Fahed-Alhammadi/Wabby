# 0001. Engine and console are separate processes and images

**Status:** accepted for the two programs. The part about two images and shared volumes is superseded by [0009](0009-one-container.md).

## Context
A proxy manager has two very different parts. One handles hostile traffic from the internet and must never stop. The other is a web application with a database, file uploads and sign-in. In many products they are one process, so a bug or an update of the interface takes the websites down, and a hole in the interface is a hole in the data path.

## Decision
`wabby-engine` (data plane) and `wabby-console` (management) are two programs in two images.

- The engine has no database, no web interface and no knowledge of users. It runs a configuration it was given.
- The console never handles public traffic.
- They share three volumes: the control socket, the website files (the console writes, the engine reads) and the logs (the engine writes, the console reads).

## Consequences
- Stopping, updating or crashing the console does not affect traffic. This is tested (`TestEngineAndConsoleAreIndependent`, and with containers in `tests/smoke.sh`).
- The engine's attack surface is small.
- Two images to build and release, and a contract between them that must stay compatible (see 0002).
