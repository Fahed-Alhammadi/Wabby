# Implementation status

Version 1.5.3. Last checked: 28 December 2026.

This file says what is built, how each part was checked, and what was **not** checked. "Tested" means an automated test or a recorded manual run exists. Nothing is marked working on the strength of the code alone.

## How to repeat the checks

| Check | Command | Result on 22 December 2026 |
| --- | --- | --- |
| Go formatting and vet | `gofmt -l cmd internal`, `go vet ./...` | clean |
| Go tests, race detector | `go test -race -count=1 ./...` | pass: 301 tests, one skipped because it needs real servers (28 December 2026, 1.5.3) |
| Web interface | `cd web && pnpm build` (TypeScript check, then build) | pass (Node 24) |
| Browser tests | `make web-test` | pass (39 tests, Chromium on Linux, 28 December 2026, 1.5.3) |
| Shell scripts | `shellcheck docker/entrypoint.sh tests/smoke.sh tests/update.sh tests/web/run.sh scripts/run-local.sh` | clean |
| Compose files | `cp .env.example .env && docker compose config -q` | valid |
| Dockerfile | `docker build --check -f docker/Dockerfile .` | no warnings |
| Update from the released image, on its data | `tests/update.sh` | pass (1.5.2 to 1.5.3, 28 December 2026) |
| Container | `make image && make smoke` | pass (linux/amd64, Docker 29 on the Linux test machine) |

These were run by hand for 1.5.0. For 1.5.1 the Go checks and the TypeScript check were run by hand, for 1.5.2 the Go tests of the console and the web build, and for 1.5.3 the Go tests, the web build, the browser tests and shellcheck; the rest by CI, which runs all of them before a release. Published images are built for linux/amd64 and linux/arm64.

The engine and manager tests start real listeners and a real engine in the test process. They are not mocks of the engine.

## Engine

