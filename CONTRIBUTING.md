# Contributing to Wabby

Thank you for wanting to help. You do not have to write code for that: a clear bug report, a guide that was wrong for your app,
or a word that confused you is just as useful.

| You want to | Do this |
| --- | --- |
| report a bug | [Open a bug report](https://github.com/Fahed-Alhammadi/Wabby/issues/new?template=bug_report.yml) |
| suggest something | [Open a suggestion](https://github.com/Fahed-Alhammadi/Wabby/issues/new?template=feature_request.yml) |
| report a security problem | [Report it privately](https://github.com/Fahed-Alhammadi/Wabby/security/advisories/new), never in an issue |
| fix a text or a guide | Send a pull request right away |
| change how Wabby works | Open an issue first, so that we agree on the way before you spend an evening on it |

## Set up

You need Go 1.27, Node.js 24 with pnpm, and Docker for the image.

```bash
git clone https://github.com/Fahed-Alhammadi/Wabby.git && cd Wabby
WABBY_ADMIN_PASSWORD='YOUR_OWN_LONG_PASSWORD' make run
```

This runs Wabby on your machine without Docker. The console is at `http://127.0.0.1:8090`, websites answer on ports 8080 and
8443, and all data is in `./.dev`. The password is only needed the first time.

For the web interface with live reload, leave that running and start `pnpm dev` in `web/`. It passes `/api` on to
`http://127.0.0.1:8090`; set `WABBY_DEV_API` for another address.

## Check your change

```bash
make test       # go vet, and all Go tests with the race detector
make lint       # gofmt, shellcheck, TypeScript
make web-test   # the console in a real browser (needs Google Chrome)
make image && make smoke   # the container: a new installation, an update and a restore
```

GitHub runs the checks your change needs on every pull request. Every change to `main` comes in this way, and it is merged only when
the check `CI passed` is green.

## What a good pull request looks like

- **One thing at a time.** Two small pull requests are easier than one big one.
- **A test that fails without your change.** For a bug, it shows the bug. The tests start a real engine; please do not mock it.
- **Say how you tried it**, not only that the tests pass.
- **A line in [CHANGELOG.md](CHANGELOG.md)** under "Unreleased" when users notice the change, and an updated guide or
  [implementation status](docs/IMPLEMENTATION_STATUS.md) when they need it.
- **No secrets**, real addresses or names of real people in code, tests or pictures.

## How Wabby is made

A few decisions explain most of the code:

- The engine faces the internet and knows as little as possible. What needs a database or an account belongs in the console.
- A configuration is checked by the console and again by the engine. One that the engine refuses changes nothing.
- Behaviour and limits are settings in the console, not new environment variables.
- Secrets are never returned by the API and never written to a log.
- Texts are plain and short, in the console as in the documentation. Say what happens and what to do.

Changes to the configuration format, to who trusts whom, or to certificates need a short
[decision record](docs/adr/README.md).

## Where things are

```
cmd/wabby             what the container runs: starts the engine and the console and keeps both running, and `wabby console open`
cmd/wabby-engine      the public engine
cmd/wabby-console     the console (API and web interface)
cmd/wabby-cli         command line tool for the API
internal/config       the configuration the engine runs (types and validation)
internal/control      the private control channel between console and engine
internal/door         the way to the console on port 80: at the IP address, for a while with the command, and while the engine is away
internal/engine       listeners, routing, static files, proxy, TLS, Shield, streams
internal/launcher     runs the two programs side by side (used by cmd/wabby)
internal/manager      database, sign-in, drafts and revisions, certificates, files, backups, statistics
web/                  the web interface (React)
docker/               the Dockerfile and the entrypoint
docs/                 guides, features, architecture decisions and the implementation status
tests/                container tests (new installation, update, restore of a backup), browser tests of the console (tests/web), screenshot script (tests/screenshots)
scripts/              run-local.sh: engine and console without Docker
Website/              the project website (GitHub Pages)
screenshots/          screenshots used here and on the website
```

New dependencies need a good reason and a license that fits. Add their notice to [NOTICE](NOTICE). GitHub Actions are pinned to
a commit.

## License

What you contribute is released under the [MIT License](LICENSE), like the rest of Wabby.
