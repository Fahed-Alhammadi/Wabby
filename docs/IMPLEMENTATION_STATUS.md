# Implementation status

Version 1.8.0. Last checked: 2 January 2027.

This file says what is built, how each part was checked, and what was **not** checked. "Tested" means an automated test or a recorded manual run exists. Nothing is marked working on the strength of the code alone.

## How to repeat the checks

| Check | Command | Last result |
| --- | --- | --- |
| Go formatting and vet | `gofmt -l cmd internal`, `go vet ./...` | clean |
| Go tests, race detector | `go test -race -count=1 ./...` | pass: 451 tests, and one skipped because it needs real servers (29 December 2026, 1.6.0) |
| Web interface | `cd web && pnpm build` (TypeScript check, then build) | pass (Node 26, 2 January 2027, 1.8.0) |
| Browser tests | `make web-test` | pass (61 tests, Chrome on macOS, 2 January 2027, 1.8.0) |
| Shell scripts | `shellcheck docker/entrypoint.sh tests/smoke.sh tests/update.sh tests/restore.sh tests/web/run.sh scripts/run-local.sh` | clean |
| Compose files | `cp .env.example .env && docker compose config -q` | valid |
| Dockerfile | `docker build --check -f docker/Dockerfile .` | no warnings |
| Update from the released image, on its data | `tests/update.sh` | pass (1.5.3 to 1.6.0 with the old compose file, then with the new one, linux/amd64, 29 December 2026) |
| A backup of 1.5.3 restored on a new installation with only ports 80 and 443 | `tests/restore.sh` | pass (tiny backups, linux/amd64, 29 December 2026) |
| Container, set up on port 80 alone | `make image`, `tests/smoke.sh` | pass (linux/amd64, Docker 29 on the Linux test machine, 29 December 2026) |

These were run by hand for 1.5.0. For 1.5.1 the Go checks and the TypeScript check were run by hand, for 1.5.2 the Go tests of the console and the web build, for 1.5.3 the Go tests, the web build, the browser tests and shellcheck, for 1.6.0 the checks with a date of 29 December, for 1.7.0 and 1.7.1 the web build and the browser tests, and for 1.8.0 the Go tests of the console, the web build and the browser tests; the rest by CI, which runs all of them before a release. Published images are built for linux/amd64 and linux/arm64.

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
| Maintenance mode and error pages for the engine's own errors | tested | `TestMaintenanceAndErrorPages`, `TestErrorPagesAreNotTheWebsite`, `TestMaintenanceModeReachesTheEngine`, `TestWebsiteDefaults` (404 on a website and on an unknown host name). Seen by hand in a browser. |
| Website defaults (redirect, HSTS, error page) and a website's own choice | tested | `TestWebsiteDefaults`, `TestSiteDefaultsAndOwnChoice` (also: a website from an older version behaves as before). Seen by hand in a browser. |
| Starter folders of websites without files are removed | tested | `TestUnusedSiteFoldersAreRemoved`. Not seen on an installation updated from an older version. |
| Admin credentials from a file (`_FILE`, Docker secrets) | tested | `tests/smoke.sh`: a root-only file in a hardened container, sign-in with it, both set refused, missing file refused. By hand: a file only PUID can read, and a Windows line ending. Not tried with Swarm secrets. |
| Ports 80 and 443 inside the container, old ports closed | tested | `tests/smoke.sh`: the hardened container (PUID, no capabilities) serves a website on 80 and 443, and no longer answers on 8080 and 8443. `TestSeveralListenAddresses`: every address that opens serves, a busy one is skipped. HTTP/3 on UDP 443 was not requested by a client in the test. Tried by hand with host networking on other ports, because the image cannot open 80 and 443 there. Not tried on Podman. |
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
| Uploads to PHP websites when their space is full: slow ones make room, others go on; the size is a setting | tested over HTTP/1.1, 2 and 3 with a space of 8 MB. By hand on 29 December 2026 against PHP-FPM with a space of 1 GB: 75 slow uploads from 5 addresses, and 20 MB each from 60 addresses. All but the first few honest uploads arrived whole. Attackers who really send fast (about 1.2 MB a second for 1 GB) still keep large uploads out. **An attack on 4 GB was only simulated**, with the real choosing code and a clock moved by the test. A large honest upload that is silent for 10 to 15 seconds while the space is full can be ended | `TestSlowUploadsDoNotBlockOthers`, `TestTheSlowestUploadMakesRoom`, `TestDecoysDoNotPushOutHonestUploads`, `TestAnHonestCrowdStillFinishes`, `TestALargeUploadGoesOn`, `TestUploadSpaceSetting`, `TestPHPUploadSpaceSetting` |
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
| Sign-in in front of a site: basic auth, forward-auth | tested against a test auth server, not against Authelia or Authentik | `TestBasicAuth`, `TestForwardAuth`, `TestAuthServiceGetsNoSignInOfTheConsole` |
| Security headers, CORS | tested | `TestSecurityHeadersAndCORS` |
| CrowdSec decisions | tested against a test server that speaks the decision API, not against a real CrowdSec | `TestCrowdSecDecisions` |

