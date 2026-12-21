# Console redesign: review and plan

> **History, kept for reference (21 December 2026).** Step 1 was released in 0.6.0. The "Bold" look it describes
> was replaced in 0.9.0 by the Graphite and Light themes with Inter. Steps 2 to 4 were never started and are not a
> plan: they are ideas, and some no longer fit the current console (the website page has had Overview,
> Configuration, Security, Files and Logs tabs since 0.9.0). The console today is described by the code
> (`web/src/app.css`, `web/src/ui.tsx`, `web/src/shell.tsx`) and the screenshots in `screenshots/web`.

Written 14 December 2026, after a review of every page of the console on a local run with sample data.
Branch `console-redesign`, not committed, not released. Step 1 below is built and tested. Steps 2 to 5 are
proposals.

**Update, 15 December 2026 (0.9.0):** the "Bold" look described below was replaced by a neutral Graphite (dark)
and Light theme with the Inter typeface, a menu of folding groups (Hosting, HTTPS, Security, Monitoring,
Administration) with pins, and one searchable Settings page (pull request #8). The flows below are unchanged.
Where this document says "same colours, type and radii", read it as the state before 0.9.0.

## What the review found

The look chosen on 13 December ("Bold": navy menu, Plus Jakarta Sans, colour tiles) holds up. The weak side was
how tasks flow, not how pages look.

| # | Finding | Where |
|---|---------|-------|
| 1 | One task was spread over three places. A first certificate needed Settings (email, terms), then DNS providers, then Certificates. Nothing on Certificates said that the account was missing; the request just failed later. | Certificates, Settings, DNS providers |
| 2 | The menu had 28 entries. Three of them (Bots, Rate limits, Countries) showed one part of the security profiles again. | Menu, Protect |
| 3 | Lists of choices were the browser's own select boxes. They looked different on every system and could not be searched (30 DNS services, about 250 countries). | Every form |
| 4 | Lists of values were plain text areas, one value per line. Countries were typed as two-letter codes. | Domains, IP rules, profiles |
| 5 | Countries showed as bare codes ("AE") in the log and the events. | Logs, events, Shield, Insights |
| 6 | The dashboard showed figures, but not what needs a person. A down upstream was one number among six. | Dashboard |
| 7 | Charts were plain: default tooltip, hard grid, and the number in the middle of the ring charts was missing (a bug). | Dashboard, Insights, Shield |

## Principles used

1. **A task is finished where it starts.** If a form needs something that lives elsewhere, the form offers it in
   place. No "go to Settings first".
2. **Ask late, ask once.** The Let's Encrypt account is asked for at the first request, then never again.
3. **The system chooses when there is no choice.** A wildcard selects the DNS method. A single DNS provider is
   selected by itself.
4. **Say what will happen before it happens.** The request window ends with one sentence: what is requested,
   from whom, proven how.
5. **Pages that belong together are tabs of one page**, not menu entries.
6. **A country is a flag and a name, never a flag alone.** Unknown shows a globe.
7. **No new look.** Same colours, type and radii. New components follow the existing tokens.

## Step 1: built on this branch

**Certificates in one window**
- `Request certificate`: domains (chips), who issues it, how the domain is checked, DNS provider with "Add" in
  place, the Let's Encrypt account the first time, a one-sentence summary, then progress and result in the
  same window.
- The website wizard and a website's HTTPS tab use the same pieces.
- Certificates, DNS providers, Internal CA and Let's Encrypt account are the menu group "HTTPS" (Fahed asked on
  14 December, after seeing them as tabs). The account is no longer in Settings.
- Websites: the Security profile column is a dropdown, changed in place and published with the draft.
- The Certificates page asks for the account only when something waits for it. The list shows why a
  certificate failed, in the row.
- New API: `GET` and `PUT /certificates/account`. An operator sees whether the account is set, not the email.

**Components** (`web/src/pick.tsx`, used through `web/src/ui.tsx`)
- `Dropdown`: replaces every select box. Keyboard, type-ahead, search above 8 entries.
- `TagInput`: values as chips; paste a list; what is typed counts without pressing Enter.
- `Segmented`: period switches and list filters.
- `Flag`, `Country`, `CountryField`: 3x2 SVG flags from `country-flag-icons` (MIT), loaded once as their own
  file (about 49 kB compressed), only when a page shows a country.

**Pages**
- Dashboard: "Needs your attention", trend lines in the tiles, countries card, ring chart with its own legend.
- Insights and Shield overview: period switch, trend lines, flags, ring chart fixed.
- Access log and security events: flag before the address, country name in the details.
- Menu: 28 entries down to 26. All addresses still work; search finds every page.

**Checked**
- `make lint`, `make test` (Go, race detector) and `make web-test` (13 browser tests, one new) pass.
- Every page seen in the dark theme, the main pages in the light theme and at phone width.
- Not run: a real Let's Encrypt request from the new window. It was run up to the point of sending.

## Step 2: proposed next, small

- Website page: put Domains, HTTPS and Security on one "Settings" tab with sections. Today each is a tab with
  its own Save.
- New website wizard: show the review as the sentence "Wabby will serve … at … with a certificate from …".
- Upstreams: show the last check result and its time in the row, and a "Check now" button.
- Empty pages: each one gets one sentence on what the page is for and one button for the first step.
- Tables: remember sorting and page size per table in the browser.

## Step 3: proposed, medium

- A first-run checklist on the dashboard (first website, HTTPS, security profile, backup, notification),
  which goes away when done.
- Security profile editor as a page instead of a window, with a plain-words summary of what the profile does.
- Access log: click a value (address, path, status) to filter by it. Save a filter.
- One "Test" button per notification channel and per DNS provider (today a provider is tested only by the first
  request).

## Step 4: proposed, larger

- A map of the request path for one website: listener, website, route, profile, upstream, with the live state
  of each part. You rejected a decorative version of this on 13 December; this one would be a working view
  with real state, on the website page only.
- Country view on Insights over a chosen period. Needs the engine to count countries per hour; today countries
  exist only in the recent sample and in security events.
- Accessibility audit with a tool (axe) and fixes. Labels, focus and keyboard reach are built in but were never
  audited.

## Step 5: before a release

- Done 14 December: `screenshots/web` and `Website/assets` retaken from the demo after the design was accepted.
- README and website text where they name menu paths.
- One real Let's Encrypt request from the new window, HTTP-01 and DNS-01, then update
  `docs/IMPLEMENTATION_STATUS.md`.

## Decisions that are yours

1. **The menu.** Decided 14 December: an "HTTPS" group with four entries. Bots, Rate limits and Countries are still tabs. Say so if you want
   the old menu back; it is one list in `web/src/shell.tsx`.
2. **Flags.** They follow ISO country codes as the library draws them. Disputed territories show the flag of
   their ISO code. The name always stands next to the flag.
3. **Version.** This is a visible change. It fits 0.6.0.
