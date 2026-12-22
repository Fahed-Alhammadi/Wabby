# One sign-in for all your apps

Wabby can put its own sign-in page in front of your websites: people sign in once, with a passkey or with a password
and a two-factor code, and then open every app you allow them. You need no Authelia or Authentik for this.

## Set it up

Everything is on one page: **Security, Sign-in protection**.

1. **Where should people sign in?** Give the page a name of its own, such as `auth.example.com`. Wabby looks it up and says
   whether it leads to your server; if not, the DNS entry is missing or misspelt. Pick a name that can stay: passkeys
   belong to it. If you have a certificate that covers the name, it is used.
2. **Which websites should ask for it?** Tick one or two. The websites need HTTPS in Wabby. Then set up and publish.
3. **Your own sign-in.** You were added by yourself, but your login for the console does not work there. Click "Make my link",
   open the link, and choose a passkey or a password.
4. **Others.** Add each person and send them their link. It works once, for 72 hours. Groups, such as Family, let you allow
   several people at once. None of these people can open the Wabby console.
5. **Who can open what.** Next to each website, choose everyone, everybody who signs in, a group, or single people, and publish.

Behind each choice is an access policy, one per website, which Wabby makes and removes by itself. You find it under
**Advanced**, together with what the simple page does not offer. A policy you change there by hand is yours: Wabby does not
touch it again.

A policy can also be on a single route. For example, Family on the website and Admins on the route `/admin`. Wabby refuses
other spellings of such a path (`//admin`, `/ADMIN`), because some apps read them as the same page. An app that shows
its admin pages under more than one path needs a policy on each.

## Phone apps, scripts and other things without a browser

They cannot show a sign-in page, so they get the answer 401. Two ways out:

- **Paths without a sign-in**, under "Choose people…" next to the website, for example `/api`, if the app checks an API key there itself. Everything
  below the path is open to the internet, so list only what the app protects.
- A second website with another name for the phone app, with an IP rule or a VPN in front of it. Wabby warns at publishing
  that the same app can be reached without a sign-in, so that this is never an accident.

## Telling the app who signed in

The app gets `Remote-User` (the username), `Remote-Name`, `Remote-Email` and `Remote-Groups` (names, separated by
commas). Many apps can take these as their own sign-in; look for "proxy authentication", "trusted header" or "external
authentication" in their documentation. Wabby removes the same headers from what visitors send. The app must be
reachable only through Wabby: whoever reaches it directly can write any name into these headers.

If an app has no such setting, people sign in twice, or you switch the app's own sign-in off when only Wabby leads to it.

## Good to know

- **Lost phone or forgotten password:** make a new link in the menu next to the person. When it is used, the old password, codes
  and passkeys stop working.
- **Taking access away** counts at once: change the groups, disable the person, or sign them out everywhere. A video or
  live connection that is already running goes on until it is opened again.
- **How long:** a sign-in lasts 30 days, or 7 days without use. Both are on the tab Settings.
- **Wabby's console is away** (an update, a restart): signed-in people go on. New sign-ins wait.
- **A CDN in front:** everything behind the sign-in page is marked `private`, also what the app calls public, so that a CDN
  does not keep it. Do not set a CDN to "cache everything" for these websites.
- **Backups and exports:** people, groups and their passkeys are in a backup, not in an exported configuration. After an
  import on a new installation, add the groups and choose them in the policies again.
- **A new phone:** people move their codes themselves, under Account. A recovery code works in place of the old phone.
- **The same app under two names:** Wabby sees that two websites lead to the same app when both pools use the same name or
  the same address. A name in one and its IP address in the other are not recognised.
- **Apps that call each other** in the browser: if an app stops working behind the page, look for 403 answers in the
  access log. "Other addresses may write to this app" in the policy allows it.
- **A restored backup** signs everybody out.