| Feature | Status | Evidence |
| --- | --- | --- |
| Host and path routing, unknown hosts | tested | `TestTwoDomainsStaticProxyAndMixed`, `TestRouting`, `TestUnknownHostIsNeutral` |
| Static files, ranges, compression, SPA fallback, traversal protection | tested | `TestStaticFiles`, `TestSPAFallback`, `TestMalformedRequests` |
| Reverse proxy, forwarded headers, trusted proxies | tested | `TestProxyForwarding`, `TestProxyTrustedProxyChain`, `TestProxyFailures` |
| Visitor's address from a header of the CDN (`CF-Connecting-IP` and the like), only from trusted proxies | tested, not behind a real CDN | `TestClientAddressHeader`, `TestVisitorAddressHeaderSetting`, browser test "the header with the visitor's address" |
| A header per CDN, chosen by the address a request comes from; other CDNs' headers removed | tested, not behind a real CDN | `TestClientAddressHeaderPerCDN`, `TestCDNHeadersSetting`, browser test "each CDN in front of Wabby can have a header of its own" |
| Answers behind a password, a sign-in service or the sign-in page are private for a CDN | tested; also by hand on 22 December 2026 behind a caching nginx (1.3.0 leaked six of six files, the fix none), **not behind a real CDN** | `TestProtectedAnswersArePrivateOnTheWay`, `TestSignInAnswersArePrivateOnTheWay` |
| A policy on a route holds for every spelling of its path | tested | `TestPolicyOnARouteCannotBeWalkedAround`, `TestPolicyHoldsForNeighbouringPaths`, `TestOpenPatternDoesNotOpenProtectedPages`, `TestRandomPathsNeverPassAPolicy` (random paths, read in 384 ways; five million of them by hand on 22 December 2026) |
| WebSocket, server-sent events, gRPC-style streaming | tested | `TestProxyUpgradeAndStreaming`, `TestGRPCStyleStreamingOverH2C` |
| Response cache on proxy routes | tested | `TestProxyCache` (what is kept and what is not, Vary, conditional and range requests, invalidation, emptied on publish), `TestCacheMemoryLimit`. Seen by hand: three requests through a local run reached the app once. Not tried under load. |
| Maintenance mode and error pages for the engine's own errors | tested | `TestMaintenanceAndErrorPages`, `TestMaintenanceModeReachesTheEngine`, `TestWebsiteDefaults` (404 on a website and on an unknown host name). Seen by hand in a browser. |
| Website defaults (redirect, HSTS, error page) and a website's own choice | tested | `TestWebsiteDefaults`, `TestSiteDefaultsAndOwnChoice` (also: a website from an older version behaves as before). Seen by hand in a browser. |
| Starter folders of websites without files are removed | tested | `TestUnusedSiteFoldersAreRemoved`. Not seen on an installation updated from an older version. |
| Admin credentials from a file (`_FILE`, Docker secrets) | tested | `tests/smoke.sh`: a root-only file in a hardened container, sign-in with it, both set refused, missing file refused. By hand: a file only PUID can read, and a Windows line ending. Not tried with Swarm secrets. |
| Ports 80 and 443 inside the container, old ports closed | tested | `tests/smoke.sh`: the hardened container (PUID, no capabilities) serves a website on 80 and 443, and no longer answers on 8080 and 8443. `TestSeveralListenAddresses`: every address that opens serves, a busy one is skipped. HTTP/3 on UDP 443 was not requested by a client in the test. Not tried on Podman or with host networking. |
| HSTS preload | tested | `TestHSTSPreload`. The header is sent; no domain was submitted to the preload list. |
| Load balancing, health checks, backup servers | tested | `TestHealthChecksAndBalancing` |
| Resting an app that keeps failing | tested | `TestAFailingAppIsPaused`, `TestASilentAppIsPaused`; `TestVisitorsCannotPauseAnApp`, `TestRefusedRequestsAreNotFailures`, `TestOwnShortageIsNotAFailure` and `TestEarlyAnswersAreNotPassedOn` for what must not count. An app that breaks connections off without an answer, or is silent over HTTP/2, is found only by a health check. |
| Connection check for pools without a health check | tested | `TestConnectionCheckWithoutHealthCheck`; seen in a local run with a stopped and a started app |
| TLS, SNI, mutual TLS, expired certificate still served | tested | `TestTLS`, `TestMutualTLS`, `TestExpiredCertificateIsStillPresented` |
| HTTP/3 | tested | `TestHTTP3`, `TestHTTP3RequestsWithoutABody` (next server, PHP), `TestHTTP3BodiesArriveWhole`, `TestHTTP3ABrokenAnswerIsNotCached` |
| A connection reused for another website on the same certificate (HTTP/2 and HTTP/3 connection reuse) | **works on a real server** | `TestReusedConnectionForAnotherSite`: one connection opened for one name, requests for six other names sent over it, over HTTP/1.1 on TLS and over one HTTP/3 connection. Served when the certificate covers the name and the website has no TLS settings of its own; 421 for client certificates, TLS 1.3 only, a website without HTTPS, a name the certificate does not cover and an unknown name. On 20 December 2026 the author confirmed on his server, with an iPhone over a VPN and a wildcard certificate, that his internal services no longer show 421 after the update to 1.1.1. |
| Redirects | tested | `TestRelativeRedirectStaysOnHost`, `TestRouting` |
| TCP, UDP, TLS passthrough by server name | tested | `TestTCPStreams`, `TestUDPStream`, `TestTLSPassthroughByServerName` |
| PHP through FastCGI | tested against a FastCGI server written for the test; most of it also by hand against PHP-FPM 8.6.1 on 28 December 2026, over HTTP/2 and HTTP/3 (a form without a length, a 3 MB upload, a slow answer, a silent script, a worker killed in the middle of an answer) | `TestFastCGI`, `TestPHPGetsBodiesWithoutALength`, `TestPHPBodyLimits`, `TestPHPBrokenUpload`, `TestPHPBrokenAnswer`, `TestPHPMaySlowlyGoOn`, `TestPHPIsFreedWhenTheVisitorLeaves`, `TestStoredUploadsCannotFillTheDisk`, `TestSilentUploadsEnd` (the last three not against PHP-FPM) |
| Atomic configuration switch, refusal of a bad one, last good on restart | tested | `TestInvalidConfigIsRejectedAndOldStays`, `TestSwapUnderTraffic`, `TestLastGoodSurvivesRestart` |
| Control socket | tested | `TestControlSocket` |
| Access log, statistics | tested | `TestLogsAndStats` |
| Firewall (Coraza, OWASP Core Rule Set) | tested | `TestWAF`; manual run: SQL injection, XSS, path traversal and command injection each answered 403 |
| Firewall limits: filler cannot hide an attack, long normal requests pass, hidden upload names are refused, exclusions match the address as sent | tested; no real calendar client | `TestFillerDoesNotHideAnAttack`, `TestLongButNormalRequestsPass`, `TestHiddenUploadNamesAreRefused`, `TestExclusionMatchesTheAddressAsSent`, `TestUploadOfManyFilesPasses` |
| App answers: hide server headers, hide app error pages, check answers for leaks (monitor or block) | **works** (confirmed with real apps by the author on his server, 15 December 2026) | `TestResponseShield` (SQL errors, gzip, directory listing, large answers, streams, ranges), `TestAStoppedAnswerIsNotCached`, `TestCachedAnswersFollowTheAnswerCheck`, `TestTheAppIsAskedForAnswersTheCheckCanRead`, `TestTheAnswerCheckIsForPHPOnly`, `TestAppAnswerSettings`, browser test "security profile: app answers are hidden and checked"; upgrades, SSE and a 20 MB upload with the guard on |
| Rate limits, connection limits, automatic bans | tested | `TestRateLimitAndAutoBan`, `TestPerClientConcurrency`, `TestTokenLimiterIsBounded` |
| Automatic bans: an IPv6 ban covers the /64, wrong passwords on a protected website count, longer bans for repeat offenders (up to 30 days, kept across restarts) | tested; not seen with a real IPv6 visitor | `TestBanCoversTheIPv6Range`, `TestOldBanFileLoads`, `TestWrongPasswordsLeadToABan`, `TestRightPasswordInParallelIsNeverPunished`, `TestOneBurstIsOneBan`, `TestRepeatedBansGetLonger`, `TestBanHistorySurvivesARestart`. Update from the published 1.1.3 image on the same volume, 22 December 2026: an old ban became a range, the existing profile kept its settings. |
| Country and flag beside banned addresses, blocked addresses and the clients on Insights | tested with a made-up country database | `TestBansNameTheirCountry`; seen in the console with sample traffic |
| IP lists: typed in, downloaded (HTTPS, public addresses only, review of big changes), kept by the engine across restarts, looked up by address | tested; the presets were downloaded from their real addresses on 18 December 2026 (Cloudflare through the console), not run for days | `TestIPListTypedInAndUsedByARule`, `TestIPListDownloadedWithReview`, `TestIPListRefusesLocalAddresses`, `TestListsSurviveARestart`, `config.TestParseIPList*`, `config.TestIPSet*`, browser test "IP lists: a typed list is made, found by address and used by an IP rule" |
| IP rules with a list, a scope (website, profile, global) and "drop the connection" | tested | `TestIPRulesWithLists`, `TestDropRule` |
| CDN addresses from IP lists | tested, not behind a real CDN | `TestCDNRangesFromAList`, `TestCDNGroupFromAList` |
| Custom rules (conditions, groups, block/allow/redirect/log, 444, hit counts, try on a request) | tested | `internal/rules` tests (paths that try to dodge a rule, groups, operators), `TestCustomRules`, `TestCustomRulesSkippedForTrustedAddress`, `TestCustomRulesThroughTheConsole`, browser test "custom rules: a rule on a profile is tried on a request and saved" |
| IP rules, country rules, bot rules | tested (country rules with a database generated in the test; the built-in database is checked by `tests/smoke.sh` and `TestBuiltinCountryDatabase`) | `TestIPRules`, `TestIPDenyRuleBlocks`, `TestGeoIP`, `TestBots` |
| Sign-in in front of a site: basic auth, forward-auth | tested against a test auth server, not against Authelia or Authentik | `TestBasicAuth`, `TestForwardAuth` |
| Security headers, CORS | tested | `TestSecurityHeadersAndCORS` |
| CrowdSec decisions | tested against a test server that speaks the decision API, not against a real CrowdSec | `TestCrowdSecDecisions` |

