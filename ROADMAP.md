# Roadmap

Ideas for Wabby after 1.0. None of them has a date, and none is a promise. The order is a rough guess
at what comes first. To ask for something, or to say which of these you need, open an
[issue](https://github.com/Fahed-Alhammadi/Wabby/issues).

What Wabby does today is in the [README](README.md); what changed in each version is in the
[changelog](CHANGELOG.md).

## Several engines

Today one Wabby runs on one server: one engine serves the websites, one console manages it.

- **More than one engine for one configuration.** Several servers that serve the same websites, so
  one can go down or be updated while the others keep serving. The console would publish to all of
  them and show each one's health.
- **Shared state between engines.** Bans, rate limits and the response cache are kept per engine
  today. With several engines they would need to be shared, or a visitor could get around a limit
  by reaching another server.
- **Certificates once for all engines.** One engine requests and renews a certificate, and the
  others receive it.

## Finding apps by themselves

- **Docker labels.** A container started with labels such as `wabby.domain=app.example.com` gets a
  website without opening the console, as some other proxies do.
- **Kubernetes.** Wabby as an ingress controller that reads Ingress resources.

## Not planned

This was looked at and left out on purpose:

- **Running a build inside Wabby** (`npm install`, `npm run build`). It would run other people's
  code next to your certificates and passwords. Build elsewhere, then upload a ZIP or use Git
  deploy with the built folder.
