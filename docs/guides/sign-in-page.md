# One sign-in for all your apps

Wabby can put its own sign-in page in front of your websites: people sign in once, with a passkey or with a password
and a two-factor code, and then open every app you allow them. You need no Authelia or Authentik for this.

## Set it up

1. **Security, Sign-in protection, Sign-in page.** Choose a name of its own, such as `login.example.com`, and point it
   at your server first. Create the page and publish. Pick a name that can stay: passkeys belong to it.
2. **Groups.** Add the ones you need, for example Family and Admins.
3. **Visitors.** Add each person and send them the link you get. It works once, for 72 hours. With it they choose a
   passkey or a password. Visitors have no access to the Wabby console. "Add myself" makes one for you.
4. **Policies, New policy.** Choose the kind "Wabby sign-in page" and who may pass.
5. Open the website, tab **Security**, choose the policy, and publish. The website needs HTTPS in Wabby.

A policy can also be on a single route. For example, Family on the website and Admins on the route `/admin`. Wabby refuses
other spellings of such a path (`//admin`, `/ADMIN`), because some apps read them as the same page. An app that shows
its admin pages under more than one path needs a policy on each.

## Phone apps, scripts and other things without a browser

They cannot show a sign-in page, so they get the answer 401. Two ways out:

- **Paths without a sign-in** in the policy, for example `/api`, if the app checks an API key there itself. Everything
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

- **Lost phone or forgotten password:** make a new link on the Visitors page. When it is used, the old password, codes
  and passkeys stop working.
- **Taking access away** counts at once: change the groups, disable the visitor, or sign them out everywhere. A video or
  live connection that is already running goes on until it is opened again.
- **How long:** a sign-in lasts 30 days, or 7 days without use. Both are on the page Sign-in page.
- **Wabby's console is away** (an update, a restart): signed-in people go on. New sign-ins wait.
- **A CDN in front:** everything behind the sign-in page is marked `private`, also what the app calls public, so that a CDN
  does not keep it. Do not set a CDN
  to "cache everything" for these websites.
- **Backups and exports:** visitors, groups and their passkeys are in a backup, not in an exported configuration. After an
  import on a new installation, add the groups and choose them in the policies again.
- **A new phone:** visitors move their codes themselves, under Account. A recovery code works in place of the old phone.
- **The same app under two names:** Wabby sees that two websites lead to the same app when both pools use the same name or
  the same address. A name in one and its IP address in the other are not recognised.
- **Apps that call each other** in the browser: if an app stops working behind the page, look for 403 answers in the
  access log. "Other addresses may write to this app" in the policy allows it.
- **A restored backup** signs every visitor out.
