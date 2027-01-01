# DNS records at home and on the internet

A name such as `photos.example.com` often needs two records: one at home, so that your own devices go straight to Wabby, and one on the
internet for everybody else. **Hosting → DNS records** shows both on one page and changes them where they are kept: in UniFi and at
Cloudflare. You can also connect only one of them.

- Changes work at once. They are no part of the draft, and going back to an earlier configuration does not touch them.
- Only administrators can change records. The audit log has every change, with the value before and after.
- UniFi and Cloudflare keep answering when Wabby is off.

## Connect UniFi

You need UniFi Network 10.1 or newer on a UniFi console (a Dream Machine, a Cloud Gateway) or UniFi OS Server.

1. In UniFi, open **Settings → Integrations** and create an API key. You see it only once.
2. In Wabby, open **DNS records → Connect UniFi**, and enter the address, such as `https://192.168.1.1`, and the key.
   If your UniFi has a name with a certificate of its own (for example from Let's Encrypt), enter that name. Then step 3 falls away.
3. Wabby shows the certificate of UniFi. Compare the fingerprint with the one your browser shows at the same address, and choose
   **Trust and connect**. Nothing was sent to UniFi until now.

**The key can change your whole UniFi network, not only DNS.** UniFi has no smaller one. Wabby stores it encrypted, never shows it again, and
sends it only to the certificate you trusted. When UniFi gets a new certificate, for example after a reset, the page says so and you
connect again.

Good to know:

- Names set on the page of a device in UniFi are not listed, because UniFi does not share them.
- Each change can stop the answers of UniFi for a second or two.
- UniFi takes no CNAME for all names (`*.example.com`). Use a record of type A.

## Connect Cloudflare

If Wabby already has a Cloudflare token for certificates (under **HTTPS → DNS providers**), use that one. Otherwise make a token at Cloudflare with the
template **Edit zone DNS**, limited to the domains you want to change.

**The proxy (orange cloud)** hides your home address. Before you switch it on for a website of Wabby, tell Wabby about Cloudflare under **Settings → Engine
and network** ([guide](behind-a-cdn.md)). Without that Wabby takes Cloudflare for the visitor, and one ban can shut out everybody.

## Two views

- **By name:** one line per name, with both places side by side. *No record yet* lists websites of Wabby that have none.
- **By place:** one list for UniFi and one for Cloudflare, with a switch in each line.

## A new website

When a service is connected, **New website** offers to make its records. They are made once, when you publish the website for the first time. A name that
already has an address is left alone. The record on the internet is off at first: switch it on only for a website that everybody may reach.
