# 0015: DNS records are changed where they are kept

Date: 2027-01-02

## Decision

The console shows and changes the DNS records of a UniFi console (the names at home) and of Cloudflare (the names on the internet). It keeps
no copy. Opening the page reads both (an answer is used again for five seconds, or an open script could use up what Cloudflare allows), and a change acts at once. It is no part of a draft, and going back to an earlier revision does not
touch it: the records belong to the other service, and people change them there as well.

**Nobody overwrites what they have not seen.** A change or a deletion carries the record as the person saw it. Wabby reads it again first, and
refuses when it is different by now. Cloudflare gets only the fields that changed, and UniFi gets its record back with the fields Wabby does not
know. Types that Wabby does not know, and records that the service manages itself, are only shown.

**Only administrators change records and connections.** The others see them. Every change is in the audit log with the value before and after, also one that got no clear answer and may have been made.

**The key of UniFi goes only to the certificate that was trusted.** UniFi has no key for DNS alone: the key can change the whole network. Its
certificate is usually its own, so Wabby reads that first without sending anything, and an administrator compares the fingerprint. From then on
any other certificate ends the connection before the key is sent. A certificate that everybody trusts is checked as usual. A stored key
stays with its address. Redirects are not followed.

**The official API of UniFi only** (Network 10.1 or newer). The older one is undocumented and has no way to change a record.

**Records of a new website wait for its first publishing.** They are chosen in the window for a new website and made once, when it goes live. A name that
has an address already is left alone. A service that fails does not stop the publishing; the administrators get a message. The record on the internet is off until
somebody switches it on, because it can open an app to everybody.

## Not done

Records on the page of a device in UniFi are not in its API, so they are not listed. Other DNS services can be added later behind the same page.
