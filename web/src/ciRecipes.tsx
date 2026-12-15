import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { GitBranch, Upload, Workflow } from 'lucide-react'
import type { Res, Site } from './api'
import { useConsoleSite } from './consoleAddress'
import { Segmented } from './pick'
import { Card, Code, CopyButton, Notice, SelectField, TextField } from './ui'

// Wabby copies files that are ready to serve; it never runs a build. Build tools run any
// package's install scripts, and here they would run next to the firewall and the master key.
// So the build happens in CI, and the result comes to Wabby in one of two ways.

type Way = 'upload' | 'branch'

export const usesFiles = (s: Res<Site>) => s.data.routes.some((r) => r.action.static?.root?.startsWith('@managed') || r.action.fastcgi?.root?.startsWith('@managed'))

function setupSteps(build: string): string {
  const steps: string[] = []
  if (/\bpnpm\b/.test(build)) steps.push('      - uses: pnpm/action-setup@v4')
  if (/\b(npm|npx|pnpm|yarn)\b/.test(build)) steps.push('      - uses: actions/setup-node@v5\n        with:\n          node-version: 24')
  return steps.length ? steps.join('\n') + '\n' : ''
}

export function workflowFor(way: Way, o: { build: string; folder: string; consoleURL: string; siteId: string }) {
  const folder = o.folder.replace(/^\.?\/+|\/+$/g, '') || '.'
  const head = `name: Deploy to Wabby
on:
  push:
    branches: [main]
  workflow_dispatch:
permissions:
  contents: ${way === 'branch' ? 'write' : 'read'}
jobs:
  deploy:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    steps:
      - uses: actions/checkout@v5
        with:
          persist-credentials: false
${setupSteps(o.build)}      - name: Build
        run: ${o.build.trim() || 'echo "nothing to build"'}
`
  if (way === 'upload') {
    return head + `      - name: Send the site to Wabby
        env:
          WABBY_TOKEN: \${{ secrets.WABBY_TOKEN }}
        run: |
          (cd ${folder} && zip -qr "$RUNNER_TEMP/site.zip" .)
          curl --fail-with-body -sS -X POST \\
            -H "Authorization: Bearer $WABBY_TOKEN" \\
            -H "Content-Type: application/zip" \\
            --data-binary "@$RUNNER_TEMP/site.zip" \\
            "${o.consoleURL}/api/v1/sites/${o.siteId}/releases?activate=1&note=Commit%20\${GITHUB_SHA::7}"
`
  }
  return head + `      - name: Push the built site to the wabby-deploy branch
        env:
          GH_TOKEN: \${{ github.token }}
        run: |
          cd ${folder}
          git init -q -b wabby-deploy
          git add -A
          git -c user.name="github-actions[bot]" -c user.email="41898282+github-actions[bot]@users.noreply.github.com" commit -qm "Build of \${GITHUB_SHA::7}"
          git push -qf "https://x-access-token:\${GH_TOKEN}@github.com/\${GITHUB_REPOSITORY}.git" HEAD:wabby-deploy
`
}

