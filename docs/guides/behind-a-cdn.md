# Wabby behind Cloudflare or another CDN

When a CDN or another proxy stands in front of Wabby, every request reaches Wabby from the CDN's address.
Until Wabby knows that, the access log, the rate limits, the country rules and the automatic bans all see the
CDN instead of the visitor, and one ban can lock out everybody. Two settings fix it.

Both are under **Settings → Engine and network → Proxies in front of Wabby**. They are part of the
configuration, so they take effect when you publish.

## 1. Trusted proxy addresses

Enter the address ranges your CDN sends requests from, one per line. Only from these addresses does Wabby
believe what a header says about the visitor. From everyone else the header is ignored, so a visitor cannot
make up an address.

Use the list your CDN publishes, and look at it again now and then, because the ranges change:

- Cloudflare: <https://www.cloudflare.com/ips/>
- Fastly: <https://api.fastly.com/public-ip-list>
- Amazon CloudFront: the `CLOUDFRONT` entries of <https://ip-ranges.amazonaws.com/ip-ranges.json>
- bunny.net, Akamai and others: see their documentation

For a proxy of your own on the same machine or network, enter its address, for example `172.18.0.0/16` or
`192.168.1.10`.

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

## What has been tested

The handling of the header and of the trusted ranges is covered by the engine's tests
(`TestClientAddress`, `TestClientAddressHeader`, `TestProxyTrustedProxyChain`). It has not been run behind a
real CDN yet.
