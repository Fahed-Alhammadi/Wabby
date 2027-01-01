# Changelog

What changed in each version of Wabby (the container image `ghcr.io/fahed-alhammadi/wabby`), newest first.
Read it before you update:

```sh
docker compose pull && docker compose up -d
```

Sections marked **Before you update** need an action from you. Each version also has a
[release page](https://github.com/Fahed-Alhammadi/Wabby/releases).

## Unreleased

## 1.8.0 (2027-01-02)

**DNS records of your home network and your domains, on one page.**

Nothing changes in your websites, settings or data. The new page is empty until you connect a service.

**Added**

- **Hosting → DNS records** shows and changes the records of UniFi (the names at home, UniFi Network 10.1 or newer) and of Cloudflare (your domains).
  Switch between one line per name, with both places side by side, and one list per place. Changes work at once, without publishing, and
  can be taken back. Only administrators can change records, and the audit log has the value before and after.
- A new website can get its DNS records when you publish it. The one on the internet is off until you switch it on.
- The [guide](docs/guides/dns-records.md) says how to connect both, and what the key of UniFi can do.

## 1.7.1 (2026-12-29)

**Lists fit beside the menu, also with long names.**

Nothing changes in your websites, settings or data.

**Fixed**

- In the list of websites, the button with the actions of a website was cut off on many screens when names and domains were long. Every list now
  shows as many columns as fit beside the menu. The page of a website still says everything that a narrow list leaves out.
- On a phone, long domains and names go to the next line instead of pushing the list out of its panel.

## 1.7.0 (2026-12-29)

**A new look for the console: glass panels on a coloured ground, in light and dark.**

Nothing changes in your websites, settings or data. You can go back to 1.6.0 with the same volumes.

**Changed**

- The menu and the top bar float over the page, icons are glossy tiles in the colour of their subject, and buttons are round. Everything is
  still in the same place and works as before.
- The dashboard says what needs your attention in one line, and shows as small rings how many certificates are valid and how many upstream servers are up.
- The search window finds the best match first, and can look in pages or websites only.
- The sign-in page of the console has a button that shows the password you type.
- The page where people sign in to your websites has the same new look. People sign in the same way as before.
- The Access logs page loads faster, because it no longer loads the chart library.
- Devices that ask for less transparency get solid panels.

**Fixed**

- On an iPhone the sort arrows in the heads of tables were drawn as emoji.
- On very narrow screens (320 px) a few filters and values stuck out of their panel.

## 1.6.0 (2026-12-29)

**Secure Wabby: set up on port 80, a name and HTTPS for the console in one window, and a way back in when you are locked out.**

**Before you update:** make a backup. Wabby 1.5 cannot open the data after the update, so going back needs new volumes and that backup. Keep your
`docker-compose.yaml` as it is: the console stays on port 8090, and port 80 at the server's IP address stays closed. Everybody
signs in to the console once more.

Most installations need nothing else. Look here only if one of these is true for you:
- **A website of Wabby leads to the console through the server's own address,** such as `http://host.docker.internal:8090` or `http://SERVER-IP:8090`:
  change the server in its pool to `http://127.0.0.1:8090` and publish, best before the update. The port is 8090 there, whatever
  port your compose file opens. Otherwise signing in there may be refused after the update, and the message says what to do.
- **Other people have the role Operator:** look at the routes and access policies of every website that leads to the console before you sign
  in there, and at the streams under TCP / UDP. Until now operators could change these. From 1.6 on only administrators can,
  except for UDP streams.
- **Other people have the role Operator or Viewer, and you use one of these:** make a new key or token at the service, if you do not trust
  everybody who had such an account. Until now these secrets could reach them.
  - An access token for Git deploy, or a CrowdSec key: an operator could change the address and have the stored one sent there.
  - ClouDNS, Duck DNS, Namecheap, or an own script with a secret in its address, as the DNS provider of a certificate: when a request
    failed, the error in the job log, on the certificate and in the notification could show the password or key. Old entries stay.
    Messages that were sent to your channels have it too.
  - A webhook, or a topic on a public ntfy server: its full address was shown to them.
- **You use Git deploy with an access token, or CrowdSec, and the address you entered redirects to another one:** enter the address it leads
  to, for CrowdSec best before the update. A renamed repository or a missing `.git` at its end can be such a case. Redirects are no longer
  followed there. A deploy then fails and its job log says why. CrowdSec then blocks nobody until you change the address, and a message
  under Security events says so.
- **You wrote an error page of your own with scripts or fonts:** it now runs without the rights of the website, see Changed.
- **You take the new `docker-compose.yaml` too:** it no longer has the line for port 8090. Put `- "8090:8090"` back under `ports:` to keep that
  way in, or first give the console a name of its own with **Secure Wabby** (Settings, Secure address). Without the line, this command on
  the server opens the console at `http://SERVER-IP` for 30 minutes: `docker exec wabby wabby console open`.

**New**
- A new installation needs only ports 80 and 443. The first setup is at `http://SERVER-IP`, by IP address and not by name. This
  page is not encrypted, and it stays open until you close it with Secure Wabby.
- **Secure Wabby** gives the console a name and HTTPS of its own in one window: choose the name and the certificate, publish, and
  Wabby tests the address. The test runs on this server and works whatever the router does. The window is under Getting started,
  Settings and Account.
- New installations: once an administrator has signed in at that name over HTTPS, the console no longer opens at the IP address,
  which then answers "not found". It opens again, with a message to you, when none of the names at which an administrator signed
  in leads to the console any more, or when a certificate that browsers may not trust takes the place of the good one.
- `docker exec wabby wabby console open` lets you back in on every installation. For 30 minutes the console opens at
  `http://SERVER-IP`, whatever IP rules, bans, trusted networks and sign-in locks say. You still sign in with a password.
  `docker exec wabby wabby console close` ends it earlier.
- Settings, **Secure address**: how the console is reached, who can open it, whether a passkey or two-factor code is required, and
  whether the IP address stays open. "Only trusted networks" refuses everybody else at the name, the IP address and port 8090,
  also with an API token. A list without your own address is not saved, nor one from an address that Docker or the router hides.
- With trusted networks, only proxies that an administrator approved may say where a visitor is. A later change of the trusted
  proxies waits for approval on the same page. Enter each proxy of your own by its single address: a range in a private network is
  not accepted there. A proxy that is not entered at all is noticed when it adds the usual headers, and then nobody gets in through
  it. One that adds none, such as nginx with only `proxy_pass`, cannot be noticed: never put its address in the list.
- When the engine cannot start, port 80 no longer stays dead. New installations open the console there between the tries, so you
  can repair what is wrong. Installations from before 1.6 answer a short 503.
- When the saved configuration itself stops the engine, an administrator can start it once without the websites and then go back
  to an earlier revision. After an ordinary crash the websites still come back by themselves.
- A notice says when the console is open over the network without encryption. "Not now" hides it in that browser.
- The console warns before you publish, go back to a revision or import a configuration when it would lose its own address. A page
  that is still open at an address that no longer leads to the console says so, and where to go.

**Security**
- Websites and sign-in services never get the cookies of the console any more. Before, a browser went on to send them to a name that
  had led to the console, so whoever published an app there could take over the session.
- A session counts only at the name or address where it was made, and ends when that name stops leading to the console. Sessions
  from before the update end.
- The cookies of the console have a name of their own on every installation, so two Wabbys at the same address, or one behind the
  other, no longer get in each other's way.
- Only administrators can use a name of the console or its sign-in page for another website or redirect. The same holds for names that
  stop leading there from 1.6 on.
- An operator who puts a page at a name of the console can act as an administrator who is signed in there. These ways are closed:
  - A website that leads to the console through its port, for example `http://127.0.0.1:8090`, can only be made, changed and deleted
    by administrators, like the other websites of the console. The same holds for the pools, access policies and files of all
    of them. Wabby asks the servers of a website whether they lead to the console before an operator may change it.
  - The default error page never shows at an address of the console or its sign-in page, nor at a bare IP address or `localhost`.
    There you see Wabby's own page.
  - Redirects and browser headers of a security profile do not hold for websites that lead to the console.
  - Only administrators can create, change and delete TCP streams. An app behind one could get the console's cookies over plain HTTP.
  - Custom rules no longer see the sessions of the console and of the sign-in page, nor the API tokens of the console. How often a rule
    matched could give them away. The code of single sign-on is hidden too. At the console and its sign-in page, rules therefore see
    the path but nothing after the `?`, and no `Authorization` header. Rules for your other websites work as before.
- A stored Git token or CrowdSec key is only sent to the server it was entered for. When you change the scheme, name or port of the
  address, enter it again. This also holds for an import. A new path on the same server needs nothing,
  except when the address has a `@` or `#` in it. An address that stays as it is never asks for its secret again.
- Git with a token, and CrowdSec, no longer follow a redirect. It could take the token or key to another server.
- Errors of a DNS service no longer show its credentials: not in job logs, on certificates, in notifications or in the container log.
- Only administrators see the full address of a webhook, an ntfy server or an own DNS script, and the ntfy topic. Others see the server.
- An error page of your own never shows at the address that takes a sign-in ticket. Its scripts could have read the ticket.
- A sign-in service that is asked about one route no longer gets the cookies of Wabby's sign-in page for another route. In front of the
  console it no longer gets the cookie of single sign-on or an API token of the console.

**Changed**
- An error page of your own is shown without the rights of the website: its scripts run, but cannot read cookies or stored data, or
  use the website in the name of a visitor. Fonts that it loads from the website need a CORS header.
- "Most connections at once" must be at least 100, or 0 for no limit. A lower number that you have already stays. While `wabby console open`
  holds, the limit does not keep you out of the console at the IP address.
- When a website uses an imported certificate, the one that Wabby made for it before is no longer shown there, also when it
  ends later.
- Uploads to PHP websites share a space on the server. When it is full, uploads that hardly move are ended with 503 to make room, so
  a few visitors who send almost nothing no longer keep everybody else out. Uploads that really move go on, and new ones above
  64 KB are refused until there is room. The size is now a setting (Settings, Engine and network, Protocols and limits): from 1 GB
  to 1 TB, 4 GB unless you change it, and one visitor gets a quarter.
- When an upload finds no room, Security events says so, at most once a minute.
- A sign-in made over plain HTTP from now on does not count at the console's HTTPS address. Sign in there once more.
- After a backup is restored, everybody signs in to the console again.
- Wrong passwords from strangers no longer lock you out in a browser in which you signed in before. It has a count of its own, with the
  same number of tries. Over IPv6, wrong tries count for the whole /64 network.
- An administrator who signed in with a passkey can require two-factor sign-in without setting up codes first.
- New websites and redirects cannot have a name that ends in a number, such as `*.2.10`, because browsers read it as an IP
  address. Names you already have stay.
- The public address in Settings must be a bare address such as `https://wabby.example.com`. One that you saved before stays.
- New installations: only administrators can add, remove or stop renewing a certificate for a name of the console or its sign-in page.
- Getting started begins with Secure Wabby. A website that only leads to the console does not tick the other steps.

**Fixed**
- After a restore, the engine could go on with the old websites when the backup and the server had the same revision number.
- Checking or restoring a large backup no longer fails after 5 minutes when you open the console through Wabby itself.
- A Settings page that was left open no longer puts an older two-factor rule back.
- IP rules of a deleted website hold until the deletion is published. They ended at once, while the website still ran, and were lost when
  you discarded the draft.
- When something cannot be saved, the page moves to the field that is wrong, or to the reason. Both could be hidden under the save bar
  or below the visible part of a window.
- A revision no longer shows "Waiting for the engine" for ever when its publishing was cut off. It then counts as not published.
- When publishing or going back to an earlier revision fails, the audit log says so, also when the browser lost its connection meanwhile.
- A Git deploy or certificate request that a restart of Wabby cut off counted as running for up to 30 days. Until then the website could
  not be deployed again, and the certificate was not requested or renewed. It now ends with the restart, and a certificate is requested
  again after five minutes. This also frees what is stuck since an earlier version. A restored backup no longer shows a backup that never ends.
- Wabby stops at once while a Git deploy waits for a slow server. Docker had to end it before.
- The top lists under Insights left out slow requests that ended after newer ones. They count now.
- When the engine is stopped, the console says that your websites are off. Before, it said that they may still be served.
- After a window is closed, the keyboard goes on where it was. Errors no longer show the internal names of fields.
- The audit log, Notifications and Insights in the console no longer scroll on into empty space below the content.
- On an iPhone or iPad the console no longer zooms in when you tap a field, which pushed the page off the side of the screen.
  Its top bar no longer slides under the clock, and the end of a page is no longer behind Safari's own bar.

**API**
- `GET` and `PUT /console-access` show and change how the console can be opened, and by whom. `POST /console-access/test` tests its
  address, and `PUT /console-access/public-address` makes it the public address.
- `GET /config/warnings` says what to know before publishing, and `POST /config/import` answers with the same warnings.
- `POST` and `DELETE /engine/start-without-websites`, and `POST /engine/start-websites`. `GET /engine/status` says whether the engine
  runs, or will start, without the websites.
- `POST` and `PUT /sites` take `copyRulesFrom`, the ID of a website whose IP rules the saved one gets too.
- Requests from outside the trusted networks get 403 with the code `network`.
- `GET` and `PUT /settings/engine` have `phpUploadSpaceMB`.
- `PUT /settings/engine`, `PUT /sites/{id}` and `POST /config/import` answer 422 for `crowdsec.apiKey` or `deploy.token` when the address moves to
  another server and the secret is left empty.
- The name of a secret, such as `token`, must be written exactly. `Token` was taken before and is refused with 400 now: such a value was
  stored without encryption.
- `GET /channels` and `GET /dns-providers` give shortened addresses, and no ntfy topic, to operators and viewers.

## 1.5.3 (2026-12-28)

**Security fixes for accounts and for "Check answers for data leaks", and PHP websites that work over HTTP/3.**

**Before you update:** if a proxy of your own stands in front of the console and does not pass on the `Host` header, signing in
is now refused, with a message that says so. Until now signing in worked there and only changes were refused.

If you use single sign-on, look at the email addresses of users who are not administrators and have never signed in with it. Until
now they could change their address themselves, and existing addresses still count. Do the same after restoring a backup from
1.5.2 or older.

If you turned off the size limit for request bodies, PHP websites now refuse uploads above 1 GB. Set a higher limit on the route
if you need more.

**Security**
- Changing your own email address asks for your password, and an API token can no longer change it. Single sign-on finds an
  account by this address, so with single sign-on turned on it could be used to take over an account.
- Single sign-on finds an account only by an address that an administrator gave it. It links nobody when several accounts have
  the same address or the person typed it in themselves (Users shows a switch to confirm it), does not take look-alike letters for the normal ones, and writes an audit entry for each new link.
- Your own password, email address and two-factor codes, and deleting yourself, are only on the Account page, which asks for
  your password. The Users page was a way around it. API tokens of administrators work as before.
- Wrong passwords are counted when you delete your own account, and setting up two-factor sign-in asks for your password.
- The console and the sign-in page refuse requests from other websites more strictly, also while signing in.
- "Check answers for data leaks": an answer that Wabby had blocked could stay in the cache, and a request for a part of it got it.
  Blocked answers are no longer stored, and cached answers are dropped when you change the check.
- The same check could be avoided by asking for a range of a page or for another compression. A complete answer is now always
  checked, and apps on such websites are asked only for gzip or uncompressed answers. A real partial answer (206) is still not checked.

**Changed**
- PHP: the timeout now counts how long PHP stays silent, not the whole request. Long downloads and slow uploads go on while data moves.
- PHP: an upload is stored first and handed to PHP when it is complete. Uploads above 64 KB need free space in the container's
  `/tmp` meanwhile: at most 1 GB for one visitor and 4 GB for all. Where a route allows larger uploads, one visitor may use that much, and
  the total can be about four times that. An upload or a download
  that stands still for a minute ends.
- Security profiles say what sets them apart: how strict the rules are, how many requests a minute, and AI crawlers.
- The page "Revisions" is now called "Configuration history", like its menu entry.
- Two-factor codes are no longer offered to people who only use single sign-on, because they were never asked for them. Whoever
  has them can turn them off without a password.

**Fixed**
- PHP websites answered every page over HTTP/3 with 411, and refused uploads without a stated length.
- PHP: an answer that breaks off half way is no longer shown as complete, and neither is a broken upload to PHP.
- HTTP/3: a request goes to the next server when one is down, and an answer that an app broke off is no longer passed on or cached as complete.
- The access log shows 499 for a visitor who left before the answer, also with "Hide app error pages" on. It said 200.
- A blocked leak no longer counts as an error of the app, and "Hide app error pages" no longer hides Wabby's own explanations.
- Files that Wabby serves itself on a PHP website are no longer held back by the answer check.
- The notice "The website is saved to the draft" goes away once the website is published. After "Discard draft", the page of a
  website that was only in the draft closes.
- New website: everything that is missing on the first step is shown at once, each at its own field.
- Names in Arabic and other scripts are no longer cut in half, and shortened texts no longer end in a broken character.
- Uploading a backup says what went wrong: a full disk, a broken connection or the size limit. A file that is not a backup is
  refused before it is sent.
- The Account page works for people without a password.
- The collapsed menu shows no scrollbar over its highlight, and the step picture shows "Passkey or password" in full.
- Guides: how to give the console a secure address, and how to reach an app below a path.

## 1.5.2 (2026-12-25)

**No more false "is down" messages when an app restarts for an update.**

**Before you update:** nothing to do. The new wait of 5 minutes applies by itself.

**Changed**
- No message any more when an app only restarts, for example for an update. Wabby now sends "is down" when a server has been
  down for 5 minutes, and "is healthy again" once it has stayed up for 2 minutes. An app that keeps starting and crashing is
  still reported. Choose another time under Settings, Alerts, "Tell me after"; 0 sends both messages at once, as before.
  The dashboard still shows a server that is down right away.

**Fixed**
- The console and the guide said that Wabby waits 60 seconds by default for the first byte of an app's answer. There is no limit
  unless you set one on the route. The text is corrected; how Wabby works has not changed.

## 1.5.1 (2026-12-24)

**A security fix: visitors could have a healthy app paused.**

**Before you update:** nothing to do. If one of your apps runs on several servers, read the first point under Changed.

**Security**
- A visitor could have a healthy app paused for everybody. Wabby rests an app for 30 seconds after three failed requests in a
  row, and it also counted requests that failed because of the visitor, such as hanging up early or an upload over the size
  limit. Now only two things count: Wabby cannot connect to the app, or the app does not answer a complete request in time.
  All earlier versions are affected. Until you update, you can turn off "Stop using a server that keeps failing" in the
  upstream's advanced settings.

**Changed**
- An app that accepts connections but breaks them off without an answer is no longer paused, because visitors could cause
  that too. The same goes for late answers of an app that Wabby reaches over HTTP/2. If you use several servers for one app,
  add a health check, which finds such a server.
- Early answers of an app, such as 103 Early Hints, are no longer passed on to visitors. A visitor who did not read them could
  hold up the app's answers for others.

**Fixed**
- The number of received bytes in the log could be slightly wrong when an app answered before an upload had ended.

## 1.5.0 (2026-12-23)

**A new design for the whole console, and security fixes in the firewall engine.**

**Before you update:** nothing to do. Settings, websites and accounts stay as they are.

**Security**
- The firewall reads a limited number of values in a request. Values beyond it were passed on unchecked, so an attack behind
  1,000 filler values got past the rules for cross-site scripting and SQL injection. Such requests are now refused, or recorded
  in monitor mode. All earlier versions are affected. The limit is now 3,000 values, so long forms and calendar syncs still work.
- The firewall engine, Coraza, is updated to 3.9.0. It fixes 18 published weaknesses, one of them rated high: a request with a
  prepared XML body could use up the memory.
- Uploads that hide a file name from the firewall in a field name or an unusual character set are refused.
- Update soon if one of your websites uses a security profile with the firewall on.

**New**
- Automatic bans show the flag and the country of every address, and you can filter them by country. So do the addresses on
  the Shield overview, the clients on Insights and the latest requests of a website.
- A new website is built from tiles, with a picture of the way a request takes through Wabby that fills in as you go.
- A website shows the same picture on its overview. Click a stop to change it.

**Changed**
- Every page and form has a new look: grouped settings, shorter texts with the rest behind "More", tiles that say what a
  choice does, and new fonts. The left menu and the dashboard keep their layout.
- A website has one menu for its parts, Overview, Routes, HTTPS, Protection, Files, Logs and Configuration, instead of tabs
  inside tabs. What was under Security is now under HTTPS and Protection.
- Security profiles are edited in eight parts, and rate limits, bots, countries and custom rules one profile at a time.
- "Save" appears only when something has changed.
- A new website starts with HTTPS when you already have a certificate that covers its domains. Before, it started without.
- The firewall refuses more forms that are built wrongly on purpose, and forms with more than 1,000 files. The security event
  says why a request could not be checked.
- An exclusion made from a security event also works for addresses with spaces or accents.
- HTTP/3 is updated to quic-go 0.67.0.

## 1.4.0 (2026-12-22)

**The sign-in for your websites is set up on one page.**

**Before you update:** nothing to do. A sign-in page, people, groups and policies you have stay as they are and show up on the
new page.

**New**
- Security, Sign-in protection shows who can open which website and the people who may sign in, side by side. Next to each
  website you choose everyone, everybody who signs in, a group, or single people. Wabby makes the access policy for it.
- The first setup asks for the address, checks whether the name leads to your server, uses a certificate you have, and
  puts the sign-in in front of the websites you tick. One publish makes it live.

**Changed**
- Visitors and Groups are part of that page now. Policies are under Advanced, and work as before.
- The people who sign in are called people, no longer visitors.

**Fixed**
- Publishing no longer lists a change "A secret value changed" when a website was changed and changed back.

## 1.3.1 (2026-12-22)

**For Wabby behind a CDN: files of protected websites do not stay in the CDN any more.**

**Before you update**
- Only if a CDN such as Cloudflare stands in front of a website with an access policy (username and password, or Authelia
  and the like): update, then **empty the CDN's cache once**. Files it kept before the update stay there until then.
  Without a CDN there is nothing to do.

**Fixed**
- Every answer behind an access policy is now marked `private`, also when the app calls it public or says nothing. A CDN
  could keep pictures, scripts and documents of such a website, because of their ending, and hand them to people who
  never signed in, without asking Wabby. Wabby's own sign-in page does this since 1.3.0. Visitors' browsers and Wabby's own
  cache keep files as before.

## 1.3.0 (2026-12-22)

**One sign-in for all your apps: Wabby has a sign-in page of its own, with passkeys, two-factor codes and groups.**

**Before you update:** nothing to do, and nothing changes until you set the page up. Older versions of Wabby cannot open the
data of this one: make a backup first if you may want to go back.

**New**
- A sign-in page at one address of yours, such as `login.example.com`. People sign in once and then open every website
  you allow them, without Authelia or Authentik (Security, Sign-in protection). See the
  [guide](docs/guides/sign-in-page.md).
- Visitors: accounts for your websites, without any access to the console. Each gets a link that works once, and
  chooses a passkey or a password with two-factor codes.
- Groups and a new kind of policy say who may open which website or route. Changes count at once.
- "Your apps": the sign-in address shows each visitor what they may open, their passkeys, and where they are signed in.
- Signed-in people keep working while the console restarts.
- Apps can be told who signed in (`Remote-User`, `Remote-Name`, `Remote-Email`, `Remote-Groups`).

**Changed**
- An operator cannot change the sign-in page or the address of the console by rolling back or by discarding the draft.
- Changing your own password and turning off your codes in the console allow five tries, like adding a passkey.
- The firewall is off for a website that opens the console with the "Open the Wabby console" action, as the documentation
  said already. The rest of its security profile applies.

## 1.2.1 (2026-12-22)

**A security release: a sign-in policy on a single route could be passed by.**

**Before you update**
- **Please update if a route of yours, such as `/admin`, has an access policy of its own** (username and password, or
  Authelia and the like) while the rest of the website is open or has another policy. All versions before this one are
  affected. A policy on a whole website was not affected.
- On websites with an access policy, strange spellings of a protected path (`//admin`, `/admin;x`) and
  paths that hide a `..` are now refused with 400.
- If a path could be read as one of a route with another policy, for example `/Admin` next to `/admin`, that policy must be
  satisfied as well as its own. Give an area like `/admin` the match "This path and below", not "Exactly this path":
  otherwise `/admin/` asks for two different sign-ins when the rest of the website has a policy too.

**Fixed**
- A policy on a route could be passed by writing its path in another way, for example `//admin/` for `/admin/`. Wabby's
  own file server and PHP, and apps that merge slashes, ignore case or drop `;...`, then answered as if no policy were there.
- A policy on one file now also covers the folder address that shows it, its compressed copies, and a script with more
  path after its name (`/login.php/x`).
- `..;` in a path is refused everywhere: Java servers read it as `..`.
- `/index.php/admin` is treated as `/admin` too, because many PHP apps do.
- A visitor cannot send the headers in which Authelia and the like name the signed-in person (`Remote-User`), also on
  routes without that policy and also through a CDN. Until now they were removed only on routes that have it.
- Wrong passwords and codes at the console's sign-in are counted before they are checked, so many tries at the same moment cannot
  pass the limit.
- A visitor cannot make the headers that name them (`X-Forwarded-User`) disappear with a `Connection` header any more.
- Go module update: `klauspost/compress` 1.20.2.

## 1.2.0 (2026-12-22)

**Safety release: bans that hold, two-factor sign-in you can require, an alert for sign-ins from a new address, and
backup copies on another machine.**

**Before you update**
- Wrong passwords on a protected website now count towards an automatic ban, where the website's security profile has
  bans switched on. An app that keeps sending an old password can get its address banned. Update the password in the
  app, or add an allow rule for its address.
- A ban of an IPv6 address now covers its whole /64 range. That is often one home network, as with a shared IPv4 address.
- The alert for a sign-in from a new address is on. Switch it off under Settings, Alerts. Addresses in the audit log
  count as known.

**New**
- Required two-factor sign-in, for administrators or for everyone (Settings, Sign-in and sessions). Someone without it
  sees only the setup after their password. Signing in with a passkey counts. Set up the codes on your own account first,
  and have everyone else do it too before you turn the rule on: until an account has codes, its password alone is
  enough to set them up, also when it has a passkey.
- An alert when an account signs in to the console from an address it has not used in the last 90 days.
- Scheduled backups can be copied to S3 storage or an SFTP server (Settings, Scheduled backups). A failed copy is tried
  again four times and then reported. The key of an SFTP server is shown for you to accept, and a changed key stops
  the copy.
- Longer bans for repeat offenders: each new ban lasts twice as long as the one before, up to 30 days. On in new
  installations, a switch in the security profiles you already have.

**Changed**
- Automatic bans cover the /64 range of an IPv6 address, so changing the address inside it does not help any more.
- Wrong usernames and passwords on websites with sign-in protection count towards the ban.

## 1.1.3 (2026-12-21)

**The console is built with Vite 8. Nothing changes in how Wabby works.**

**Before you update:** nothing to do.

- The web console is now built with Vite 8 (was 6) and its React plugin 6 (was 5). Vite 8 bundles with Rolldown
  instead of Rollup and esbuild. Vite only builds the console: none of it runs in the container. Every browser
  test passes on the new build.
- The website has a picture of Git deploy: a website connected to a repository, with its webhook address.
  Every screenshot is retaken from 1.1.3.
- The screenshot script connects the sample blog to a public Git repository and deploys it once, and it uses a
  prebuilt `bin/mkgeo` when there is one, so it runs on a Mac without Go.
- `docs/REDESIGN.md` is marked as history: the plan it holds was partly done in 0.6.0 and the rest was never
  started.

## 1.1.2 (2026-12-21)

**Security update of the web application firewall (Coraza 3.8.2). Everyone should update.**

**Before you update:** nothing to do. The firewall now refuses more malformed form uploads (multipart) and XML
bodies, as the OWASP rules intend. If an app of yours sends such bodies, its requests show up as blocked under
Security events. From the event there you can exclude the rule for that path, or give the website the
"Monitor only" profile while you fix the app.

- Coraza 3.8.2 fixes 99 advisories (4 high). The high ones let a request make the firewall spend far too much
  CPU or memory (JSON keys, multipart part names, long variable names, a memory leak). Most others close gaps in
  what it inspected, in JSON, XML, multipart, operators and transformations. libinjection-go 0.3.7 fixes
  how it detects script links that hide a tab or a line break in the address.
- Fixed: when the engine saved its last-minute statistics (at shutdown) or showed live figures, it could read
  the response-time counts of a request still being counted at the same moment. The saved or shown numbers
  could be slightly off, and the Go race checker flagged it in a test. They are now copied while locked.
- Updated dependencies: the web application firewall (Coraza 3.8.2), Go crypto, and the console's build tools and
  libraries (TypeScript 7, the icon set, the QR code library for two-factor setup). Icons look slightly different.
- Documentation: the README explains one wildcard certificate for many websites over a shared
  connection, and the status document says reused connections were proven on a real server with 1.1.1.

## 1.1.1 (2026-12-20)

**Websites on one certificate no longer answer "This address is not served here" (421) at random.**

- Browsers keep one HTTP/2 or HTTP/3 connection open to your server and send requests for every name the
  certificate covers over it, when those names have the same address (a wildcard certificate for your own
  services, for example). Wabby answered such a request with 421 when it was for another website than the one
  the connection was opened for. Chrome on a computer quietly tried again on a new connection, but Safari and
  every browser on iPhone and iPad showed the error page, so a service worked for a few seconds and then failed.
  Wabby now serves the request when the certificate on the connection covers the name and the website has no
  TLS settings of its own. A website with client certificates or "TLS 1.3 only" still needs a connection made for
  it and still answers 421 to a reused one, which browsers handle by opening a new connection.

## 1.1.0 (2026-12-18)

**IP lists that stay up to date, IP rules for whole lists, and custom firewall rules.** Asked for in
[issue #13](https://github.com/Fahed-Alhammadi/Wabby/issues/13).

- **IP lists** (Security, IP lists). A list of addresses and ranges, typed in or downloaded from up to four
  HTTPS addresses and fetched again every hour, 6 hours, day or week. Known sources are one click away:
  Cloudflare, Fastly, Amazon CloudFront, bunny.net, Googlebot, Bingbot, Spamhaus DROP and an AbuseIPDB list.
  A changed download is used at once, or waits for you to look at it first if you prefer; a download that would
  remove more than half of a list always waits, and a failed or empty one never replaces the list. Wabby
  downloads only over HTTPS from public addresses (never from your own network), at most 64 MB. Lists take
  effect at once, without publishing, and a list of a million entries is checked in well under a microsecond.
  "Find an address" says which lists hold an address.
- **IP rules for a list, a website or a security profile.** An IP rule can now name an IP list instead of an
  address, and apply to all websites, one website, or the websites that use a security profile. A typed address
  or range always counts before a list.
- **Drop the connection.** A block rule for all websites can close the connection as soon as it opens, before
  TLS or HTTP. An allow rule for the same address, at any scope, still wins. (Blocking in the Linux kernel, as
  the issue suggested, is not possible in a container without capabilities; this is the closest safe way.)
- **CDNs from IP lists.** A CDN under Settings, Engine and network can take its addresses from IP lists, and
  "Add a known CDN" sets up Cloudflare, Fastly, CloudFront or bunny.net with its list and header in one step.
- **Custom rules** for a security profile (Security profiles, Custom rules) and for one website (its Security
  tab). Conditions on the path, path and query, query string, one query parameter, method, visitor address,
  IP list, country, user agent, referrer, any header and the host, with is, contains, starts with, ends with,
  a pattern (regular expression), one of, present and missing, and their opposites. Conditions are grouped:
  all of a group, any of the groups. Actions: block (403, 404, 410, 429, or close the connection), allow,
  redirect, or log only. Rules run in the order shown, website rules first; the first block, allow or redirect
  decides. Each rule shows how often it matched, and "Try on a request" checks the rules before you save.
  Paths are cleaned and compared without case by default, so `/ADMIN` or `//admin` do not get past a rule for
  `/admin`. Matches are security events of the type "Custom rule".
- Not included from the issue: conditions on the request body, and a "challenge" action.
- **Fixed:** an automatic ban made in the first moment after the engine started could be missed by
  the regular save of bans (from 1.0.3), so it was lost if the engine was then killed.
- **README:** the Known limitations section and the roadmap are removed, with their links in the
  README and on the website. What is tested and what is not stays in the
  [implementation status](docs/IMPLEMENTATION_STATUS.md).
## 1.0.4 (2026-12-16)

**The Git deploy webhook works at the website's own address, so the console can stay private.**

- **Git deploy: the webhook works at the website's own address.** The Git deploy card now shows
  `https://<your domain>/.well-known/wabby/deploy/<code>`, so GitHub, GitLab, Gitea or Forgejo can
  reach it while the console stays on your own network. The engine passes only this one address
  to the console's webhook of that website. The firewall and the bot rules of the security profile
  do not read it (they refused GitHub's JSON, which is full of links), so the website can stay on
  Strict. IP rules, automatic bans, country rules and rate limits still apply. The address works
  once the website is published. The console address keeps working, and so does a route you made
  by hand for it.
- **The webhook is hard to flood.** The engine refuses anything that cannot be a delivery (not
  POST, not JSON, no signature, over 5 MB) without asking the console, allows 30 deliveries a
  minute per address and 120 per website, and counts refused deliveries and wrong signatures
  towards the automatic ban. The console reads at most two deliveries at a time and answers the
  rest with 429.

- **Releases:** the image's web interface and programs are now built on the build machine's own
  processor for both x64 and arm64, instead of under emulation for arm64, which took most of a
  release's 20 minutes. The image is the same for you. A release is now built only from a commit
  whose tests passed on main, the tag must match the version in the code, and a fix for an older
  version no longer moves `latest`.

## 1.0.3 (2026-12-16)

**Automatic bans stay after a restart.**

- **Fixed: automatic bans were lost when the container restarted.** The engine saved them only
  as the last step of stopping, after waiting for open connections. A connection that stays open
  (the console's live view, a websocket) kept it waiting until the container killed it, before
  the bans were saved. Now they are saved a few seconds after each change, and again as soon as
  the engine starts stopping. Nothing needs to be turned on.

## 1.0.2 (2026-12-16)

**Website folders keep the name you typed, and left-over folders can be cleaned up from Files.**

**Before you update:** nothing to do. Websites you already have keep their folder. If your sites
folder has numbered folders such as `example-com-2` left from earlier deletions, open Files after
the update: they are listed under "Folders without a website", where you can delete them.

- **Fixed: a website created again under the same name got the folder "name-2".** This happened when
  a website was deleted and created again before publishing: the old website still held its folder
  until the publish. Now the new website gets the plain name back once the old folder is removed,
  as long as it still holds only the starter page. A folder you have put files in never moves.
- **Changed: a website's folder has the name you typed.** "uaealhamadi.com" is now the folder
  `uaealhamadi.com`, not `uaealhamadi-com`. Letters of any language, digits, spaces, dots, dashes
  and underscores are kept; other characters become a dash. Websites you already have keep their
  folder.
- **New: Files lists the folders that belong to no website**, with their size and a Delete button.
  They are left over from a website deleted with its files kept (the default before 1.0.1). While
  one has a website's name, a new website with that name gets a number; delete it to free the name.
- **Folder names are kept safe:** never hidden, never `.` or `..`, no slashes, invisible characters
  or right-to-left tricks, and under 200 bytes.
- **README:** Known limitations lists only real limits now; key types, the country database and the
  app guides are described where they belong. Plans for several engines and Docker labels moved to
  a roadmap file.

## 1.0.1 (2026-12-15)

**A deleted website takes its folder with it, and the first upload is version 1.**

### Fixed

- **Fixed: a deleted website's folder stayed in the sites folder.** Deleting a website now deletes
  its files and versions too (a switch, on by default, in both places you can delete a website; the
  website's own page never offered it before). The folder goes when you publish the deletion, not
  at once, because the published website still serves it until then. A website that was never
  published loses it at once. Folders left behind by earlier versions are not touched: remove them
  by hand.
- **The first upload is version 1.** A new website starts with Wabby's starter page. The first
  ZIP you upload or the first Git deploy now takes its place as version 1 and goes live at once,
  instead of becoming version 2 next to it. If you edited the starter page, your edit stays version 1
  and the upload becomes version 2, as before.

## 1.0.0 (2026-12-15)

**Wabby 1.0: data that survives restarts, a cache on disk, a firewall that also checks app answers,
passkeys behind a secure address, and files, versions and Git deploy in one place.**

Nothing to do before you update. The Deployments page is gone: Git deploy is now in each website's
Files tab, and its webhook address stays the same.

### New

- **Nothing is lost on a restart or an update any more.** Before, these lived only in the engine's
  memory:
  - "Where visitors come from" and the top lists on Insights (pages, visitors, browsers, referrers,
    status codes). They are now counted per hour in the statistics database and follow the period
    you choose (1 hour to 90 days). How long they are kept is under Settings, Data retention
    ("Top lists", 30 days by default). The first start fills them from the access log file.
  - The Live view of the access logs: it is filled again from the log file when the engine starts.
  - Automatic bans: a banned address stays banned after a restart until its ban ends.
  - The statistics of the last minute before a stop.
- **Cache on disk, and a Clear cache button.** New page Settings, Cache:
  - Optionally keep cached answers on disk as well as in memory (in the data volume, under
    `cache`). They stay after a restart or an update, and answers larger than 8 MB fit too.
  - Set the disk space, the largest answer to cache, and how long an answer is kept at most
    (7 days by default, up to 30).
  - Clear one address (a host, or a host and the start of a path) or the whole cache. A
    website's actions menu has "Clear cache" when one of its routes caches. Each clear is in the
    audit log.
  - Publishing no longer empties the whole cache: it drops only the answers of websites whose
    configuration (or upstream pool) changed.
  - The route switch is now called "Cache answers".
- **Access log files can be kept for a number of days.** Settings, Data retention has a new
  "Access log files" part: delete files older than a number of days (0, the default, keeps the
  old behaviour), start a new file at a size, and how many files to keep. With a day limit a
  new file starts every day, so old requests really go. The size and file count moved here from
  Engine and network.
- **The firewall also looks at app answers.** Security profiles have a new part, App answers, for
  proxy and PHP routes (files Wabby serves itself are not touched):
  - *Hide the server software* removes `Server`, `X-AspNet-Version`, `X-AspNetMvc-Version` and
    `X-Generator`. No delay.
  - *Hide app error pages* replaces an app's own 500 to 599 answer with Wabby's error answer and the
    same code, so stack traces and SQL errors never reach visitors. No delay.
  - *Check answers for data leaks* (off, monitor or block) runs the Core Rule Set's response rules
    (SQL errors, PHP source, directory listings, Java, IIS and Ruby errors, web shells) over HTML,
    JSON, XML and text answers up to a limit (1 MB by default). Blocked answers become a 502. Answers
    are held until checked, so it is off by default. Streams, WebSockets, downloads, partial and
    non-gzip compressed answers are never held.
  The Strict profile of a new install has the first two on. Existing installs: turn them on under
  Security profiles.
- **A secure address for the console, for passkeys.** Passkeys need a name and HTTPS, and the
  console alone listens on plain HTTP. On the Account page, Passkeys has "Set up a secure address"
  (administrators): give a name that points to the server, choose the certificate, and publish.
  Wabby creates a website of the new type "Wabby console" whose route opens the console itself.
  The engine forwards it over a private socket (`console.sock` next to the control socket), so
  the console still sees the visitor's real address and that HTTPS was used: sign-in lockout,
  sessions and the Secure cookie work as they should. Only administrators can create or change
  such a website. Not yet tried with a real phone or security key.

### Changed

- **Files and versions in one place.** A website's Files tab shows its files, and below them its
  versions (until now "Releases", a tab of its own). Changes to the files are live at once, as before;
  a version is a complete copy of the site you upload as a ZIP, save before a big change, or get from
  Git deploy, and make live or go back to in one step. Old links to `#releases` and `#deploy` open the
  Files tab.
- **The Deployments page is gone.** Git deploy is now a card in each website's Files tab, under
  Versions, since every deploy makes a new version. It works as before.
- **Git deploy webhook checks the branch.** A push to another branch is answered "Ignored" and
  GitHub's test delivery starts nothing. Before, every push started a deployment of the configured
  branch.
- **Statuses with icons.** Every status in the console (HTTPS, state, health, certificates, firewall,
  backups, jobs, notices, users) is now a small coloured tile with its own icon, followed by the words.
  One meaning has one icon and one colour on every page: an open lock is HTTP only, a landmark is the
  Internal CA, an arrow down is a server that is down. Problems also show their words in amber or red.
- **A click on the dark area closes a window or an editor panel.** If you changed something in an
  editor panel and did not save it, it asks "Discard changes?" first (Escape and the close button
  too). With a list open, the first click only closes the list.

### Fixed

- **Fixed: a dropdown list in an editor panel stayed open** after a click elsewhere in the panel
  (for example Kind when editing a redirect). It now closes like it does on the pages.
- **Fixed: a new form could open with values from the last one** you cancelled. Each editor panel
  now starts fresh.
- **Fixed: an update started the engine with no sites.** The saved configuration was checked by
  encoding it again with the new version; a field added since then changed the bytes, the check
  failed, and every website answered "not found" until the console sent the configuration again.
  The check now runs over the bytes as they were saved.

## 0.9.1 (2026-12-15)

**The same icon tiles on every page, and a server that was down comes back after its checks change.**

### Changed

- Every page now uses the same figure tiles and card headings as the Dashboard. Shield overview,
  Insights, Health checks and a website's Overview had tiles with a small grey icon or none; they now
  have the coloured icon tile. Every card with a title has an icon too.
- One meaning, one icon: "Blocked" is the same crossed shield everywhere, and "Data sent" the same
  paper plane.

### Fixed

- Turning off the checks of a server that was down no longer leaves it down. For 30 seconds after a
  change, the old configuration's checks kept running and could mark the server down again, and then
  nothing ever brought it back. Only the live configuration's checks change a server's state now.
- Checking a configuration without publishing it no longer resets what the checks know about a server.

## 0.9.0 (2026-12-15)

**A calmer console, and a header per CDN.** Nothing to do before updating.

- New, Settings, Engine and network: "CDNs with a header of their own". When websites on one server sit behind
  different CDNs, add each CDN with its address ranges and the header it gives the visitor's address in, for
  example `CF-Connecting-IP` for Cloudflare and `CDN-SRC-IP` for CDNetworks. Wabby reads each request with the
  header of the CDN it comes from, and removes the other CDNs' headers before the request reaches your app.
  Your trusted proxy addresses and header keep working as before. Asked for in
  [#7](https://github.com/Fahed-Alhammadi/Wabby/issues/7). Not yet run behind a real CDN.

- Changed, look: the console has a neutral Graphite (dark) and Light theme with the Inter typeface. Your
  Appearance choice (Same as this device, Graphite or Light) is kept.
- Changed, menu: Dashboard, Websites, Access logs and Settings are always at the top. The other pages are in
  folding groups (Hosting, HTTPS, Security, Monitoring, Administration), and any page can be pinned to the top.
  A folded group still shows the page you are on.
- Changed, Settings: one searchable page with four groups. Users and Notification channels opened from Settings
  show a way back to Settings.
- Changed, websites: the page of a website has the tabs Overview, Configuration, Security, Deployment and Logs.
  Editors open as a panel on the right on wide screens.

## 0.8.1 (2026-12-14)

**Allow rules can let your own network past the firewall.** Nothing to do before updating. Afterwards,
edit the allow rules of your own network or VPN and switch on "Also skip the firewall" if the firewall blocks you.

- New, IP rules: "Also skip the firewall" on an allow rule, off by default. Turn it on for addresses you trust,
  such as your own network or VPN, so the firewall no longer blocks your own requests. An allow rule without
  it skips bans, country and bot checks and rate limits, but still goes through the firewall.
- Fixed, IP rules: the page said that every allow rule skips the firewall. It never did; the text now says what
  happens. Existing allow rules keep the firewall until you switch the new option on for them.
- New, IP rules: rules can be changed. Click a row or the pencil; before, a rule could only be deleted.
- Screenshots retaken from 0.8.1.

## 0.8.0 (2026-12-14)

**A profile picture, and first and last name for every console user.** Nothing to do before updating;
afterwards, check your name on the Account page.

- New, Account: a profile picture. Add, change or remove it on the Account page. It shows in the top bar, on
  the Settings card and in the list of users; without one, the initials of the first and last name show.
  The browser cuts the picture to a square of 256 pixels before sending it; Wabby takes PNG or JPEG up to 1 MB
  and encodes it again, which drops everything but the pixels (such as the place a photo was taken). Only the
  user and administrators can open it. Administrators can remove a user's picture.
- Changed, Account and Users: "Name" is now "First name" and "Last name". Names you entered before are split
  at the first space when you update; check them on the Account page. Single sign-on fills both from the
  `given_name` and `family_name` claims. The API still returns `name` (the full name) and still accepts it.
- Screenshots retaken from 0.8.0.

## 0.7.2 (2026-12-14)

**The dashboard tiles no longer draw their graph over the text.** Nothing to do before updating.

- Fixed, Dashboard: the small graph at the foot of the figure tiles lay on top of the line below the figure
  ("no earlier data to compare", the visitors). It is now a row of its own below the text. 0.7.1 fixed this for
  the tiles of Insights and missed the ones of the Dashboard.
- Fixed, charts: the box that follows the pointer stays beside the pointer and above the axis, so it no longer
  covers the times.
- Screenshots retaken from 0.7.2.

## 0.7.1 (2026-12-14)

**The visitor's address behind a CDN, and a new About page.** Nothing to do before updating.

- New setting "Header with the visitor's address" under Settings, Engine and network, next to the trusted proxy
  addresses. For a CDN that gives the address in a header of its own, such as `CF-Connecting-IP` or
  `True-Client-IP`. Empty means `X-Forwarded-For`, as before. The header is believed only from a trusted proxy,
  and from anyone else it is removed before the request reaches your app.
- New guide: [Wabby behind Cloudflare or another CDN](docs/guides/behind-a-cdn.md).
- Not yet run behind a real CDN.
- About: a new layout with the sections Support, Project and Legal. The version is shown without the build
  number, and a click on it copies it. New rows: Source code, What's new, Software license and Third-party
  licenses. The last three open inside the console and need no connection: the changelog, the license and the
  notices of the bundled software are part of the program now.
- Sign-in page: the line "Locked out? Run wabby-console reset-password" is gone. The command still works and
  is described in the README under Everyday use.
- Fixed, Insights: the small graphs in the figure tiles no longer lie on top of the text. A graph sits beside
  the hint when the tile is wide enough and below it when it is not. This showed on phones and on wide screens.
- Fixed, charts: the legend is now a row of its own below the plot. On a narrow screen it used to wrap upward
  and cover the times. A line is still switched off and on by its legend entry, now also with the keyboard.
- Fixed, charts: the last time on the right is no longer cut off, and the box that follows the pointer stays
  inside the chart.
- Changed, Insights: the small graph under "Typical response" now follows the typical (median) time, like the
  figure above it. It used to follow the slow responses.
- Fixed, new website: a pasted address such as `https://example.com/shop` becomes `example.com`. Before, the
  website was refused at the last step. A domain that cannot be right is named at the Address step.
- Fixed, new website: a warning goes away when you correct what it was about. On a phone the steps show as
  "Step 2 of 6".
- Fixed, phones: on a very narrow screen the engine status no longer runs under the search button, and the
  period buttons of Insights scroll, so "90 days" can be reached.
- Screenshots retaken from 0.7.1.

## 0.7.0 (2026-12-14)

**Sign in with a passkey.** Nothing to do before updating.

- Passkeys: sign in to the console with your fingerprint, your face or the PIN of your device instead of the
  password. Add one under your name, Account, Passkeys. The sign-in page then shows "Sign in with a passkey".
  No username is typed, and no two-factor code is asked after it, because the device checks who you are.
- Passkeys work only when the console is opened over HTTPS and by a name (or on `localhost`). Browsers refuse
  them over plain HTTP and for an IP address. The Account page says so where they cannot be used.
- A passkey belongs to the address it was made at. The list shows that address for each one.
- Adding a passkey asks for your password again. An API token cannot add or remove passkeys. Up to 20 per user.
- The password keeps working. Passkeys are an extra way in, not a replacement.
- Changed: `wabby-console reset-password` now also removes the passkeys of that user, as it already turned off
  two-factor sign-in. Add them again after signing in.
- The audit log records each passkey that is added, renamed or removed, and each sign-in with one.
- Tested with an authenticator in software and in Chrome with its test authenticator. Not yet tried with a
  phone or a security key.

Also in this release, outside the container:

- Website: a new design in the look of the console, with its typefaces (Plus Jakarta Sans, JetBrains Mono) and the
  pages Serve, Route and Protect. It now shows the one-window certificate request and the upstream health.
- Screenshots: all retaken from 0.7.0, with a new one of the passkeys. `tests/screenshots/run.sh` now retakes them
  in one step.
- README: the status says the current version, and Everyday use explains the certificate window and the profile dropdown.
- Fixed: the website's "Page not found" page loaded without its style, and its link home did not work.
- Fixed: NOTICE listed the Inter typeface. The console and the website use Plus Jakarta Sans and JetBrains Mono.

## 0.6.0 (2026-12-14)

**A certificate is requested in one window, and the console is easier to read.** Nothing to do before updating.

- Certificates: "Request certificate" now asks for everything in one window. The domains, who issues it, how the
  domain is checked, the DNS provider (add one without leaving the window), and, the first time only, the contact
  email and the Let's Encrypt terms. The progress and the result show in the same window. No trip to Settings or
  to DNS providers first.
- The same goes for a website: its HTTPS step lets you add a DNS provider and fill in the Let's Encrypt account
  in place. A wildcard chooses the DNS method by itself.
- The menu has an "HTTPS" group: Certificates, DNS providers, Internal CA and the Let's Encrypt account. The
  account is no longer a row in Settings; its old address leads to the new page. Rate limits, Bots and Countries
  are tabs of "Security profiles". The menu went from 28 entries to 26, and the search (Ctrl or Cmd + K) still
  finds every page.
- Websites: the Security profile column is a list you change in place, so several websites can get a profile in
  a row and be published together.
- Dashboard: a "Needs your attention" list on top (an upstream that is down, a failed or expiring certificate, a
  website without a security profile, a certificate that waits for the Let's Encrypt account), and a card with
  the countries visitors come from.
- Countries show with their flag in the access log, security events, Shield overview, Insights and the dashboard.
  The flags are drawings that come with Wabby (no emoji, nothing loaded from the internet). An unknown country
  shows a globe. Countries in a security profile are picked from a list with flags instead of typed as codes.
- Every list of choices is a dropdown in Wabby's own look, with a search box when the list is long. Lists of
  values (domains, addresses, paths) are entered as chips: type, then Enter or a comma, or paste a whole list.
- Charts: clearer tooltips with totals, softer grid, small trend lines in the figure tiles, and a period switch
  instead of a list on Insights and Shield overview.
- Fixed: the number in the middle of the ring charts was missing.
- A person with the Operator role can see whether the Let's Encrypt account is set, but not the email address.

## 0.5.0 (2026-12-13)

**A country database comes with Wabby. Nothing to upload.** Nothing to do before updating.

- The image carries the free DB-IP "IP to Country Lite" database (Creative Commons Attribution 4.0), in the release
  of the month the image was built. Each Wabby update brings a newer one. Lookups happen on your server.
- Country lookup itself is still a switch: Protect, Countries, "Switch country lookup on", then publish.
- You can still upload your own `.mmdb` database (for example MaxMind GeoLite2 Country). It replaces the built-in
  one. Remove it to go back.
- Fixed: an uploaded database was lost when the container was created again, for example on every update. It is
  now kept in the data volume.
- While the built-in database is in use, the console shows the link "IP Geolocation by DB-IP" at the foot of its
  pages. The license of the database asks for it.
- The free edition is less accurate than a paid one. Treat a country as a hint.

## 0.4.0 (2026-12-13)

**The old ports 8080 and 8443 are closed. Wabby listens on 80 and 443 only.**

**Before you update:** open your `docker-compose.yaml` and look at the `ports` lines. If they read `"80:8080"`,
`"443:8443"` or `"443:8443/udp"` (a file from before 0.2.7), change them to `"80:80"`, `"443:443"` and
`"443:443/udp"`. If you do not, your websites stop answering after the update. A file that already reads `"80:80"`
and `"443:443"` needs nothing.

- Inside the container the engine no longer listens on 8080 and 8443. Health checks, Listeners shows one HTTP and
  one HTTPS address.
- Where a container may not open ports below 1024 (host networking, some other runtimes) the engine used to fall
  back to the old ports. Now set `WABBY_HTTP_ADDR=:8080` and `WABBY_HTTPS_ADDR=:8443` in `.env` yourself.

## 0.3.2 (2026-12-13)

**Upstreams no longer read as up when the app is not running.**

- Fixed: a pool without a health check was always shown as up, because nothing ever checked it. Wabby now opens a
  connection to each server of such a pool every 10 seconds. A server that refuses it is shown as down, gets no
  visitors, and a notification for "upstream down" is sent if you have one set up. It is back in use after the
  first connection that works.
- Changed: while every server of a pool is down, visitors get 503 at once. Before, Wabby tried the server on each
  request and answered 502.
- A pool has a new choice, "How Wabby checks the servers": open a connection (the default), request a page (the
  health check as before), or do not check. With checks off the lists say "Not checked" instead of "Up".
- Fixed: Files listed every website, also those that only pass requests to an app and have no folder. It now lists
  the websites that serve files or take them from a Git repository.

## 0.3.1 (2026-12-13)

**A new look for the console.** Nothing to do before updating.

- New design in light and dark: a navy menu, roomier panels, the Plus Jakarta Sans typeface (bundled, nothing is
  loaded from the internet) and JetBrains Mono for domains and addresses.
- **Search**: press Ctrl+K (Cmd+K on a Mac) or use the Search box at the top to jump to any page or website by name.
- Unpublished changes show as a bar under the header with the "Review & publish" button, so it is clear that
  nothing is live yet.
- Dashboard: the six figures are colour-coded tiles in the order a request meets them, and each opens its page.
- Websites: a new **Security profile** column shows which profile protects each website, and warns when a website
  has none. The search finds websites by profile name too.
- The groups of the menu can be folded away. The choice is kept in the browser.
- The sign-in page has a new layout. Fixed: a text field showed two focus rings at once.

## 0.3.0 (2026-12-13)

**Website defaults: set the HTTPS rules and the error page once, for every website.** Nothing to do before
updating: every website behaves as it did.

- New page **Settings, Website defaults**: "Send visitors from HTTP to HTTPS", HSTS and the error page (short text,
  Wabby page or your own HTML). Every website follows it. A change goes to the draft and is live when you publish.
- Each website can make its own choice: "Set for this website" on its HTTPS tab, and the error page on its Settings
  tab. Including subdomains and the browser preload list stay per website.
- After the update the defaults are what websites started with before (redirect on, HSTS off, short text). A
  website with these values now follows the defaults; a website with other values keeps them as its own choice.
- The error page is now used for every error Wabby answers itself, not only 502, 503 and 504: also 404 (nothing
  is served at the address), refused requests (403, 429) and host names no website has. Programs that ask for JSON
  still get the short text. A static website's own 404 file still comes first.
- Error pages are part of the configuration and never files of a website. Wabby also removes the folder of a
  website that serves no files (it only passes requests on) when the folder holds nothing but the starter page an
  earlier version put there. A folder with anything else in it is not touched.
- **Removed: "Import from another proxy"** (Nginx Proxy Manager, Traefik, Caddy) and its API (`/import/preview`,
  `/import/apply`). Export and import of Wabby's own configuration are unchanged.
- API: a website has a new field `own` (`https`, `errorPage`). A website sent without it follows the defaults
  where it has the starting values. Send `"own": {"https": true}` to make the values in `tls` count.

## 0.2.8 (2026-12-13)

**Old CBC cipher suites are off.**

- TLS 1.2 visitors now get AES-GCM or ChaCha20 only. The two CBC suites that SSL Labs marks as weak are gone.
  Very old clients that know nothing else (Safari 8 and older, from 2015 and before) can no longer connect.

## 0.2.7 (2026-12-13)

**The port lines are now the usual `"80:80"` and `"443:443"`.** Nothing to do before updating: your compose file
keeps working as it is.

- Inside the container Wabby listens on 80 and 443 (and UDP 443 for HTTP/3). The example compose file maps
  `"80:80"`, `"443:443"` and `"443:443/udp"`.
- It still listens on 8080 and 8443, so a compose file with `"80:8080"` and `"443:8443"` works after the update.
  Change the lines when you like.
- No extra permission is needed: Docker lets a container open ports below 1024. Where a runtime does not, Wabby
  says so in its log and serves on 8080 and 8443 as before.

## 0.2.6 (2026-12-13)

**Website folders carry the website's name, a whole folder can be uploaded, and the console works behind Wabby itself.** Nothing to do before updating.

- **A new website's folder is named after it** (`sites/my-blog`, not a random id), so you can find it on the
  server. The Files tab shows the name. It stays the same when you rename the website. Websites you already
  have keep their folder.
- **Upload folder:** the Files tab can upload a whole folder with everything inside it, keeping its structure.
- **The console works behind Wabby itself.** A website that leads to Wabby's own console no longer has its
  saves refused by the firewall of its security profile: the firewall is off for that website, the rest of the
  profile (rate limits, bots, countries, bans) still applies, and publishing says so. To get it, update and
  publish once from the console's own port.
- **A reverse proxy has no file tabs.** A website that only passes requests on no longer shows Files, Releases
  and Git deploy, and no folder is made for it. They appear when you add a route that serves files.

## 0.2.5 (2026-12-13)

**The firewall no longer breaks apps that use more than GET and POST.** Nothing to do before updating.

- **Fixed: a security profile refused PUT, PATCH and DELETE** ("Method is not allowed by policy"), and with them
  most apps that have an API, and WebDAV, CalDAV and CardDAV (Nextcloud and the like). These methods now pass;
  what they carry is still inspected.
- **Fixed: uploads and calendar entries were read as forms.** A body that is not a form, XML or JSON is no longer
  split into "fields", which set off rules meant for forms.
- More body types are accepted: JSON patch formats, plain text, calendar and contact entries, binary uploads.
- The console now says when a proxy or firewall in front of it refused a request, instead of "The console
  answered 403".
- README: how to put the console behind Wabby itself.

## 0.2.4 (2026-12-13)

**Fixes found on a real server.** Nothing to do before updating.

- **A new website uses a certificate you already have.** If a valid certificate under Certificates covers the
  website's names (for example a wildcard), the wizard chooses it and requests nothing new. The choice
  "My own certificate" is now called "An existing certificate", and the form says which one will be used.
- **Fixed: the "…" menu of a row showed nothing in a short list.** With one or two rows the table cut the
  menu off, so actions such as "Try again now" on a certificate could not be reached. The menu is now drawn on
  top of the page, and opens upwards near the bottom of the window.
- Fixed a timing fault in the certificate code: a request that had just started could read the list of names
  while it was being updated. Found by the race detector in CI; no wrong certificate was seen.
- Documentation: issuing from Let's Encrypt through DNS-01 at Cloudflare is now confirmed on a real server.

## 0.2.3 (2026-12-13)

**Small fixes and more tests.** Nothing to do before updating.

- **Addresses show the right port.** If you map other host ports than 80 and 443, set `WABBY_PUBLIC_HTTP_PORT` and
  `WABBY_PUBLIC_HTTPS_PORT`; the wizard's review step and the "Open" button then use them.
- **Audit log:** the Area filter now matches whole groups and covers every kind of entry (redirects, TCP / UDP,
  DNS providers, sign-in protection, deployments, notification channels were missing).
- **Phones:** the header no longer shows the collapse button next to the menu button.
- **Git deploy:** a link stored in the repository is left out of the release. Before, it became a small text file
  holding the link's target.
- New automated tests: browser tests of the console, the command line tool against a real console, Git deploy
  against a local Git server, and the alerts.

## 0.2.2 (2026-12-13)

**Docker secrets.** Nothing to do before updating.

- `WABBY_ADMIN_PASSWORD_FILE` and `WABBY_ADMIN_USERNAME_FILE` read the value from a file such as `/run/secrets/…`.
  The container reads the file before switching to `PUID`, so a secret only root can read works; a file only the
  `PUID` user can read works too. Setting a variable and its `_FILE` together is refused.

## 0.2.1 (2026-12-13)

**Library updates for security advisories.** Nothing to do before updating.

- go-jose 4.1.6, gRPC 1.83.2 and OpenTelemetry 1.47.0 (Go), and ECharts 6.1.0 (web interface). Each fixes a published
  advisory in the older version.
- The project now checks its dependencies for advisories on every change and once a week.

## 0.2.0 (2026-12-13)

**More DNS services, a choice of key type, a cache, maintenance mode.** Nothing to do before updating.

- **30 DNS services for wildcard certificates** (DNS-01): Cloudflare, Amazon Route 53, Azure DNS, Google Cloud DNS,
  DigitalOcean, Hetzner, GoDaddy, Namecheap, OVH, Porkbun and more, plus RFC 2136 and your own HTTP hook. None of
  them has been run against the real service yet.
- **Key type per certificate:** ECDSA P-256 (default) or P-384, RSA 2048, 3072 or 4096. Changing it on a website
  requests a new certificate.
- **Response cache for proxied sites**, switched on per route. It follows `Cache-Control`, never keeps answers that
  set a cookie, are marked private or belong to a signed-in request, and is emptied on every publish. The memory
  limit is under Settings → Engine and network (64 MB by default).
- **Maintenance mode per website**, with your message and a list of addresses that still get in.
- **A page when the app is down.** Browsers get a page instead of a line of text for 502, 503 and 504: the built-in
  one or your own HTML. Websites that do not turn it on answer as before.
- **HSTS preload switch.** It is refused unless subdomains are included and the period is a year or more.
- **Guide:** [putting common apps behind Wabby](docs/guides/apps.md).
- The image is built on Alpine 3.25; the web interface is built with Node 26.

## 0.1.1 (2026-12-13)

**Fixes.** Nothing to do before updating.

- The engine could crash at shutdown when a request was logged while the access log was closing.
- The image build no longer depends on corepack, which newer Node images do not include.

## 0.1.0 (2026-12-13)

**First release.** Web server, reverse proxy, automatic HTTPS, firewall and the web console in one container.
See the [README](README.md) for what it does and [the implementation status](docs/IMPLEMENTATION_STATUS.md) for
what has been tested.
