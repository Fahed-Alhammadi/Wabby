# Wabby behind Cloudflare or another CDN

When a CDN or another proxy stands in front of Wabby, every request reaches Wabby from the CDN's address.
Until Wabby knows that, the access log, the rate limits, the country rules and the automatic bans all see the
CDN instead of the visitor, and one ban can lock out everybody. The settings below fix it.

**The short way (Cloudflare, Fastly, Amazon CloudFront, bunny.net):** go to **Settings → Engine and network →
CDNs with a header of their own**, choose your CDN under **Add a known CDN**, save and publish. Wabby downloads the
CDN's address list, keeps it up to date every day (under **Security → IP lists**) and reads the CDN's own header.
The rest of this guide explains what that does, and how to set it up by hand.

Both settings below are under **Settings → Engine and network → Proxies in front of Wabby**. They are part of the
configuration, so they take effect when you publish.

## 1. Trusted proxy addresses

Enter the address ranges your CDN sends requests from, one per line. Only from these addresses does Wabby
believe what a header says about the visitor. From everyone else the header is ignored, so a visitor cannot
make up an address.

Use the list your CDN publishes. The ranges change now and then, so a list that Wabby downloads itself (under
**Security → IP lists**, chosen for the CDN under "CDNs with a header of their own") is better than ranges typed in
here:

- Cloudflare: <https://www.cloudflare.com/ips/>
- Fastly: <https://api.fastly.com/public-ip-list>
- Amazon CloudFront: the `CLOUDFRONT` entries of <https://ip-ranges.amazonaws.com/ip-ranges.json>
- bunny.net, Akamai and others: see their documentation

For a proxy of your own on the same machine or network, enter its single address, for example `172.18.0.5` or
`192.168.1.10`, not the whole network: every machine in a range could say who its visitors are. A container keeps its address when you
give it one with `ipv4_address` in its compose file.

Do not enter `0.0.0.0/0`. That would let every visitor choose the address Wabby sees.

## 2. Header with the visitor's address

Leave this empty if your CDN sends `X-Forwarded-For`, which most do. Wabby reads the chain from the right and
takes the first address that is not a trusted proxy.

Fill it in when your CDN gives the visitor's address in a header of its own:

| CDN | Header |
| --- | --- |
| Cloudflare | `CF-Connecting-IP` (it also sends `X-Forwarded-For`, so empty works too) |
| Akamai, Cloudflare Enterprise | `True-Client-IP` |
| Fastly | `Fastly-Client-IP` |
| Others | the name from their documentation, for example `CDN-SRC-IP` |

The header must hold one address. If it is missing in a request or is not an address, Wabby reads
`X-Forwarded-For` for that request instead. A name with an underscore cannot be used: Wabby drops such headers.

When a request does not come from a trusted proxy, Wabby also removes this header before it passes the request
on, so your app cannot be fooled by it either.

## Several CDNs on one server

When your websites sit behind different CDNs, for example one behind Cloudflare and one behind CDNetworks,
one header for everybody is not enough. Add each CDN under **CDNs with a header of their own**, on the same
settings page:

- **Name:** for you only, for example `Cloudflare`.
- **Header with the visitor's address:** that CDN's header, for example `CF-Connecting-IP` or `CDN-SRC-IP`.
  Leave it empty for `X-Forwarded-For`.
- **Addresses it connects from:** that CDN's ranges, from the lists above.

Wabby picks the header by the address a request comes from, not by the website. A request from a Cloudflare
address is read with `CF-Connecting-IP`, a request from a CDNetworks address with `CDN-SRC-IP`. So nothing has
to be set per website, and a new website works at once.

The ranges of these CDNs are trusted like the trusted proxy addresses above, so do not enter them twice. Any
other trusted proxy keeps using the general header. Before a request reaches your app, Wabby removes the
headers of the other CDNs, so a visitor cannot send `CF-Connecting-IP` through CDNetworks to fool an app that
reads it.

## Check that it works

1. Publish the change.
2. Open one of your websites through the CDN.
3. Look at **Access logs**. The client should be your own public address, not one of the CDN.

If the log still shows the CDN's address, the range it came from is missing from the trusted list.

If the log shows a private address such as `172.17.0.1` for every visitor, also for direct visits, Docker is
replacing the address before Wabby sees it. That happens with rootless Docker and with some IPv6 setups. Wabby
cannot repair that; the CDN's header still works once that private address is in the trusted list, but then
make sure Wabby can only be reached through the CDN.

## Keep direct visitors out

The settings above tell Wabby whom to believe. They do not stop someone from skipping the CDN and connecting
to your server directly. If the CDN is meant to be the only way in, allow ports 80 and 443 only from the
CDN's ranges in your firewall.

## Protected websites

What a CDN keeps, it hands out by itself. Wabby is not asked, so no password, sign-in, IP rule or country rule applies to it.

- **Websites with an access policy** (username and password, Authelia and the like, or Wabby's sign-in page): Wabby marks
  every answer `Cache-Control: private`, so a CDN does not keep it. The sign-in page does so since 1.3.0, the
  other policies since 1.3.1. If you used an older version behind a CDN, empty the CDN's cache once after
  the update.
- **Do not set "cache everything"** or a fixed cache time at the CDN for these websites. Such a rule can ignore what Wabby says.
- **Websites closed by IP or country rules only:** Wabby cannot know that their files are not for everybody. Turn the cache of
  the CDN off for them, or give them an access policy.

## What has been tested

The handling of the header and of the trusted ranges is covered by the engine's tests
(`TestClientAddress`, `TestClientAddressHeader`, `TestClientAddressHeaderPerCDN`, `TestProxyTrustedProxyChain`,
`TestCDNRangesFromAList`). The CDN lists were downloaded from the CDNs' real addresses. Protected
websites were tried behind a caching nginx. Nothing here has been run behind a real CDN yet.