## The way to the console

New in 1.6.0. The decision is in [0014](adr/0014-console-address.md).

| Feature | Status | Evidence |
| --- | --- | --- |
| First setup at the IP address on port 80; unknown names, HTTPS and certificate checks never lead to the console there | tested | `TestNewInstallIsReachedAtTheAddress`, `TestConsoleAtTheAddress` and the tests beside it, `TestIsAddress`, `tests/smoke.sh` |
| An installation from before 1.6 stays as it was, also with the new compose file | tested | `TestExistingInstallStaysClosedAtTheAddress`, `TestAddressOfAnExistingInstallStaysClosed`, `tests/update.sh` |
| The first sign-in of an administrator at the console's own name closes the IP address; it opens again when no such name works any more | tested. With trusted proxies configured, a deleted certificate does not open it, because Wabby cannot tell whether a proxy ends HTTPS | `TestAddressClosesAfterTheSignIn`, `TestWhatDoesNotCloseTheAddress`, `TestAddressOpensAgain`, `TestLeadsToConsole`, `tests/smoke.sh` |
| The certificate at the console's name: one for another website does not take its place, and only administrators can add or remove one | tested; a self-signed certificate stood for a public one | `TestAnotherCertificateForTheConsole`, `TestACertificateOfAWebsiteLeavesTheConsoleAlone`, `TestOnlyAdministratorsStopTheRenewalForTheConsole` |
| An imported certificate takes the place of Wabby's own one; the IP address opens within a minute when the good certificate ends and another one is shown | tested with self-signed certificates | `TestAnImportedCertificateTakesOver`, `TestAddressOpensWhenTheGoodCertificateEnds`, browser test |
| The console's session: no website or sign-in service gets it, it counts only where it was made, and it ends with the name. Only administrators can use a former name | tested | `TestConsoleCookiesAreForTheConsole`, `TestASessionIsNotForAFormerName`, `TestAWildcardOfTheConsoleIsKept`, `TestFormerNamesWithoutASignIn`, `TestSessionsFromBeforeEnd`, `tests/update.sh`. Custom rules do not see it, nor the code of single sign-on: `TestCustomRulesDoNotSeeSessions`, `TestCustomRulesDoNotSeeSingleSignOn`, `TestCustomRulesAtTheSignInPage`. Only administrators forward TCP: `TestOnlyAdministratorsForwardTCP`, browser test "only administrators can forward TCP" |
| The console behind a website that proxies to it, also through the port that the host publishes; another Wabby behind this one; only administrators change such websites and pools | tested | `TestTheConsoleThroughThePortOfTheHost`, `TestTheConsolesOwnAddressInThePool`, `TestNoSessionThroughAMixedPool`, `TestAnotherWabbyBehindThisOne`, `TestOperatorsAndAProxyToTheConsole`, `TestAProxyToTheConsolesOwnPortKeepsItsCookies`, `TestPoolOfTheConsoleStaysHere`, `tests/update.sh` |
| Operators cannot put a page at a name of the console: error pages, access policies, security profiles, files, other spellings of its port, before the first sign-in, and beside other apps behind one inner proxy | tested. The last corrections were reviewed by reading only. The inner proxy was a test program, not nginx | `TestErrorPagesAreNotTheWebsite`, `TestDefaultErrorPageIsNotForTheConsole`, `TestOperatorsAndThePolicyOfTheConsole`, `TestOperatorsBeforeTheFirstSignIn`, `TestOperatorsAndOtherSpellings`, `TestProfileCannotLeadAwayFromTheConsole`, `TestOperatorsAndFilesBesideTheConsole`, `TestConsoleBehindAnInnerProxy`, `tests/update.sh`, browser test "an error page cannot act as the website" |
| A new name for the console comes with the IP rules of the old one; rules of a deleted website hold until that is published | tested | `TestAWebsiteIsSavedWithTheRulesOfAnother`, `TestRulesOfADeletedWebsiteHoldUntilItIsGone`, browser test |
| `wabby console open` and `close`: with the engine down, a drop rule, a ban, a wrong list, a limit of connections that is reached, and locked sign-ins | tested | `TestConnectionLimitAndTheWindow`, `TestConsoleCommand`, `TestWindow`, `TestWindowOfTheCommand`, `TestWindowOpensTheConsole`, `TestWindowEndsByItself`, `tests/smoke.sh` |
| The console on port 80 while the engine keeps failing | tested, with another program on port 443 and with a saved configuration that stops the engine. An engine that hangs without stopping, and a port 80 that cannot be opened, are not covered | `TestStandby`, `TestRescueByState`, `TestRescueByIPRule`, `TestServeGivesThePortBack`, `tests/smoke.sh` |
| Start without the websites, and back to an earlier revision | tested. The buttons were also used by hand in Firefox and WebKit against an engine that really crashed; the browser test gives the answers itself | `TestPublishingThatIsCutOff`, `TestCutOffWithNothingApplied`, `TestFailedPublishingWithoutABrowserIsInTheAuditLog`, `TestStartWithoutTheWebsites`, `TestStartWithoutTheWebsitesIsForgotten`, `tests/smoke.sh`, browser test |
| Only trusted networks | tested. The tests send the headers of a proxy themselves. nginx 1.30, HAProxy 3.5, Caddy 2.11 and Traefik 3.8 were tried by hand in front of a container, also two in a row and after the last changes of the rules. An IPv6 gateway of Docker and host networking were tried by hand too | `TestARangeOfLocalProxiesIsRefused`, `TestARangeOfAPublicNetworkOfThisMachine`, `TestAProxyThatIsNotEntered`, `TestAnotherProxyInAHeaderOfItsOwn`, `TestTrustedNetworks`, `TestTrustedNetworksThatAreRefused`, `TestOnlyApprovedProxiesCount`, `TestUnknownVisitorOfAProxyIsKeptOut`, `TestGateways`, `tests/smoke.sh`, browser test |
| Strangers cannot lock a browser out that signed in before; tries over IPv6 count per /64 | tested | `TestStrangersDoNotLockAKnownBrowser`, `TestStrangersDoNotLockTheCodes`, `TestStrangersDoNotLockPasskeys`, `TestSignInLockOverIPv6` |
| A session made over plain HTTP is refused over HTTPS | tested | `TestPlainSessionIsRefusedOverHTTPS` |
| The test of the console's address | tested with Wabby's own certificate and with an unknown issuer, not with a public one. It comes from the server itself and uses the DNS server of this machine, so it cannot see what a router does | `TestAddressTest`, `TestAddressTestFindsTheFault`, `TestAddressTestRefuses`, `TestPublicAddress` |
| The window Secure Wabby | tested in Chrome with Wabby's own certificate. **A real Let's Encrypt request from this window was not made**, neither through DNS nor through port 80; a certificate that signed itself was imported in it. By hand it was also used in the Firefox and WebKit builds of Playwright, before the last corrections, and on 29 December 2026 in Safari on a simulated iPhone (iOS 27), from the name to the test result. **Not tried on a real phone** | browser tests from "the notice about plain HTTP" to "a page outside the trusted networks" |
| A restore on a new server: old password, websites, files, certificate, everybody signed out, the address open until the first sign-in at the name | tested with tiny backups. By hand on 29 December 2026 also with one of 2 GB from 1.5.3, over HTTPS at the console's own name. It was sent with curl, **not with the browser's file dialog** | `TestStateAfterARestore`, `TestRestoreWithTheSameRevisionNumber`, `TestRestoreEndsSessionsAndSaysThatTheAddressIsOpen`, `tests/restore.sh` |

