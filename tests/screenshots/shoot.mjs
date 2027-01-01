// The screenshots in screenshots/web, from the Wabby that run.sh started. usage: node shoot.mjs <outdir>
import { createRequire } from 'node:module'
import { mkdirSync } from 'node:fs'
import { pretendCloudflare, startUnifi, unifiKey } from '../web/dns.mjs'
const require = createRequire(new URL('../web/', import.meta.url))
const { chromium } = require('playwright-core')
const out = process.argv[2]
mkdirSync(out, { recursive: true })
const base = process.env.SHOT_CONSOLE
const pw = process.env.SHOT_PASSWORD
const browser = await chromium.launch({ channel: 'chrome' })
const errors = []
async function session(viewport, theme, fn, signIn = true) {
  const page = await (await browser.newContext({ viewport, deviceScaleFactor: 2, colorScheme: theme })).newPage()
  page.setDefaultTimeout(8000)
  page.on('pageerror', (e) => errors.push(String(e)))
  const th = () => page.evaluate((t) => { document.documentElement.dataset.theme = t }, theme)
  await page.goto(base + '/login', { waitUntil: 'domcontentloaded' })
  if (signIn) {
    await page.getByLabel('Username').fill('admin'); await page.getByLabel('Password').fill(pw)
    await page.getByRole('button', { name: 'Sign in' }).click()
    await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
  }
  const go = async (p) => { await page.evaluate((x) => { history.pushState({}, '', x); dispatchEvent(new PopStateEvent('popstate')) }, p); await page.waitForTimeout(1100); await th() }
  const shot = async (n) => { await th(); await page.waitForTimeout(400); await page.screenshot({ path: `${out}/${n}.png` }) }
  await fn(page, go, shot)
  await page.context().close()
}
const big = { width: 1440, height: 900 }
await session(big, 'dark', async (page, go, shot) => {
  const sites = await page.evaluate(() => fetch('/api/v1/sites').then((r) => r.json()))
  const id = (n) => sites.find((s) => s.name === n).id
  const dlg = page.getByRole('dialog')
  const certs = await page.evaluate(() => fetch('/api/v1/certificates').then((r) => r.json()))
  if (!JSON.stringify(certs).includes('nas.home.arpa')) {
    await go('/certificates')
    await page.getByRole('button', { name: 'Request certificate' }).first().click()
    await dlg.getByLabel('Domains').fill('nas.home.arpa'); await page.keyboard.press('Enter')
    await dlg.getByText('Internal CA').click()
    await dlg.getByRole('button', { name: 'Request certificate' }).click()
    await page.waitForTimeout(2500)
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).last().click()
    await page.waitForTimeout(600)
  }
  const list = [
    ['01-dashboard', '/'], ['02-websites', '/sites'], ['03-new-website', '/sites/new'],
    ['06-reverse-proxies', '/routes'], ['07-upstreams', '/pools'], ['08-certificates', '/certificates'], ['09-shield', '/security'], ['10-security-profiles', '/security/policies'],
    ['11-security-events', '/security/events'], ['12-insights', '/analytics'], ['13-access-logs', '/logs'], ['14-health', '/health'], ['15-revisions', '/revisions'],
    ['16-backups', '/backups'], ['17-settings', '/settings'], ['18-about', '/about'], ['29-whats-new', '/about/whats-new'], ['19-account', '/settings/account'], ['23-dns-providers', '/dns'],
    ['26-website-defaults', '/settings/websites'], ['30-ip-lists', '/security/lists'], ['32-ip-rules', '/security/ip'], ['38-getting-started', '/setup'],
  ]
  for (const [n, p] of list) { await go(p); await shot(n) }
  // Secure Wabby, at the choice of the certificate. Nothing is saved.
  await go('/setup')
  await page.getByRole('listitem').filter({ hasText: 'Secure Wabby' }).getByRole('button', { name: 'Set up' }).click()
  await dlg.getByLabel('Name for Wabby').fill('wabby.example.com'); await dlg.getByRole('button', { name: 'Next' }).click()
  await dlg.getByText("Let's Encrypt, through DNS").waitFor(); await shot('39-secure-wabby')
  await dlg.getByRole('button', { name: 'Close' }).click()
  await go('/security/rules')
  await page.getByRole('button', { name: /WordPress probes/ }).first().click(); await shot('31-custom-rules')
  // The form with sample values; nothing is saved.
  await go('/settings/backups'); await page.getByText('SFTP server', { exact: true }).click()
  await page.getByLabel('Server', { exact: true }).fill('nas.home.arpa'); await page.getByLabel('Username').fill('wabby')
  await page.getByLabel('Folder (optional)').fill('/backups/wabby'); await page.getByText('Copy to another place').scrollIntoViewIfNeeded()
  await shot('34-backup-destination'); await page.getByRole('button', { name: 'Undo changes' }).click()
  await go(`/sites/${id('Shop')}`); await shot('04-website')
  await page.getByRole('tab', { name: 'Routes' }).click(); await shot('05-website-routes')
  await page.getByRole('tab', { name: 'HTTPS' }).click(); await shot('27-website-https')
  await go(`/sites/${id('Blog')}`)
  await page.getByRole('tab', { name: 'Files' }).click()
  await page.getByRole('heading', { name: 'Git deploy' }).waitFor()
  await page.evaluate(() => { const m = document.getElementById('main'); const h = [...document.querySelectorAll('h2')].find((x) => x.textContent === 'Git deploy'); m.scrollTo(0, h.getBoundingClientRect().top + m.scrollTop - 110) })
  await shot('33-git-deploy')
  await go('/certificates')
  await page.getByRole('button', { name: 'Request certificate' }).first().click()
  await dlg.getByLabel('Domains').fill('*.example.com'); await page.keyboard.press('Enter')
  await dlg.getByLabel('Domains').fill('example.com'); await page.keyboard.press('Enter')
  await shot('24-request-certificate')
  await dlg.getByRole('button', { name: 'Cancel' }).click()
  await page.goto(`http://docs.localhost:${process.env.SHOT_HTTP_PORT}/`, { waitUntil: 'domcontentloaded' }).catch(() => {})
  await page.waitForTimeout(500); await page.screenshot({ path: `${out}/25-maintenance-page.png` })
})
await session(big, 'light', async (page, go, shot) => { await go('/'); await shot('21-dashboard-light') })
await session({ width: 390, height: 844 }, 'dark', async (page, go, shot) => { await shot('22-dashboard-phone') })
// DNS records, with stand-ins for UniFi and Cloudflare. They are taken out again.
{
  const a = (name, ipv4Address, more) => ({ type: 'A_RECORD', domain: name + '.example.com', ipv4Address, ttlSeconds: 300, ...more }), c = (name) => ({ type: 'CNAME_RECORD', domain: name + '.example.com', targetDomain: 'example.com', ttlSeconds: 300 })
  const unifi = await startUnifi([{ ...a('', '192.168.1.10'), domain: 'example.com' }, c('photos'), c('cloud'), c('home'), a('nas', '192.168.1.20'), a('printer', '192.168.1.31', { enabled: false }), { type: 'FORWARD_DOMAIN', domain: 'office.example.net', ipAddress: '10.8.0.1' }])
  await session(big, 'dark', async (page, go, shot) => {
    const call = (method, path, data) => page.evaluate(async ([method, path, data]) => {
      const { csrf } = await (await fetch('/api/v1/auth/me')).json()
      const r = await fetch('/api/v1/dns/' + path, { method, headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf }, body: data && JSON.stringify(data) })
      return r.status === 204 ? null : r.json()
    }, [method, path, data])
    const { address, certificate } = await call('POST', 'unifi/look', { address: unifi.address })
    await call('PUT', 'unifi', { address, apiKey: unifiKey, fingerprint: certificate.fingerprint })
    await pretendCloudflare(page, [
      { type: 'A', name: 'example.com', value: '203.0.113.10', proxied: true }, { type: 'MX', name: 'example.com', value: 'mail.example.net', priority: 10 },
      { type: 'CNAME', name: 'photos.example.com', value: 'example.com', proxied: true, comment: 'Family photos' }, { type: 'CNAME', name: 'cloud.example.com', value: 'example.com', comment: 'Large uploads, so not proxied' },
    ], ['example.com', 'photos.example.com', 'cloud.example.com', 'home.example.com', 'status.example.com'], { address: 'https://192.168.1.1' })
    await go('/dns-records'); await page.getByText('photos.example.com', { exact: true }).waitFor(); await shot('41-dns-records')
    await page.getByRole('button', { name: 'Add record' }).click()
    const dlg = page.getByRole('dialog')
    await dlg.getByLabel('Name', { exact: true }).fill('music.example.com'); await dlg.getByLabel('IPv4 address at home').fill('192.168.1.10'); await dlg.getByLabel('IPv4 address on the internet').fill('203.0.113.10')
    await shot('42-add-dns-record'); await dlg.getByRole('button', { name: 'Cancel' }).click()
    await call('DELETE', 'unifi')
  })
  await unifi.stop()
}
// Passkeys: browsers give them to localhost and HTTPS only, so this part opens the console as
// localhost. Chrome's virtual authenticator stands in for a fingerprint reader.
{
  const local = base.replace('127.0.0.1', 'localhost')
  const ctx = await browser.newContext({ viewport: big, deviceScaleFactor: 2, colorScheme: 'dark' })
  const page = await ctx.newPage()
  page.setDefaultTimeout(8000)
  page.on('pageerror', (e) => errors.push(String(e)))
  const cdp = await ctx.newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } })
  const th = () => page.evaluate(() => { document.documentElement.dataset.theme = 'dark' })
  await page.goto(local + '/login', { waitUntil: 'domcontentloaded' })
  await page.getByLabel('Username').fill('admin'); await page.getByLabel('Password').fill(pw)
  await page.getByRole('button', { name: 'Sign in', exact: true }).click()
  await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
  await page.evaluate(() => { history.pushState({}, '', '/settings/account'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('button', { name: 'Add a passkey' }).click()
  const dlg = page.getByRole('dialog')
  await dlg.getByLabel('Name of the passkey').fill('MacBook, Touch ID')
  await dlg.getByLabel('Your password').fill(pw)
  await dlg.getByRole('button', { name: 'Continue' }).click()
  await page.getByText(/added/).first().waitFor()
  await page.reload({ waitUntil: 'domcontentloaded' }); await page.getByText('Works at').waitFor(); await th()
  await page.evaluate(() => { const m = document.getElementById('main'); const h = [...document.querySelectorAll('h3')].find((x) => x.textContent === 'How you sign in'); m.scrollTo(0, h.getBoundingClientRect().top + m.scrollTop - 90) })
  await page.waitForTimeout(500); await page.screenshot({ path: `${out}/28-passkeys.png` })
  await page.getByRole('button', { name: 'Log out' }).first().click()
  await page.getByRole('button', { name: 'Sign in with a passkey' }).waitFor()
  await th(); await page.waitForTimeout(500); await page.screenshot({ path: `${out}/20-sign-in.png` })
  await ctx.close()
}
// The sign-in page for visitors comes last: its websites would show up in the pictures above.
await session(big, 'dark', async (page, go, shot) => {
  const api = async (method, path, data) => {
    const me = await (await page.request.get(base + '/api/v1/auth/me')).json()
    const r = await page.request.fetch(base + '/api/v1' + path, { method, headers: { 'X-CSRF-Token': me.csrf }, data })
    if (!r.ok()) throw new Error(`${method} ${path}: ${r.status()} ${await r.text()}`)
    return r.json().catch(() => null)
  }
  const site = (name, type, domain, action, extra = {}) => api('POST', '/sites', { data: { name, type, enabled: true, domains: [domain], certMode: 'internal', tls: { enabled: true, redirectHttp: true }, accessLog: true, profileId: 'balanced', routes: [{ match: { path: '/', pathType: 'prefix' }, action }], ...extra } })
  const files = { type: 'static', static: { root: '@managed', index: ['index.html'] } }
  await site('Sign-in page', 'signin', 'login.localhost', { type: 'signin', signIn: {} })
  const family = await api('POST', '/visitor-groups', { name: 'Family' }), admins = await api('POST', '/visitor-groups', { name: 'Admins' }), friends = await api('POST', '/visitor-groups', { name: 'Friends' })
  const allow = async (website, who) => api('PUT', '/signin-page/apps/' + (await website).id, { protected: true, ...who })
  await allow(site('Photos', 'static', 'photos.localhost', files), { groups: [family.id] })
  await allow(site('Recipes', 'static', 'recipes.localhost', files), { everyone: true })
  await allow(site('Music', 'static', 'music.localhost', files), { groups: [family.id] })
  await api('POST', '/config/publish', { comment: 'Sign-in page' })
  const add = (username, name, groups) => api('POST', '/visitors', { username, name, groups: groups.map((g) => g.id) })
  const maha = await add('maha', 'Maha', [family, admins])
  await add('omar', 'Omar', [family]); await add('lina', 'Lina', [friends])
  // Visitors see it in their own browser, which takes the test certificate for a real one.
  const theirs = await chromium.launch({ channel: 'chrome', args: ['--ignore-certificate-errors'] })
  const visitor = async (viewport, scheme) => {
    const ctx = await theirs.newContext({ viewport, deviceScaleFactor: 2, colorScheme: scheme, reducedMotion: 'reduce' })
    const p = await ctx.newPage(); p.setDefaultTimeout(8000); p.on('pageerror', (e) => errors.push(String(e)))
    const cdp = await ctx.newCDPSession(p)
    await cdp.send('WebAuthn.enable')
    await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } })
    return p
  }
  const photos = `https://photos.localhost:${process.env.SHOT_HTTPS_PORT}/`
  const wide = await visitor(big, 'light')
  for (let i = 0; ; i++) { try { await wide.goto(photos); break } catch (e) { if (i > 30) throw e; await wide.waitForTimeout(500) } }
  await wide.getByRole('button', { name: 'Sign in with a passkey' }).waitFor(); await wide.waitForTimeout(500)
  await wide.screenshot({ path: `${out}/35-visitor-sign-in.png` })
  const phone = await visitor({ width: 390, height: 844 }, 'dark')
  await phone.goto(maha.link)
  await phone.getByRole('button', { name: 'Make a passkey' }).click()
  await phone.getByRole('heading', { name: 'Your apps' }).waitFor(); await phone.waitForTimeout(500)
  await phone.screenshot({ path: `${out}/36-visitor-apps-phone.png` })
  await theirs.close()
  await go('/security/sign-in'); await page.getByRole('combobox', { name: 'Who can open Photos' }).waitFor(); await shot('37-who-can-open-what')
})
// Settings, Secure address, last of all: the console gets a name, and a list that keeps its own port out.
// The test proxy that the traffic comes through (seed.mjs) says that this visitor is in the home network.
await session(big, 'dark', async (page) => {
  const name = 'wabby.example.com', at = `https://${name}:${process.env.SHOT_HTTPS_PORT}`
  const api = async (p, from, method, path, data) => {
    const me = await (await p.request.get(from + '/api/v1/auth/me')).json()
    const r = await p.request.fetch(from + '/api/v1' + path, { method, headers: { 'X-CSRF-Token': me.csrf, Origin: from }, data })
    if (!r.ok()) throw new Error(`${method} ${path}: ${r.status()} ${await r.text()}`)
  }
  await api(page, base, 'POST', '/sites', { data: { name: 'Wabby console', type: 'console', enabled: true, domains: [name], certMode: 'internal', tls: { enabled: true, redirectHttp: true }, accessLog: true, routes: [{ match: { path: '/', pathType: 'prefix' }, action: { type: 'console', console: {} } }] } })
  await api(page, base, 'POST', '/config/publish', { comment: 'A secure address for the console' })
  const own = await chromium.launch({ channel: 'chrome', args: ['--ignore-certificate-errors', `--host-resolver-rules=MAP ${name} 127.0.0.1`] })
  const p = await (await own.newContext({ viewport: big, deviceScaleFactor: 2, colorScheme: 'dark', extraHTTPHeaders: { 'X-Forwarded-For': '192.0.2.20' } })).newPage()
  p.setDefaultTimeout(8000); p.on('pageerror', (e) => errors.push(String(e)))
  for (let i = 0; ; i++) { try { await p.goto(at + '/login', { waitUntil: 'domcontentloaded' }); break } catch (e) { if (i > 30) throw e; await p.waitForTimeout(500) } }
  await p.getByLabel('Username').fill('admin'); await p.getByLabel('Password').fill(pw)
  await p.getByRole('button', { name: 'Sign in', exact: true }).click()
  await p.getByRole('heading', { name: 'Dashboard' }).waitFor()
  // In the page: only the browser itself knows that this name leads here.
  const saved = await p.evaluate(async () => {
    const { csrf } = await (await fetch('/api/v1/auth/me')).json()
    const r = await fetch('/api/v1/console-access', { method: 'PUT', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf }, body: JSON.stringify({ networks: ['192.0.2.0/24'], proxyOnServer: true }) })
    return r.ok ? '' : `${r.status} ${await r.text()}`
  })
  if (saved) throw new Error('PUT /console-access: ' + saved)
  // Loaded again, because saving the list ended the live updates of the open page.
  await p.goto(at + '/settings/address', { waitUntil: 'domcontentloaded' })
  await p.getByText(`Closed since an administrator signed in at ${name}.`).waitFor()
  await p.evaluate(() => { document.documentElement.dataset.theme = 'dark' })
  await p.waitForTimeout(600); await p.screenshot({ path: `${out}/40-secure-address.png` })
  await own.close()
})
if (errors.length) console.log('ERRORS\n' + [...new Set(errors)].join('\n'))
await browser.close(); console.log('done')