export function BuiltByCI({ sites }: { sites: Res<Site>[] }) {
  const choices = sites.filter(usesFiles)
  const [siteId, setSiteId] = useState('')
  const [way, setWay] = useState<Way>('upload')
  const [build, setBuild] = useState('npm ci && npm run build')
  const [folder, setFolder] = useState('dist')
  const consoleSite = useConsoleSite()
  const site = choices.find((s) => s.id === siteId) ?? choices[0]
  const consoleURL = consoleSite.url || window.location.origin
  const plainHTTP = consoleURL.startsWith('http://')
  const host = new URL(consoleURL).hostname.replace(/^\[|\]$/g, '')
  const local = /(^|\.)(localhost|local|lan|home\.arpa|internal|test)$/.test(host) || /^(127\.|10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.|::1$|f[cd])/.test(host)
  const yaml = useMemo(() => site ? workflowFor(way, { build, folder, consoleURL, siteId: site.id }) : '', [way, build, folder, consoleURL, site])
  return (
    <Card title="Built by CI" icon={Workflow} className="mb-4">
      <div className="space-y-4">
        <p className="max-w-3xl">Wabby serves files that are ready; it does not run <span className="font-mono text-[13px]">npm install</span> or a build. Let GitHub Actions build the site, then hand the result to Wabby. Pick the website and the way, and copy the workflow into your repository as <span className="font-mono text-[13px]">.github/workflows/wabby.yml</span>.</p>
        {!choices.length ? (
          <Notice tone="info">No website serves files managed by Wabby yet. Create one with the Static files type first.</Notice>
        ) : (
          <>
            <div className="grid gap-4 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
              <SelectField label="Website" value={site?.id ?? ''} onChange={setSiteId} options={choices.map((s) => ({ value: s.id, label: s.name }))} />
              <div>
                <span className="mb-1.5 block text-[13px] font-medium">How the site reaches Wabby</span>
                <Segmented label="How the site reaches Wabby" value={way} onChange={setWay} options={[{ value: 'upload', label: 'Upload with an API token', icon: Upload }, { value: 'branch', label: 'Push to a deploy branch', icon: GitBranch }]} />
              </div>
              <TextField label="Build command" value={build} onChange={setBuild} mono />
              <TextField label="Folder with the built site" hint="For example dist, build, out or public." value={folder} onChange={setFolder} mono />
            </div>
            {way === 'upload' ? (
              <ol className="ml-5 list-decimal space-y-1.5">
                <li>Create an <Link className="text-primary-ink hover:underline" to="/settings/tokens">API token</Link> with the Operator role. Your account must be allowed to manage files. Give it an expiry.</li>
                <li>In the GitHub repository: Settings, Secrets and variables, Actions, New repository secret. Name it <span className="font-mono text-[13px]">WABBY_TOKEN</span> and paste the token.</li>
                <li>Commit the workflow below. Each push to main builds the site and makes it live as a new release; going back is one click under Releases.</li>
              </ol>
            ) : (
              <ol className="ml-5 list-decimal space-y-1.5">
                <li>Commit the workflow below. Each push to main builds the site and puts only the built files on the branch <span className="font-mono text-[13px]">wabby-deploy</span>.</li>
                <li>Open <Link className="text-primary-ink hover:underline" to={`/sites/${site!.id}#deploy`}>{site!.name}, Git deploy</Link>: the repository address, branch <span className="font-mono text-[13px]">wabby-deploy</span>, folder empty. For a private repository, add a read-only access token.</li>
                <li>Add the webhook shown there. Wabby starts a deployment only for pushes to <span className="font-mono text-[13px]">wabby-deploy</span>, not for the push to main that started the build.</li>
              </ol>
            )}
            {way === 'upload' && plainHTTP ? (
              <Notice tone="warn" title="The token would travel over plain HTTP">GitHub would send the API token to {consoleURL} without encryption. Give the console a secure address first (Account, Passkeys, Set up a secure address), then come back: the workflow uses it.</Notice>
            ) : null}
            {local ? (
              <Notice tone="info">GitHub's runners cannot reach {consoleURL}. Use a self-hosted runner on your network, or {way === 'upload' ? 'the deploy branch with "Deploy now" by hand' : 'press "Deploy now" after each build instead of the webhook'}.</Notice>
            ) : null}
            <div>
              <div className="mb-1.5 flex items-center justify-between gap-2">
                <span className="text-[13px] font-medium">.github/workflows/wabby.yml</span>
                <CopyButton text={yaml} label="Copy workflow" />
              </div>
              <Code block>{yaml}</Code>
            </div>
            <p className="text-[13px] text-muted">Another CI service works the same way: build, ZIP the folder, and send it with the same request. Wabby can also download a ZIP from an HTTPS address, such as a GitHub Release asset: Releases, Download a ZIP. More in the guide <span className="font-mono">docs/guides/deploy-from-ci.md</span>.</p>
          </>
        )}
      </div>
    </Card>
  )
}
