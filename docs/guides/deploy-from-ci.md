# Deploy a site that needs a build

Wabby serves files that are ready. It never runs `npm install`, a build tool or any script from a
repository. Those tools run every package's install scripts, and inside Wabby they would run next to
the firewall, the certificates and the master key. So the build runs in CI, and the result comes to
Wabby in one of three ways.

The Deployments page has a **Built by CI** card that writes the GitHub Actions workflow for you:
pick the website, the build command and the folder, and copy it to `.github/workflows/wabby.yml`.

## 1. Upload with an API token (recommended)

The workflow builds the site, puts the built folder in a ZIP file and sends it to Wabby. Wabby makes
a new release and, with `activate=1`, makes it live.

1. In Wabby: Settings, API tokens. Create a token with the **Operator** role and an expiry. The account
   that creates it must be allowed to manage files.
2. In GitHub: the repository's Settings, Secrets and variables, Actions. Add the secret `WABBY_TOKEN`.
3. Commit the workflow from the Built by CI card.

The request it sends:

```bash
curl --fail-with-body -sS -X POST \
  -H "Authorization: Bearer $WABBY_TOKEN" \
  -H "Content-Type: application/zip" \
  --data-binary @site.zip \
  "https://wabby.example.com/api/v1/sites/SITE_ID/releases?activate=1&note=Commit%20abc1234"
```

Leave out `activate=1` to review each release first and make it live under Releases.

The runner must reach the console over HTTPS. If the console has no name with HTTPS yet, create one
first: Account, Passkeys, **Set up a secure address**. Never send a token to `http://`.
If the console is only on your own network, use a self-hosted runner there, or way 2 with
"Deploy now" by hand.

## 2. Push the built site to a deploy branch

The workflow builds the site and force-pushes only the built files to the branch `wabby-deploy`.
Wabby's Git deploy fetches that branch.

1. Commit the workflow from the Built by CI card (it needs `contents: write`).
2. On the website: Git deploy. Repository address, branch `wabby-deploy`, folder empty.
3. Add the webhook shown there to the repository.

Wabby starts a deployment only for a push to the branch it deploys. The push to `main` that starts the
build is answered with "Ignored", and GitHub's test delivery (ping) starts nothing.

## 3. Download a ZIP from an address

On the website's Releases tab, **Download a ZIP** takes an HTTPS address, for example a file attached to
a GitHub Release. Through the API:

```bash
curl -X POST -H "Authorization: Bearer $WABBY_TOKEN" -H "Content-Type: application/json" \
  -d '{"url": "https://github.com/you/site/releases/download/v1.0/site.zip", "activate": true}' \
  "https://wabby.example.com/api/v1/sites/SITE_ID/releases"
```

The answer is a job; the download runs in the background and shows under Deployments, Recent deploys.

- Only HTTPS. Redirects must stay on HTTPS (GitHub sends downloads on to its storage service).
- Addresses on the Wabby machine itself and link-local addresses (such as cloud metadata services)
  are refused. Addresses on your private network are allowed.
- The file may not be larger than the upload limit (Settings, Files).
- For a private GitHub repository, give a token and use the asset's API address
  (`https://api.github.com/repos/OWNER/REPO/releases/assets/ASSET_ID`). The token is used for this
  one download and not kept. It is sent only to the first host, never to the host a redirect leads to.

## What was tested

- Way 1: run from the generated workflow's commands against a local Wabby, through a console website
  with HTTPS (the Go test `TestReleaseFromCI` covers it too).
- Way 2: the webhook branch check is covered by `TestGitDeploy`. The workflow itself has not been run
  on GitHub yet.
- Way 3: `TestReleaseFromCI` with a local HTTPS server: redirect, token, size limit, refused addresses.
  Not yet tried with a real GitHub Release.
