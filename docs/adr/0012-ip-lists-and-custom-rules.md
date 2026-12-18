# 0012: IP lists, list rules and custom rules

Date: 2026-12-18

## Decision

**IP lists** are named sets of addresses and ranges, typed in or downloaded from up to four HTTPS addresses. They
live apart from the configuration, like IP rules and certificates: a change takes effect at once, without
publishing. The console keeps them in SQLite and pushes each list to the engine as plain text over the control
socket (`PUT /v1/iplists/{id}`). The engine keeps a copy in `state/iplists/<id>.txt`, so it still has them after a
restart while the console is not there yet. In memory a list is a sorted array of merged ranges; a lookup is a
binary search (about 35 ns on a list of a million entries).

Lists are used in three places: an **IP rule** can name a list instead of an address, a **CDN** under Settings can
take its addresses from lists, and a **custom rule** can check whether the visitor is in a list.

**Downloads are careful.** HTTPS only, public addresses only (the dialer refuses private, loopback, link-local and
shared ranges, after DNS and on every redirect), at most 3 redirects, 64 MB and 90 seconds. Ranges wider than /8
(IPv4) or /16 (IPv6) are skipped. A download with no valid entries, or mostly invalid lines, is an error and the
last good list stays. The first download is used at once; after that a change is used at once only if the list
says so, and a change that would remove more than half of a list of 10 or more always waits for review. A failed
download is tried again every 30 minutes and sends a notification.

**IP rules** gain a scope (all websites, one website, or the websites of one security profile) and, for a block on
all websites, "drop the connection": the engine closes the connection when it is accepted, before TLS or HTTP. The
order is fixed: a typed address or range counts before a list; among ranges the narrowest wins, then website,
profile, global, then block before allow; among lists website, profile, global, then allow before block. A drop
never happens when an allow rule of any scope matches the address.

**Custom rules** belong to a security profile or to a website. A rule has groups of conditions (a group matches when
all of its conditions match, the rule when any group matches) and an action: block (403, 404, 410, 429 or close the
connection), allow, redirect, or log. They run after IP rules, bans and CrowdSec and before country rules, bots,
rate limits and the firewall. Website rules come first, then profile rules; the first block, allow or redirect
decides; log rules record and go on. Allow skips country, bots, rate limits and the firewall, never sign-in
protection. The rules are in `internal/rules`, shared by the engine and the console's "Try on a request".

## Why

GitHub issue #13 asked for all of it: CDN ranges that stay up to date, reusable lists, list rules with a scope, and
a rule engine with conditions and actions.

## Approaches considered

1. **Lists outside the configuration (chosen).** A list of a million lines in every revision would make the draft,
   diff, backup and rollback heavy, and a threat list that changes every hour would need a publish every hour.
2. **Lists as configuration resources.** Easy to roll back, but too heavy, as above.
3. **Kernel blocking (nftables, ipset), as the issue suggested.** Not possible: the container drops every
   capability (ADR 0008) and runs as PUID. "Drop the connection" in the engine is the closest safe alternative.

## Not done

Conditions on the request body (the firewall reads bodies; a second reader would double the work), and a
"challenge" action (it needs a page with a puzzle or proof of work, which Wabby does not have).

## Safety details

A condition or rule that names a list the engine does not have never matches, for "in list" and "not in list"
alike, so a missing list can neither block nor allow everyone. Paths in conditions are cleaned (`//a/./b/../c` is
`/a/c`) and compared without case by default, so `/ADMIN` and `//admin` cannot slip past a rule for `/admin`.