## Console

| Feature | Status | Evidence |
| --- | --- | --- |
| First administrator from `.env`, example password refused | tested | `TestFirstRunRefusesExamplePassword`, container smoke test |
| Sign-in, sessions, CSRF, lockout, Secure cookie only over HTTPS | tested | `TestSignInSessionAndCSRF`, `TestSignInLockout`, `TestSecureCookieBehindTrustedProxy`, container smoke test |
| Roles, API tokens | tested | `TestRolesAndTokens` |
| Two-factor sign-in | tested | `TestTwoFactor` |
| Two-factor sign-in required by an administrator | tested | `TestTwoFactorRuleNeedsOwnCodesFirst`, `TestTwoFactorSetupComesFirst`, `TestTwoFactorForEveryoneAndOpenSessions`, `TestTwoFactorRuleLocksNobodyOut`, browser test "two-factor can be required" |
| The sign-in page for visitors: setting it up, invitations, password, codes, passkeys, groups, sign-out, second factor required later | tested; also by hand on 22 December 2026 with Grafana 13.4 and Gitea 28.5 (WebSocket, forms, `git clone` and `git push`), a passkey in Safari on the iOS 27 simulator, and behind a caching nginx. **Not yet on a real phone or behind a real CDN** | `TestVisitorTheWholeWay`, `TestInvitationWorksOnce`, `TestVisitorCodes`, `TestVisitorPasskey`, `TestSecondFactorRequiredLater`, `TestSigningOut`, `TestCodesMoveToAnotherPhone` and the others in `internal/manager/signin_test.go`; browser test "the sign-in page" |
| The sign-in page and abuse: tries at the same moment, strangers locking a name, held requests, foreign addresses, operators | tested | `TestOwnErrorPageDoesNotGetATicket`, `TestSignInCookiesStayFromTheAuthService`, `TestWrongPasswordsAtTheSameTime`, `TestKnownDevicesAreNotLockedOutByStrangers`, `TestHeldRequestDoesNotOutliveAReset`, `TestOnlyPlainNamesBecomeAddresses`, `TestOperatorCannotRollTheSignInPageBack` |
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
| Deploys and certificate requests that a restart cuts off | tested | `TestJobsThatAreCutOff`, `TestDeployThatIsCutOff` |
| Git deploy | tested | `TestGitDeploy` against a local HTTPS Git server: fetch with a token, release made live and served, links and files outside the chosen folder left out, token never in the log or the API, webhook signature and repeated delivery, refused addresses and branch names, missing folder. By hand on 13 December 2026 against a public repository. Not tried against a private repository on a real forge.. Run by hand on 15 December 2026 against a real public GitHub repository: fetched, made live as a new version and served. Webhook at the website's own address: `TestDeployWebhookOnTheWebsite` (engine + console, Strict profile, GitHub-like JSON) and `TestDeployHook`, `TestDeployHookFlood` (refusals, rate limit, ban after wrong signatures, maintenance). On 16 December 2026, with 1.0.4 on a real server, a push sent by GitHub to the website's own address was accepted (202) and deployed, with the website on Strict and the console not reachable from the internet. |
| Certificates: internal CA, import, renewal logic, validation of requests | tested | `TestCertificates` |
| Certificates: issuing from an ACME service | **works with Let's Encrypt: HTTP-01, Cloudflare DNS-01, automatic renewal** | On 13 December 2026 a running Wabby 0.2.2 issued a wildcard certificate (a domain and `*.` of it, ECDSA P-384) from the Let's Encrypt production service through DNS-01 at Cloudflare; it shows as valid for 89 days. HTTP-01, TLS-ALPN-01, the other 29 DNS services, renewal near expiry and other ACME services have not been run against the real thing. The request path is covered by tests up to the call into lego. HTTP-01 and automatic renewal were confirmed by the author on his server on 15 December 2026. |
| DNS-01 through a DNS provider (30 types) | **not tested end to end** | `TestDNSProviderTypesBuild` builds every type from the fields the interface asks for (Azure DNS excepted: its setup contacts Azure). `TestDNSProviderFields` covers saving, sealing and hiding the credentials. Errors come without them: `TestErrorsOfDNSServicesAreWithoutCredentials`, and `TestFailedCertificateTellsNoCredentials` with a made-up ACME service and DNS provider, not with a real one. No type has added a record at the real service. |
| DNS records of UniFi and Cloudflare: read, add, change, delete, and made for a new website | **works with a real UniFi (Network 11.1.69, a certificate of Let's Encrypt) and a real Cloudflare account**: on 2 January 2027 the author's 40 records were read, and one record of type A was added, changed, switched off or proxied, and deleted in each; both answered DNS questions with the new values, a change from an outdated page was refused, and the other records stayed the same. The other types, a UniFi with its own certificate and records of a new website: only against stand-ins | `TestUnifiRecords`, `TestUnifiConnection` (the key goes only to the trusted certificate), `TestUnifiWithAPublicCertificate`, `TestCloudflareRecords`, `TestDNSRecordsRoles`, `TestRecordsOfANewWebsite`, `TestTXTQuotes`, `TestUnclearDNSChangeIsWrittenDown`, `TestDNSAnswersAreShared`, `TestChangeKeepsWhatWasThere`, browser tests "DNS records" |
| Key type per certificate (ECDSA P-256/P-384, RSA 2048/3072/4096) | **works with the internal CA** | `TestCertificateKeyTypes` issues each type, checks the key in the certificate, and that changing a site's key type issues a new certificate. Seen by hand: the engine served an RSA 4096 and a P-384 certificate over TLS. With Let's Encrypt the type is passed to the same library, not tried. |
| IP rules that act at once, security events | tested | `TestIPRulesAndSecurityEvents` |
| Allow rule that also skips the firewall (off by default; a narrower plain allow rule wins; ignored on a block rule) | tested | `TestWAF` "an allow rule skips the firewall only when it says so", `TestIPRulesAndSecurityEvents`; the switch and the edit dialog checked by hand in a browser. Proven on a real server (0.8.1, 14 December 2026): a LAN allow rule with the switch let through a request the firewall had blocked before (rule 920440). |
| Secrets never returned by the API | tested | `TestSecretsStayInside`. Addresses of channels and own DNS scripts are shortened for everybody but administrators: `TestAddressesOfChannelsAreForAdministrators`. Another spelling of a name does not get around the encryption: `TestSecretsUnderAnotherSpelling` |
| A stored Git token or CrowdSec key stays with its server | tested | `TestStoredSecretsStayWithTheirServer` (settings, websites and import), `TestSameServer`, `TestUnchangedAddressKeepsItsSecret`, redirects to another server: `TestGitTokenDoesNotFollowARedirect` and `TestCrowdSecKeyDoesNotFollowARedirect`, browser tests "a website has file tabs, a reverse proxy does not" and "the CrowdSec key stays with its server" |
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

The look of 1.7.0, checked by hand on 29 December 2026 with sample data:

- Chrome: 45 pages in the dark and the light theme at 1440 and 390 px, and in one theme at 1024, 360 and 320 px, without JavaScript errors and with nothing cut off or sticking out.
- Firefox 162 and WebKit 27.2 on Linux: 26 pages in both themes at 1440 and 390 px and at 320 px, with sign-in, search, a change that was reviewed and published, menus, and signing in to a website with a password.
- Safari on an iPhone simulator (iOS 27): sign-in, dashboard and menu of the console; invitation, password and list of apps on the page where people sign in to websites. **Not on a real phone.**
- Text and controls were measured on the rendered pages: text at least 4.5:1, and edges of fields and switches at least 3:1, on the pages measured (not on all).
- Scrolling 300 log lines on a processor slowed down four times is as fast with the blur as without it (Chrome).

1.7.1: eleven lists were measured at 13 widths from 360 to 1920 px with long names, and none is wider than its panel (Chrome). A browser test checks the list of websites.

**Browser tests** (`tests/web`, run in CI with Chrome): sign-in and a refused password, the new-website wizard, publishing, maintenance mode, the one-window certificate request (up to sending), the audit log filter, the phone layout, sign-out. Most other forms are exercised through the API tests, not by clicking through each one. Accessibility was built in (labels, focus rings, keyboard reach) but not audited with a tool.

## `wabby-cli`

Run by hand against a running console on 13 December 2026: `status`, `validate`, `config export`, `config apply`, `publish`, `revisions`, `rollback`, `cert status`, `backup verify` (right and wrong passphrase), `version`. `TestCommandLineTool` builds the tool and runs it against a real console: status, validate, publish, revisions, rollback, config export and apply, cert status, wrong token, unreachable console, a viewer token that may not publish. `backup verify` is only tested by hand.

## Container

`tests/smoke.sh`, run on 29 December 2026 with the project's `docker-compose.yaml` and the hardened flags. Port 8090 is not open until the last steps turn its line on:

- the example password is refused; a real one creates the administrator
- `wabby`, the engine and the console are three processes, each running as user 1000 with an empty capability set and `no-new-privileges`
- the administrator's credentials are in no process environment: process 1, the engine, the console, and a command run with `docker exec`
- the health check, which asks both programs, reports healthy
- sign-in over plain HTTP at the IP address on port 80; the cookie is not marked Secure
- a website is created and published, then served over HTTP and over HTTPS with a certificate from the internal CA
- a script-injection request is answered 403
- the engine keeps serving while the console is frozen and after the console is ended; the console is started again and the engine is not restarted
- websites are served again after the container restarts
- an engine that keeps failing: the console on port 80, and the port goes back to the engine
- the first sign-in at the console's own name closes the IP address, and `wabby console open` opens it for a while
- a list of trusted networks holds for another container and for the gateway
- `wabby-console reset-password` through `docker exec`

1.6.0 was run by hand on linux/amd64 only. The release runs it on both processors. 1.7.0 changes the look of the web pages and nothing in the engine, the data or the API.

## Not built

No build step (by design: it would run other people's code next to the certificates and passwords), several engines for one configuration, Docker label discovery, Kubernetes.

## CI and release

First run on 13 December 2026, after the repository was created:

- `ci.yaml`: passed on the first push (Go tests with the race detector, the web build, compose check, shellcheck, image build and the container smoke test on linux/amd64).
- `pages.yaml`: published the website.
- `container.yaml`: tag `v0.1.0` built linux/amd64 and linux/arm64 with SBOM and provenance, ran the smoke test on the candidate and gave it the tags `0.1.0`, `0.1`, `0` and `latest`. The image can be pulled without signing in. Since 1.0.4 (not yet run on GitHub): the web and Go stages build on `$BUILDPLATFORM` and Go cross-compiles (checked locally: both images built, both passed `tests/smoke.sh`); the release first waits for a passed CI run on main for the tagged commit (job `ci-passed`, checked against real commits), checks the tag against `Makefile` and `version.go`, and moves `X.Y`, `X` and `latest` only to the newest release (checked with made-up tags).
- The published image `ghcr.io/fahed-alhammadi/wabby:0.1.0` was pulled from GHCR on a Mac (linux/arm64) and passed `tests/smoke.sh`.

Since 31 December 2026 `ci.yaml` is the one workflow from a push to the published image, and `container.yaml` is gone. Run on GitHub that day: a push without a new version (all tests, the image tested once), and a start by hand (all tests, then the candidate for both processors, its tests, and its digest kept). The search of the release tag for that digest was run by hand, with a commit that has a candidate and one that has none. The job that gives the digest its version has not run in the new file yet: the next release is its first run.

Since 1 January 2027 a merged pull request is not tested a second time on `main` when its run passed with the same tested files. Run on GitHub that day with the pull request that brought it: all jobs ran there, and after the merge none ran again; the same with a pull request that was tested while a text changed on `main`. That a change of code in between is tested again is covered by `scripts/ci-plan-test.sh` and was not run on GitHub.

Every pull request starts `ci.yaml` and gets one answer, the job "CI passed". It fails when a job failed or was cancelled. Seen on GitHub on 1 January 2027: the answer after a run of all jobs and after one of only texts, and auto-merge, which waited for it and then merged. A direct push to `main` is refused, also for the owner (tried the same day). A failed or cancelled job was not tried there.

A later CI run found a data race: a request finishing during shutdown could log after the access logger was closed. Fixed, with `TestAccessLoggerLogAfterClose`.
