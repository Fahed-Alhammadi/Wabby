// The screenshots in screenshots/web, from the Wabby that run.sh started. usage: node shoot.mjs <outdir>
import { createRequire } from 'node:module'
import { mkdirSync } from 'node:fs'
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
    ['26-website-defaults', '/settings/websites'], ['30-ip-lists', '/security/lists'], ['32-ip-rules', '/security/ip'],
  ]
  for (const [n, p] of list) { await go(p); await shot(n) }
  await go('/security/rules')
  await page.getByRole('button', { name: /WordPress probes/ }).first().click(); await shot('31-custom-rules')
  // The form with sample values; nothing is saved.
  await go('/settings/backups'); await page.getByText('SFTP server', { exact: true }).click()
  await page.getByLabel('Server', { exact: true }).fill('nas.home.arpa'); await page.getByLabel('Username').fill('wabby')
  await page.getByLabel('Folder (optional)').fill('/backups/wabby'); await page.getByText('Copy to another place').scrollIntoViewIfNeeded()
  await shot('34-backup-destination'); await page.getByRole('button', { name: 'Undo changes' }).click()
  await go(`/sites/${id('Shop')}`); await shot('04-website')
  await page.getByRole('tab', { name: 'Configuration' }).click()
  await page.getByRole('radio', { name: /Routes/ }).click(); await shot('05-website-routes')
  await page.getByRole('tab', { name: 'Security' }).click(); await shot('27-website-https')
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
  await page.evaluate(() => { const m = document.getElementById('main'); const h = [...document.querySelectorAll('h2')].find((x) => x.textContent === 'Password'); m.scrollTo(0, h.getBoundingClientRect().top + m.scrollTop - 90) })
  await page.waitForTimeout(500); await page.screenshot({ path: `${out}/28-passkeys.png` })
  await page.getByRole('button', { name: 'Log out' }).first().click()
  await page.getByRole('button', { name: 'Sign in with a passkey' }).waitFor()
  await th(); await page.waitForTimeout(500); await page.screenshot({ path: `${out}/20-sign-in.png` })
  await ctx.close()
}
if (errors.length) console.log('ERRORS\n' + [...new Set(errors)].join('\n'))
await browser.close(); console.log('done')