## Console

| Feature | Status | Evidence |
| --- | --- | --- |
| First administrator from `.env`, example password refused | tested | `TestFirstRunRefusesExamplePassword`, container smoke test |
| Sign-in, sessions, CSRF, lockout, Secure cookie only over HTTPS | tested | `TestSignInSessionAndCSRF`, `TestSignInLockout`, `TestSecureCookieBehindTrustedProxy`, container smoke test |
| Roles, API tokens | tested | `TestRolesAndTokens` |
| Two-factor sign-in | tested | `TestTwoFactor` |
| Two-factor sign-in required by an administrator | tested | `TestTwoFactorRuleNeedsOwnCodesFirst`, `TestTwoFactorSetupComesFirst`, `TestTwoFactorForEveryoneAndOpenSessions`, `TestTwoFactorRuleLocksNobodyOut`, browser test "two-factor can be required" |
| The sign-in page for visitors: setting it up, invitations, password, codes, passkeys, groups, sign-out, second factor required later | tested; also by hand on 22 December 2026 with Grafana 13.4 and Gitea 28.5 (WebSocket, forms, `git clone` and `git push`), a passkey in Safari on the iOS 27 simulator, and behind a caching nginx. **Not yet on a real phone or behind a real CDN** | `TestVisitorTheWholeWay`, `TestInvitationWorksOnce`, `TestVisitorCodes`, `TestVisitorPasskey`, `TestSecondFactorRequiredLater`, `TestSigningOut`, `TestCodesMoveToAnotherPhone` and the others in `internal/manager/signin_test.go`; browser test "the sign-in page" |
| The sign-in page and abuse: tries at the same moment, strangers locking a name, held requests, foreign addresses, operators | tested | `TestWrongPasswordsAtTheSameTime`, `TestKnownDevicesAreNotLockedOutByStrangers`, `TestHeldRequestDoesNotOutliveAReset`, `TestOnlyPlainNamesBecomeAddresses`, `TestOperatorCannotRollTheSignInPageBack` |
| Who can open which website, chosen on one page; the access policies behind it are made and removed by Wabby | tested, also an update from 1.3.1 with a sign-in in use | `TestWhoCanOpenAWebsite`, browser test "the sign-in page" |
| Check whether the name of the sign-in page leads to this server (DNS) | tested with made-up DNS answers | `TestNameLeadsToThisServer` |
| Apps are told who signed in (`Remote-User` and others); nobody else can send these headers | tested with a test app | `TestVisitorTheWholeWay`, `TestVisitorCannotHaveTheirNameRemoved`, `TestOpenAppWarning` |
| A link for a visitor sent by email | works with a test mail server (Mailpit 1.35, 22 December 2026); not sent through a real mail provider | `TestLinkStaysWhenItCannotBeSent` covers what happens without one |
| Alert for a sign-in from a new address | tested; no alert for known addresses after an update from the 1.1.3 image | `TestNewSignInAlert`, `TestSignInAddressesFromTheAuditLog` |
| Sign-in with a passkey (add, sign in, rename, remove; refused: another origin, forged signature, no user verification, reused answer, lower counter, unknown passkey, IP address, plain HTTP, API token) | **works with a real device** (confirmed by the author on his server, 15 December 2026); also tested with an authenticator in software and in Chrome with its test authenticator | `TestPasskeySignIn`, `TestPasskeyRefused`, `TestPasskeyRules`, browser test "a passkey is added on the Account page" |
| First and last name, profile picture (PNG or JPEG up to 1 MB, encoded again; only the user and administrators can open it; names split at the first space on update) | tested | `TestPersonName`, `TestProfileNameAndPicture`, browser test "Account: first and last name, and a profile picture"; checked by hand in a browser on the Account, Settings and Users pages. The split of existing names was run on a copy of the SQL, not on a real older database. |
| About: version copied, license, notices and changelog read inside the console | tested | `TestAboutTexts`, browser test "About" |
| Insights tiles and chart legend do not cover text, 320 to 1536 px wide | tested in Chrome with a made-up series, light theme only | browser test "Insights: the small graphs and the legend never cover text" |
| Single sign-on (OpenID Connect) | tested against a test identity provider, not against a real one | `TestSingleSignOn`, `TestSingleSignOnLinksOnlyTheRightAccount`, `TestSelfChosenEmailIsNotLinked`, browser test "Users: an address somebody typed in themselves" |
| The own account: email, password and codes only with the password, requests of other websites refused | tested | `TestOwnEmailNeedsThePassword`, `TestOwnAccountOnTheUsersPage`, `TestDeletingYourselfIsLimited`, `TestTwoFactorSetupAsksForThePassword`, `TestAccountWithoutAPassword`, `TestRequestsOfOtherWebsites`, `TestVisitorRequestsOfOtherWebsites` |
| Drafts, validation, diff, publish, rollback | tested | `TestPublishProxyDiffAndRollback`, `TestEngineRefusalKeepsRunningConfig` |
| Engine and console independent | tested | `TestEngineAndConsoleAreIndependent`, container smoke test |
| File manager, ZIP upload, versions (releases in the API) | tested | `TestSiteFilesAndReleases`, `TestReleaseUploadWithToken` |
| Git deploy | tested | `TestGitDeploy` against a local HTTPS Git server: fetch with a token, release made live and served, links and files outside the chosen folder left out, token never in the log or the API, webhook signature and repeated delivery, refused addresses and branch names, missing folder. By hand on 13 December 2026 against a public repository. Not tried against a private repository on a real forge.. Run by hand on 15 December 2026 against a real public GitHub repository: fetched, made live as a new version and served. Webhook at the website's own address: `TestDeployWebhookOnTheWebsite` (engine + console, Strict profile, GitHub-like JSON) and `TestDeployHook`, `TestDeployHookFlood` (refusals, rate limit, ban after wrong signatures, maintenance). On 16 December 2026, with 1.0.4 on a real server, a push sent by GitHub to the website's own address was accepted (202) and deployed, with the website on Strict and the console not reachable from the internet. |
| Certificates: internal CA, import, renewal logic, validation of requests | tested | `TestCertificates` |
| Certificates: issuing from an ACME service | **works with Let's Encrypt: HTTP-01, Cloudflare DNS-01, automatic renewal** | On 13 December 2026 a running Wabby 0.2.2 issued a wildcard certificate (a domain and `*.` of it, ECDSA P-384) from the Let's Encrypt production service through DNS-01 at Cloudflare; it shows as valid for 89 days. HTTP-01, TLS-ALPN-01, the other 29 DNS services, renewal near expiry and other ACME services have not been run against the real thing. The request path is covered by tests up to the call into lego. HTTP-01 and automatic renewal were confirmed by the author on his server on 15 December 2026. |
| DNS-01 through a DNS provider (30 types) | **not tested end to end** | `TestDNSProviderTypesBuild` builds every type from the fields the interface asks for (Azure DNS excepted: its setup contacts Azure). `TestDNSProviderFields` covers saving, sealing and hiding the credentials. No type has added a record at the real service. |
| Key type per certificate (ECDSA P-256/P-384, RSA 2048/3072/4096) | **works with the internal CA** | `TestCertificateKeyTypes` issues each type, checks the key in the certificate, and that changing a site's key type issues a new certificate. Seen by hand: the engine served an RSA 4096 and a P-384 certificate over TLS. With Let's Encrypt the type is passed to the same library, not tried. |
| IP rules that act at once, security events | tested | `TestIPRulesAndSecurityEvents` |
| Allow rule that also skips the firewall (off by default; a narrower plain allow rule wins; ignored on a block rule) | tested | `TestWAF` "an allow rule skips the firewall only when it says so", `TestIPRulesAndSecurityEvents`; the switch and the edit dialog checked by hand in a browser. Proven on a real server (0.8.1, 14 December 2026): a LAN allow rule with the switch let through a request the firewall had blocked before (rule 920440). |
| Secrets never returned by the API | tested | `TestSecretsStayInside` |
| Backups: create, verify, restore | tested | `TestBackupVerifyRestore` |
| Scheduled backups copied to S3 or SFTP | **works with real servers in containers** (OpenSSH on Alpine, Versity S3 Gateway 1.12.0, 22 December 2026: write, read back, a 40 MB file, delete); not tried with Amazon, Backblaze, Cloudflare R2, MinIO or a NAS | `TestBackupTarget*`, `TestBackupCopy*`, `TestOldBackupCopiesAreDeleted`, `TestBackupDestination*`, `TestRealBackupTargets`, browser test "backup destination" |
| Notifications: webhook, ntfy | tested against test servers | `TestNotificationChannels` |
| Notifications: email | works with a test mail server without encryption (Mailpit 1.35), for the link of a visitor; **not tested with STARTTLS, TLS, a password or a real provider** | Seen by hand on 22 December 2026 |
| Export and import of the configuration | tested | `TestExportImportRoundTrip`; manual run with `wabby-cli config export` |
| Country database upload | tested | `TestCountryDatabaseUpload` |
| API document, health | tested | `TestAPIDocumentAndHealth` |
| Website folder named after the website, folder upload | tested | `TestSiteFolders`, `TestOldSiteFolderStays`, `TestFolderName`: name, duplicates, the name as typed (any language, dots and spaces kept), rename, delete, a website deleted and created again under the same name (`TestRecreateSiteSameName`), folders without a website listed and deleted (`TestLeftoverFolders`, browser test), an older website keeps its id folder, a reverse proxy gets none, an uploaded folder keeps its structure and cannot leave the release. Browser test for the tabs. Choosing a folder in a real browser dialog was not automated. |
| Console behind its own engine | tested | `TestConsoleBehindItself`: with a blocking profile on that website, creating, changing and deleting through the proxy work, publishing warns, and the same profile still stops an attack on another app. Recognising the container by its Docker name was not run in Docker. |
| Alerts | tested | `TestAlerts`: error rate, blocked-request spike, disk space, upstream down and back (after the chosen wait; `TestOutage` covers short restarts and an app that keeps crashing), engine offline and back, each reported once. Certificate expiry and repeated sign-in failures are covered by the certificate and sign-in tests. Delivery to a real mail server is not tested. |

