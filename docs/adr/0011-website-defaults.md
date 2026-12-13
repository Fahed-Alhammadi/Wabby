# 0011: Website defaults, and a website's own choice

Date: 2026-12-13

## Decision

Three things are set once under Settings, Website defaults, and every website follows them: the HTTP to HTTPS
redirect, HSTS (on or off, and for how long), and the error page (short text, Wabby page, or the administrator's
own HTML). A website can make its own choice for the HTTPS rules and for the error page.

The defaults are part of the engine settings, so they are in the draft, in every revision and in a rollback. A
website records what it decides for itself in `own` (`https`, `errorPage`). The console fills the defaults in when
it compiles the configuration: the engine receives finished websites and knows nothing about defaults. The one
exception is the error page for requests that belong to no website, which the engine gets as a global option.

Error pages are never files. The Wabby page is built into the engine and an own page is HTML in the configuration.
The page is used for every error the engine answers itself.

## Why

Fahed asked for it: he had to turn HSTS on website by website, and a folder with a starter page under the sites
folder for websites that only pass requests on made it hard to see which folders were real deployed websites.

## Approaches considered

1. **Fill in at compile time (chosen).** No change to the engine's configuration model, the published snapshot
   shows what each website really does, and validation stays in one place.
2. **Let the engine inherit.** The snapshot would carry the defaults and each website a "follow" flag. More code in
   the part that faces the internet, and the same rule in two programs.
3. **Copy the defaults into every website when they change.** Simple, but a website's own choice would be
   overwritten, or need the same `own` flag anyway.

## Updating from an older version

A website saved before 0.3.0 has no `own`. It follows the defaults where it has the values every website started
with (redirect on, HSTS off, short text) and keeps its own choice where it differs. The defaults start with the
same values, so an update changes nothing. `own` is written down at the website's first save.

"Include subdomains" and "preload" are not defaults: on a root domain they reach names Wabby does not serve.

## Given up

- A website sent through the API without `own` and with the starting values follows the defaults, even if the
  sender meant those values. It has to send `"own": {"https": true}`.
- The folder of a website that serves no files is removed when it holds only the untouched starter page. This is
  checked by content; a folder with any other file, a second release or a Git connection stays.