## Web interface

Checked by hand in a browser against a running engine and console with sample data (13 December 2026):

- All 39 routes render with their heading and without JavaScript errors.
- Sign-in, the new website wizard, review and publish, the resulting site served by the engine.
- Dark and light theme, and a phone-sized viewport for the dashboard.

Console redesign of 14 December 2026 (not released yet), checked by hand in a browser with sample data: every page in the dark theme, the main pages in the light theme, and the dashboard, certificates, logs and the request window at phone size, without JavaScript errors. The one-window certificate request was run to the end with the internal CA. With Let's Encrypt it was only run up to the point of sending (the account fields, the DNS provider added in place, the refusal without an email address): no request was sent to Let's Encrypt from the new window. `TestCertificateAccount` covers the two new API routes.

**Browser tests** (`tests/web`, run in CI with Chrome): sign-in and a refused password, the new-website wizard, publishing, maintenance mode, the one-window certificate request (up to sending), the audit log filter, the phone layout, sign-out. Most other forms are exercised through the API tests, not by clicking through each one. Accessibility was built in (labels, focus rings, keyboard reach) but not audited with a tool.

## `wabby-cli`

Run by hand against a running console on 13 December 2026: `status`, `validate`, `config export`, `config apply`, `publish`, `revisions`, `rollback`, `cert status`, `backup verify` (right and wrong passphrase), `version`. `TestCommandLineTool` builds the tool and runs it against a real console: status, validate, publish, revisions, rollback, config export and apply, cert status, wrong token, unreachable console, a viewer token that may not publish. `backup verify` is only tested by hand.

## Container

`tests/smoke.sh`, run on 13 December 2026 with the project's `docker-compose.yaml` and the hardened flags:

- the example password is refused; a real one creates the administrator
- `wabby`, the engine and the console are three processes, each running as user 1000 with an empty capability set and `no-new-privileges`
- the administrator's credentials are in no process environment: process 1, the engine, the console, and a command run with `docker exec`
- the health check, which asks both programs, reports healthy
- sign-in over plain HTTP; the cookie is not marked Secure
- a website is created and published, then served over HTTP and over HTTPS with a certificate from the internal CA
- a script-injection request is answered 403
- the engine keeps serving while the console is frozen and after the console is ended; the console is started again and the engine is not restarted
- websites are served again after the container restarts
- `wabby-console reset-password` through `docker exec`

Run locally on linux/arm64 and by CI on linux/amd64.

## Not built

No build step (by design: it would run other people's code next to the certificates and passwords), several engines for one configuration, Docker label discovery, Kubernetes.

## CI and release

First run on 13 December 2026, after the repository was created:

- `ci.yaml`: passed on the first push (Go tests with the race detector, the web build, compose check, shellcheck, image build and the container smoke test on linux/amd64).
- `pages.yaml`: published the website.
- `container.yaml`: tag `v0.1.0` built linux/amd64 and linux/arm64 with SBOM and provenance, ran the smoke test on the candidate and gave it the tags `0.1.0`, `0.1`, `0` and `latest`. The image can be pulled without signing in. Since 1.0.4 (not yet run on GitHub): the web and Go stages build on `$BUILDPLATFORM` and Go cross-compiles (checked locally: both images built, both passed `tests/smoke.sh`); the release first waits for a passed CI run on main for the tagged commit (job `ci-passed`, checked against real commits), checks the tag against `Makefile` and `version.go`, and moves `X.Y`, `X` and `latest` only to the newest release (checked with made-up tags).
- The published image `ghcr.io/fahed-alhammadi/wabby:0.1.0` was pulled from GHCR on a Mac (linux/arm64) and passed `tests/smoke.sh`.

A later CI run found a data race: a request finishing during shutdown could log after the access logger was closed. Fixed, with `TestAccessLoggerLogAfterClose`.
