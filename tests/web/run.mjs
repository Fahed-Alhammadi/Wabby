// Browser tests of the Wabby console. Run through run.sh, which starts the engine and the console.
// Each step is one thing a person does in the interface; a failing step stops the run and saves
// a picture of the page (set WABBY_WEB_SHOTS to a folder to keep it).
import { chromium } from 'playwright-core'
import { createHmac } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { connect } from 'node:tls'
import { pretendCloudflare, startUnifi, unifiKey } from './dns.mjs'

const base = process.env.WABBY_WEB_BASE
const sites = process.env.WABBY_WEB_SITES
const httpPort = process.env.WABBY_WEB_HTTP_PORT
const password = process.env.WABBY_WEB_PASSWORD
const shots = process.env.WABBY_WEB_SHOTS
if (!base || !sites || !password) throw new Error('run this through tests/web/run.sh')

const httpsPort = process.env.WABBY_WEB_HTTPS_PORT
// 192.0.2.20 stands for the server's IP address, and names under example.test for its own: both lead here.
const browser = await chromium.launch({ channel: 'chrome', args: ['--host-resolver-rules=MAP 192.0.2.20 127.0.0.1, MAP *.example.test 127.0.0.1'] })
const context = await browser.newContext({ viewport: { width: 1280, height: 900 } })
const page = await context.newPage()
page.setDefaultTimeout(10000)
const pageErrors = []
page.on('pageerror', (e) => pageErrors.push(String(e)))

function check(cond, what) {
  if (!cond) throw new Error(what)
}
// A full page load never goes idle (the console keeps a live event stream open), so wait for
// the document only.
const open = (path) => page.goto(base + path, { waitUntil: 'domcontentloaded' })
// What a visitor of a website gets, by host name. Node's own fetch does not let a script set
// Host, so the request goes through the browser context.
async function visitAs(host, path = '/', headers = {}) {
  const r = await context.request.get(sites + path, { headers: { Host: host, ...headers }, maxRedirects: 0, failOnStatusCode: false })
  return { status: r.status(), body: await r.text() }
}

// A page of the menu, by its exact name.
async function menu(name) {
  const nav = page.getByRole('navigation', { name: 'Main' })
  const link = nav.getByRole('link', { name, exact: true })
  const group = { Certificates: 'HTTPS', "Let's Encrypt account": 'HTTPS', 'Reverse proxies': 'Hosting', Redirects: 'Hosting', 'DNS records': 'Hosting', 'Audit log': 'Administration', 'Configuration history': 'Administration' }[name]
  if (group && !(await link.isVisible())) await nav.getByRole('button', { name: group, exact: true }).click()
  await link.click()
}

const steps = []
const step = (name, fn) => steps.push([name, fn])

step('a wrong password is refused', async () => {
  await open('/login')
  await page.getByLabel('Username').fill('admin')
  await page.getByLabel('Password').fill('definitely not the password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await page.getByRole('alert').first().waitFor()
  check(page.url().includes('/login'), 'left the sign-in page with a wrong password')
  // Safari on an iPhone zooms in on smaller text in a field, and the page then sticks out at the side.
  const phone = await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true })
  try {
    const other = await phone.newPage()
    await other.goto(base + '/login', { waitUntil: 'domcontentloaded' })
    await other.getByLabel('Username').waitFor()
    const size = await other.getByLabel('Username').evaluate((el) => parseFloat(getComputedStyle(el).fontSize))
    check(size >= 16, `text in a field is ${size} px on a phone`)
  } finally {
    await phone.close()
  }
})

step('sign in', async () => {
  await page.getByLabel('Password').fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
  await page.getByText('Engine online', { exact: true }).waitFor()
})

step('the sidebar remembers pins and settings search opens the right section', async () => {
  const nav = page.getByRole('navigation', { name: 'Main' })
  await nav.getByRole('button', { name: 'Hosting', exact: true }).click()
  await nav.getByRole('button', { name: 'Pin Upstreams', exact: true }).click()
  await page.reload({ waitUntil: 'domcontentloaded' })
  await nav.getByRole('button', { name: 'Unpin Upstreams', exact: true }).click()
  await menu('Settings')
  await page.getByPlaceholder('Find a setting').fill('webhook')
  await page.getByRole('link', { name: /Notification channels/ }).click()
  await page.getByRole('tab', { name: 'Channels', selected: true }).waitFor()
})

step('a folded group shows the open page and stays folded after leaving it', async () => {
  const nav = page.getByRole('navigation', { name: 'Main' })
  await open('/certificates')
  const https = nav.getByRole('button', { name: 'HTTPS', exact: true })
  await nav.getByRole('link', { name: 'Certificates', exact: true }).waitFor()
  check(await https.getAttribute('aria-expanded') === 'false', 'visiting a page unfolded its group')
  check(!(await nav.getByRole('link', { name: 'DNS providers', exact: true }).isVisible()), 'a folded group showed all its pages')
  await menu('Dashboard')
  await nav.getByRole('link', { name: 'Certificates', exact: true }).waitFor({ state: 'hidden' })
})

step('create a website with the wizard', async () => {
  await menu('Websites')
  await page.getByRole('link', { name: /New website/ }).first().click()
  await page.getByRole('heading', { name: 'New website' }).waitFor()
  await page.getByText('Serve files').click()
  const next = page.getByRole('button', { name: 'Continue', exact: true })
  // Without a domain and a name the wizard does not go on, and says both at once, at their fields.
  await next.click()
  const noDomain = page.getByText('Enter at least one domain.')
  const noName = page.getByText('Give the website a name.')
  await noDomain.waitFor()
  await noName.waitFor()
  const domains = page.getByLabel('Domains', { exact: true })
  check(await domains.evaluate((el) => el === document.activeElement), 'the first field that is missing is not chosen')
  check(await domains.getAttribute('aria-invalid') === 'true' && await page.getByLabel('Name').getAttribute('aria-invalid') === 'true', 'the missing fields are not marked')
  // Each message goes when its own field is filled in, and the other one stays.
  await page.getByLabel('Name').fill('Shop')
  await noName.waitFor({ state: 'detached' })
  check(await noDomain.isVisible(), 'the message about the domain went away with the one about the name')
  // A pasted address is cut down to its domain.
  await page.getByLabel('Domains').fill('https://Shop.test:443/cart?x=1')
  await page.keyboard.press('Enter')
  await page.getByText('shop.test', { exact: true }).first().waitFor()
  await noDomain.waitFor({ state: 'detached' })
  check((await page.getByText(':443/cart').count()) === 0, 'the pasted address was kept as it was')
  await next.click() // HTTPS
  await page.getByRole('heading', { name: 'Access and protection' }).waitFor()
  // The profiles say what sets them apart.
  await page.getByRole('radio', { name: /^Balanced.*standard rules.*600 requests a minute/ }).waitFor({ state: 'attached' })
  await page.getByRole('radio', { name: /^Strict.*stricter rules.*AI crawlers.*240 requests a minute/ }).waitFor({ state: 'attached' })
  await page.getByRole('button', { name: 'Review website' }).click()
  // The address shows the port visitors really use.
  await page.getByText(`http://shop.test:${httpPort}/`).waitFor()
  await page.getByRole('button', { name: 'Save as draft' }).click()
  await page.getByRole('heading', { name: /Shop/ }).waitFor()
  // The notice stays until the website is live, also when the state of the draft is read again.
  const saved = page.getByText('The website is saved to the draft')
  await saved.waitFor()
  await page.getByText(/not live yet/).waitFor()
  await page.getByRole('tab', { name: 'Routes' }).click()
  await page.getByRole('heading', { name: 'Routes' }).waitFor()
  check(await saved.isVisible(), 'the notice went away before the website was published')
})

step('nothing is live before publishing, everything after', async () => {
  check((await visitAs('shop.test')).status === 404, 'the website answers before it was published')
  await page.getByRole('button', { name: /Review & publish|Review and publish/ }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText('Shop').first().waitFor()
  await dialog.getByRole('button', { name: /^Publish/ }).click()
  await page.getByText(/Published as r\d+/).last().waitFor()
  let got
  for (let i = 0; i < 20; i++) {
    got = await visitAs('shop.test')
    if (got.status === 200) break
    await page.waitForTimeout(250)
  }
  check(got.status === 200, `the published website answers ${got.status}`)
  await page.getByText('The website is saved to the draft').waitFor({ state: 'detached' })
})

step('maintenance mode closes the website for visitors', async () => {
  await page.getByRole('tab', { name: 'Configuration' }).click()
  await page.getByText('Maintenance mode').click()
  await page.getByLabel('Message').fill('Back at nine.')
  await page.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByText(/not live yet/).waitFor()
  check(!(await page.getByText('The website is saved to the draft').count()), 'a later change brought back the notice of the new website')
  await page.getByRole('button', { name: /Review & publish|Review and publish/ }).first().click()
  await page.getByRole('dialog').getByRole('button', { name: /^Publish/ }).click()
  await page.getByText(/Published as r\d+/).last().waitFor()
  let got
  for (let i = 0; i < 20; i++) {
    got = await visitAs('shop.test', '/', { Accept: 'text/html' })
    if (got.status === 503) break
    await page.waitForTimeout(250)
  }
  check(got.status === 503 && got.body.includes('Back at nine.'), `during maintenance: ${got.status}`)
})

step('discarding the draft leaves the page of a website that was only in it', async () => {
  await menu('Websites')
  await page.getByRole('link', { name: /New website/ }).first().click()
  await page.getByText('Serve files').click()
  await page.getByLabel('Domains', { exact: true }).fill('short-lived.test')
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  await page.getByRole('button', { name: 'Review website' }).click()
  await page.getByRole('button', { name: 'Save as draft' }).click()
  await page.getByText('The website is saved to the draft').waitFor()
  await page.getByRole('button', { name: /Review & publish|Review and publish/ }).first().click()
  await page.getByRole('dialog').getByRole('button', { name: 'Discard draft' }).click()
  await page.getByRole('heading', { name: 'Websites', exact: true }).waitFor()
  check(page.url().endsWith('/sites'), 'the page of the discarded website is still open')
  await page.getByRole('link', { name: 'Shop', exact: true }).first().waitFor()
  await page.getByText('short-lived.test').first().waitFor({ state: 'detached' })
})

step('an engine that keeps stopping can be started without the websites', async () => {
  // The engine really runs; only what it says about itself is changed here. tests/smoke.sh does it for real.
  let state = { online: false, message: 'The engine is not reachable.' }
  let asked = []
  await page.route('**/api/v1/engine/status', (route) => route.fulfill({ json: state }))
  await page.route('**/api/v1/engine/start-*', (route) => {
    asked.push(new URL(route.request().url()).pathname.split('/').pop())
    if (asked.length === 1) state = { online: false, startsWithoutWebsites: true }
    return route.fulfill({ status: 202, json: {} })
  })
  try {
    await open('/')
    const bar = page.getByRole('alert').filter({ hasText: 'The console cannot reach the engine.' })
    await bar.getByText(/your websites are off/).waitFor()
    await bar.getByRole('button', { name: 'Start without the websites' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText(/^All websites stay off until/).waitFor()
    check(asked.length === 0, 'the websites were switched off without a question')
    await dialog.getByRole('button', { name: 'Start without the websites' }).click()
    await bar.getByText(/at its next try/).waitFor()
    check((await bar.getByRole('button', { name: 'Start without the websites' }).count()) === 0, 'it can be asked for twice')

    const real = await (await context.request.get(base + '/api/v1/engine/status?real')).json()
    // The engine came back before it was needed: the request is shown and can be taken back.
    state = { ...real, startsWithoutWebsites: true }
    await open('/')
    await page.getByText('The engine is running again.').waitFor()
    state = real
    await page.getByRole('button', { name: 'Take it back' }).click()
    await page.getByText('The engine starts with the websites, as always.').waitFor()
    await page.getByText('The engine is running again.').waitFor({ state: 'detached' })
    check(asked.pop() === 'start-without-websites', 'it was not taken back')
    state = { online: true, status: { ...real.status, revision: 'empty', withoutWebsites: true } }
    await open('/')
    const off = page.getByRole('alert').filter({ hasText: 'All websites are off.' })
    await off.getByRole('link', { name: 'Earlier revisions' }).click()
    await page.getByRole('heading', { name: 'Configuration history' }).waitFor()
    // The engine carries this connection too, so it breaks when the configuration stops the engine again.
    await page.route('**/api/v1/engine/start-websites', (route) => route.abort())
    await off.getByRole('button', { name: 'Try again' }).click()
    await page.getByText('the engine probably stopped again with this configuration').waitFor()
    await page.unroute('**/api/v1/engine/start-websites')
    state = real
    await off.getByRole('button', { name: 'Try again' }).click()
    await page.getByText('The engine runs the websites again.').waitFor()
    await off.waitFor({ state: 'detached' })
    check(asked.join() === 'start-without-websites,start-websites', `asked for ${asked}`)
  } finally {
    await page.unroute('**/api/v1/engine/status')
    await page.unroute('**/api/v1/engine/start-*')
    await open('/')
  }
})

step('the configuration history has the name it has in the menu', async () => {
  await menu('Configuration history')
  await page.getByRole('heading', { name: 'Configuration history', exact: true }).waitFor()
})

step('website defaults: the Wabby page for every website', async () => {
  await menu('Settings')
  await page.getByRole('link', { name: /Website defaults/ }).click()
  await page.getByRole('heading', { name: 'Website defaults' }).waitFor()
  await page.getByText('Wabby page', { exact: true }).click()
  await page.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByRole('button', { name: /Review & publish|Review and publish/ }).first().click()
  await page.getByRole('dialog').getByRole('button', { name: /^Publish/ }).click()
  await page.getByText(/Published as r\d+/).last().waitFor()
  // A host name no website has: the page comes from the server, not from a website's folder.
  let got
  for (let i = 0; i < 20; i++) {
    got = await visitAs('nobody.test', '/', { Accept: 'text/html' })
    if (got.body.includes('<html')) break
    await page.waitForTimeout(250)
  }
  check(got.status === 404 && got.body.includes('This page does not exist'), `an unknown host name: ${got.status}`)
  const api = await visitAs('nobody.test', '/', { Accept: 'application/json' })
  check(api.status === 404 && !api.body.includes('<html'), 'a program got the page instead of the short text')
})

step('the actions menu of a list with one row is visible', async () => {
  await menu('Websites')
  await page.getByRole('heading', { name: 'Websites', exact: true }).waitFor()
  await page.getByRole('button', { name: 'Actions' }).first().click()
  const item = page.getByRole('menuitem').first()
  await item.waitFor()
  // Visible to a person: the point in its middle really is the menu item, not the table over it.
  const onTop = await item.evaluate((el) => {
    const r = el.getBoundingClientRect()
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)
    return r.bottom <= window.innerHeight && !!hit && el.contains(hit)
  })
  check(onTop, 'the actions menu is cut off or covered')
  await page.keyboard.press('Escape')
  await item.waitFor({ state: 'detached' })
})

step('a website covered by an existing wildcard certificate uses it', async () => {
  await menu('Certificates')
  await page.getByRole('button', { name: 'Request certificate' }).first().click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText('Internal CA').click()
  await dialog.getByLabel('Domains').fill('*.home.test')
  await dialog.getByRole('button', { name: /^Request/ }).click()
  await page.getByRole('button', { name: 'Close' }).last().click()
  await page.getByText('Valid').first().waitFor()

  await menu('Websites')
  await page.getByRole('link', { name: /New website/ }).first().click()
  await page.getByText('Serve files').click()
  const next = page.getByRole('button', { name: 'Continue', exact: true })
  await page.getByLabel('Name').fill('Wiki')
  await page.getByLabel('Domains').fill('wiki.home.test')
  await next.click() // HTTPS
  check(await page.getByRole('radio', { name: /^Existing certificate/ }).isChecked(), 'the wizard does not start with the certificate that covers the name')
  // The wizard chooses the certificate that is already there and asks for nothing more.
  await page.getByText(/Wabby will use the certificate \*\.home\.test/).waitFor()
  check(!(await page.getByRole('group', { name: 'Domain verification' }).count()), 'the wizard still asks how to request a certificate')
  await page.getByRole('button', { name: 'Review website' }).click()
  await page.getByText('Existing certificate').first().waitFor()
  await page.getByRole('button', { name: 'Save as draft' }).click()
  await page.getByRole('heading', { name: /Wiki/ }).waitFor()
  await page.getByRole('button', { name: /Review & publish|Review and publish/ }).first().click()
  await page.getByRole('dialog').getByRole('button', { name: /^Publish/ }).click()
  await page.getByText(/Published as r\d+/).last().waitFor()
  // No second certificate was requested for the website.
  await menu('Certificates')
  await page.getByText('*.home.test').first().waitFor()
  await page.waitForTimeout(1500)
  check((await page.getByText('wiki.home.test').count()) === 0, 'a separate certificate was requested for the covered website')
})

step('a certificate request asks for everything in one window', async () => {
  await menu('Certificates')
  await page.getByRole('button', { name: 'Request certificate' }).first().click()
  const dialog = page.getByRole('dialog').first()
  await dialog.getByLabel('Domains').fill('*.example.test')
  // A wildcard leaves only the DNS method, and the provider is added without leaving the window.
  await dialog.getByText('Wildcard domains require DNS verification').waitFor()
  await dialog.getByRole('button', { name: 'Add a DNS provider' }).click()
  const add = page.getByRole('dialog').last()
  await add.getByLabel('API token').fill('test-token-for-the-browser-test')
  await add.getByRole('button', { name: 'Save' }).click()
  await dialog.getByRole('combobox', { name: 'DNS provider' }).waitFor()
  check((await dialog.getByRole('combobox', { name: 'DNS provider' }).innerText()).includes('Cloudflare'), 'the new provider is not chosen')
  // The account of Let's Encrypt is asked for here, not in Settings. Nothing is sent without it.
  await dialog.getByLabel('Your email address').waitFor()
  await dialog.getByRole('button', { name: 'Request certificate' }).click()
  await dialog.getByText('Enter your email address.').waitFor()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await page.getByRole('link', { name: 'DNS providers' }).click()
  await page.getByRole('cell', { name: 'Cloudflare' }).first().waitFor()
})

step('a dropdown in an editor drawer closes when you click elsewhere', async () => {
  await menu('Redirects')
  await page.getByRole('button', { name: 'New redirect' }).first().click()
  const drawer = page.getByRole('dialog')
  const kind = drawer.getByRole('combobox', { name: 'Kind' })
  const list = page.getByRole('listbox')
  // Open, then click empty space inside the drawer: the list closes and nothing is chosen.
  await kind.click()
  await list.waitFor()
  await drawer.getByRole('heading', { name: 'New redirect' }).click()
  await list.waitFor({ state: 'hidden' })
  // Choose an option, open again, click elsewhere: the list closes and keeps the choice.
  await kind.click()
  await page.getByRole('option', { name: /^302/ }).click()
  await kind.click()
  await list.waitFor()
  await drawer.getByRole('heading', { name: 'New redirect' }).click({ position: { x: 5, y: 5 } })
  await list.waitFor({ state: 'hidden' })
  check((await kind.innerText()).includes('302'), 'the choice was lost')
  await drawer.getByRole('button', { name: 'Cancel' }).click()
  await drawer.waitFor({ state: 'hidden' })
})

step('a refusal in a window comes into view on a phone', async () => {
  const why = 'Only an administrator can create, change or delete it.'
  await open('/pools')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.route('**/api/v1/pools', (route) => (route.request().method() === 'POST' ? route.fulfill({ status: 403, json: { error: { code: 'forbidden', message: why } } }) : route.fallback()))
  try {
    await page.getByRole('button', { name: 'New pool' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New upstream pool' })
    await dialog.getByLabel('Name', { exact: true }).fill('mine')
    await dialog.getByRole('button', { name: 'Save', exact: true }).click()
    const text = dialog.getByText(why)
    await text.waitFor()
    if (shots) await page.screenshot({ path: `${shots}/refused-pool.png` })
    check(await readable(text), 'the refusal is out of sight')
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await page.getByRole('dialog', { name: 'Discard changes?' }).getByRole('button', { name: 'Discard' }).click({ timeout: 1000 }).catch(() => {})
    await dialog.waitFor({ state: 'hidden' })
  } finally {
    await page.unroute('**/api/v1/pools')
    await page.setViewportSize({ width: 1280, height: 900 })
  }
})

step('a click on the dark area closes a panel, and asks first if something changed', async () => {
  await menu('Redirects')
  const create = page.getByRole('button', { name: 'New redirect' }).first()
  const drawer = page.getByRole('dialog', { name: 'New redirect' })
  const away = () => page.mouse.click(20, 400) // left of the drawer, on the dark area
  // Nothing changed: it just closes.
  await create.click()
  await drawer.waitFor()
  await away()
  await drawer.waitFor({ state: 'hidden' })
  // A list is open: the first click only closes the list.
  await create.click()
  await drawer.getByRole('combobox', { name: 'Kind' }).click()
  await page.getByRole('listbox').waitFor()
  await away()
  await page.getByRole('listbox').waitFor({ state: 'hidden' })
  check(await drawer.isVisible(), 'the panel closed together with the list')
  // Something changed: it asks, and Keep editing keeps what was typed.
  await drawer.getByLabel('Name').fill('Typed but not saved')
  await away()
  const ask = page.getByRole('dialog', { name: 'Discard changes?' })
  await ask.getByRole('button', { name: 'Keep editing' }).click()
  await ask.waitFor({ state: 'hidden' })
  check((await drawer.getByLabel('Name').inputValue()) === 'Typed but not saved', 'the typed name was lost')
  // Escape asks too; Discard closes the panel.
  await page.keyboard.press('Escape')
  await ask.getByRole('button', { name: 'Discard' }).click()
  await drawer.waitFor({ state: 'hidden' })
  check((await page.getByText('Typed but not saved').count()) === 0, 'the discarded redirect was saved')
})

step('a security profile is changed from the list of websites', async () => {
  await menu('Websites')
  const pick = page.getByRole('combobox', { name: 'Security profile of Shop' })
  await pick.click()
  await page.getByRole('option', { name: 'Monitor only' }).click()
  await page.getByText(/Shop gets the profile Monitor only when you publish/).waitFor()
  // The list refreshes from the draft a moment after the notice; wait for it rather than read once.
  await pick.filter({ hasText: 'Monitor only' }).waitFor({ timeout: 5000 }).catch(() => {})
  check((await pick.innerText()).includes('Monitor only'), 'the list does not show the new profile')
  check(page.url().endsWith('/sites'), 'choosing a profile opened the website')
  // The Let's Encrypt account has its own menu entry and is gone from Settings.
  await menu("Let's Encrypt account")
  await page.getByRole('heading', { name: "Let's Encrypt account" }).first().waitFor()
  await menu('Settings')
  check(!(await page.getByRole('main').getByRole('link', { name: /Let's Encrypt account/ }).count()), 'Settings still lists the account')
})

step('a website has file tabs, a reverse proxy does not', async () => {
  await menu('Websites')
  await page.getByRole('link', { name: 'Shop', exact: true }).first().click()
  await page.getByRole('tab', { name: 'Files' }).click()
  await page.getByRole('button', { name: 'Upload folder' }).waitFor()
  // The folder on the server carries the website's name.
  await page.getByText('sites/Shop', { exact: true }).waitFor()
  // Versions and Git deploy sit under the files, in the same view.
  await page.getByRole('heading', { name: 'Versions' }).waitFor()
  await page.getByRole('button', { name: 'Save a copy of the live site' }).click()
  await page.getByText(/Version \d+ saved/).waitFor()
  await page.getByRole('heading', { name: 'Git deploy' }).waitFor()
  await page.getByLabel('Repository address').fill('https://example.com/shop.git')
  await page.getByLabel('Folder in the repository').fill('dist')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page.getByText('Git settings saved.').waitFor()
  await page.getByRole('button', { name: 'Deploy now' }).waitFor()
  await page.getByText(/\/api\/v1\/hooks\/deploy\//).first().waitFor()
  // A stored token stays with the server it was entered for.
  const token = page.getByLabel('Access token (private repositories)')
  const saved = () => page.waitForResponse((r) => /\/api\/v1\/sites\/\w+$/.test(r.url()) && r.request().method() === 'PUT')
  const save = async () => { const answer = saved(); await page.getByRole('button', { name: 'Save', exact: true }).click(); return (await answer).status() }
  await token.fill('not-a-real-token')
  check(await save() === 200, 'the token was refused')
  await page.locator('input[placeholder*="stored"]').first().waitFor()
  await page.getByLabel('Repository address').fill('https://git.example.net/shop.git')
  check(await save() === 422, 'the stored token went along to another server')
  await page.getByText(/^Enter a token for the new server/).first().waitFor()
  check(await token.getAttribute('aria-invalid') === 'true', 'the token field is not marked')
  await token.fill('not-a-real-token-2')
  check(await save() === 200, 'a new token for the new server was refused')
  await page.goto(page.url().replace(/#.*$/, '') + '#deploy')
  await page.getByRole('heading', { name: 'Versions' }).waitFor()

  await menu('Reverse proxies')
  await page.getByRole('link', { name: /New reverse proxy/ }).first().click()
  const next = page.getByRole('button', { name: 'Continue', exact: true })
  await page.getByLabel('Name').fill('Notes app')
  const domains = page.getByLabel('Domains', { exact: true })
  await domains.pressSequentially('test.com')
  check(await domains.inputValue() === 'test.com', 'a period split the typed domain')
  await domains.press('Enter')
  await page.getByRole('button', { name: 'Remove test.com', exact: true }).click()
  await domains.pressSequentially('Notes.test')
  await domains.press('Enter')
  await page.getByRole('button', { name: 'Remove notes.test', exact: true }).waitFor()
  await page.getByLabel('Address of the app').fill('http://127.0.0.1:9')
  await next.click() // HTTPS
  await page.getByRole('button', { name: 'Review website' }).click()
  await page.getByRole('button', { name: 'Save as draft' }).click()
  await page.getByRole('heading', { name: /Notes app/ }).waitFor()
  await page.getByRole('tab', { name: 'Configuration' }).click()
  await page.getByRole('tab', { name: 'Routes' }).waitFor()
  for (const name of ['Files', 'Versions']) {
    check(!(await page.getByRole('tab', { name }).count()), `a reverse proxy shows the ${name} tab`)
  }
})

step('report links keep the selected website and period', async () => {
  await open('/analytics')
  await page.getByRole('radio', { name: '7 days' }).click()
  await page.getByRole('combobox', { name: 'Website', exact: true }).click()
  await page.getByRole('option', { name: /Shop/ }).first().click()
  await page.waitForURL(url => !!url.searchParams.get('site'))
  const site = new URL(page.url()).searchParams.get('site')
  await page.getByRole('main').getByRole('link', { name: /Access logs/ }).click()
  await page.waitForURL(url => url.pathname === '/logs' && url.searchParams.get('site') === site)
  await open('/security')
  await page.getByRole('radio', { name: '7 days' }).click()
  await page.getByRole('link', { name: /View blocked/ }).click()
  await page.waitForURL(url => url.searchParams.get('hours') === '168' && url.searchParams.get('action') === 'block')
  await page.getByRole('button', { name: 'Reset filters' }).click()
  await page.waitForURL(url => !url.search)
})

step('the audit log filters by area', async () => {
  await menu('Audit log')
  await page.getByRole('heading', { name: 'Audit log' }).waitFor()
  await page.getByText('auth.login').first().waitFor()
  // Only the content scrolls. The window is made low, so that also a short list is longer than it.
  const size = page.viewportSize()
  await page.setViewportSize({ width: 1280, height: 400 })
  const empty = await page.evaluate(() => ({
    list: document.querySelector('main').scrollHeight - document.querySelector('main').clientHeight,
    page: document.scrollingElement.scrollHeight - innerHeight,
  }))
  if (size) await page.setViewportSize(size)
  check(empty.list > 0, 'the audit log is too short to test scrolling')
  check(empty.page <= 0, `the page scrolls ${empty.page} pixels past the audit log`)
  await page.getByRole('combobox', { name: 'Area' }).click()
  await page.getByRole('option', { name: 'Websites, redirects, TCP / UDP' }).click()
  await page.getByText('site.create').first().waitFor()
  await page.waitForFunction(() => !document.body.innerText.includes('auth.login'))
  check(!(await page.getByText('config.publish').count()), 'the Websites area lists a publish entry')
  await page.getByRole('combobox', { name: 'Area' }).click()
  await page.getByRole('option', { name: 'Publishing and import' }).click()
  await page.getByText('config.publish').first().waitFor()
  await page.waitForFunction(() => !document.body.innerText.includes('site.create'))
})

step("the header with the visitor's address is set for a CDN", async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/engine'); dispatchEvent(new PopStateEvent('popstate')) })
  const header = page.getByLabel("Header with the visitor's address")
  await header.fill('CF-Connecting-IP')
  // Without a trusted proxy the header would never be believed, and the page says so.
  await page.getByText('Without trusted proxy addresses this header is ignored.').waitFor()
  await header.fill('Not A Header')
  await page.getByRole('button', { name: /^Save/ }).first().click()
  await page.getByText('Write the name of a header').first().waitFor()
  await header.fill('CF-Connecting-IP')
  await page.getByRole('button', { name: /^Save/ }).first().click()
  await page.getByText('Write the name of a header').first().waitFor({ state: 'detached' })
  const saved = await page.evaluate(() => fetch('/api/v1/settings/engine').then((r) => r.json()))
  check(saved.settings.clientIPHeader === 'CF-Connecting-IP', 'the header was not saved: ' + JSON.stringify(saved.settings.clientIPHeader))
})

step('each CDN in front of Wabby can have a header of its own', async () => {
  const add = page.getByRole('button', { name: 'Add a CDN' })
  await add.click()
  const first = page.getByRole('group', { name: 'CDN 1' })
  await first.getByLabel("Header with the visitor's address").fill('CDN-SRC-IP')
  await first.getByLabel('Addresses it connects from').fill('198.51.100.0/24')
  await first.getByLabel('Name').fill('CDNetworks')
  await add.click()
  // A CDN without addresses could never be believed: the form says what is missing.
  await page.getByRole('button', { name: /^Save/ }).first().click()
  await page.getByText('Enter the addresses or ranges this CDN connects from, or choose an IP list.').first().waitFor()
  await page.getByRole('button', { name: 'Remove CDN 2' }).click()
  await page.getByRole('button', { name: /^Save/ }).first().click()
  await page.getByText('Enter the addresses or ranges this CDN connects from, or choose an IP list.').first().waitFor({ state: 'detached' })
  const saved = await page.evaluate(() => fetch('/api/v1/settings/engine').then((r) => r.json()))
  const p = saved.settings.proxies
  check(p.length === 1 && p[0].name === 'CDNetworks' && p[0].header === 'CDN-SRC-IP' && p[0].ranges.join() === '198.51.100.0/24',
    'the CDN was not saved: ' + JSON.stringify(p))
  check(saved.settings.clientIPHeader === 'CF-Connecting-IP', 'the general header changed: ' + saved.settings.clientIPHeader)
})

step('IP lists: a typed list is made, found by address and used by an IP rule', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/security/lists'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('heading', { name: 'IP lists', exact: true }).waitFor()
  await page.getByRole('button', { name: 'New list' }).click()
  const drawer = page.getByRole('dialog', { name: 'New IP list' })
  await drawer.getByLabel('Name', { exact: true }).fill('Office networks')
  await drawer.getByLabel('Addresses and ranges').fill('198.51.100.0/24\n203.0.113.9  # the VPN\nnot an address')
  await drawer.getByRole('button', { name: 'Save' }).click()
  await page.getByText(/IP list created\. 2 entries/).first().waitFor()
  await page.getByRole('cell', { name: 'Office networks', exact: true }).waitFor()
  await page.getByLabel('IP address').fill('198.51.100.77')
  await page.getByRole('button', { name: 'Find', exact: true }).click()
  await page.getByRole('status').filter({ hasText: 'is in Office networks' }).waitFor()

  await page.evaluate(() => { history.pushState({}, '', '/security/ip'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('button', { name: 'Add rule' }).first().click()
  const rule = page.getByRole('dialog', { name: 'New IP rule' })
  await rule.getByRole('radio', { name: 'An IP list' }).click()
  await rule.getByRole('combobox', { name: 'IP list' }).click()
  await page.getByRole('option', { name: /Office networks/ }).click()
  await rule.getByLabel('Drop the connection').check()
  await rule.getByRole('button', { name: 'Save' }).click()
  await rule.waitFor({ state: 'hidden' })
  await page.getByRole('cell', { name: 'Office networks', exact: true }).waitFor()
  const rules = await page.evaluate(() => fetch('/api/v1/ip-rules').then((r) => r.json()))
  const made = rules.find((r) => r.data.listId)
  check(made && made.data.action === 'deny' && made.data.drop === true && !made.data.cidr, 'the list rule was not saved: ' + JSON.stringify(rules))
  // A list that a rule uses cannot be deleted.
  const lists = await page.evaluate(() => fetch('/api/v1/ip-lists').then((r) => r.json()))
  const office = lists.find((l) => l.name === 'Office networks')
  check(office && office.usedBy.length === 1, 'the list does not say where it is used: ' + JSON.stringify(office))
  await page.evaluate(() => { history.pushState({}, '', '/security/lists'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('button', { name: 'Actions for Office networks' }).click()
  await page.getByRole('menuitem', { name: 'Delete' }).click()
  const ask = page.getByRole('dialog', { name: 'Delete IP list?' })
  await ask.getByText('It is still used by').waitFor()
  await ask.getByRole('button', { name: 'Delete' }).click()
  await ask.getByText(/still used by/).last().waitFor()
  await ask.getByRole('button', { name: 'Cancel' }).click()
  await page.evaluate(() => { history.pushState({}, '', '/security/ip'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('button', { name: /^Delete rule List: Office networks/ }).click()
  await page.getByRole('dialog', { name: 'Delete IP rule?' }).getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('cell', { name: 'Office networks', exact: true }).waitFor({ state: 'detached' })
})

step('custom rules: a rule on a profile is tried on a request and saved', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/security/rules'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('heading', { name: 'Custom rules' }).first().waitFor()
  const card = page.getByRole('main')
  await card.getByRole('button', { name: 'Add a rule' }).click()
  await card.getByLabel('Name', { exact: true }).fill('No admin area')
  await card.getByLabel('Condition 1: value').fill('/admin')
  await card.getByRole('button', { name: 'Try on a request' }).click()
  const test = page.getByRole('dialog', { name: 'Try the rules on a request' })
  await test.getByLabel('Address', { exact: true }).fill('https://shop.example.com//ADMIN/users')
  await test.getByRole('button', { name: 'Try' }).click()
  await test.getByText('No admin area decides: the request is blocked.').waitFor()
  await test.getByLabel('Address', { exact: true }).fill('/shop')
  await test.getByRole('button', { name: 'Try' }).click()
  await test.getByText('No rule matches.').waitFor()
  await test.getByRole('button', { name: 'Close' }).last().click()
  await card.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByText('Saved to the draft.').first().waitFor()
  const profiles = await page.evaluate(() => fetch('/api/v1/profiles').then((r) => r.json()))
  const withRule = profiles.find((p) => p.data.customRules?.length)
  check(withRule && withRule.data.customRules[0].name === 'No admin area' && withRule.data.customRules[0].id, 'the rule was not saved: ' + JSON.stringify(profiles.map((p) => p.data.customRules)))
})

step('Cache: the disk is switched on, and an address and the whole cache are cleared', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/cache'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('heading', { name: 'What it holds now' }).waitFor()
  await page.getByText('Off', { exact: true }).waitFor()
  await page.getByLabel('Also keep cached answers on disk').check()
  await page.getByLabel('Disk space').fill('2048')
  await page.getByLabel('Largest answer to cache').fill('64')
  await page.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByText('Saved to the draft.').first().waitFor()
  const saved = await page.evaluate(() => fetch('/api/v1/settings/engine').then((r) => r.json()))
  check(saved.settings.cacheDiskMB === 2048 && saved.settings.cacheMaxObjectMB === 64 && saved.settings.cacheMaxAgeHours === 168,
    'cache settings not saved: ' + JSON.stringify(saved.settings))
  await page.getByLabel('Clear one address').fill('shop.example.com/images/')
  await page.getByRole('button', { name: 'Clear', exact: true }).click()
  await page.getByText(/Cache cleared: \d+ answers? removed\./).first().waitFor()
  check(await page.getByLabel('Clear one address').inputValue() === '', 'the address stays after clearing')
  await page.getByRole('button', { name: 'Clear the whole cache' }).click()
  const dialog = page.getByRole('dialog', { name: 'Clear the whole cache?' })
  await dialog.getByRole('button', { name: 'Clear cache' }).click()
  await dialog.waitFor({ state: 'hidden' })
  // Put the setting back so later steps publish what they expect.
  await page.getByLabel('Also keep cached answers on disk').uncheck()
  await page.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByText('Saved to the draft.').first().waitFor()
})

step('the space for uploads to PHP websites is changed', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/engine#limits'); dispatchEvent(new PopStateEvent('popstate')) })
  const space = page.getByLabel('Space for uploads to PHP websites')
  await space.waitFor()
  check(await space.inputValue() === '4096', 'the default is not shown: ' + await space.inputValue())
  const save = async (mb) => {
    await space.fill(mb)
    // The answer and not the message: that of the save before may still be there.
    const answer = page.waitForResponse((r) => r.url().endsWith('/api/v1/settings/engine') && r.request().method() === 'PUT')
    await page.getByRole('button', { name: 'Save to draft' }).click()
    check((await answer).ok(), `saving ${mb} MB was refused`)
    const saved = await page.evaluate(() => fetch('/api/v1/settings/engine').then((r) => r.json()))
    check(saved.settings.phpUploadSpaceMB === Number(mb), `not saved as ${mb} MB: ` + saved.settings.phpUploadSpaceMB)
  }
  await save('8192')
  await save('4096') // so that later steps publish what they expect
})

step('the CrowdSec key stays with its server', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/engine#lookups'); dispatchEvent(new PopStateEvent('popstate')) })
  const save = async () => {
    const answer = page.waitForResponse((r) => r.url().endsWith('/api/v1/settings/engine') && r.request().method() === 'PUT')
    await page.getByRole('button', { name: 'Save to draft' }).click()
    return (await answer).status()
  }
  const use = page.getByRole('switch', { name: 'Use CrowdSec decisions' })
  const address = page.getByLabel('Address of the CrowdSec API')
  const key = page.getByLabel('Bouncer key')
  await use.click()
  await address.fill('http://crowdsec.test:8080')
  await key.fill('not-a-real-key')
  check(await save() === 204, 'the address and the key were refused')
  await address.fill('http://other.test:8080')
  await key.fill('')
  check(await save() === 422, 'the stored key went along to another server')
  await page.getByText(/^Enter the key for the new server/).first().waitFor()
  check(await key.getAttribute('aria-invalid') === 'true', 'the key field is not marked')
  await address.fill('') // later steps publish what they expect
  await use.click()
  check(await save() === 204, 'CrowdSec could not be turned off')
})

step('Data retention: access log files are kept for a number of days', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/retention'); dispatchEvent(new PopStateEvent('popstate')) })
  const card = page.locator('section, div').filter({ has: page.getByRole('heading', { name: 'Access log files' }) }).last()
  await page.getByLabel('Delete files older than').fill('14')
  await page.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByText('Saved to the draft.').first().waitFor()
  const saved = await page.evaluate(() => fetch('/api/v1/settings/engine').then((r) => r.json()))
  check(saved.settings.accessLog.maxAgeDays === 14 && saved.settings.accessLog.maxFiles >= 1, 'access log retention not saved: ' + JSON.stringify(saved.settings.accessLog))
  check(await card.count() > 0, 'no Access log files card')
  await page.getByLabel('Delete files older than').fill('0')
  await page.getByRole('button', { name: 'Save to draft' }).click()
  await page.getByText('Saved to the draft.').first().waitFor()
})

step('Account: first and last name, and a profile picture', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/account'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByLabel('First name').fill('Ada')
  await page.getByLabel('Last name').fill('Lovelace')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page.getByText('Profile saved.').waitFor()
  await page.locator('a[title="Your account"]').getByText('Ada Lovelace').waitFor()
  // A wide JPEG made in the page: the console cuts it to a square of 256 pixels before sending.
  const pic = await page.evaluate(async () => {
    const c = document.createElement('canvas')
    c.width = 900
    c.height = 500
    const g = c.getContext('2d')
    g.fillStyle = '#2f6bff'
    g.fillRect(0, 0, 900, 500)
    const b = await new Promise((r) => c.toBlob(r, 'image/jpeg', 0.9))
    return Array.from(new Uint8Array(await b.arrayBuffer()))
  })
  await page.getByLabel('Profile picture').setInputFiles({ name: 'me.jpg', mimeType: 'image/jpeg', buffer: Buffer.from(pic) })
  await page.getByText('Picture saved.').waitFor()
  const img = page.locator('a[title="Your account"]').locator('img')
  await img.waitFor()
  const size = await img.evaluate((i) => (i.complete ? i.naturalWidth : new Promise((r) => (i.onload = () => r(i.naturalWidth)))))
  check(size === 256 && (await img.evaluate((i) => i.naturalHeight)) === 256, 'the picture is not a square of 256 pixels: ' + size)
  await page.getByRole('button', { name: 'Remove', exact: true }).click()
  await page.getByText('Picture removed.').waitFor()
  await page.locator('a[title="Your account"]').getByText('AL', { exact: true }).waitFor()
})

step('About: the version is copied, and the license and the changelog are read in the console', async () => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  await page.evaluate(() => { history.pushState({}, '', '/about'); dispatchEvent(new PopStateEvent('popstate')) })
  const capsule = page.getByRole('button', { name: /^Version \d+\.\d+\.\d+$/ })
  await capsule.waitFor()
  const version = (await capsule.innerText()).replace('Version ', '')
  await capsule.click()
  await page.getByText(`Version ${version} copied.`).waitFor()
  check((await page.evaluate(() => navigator.clipboard.readText())) === version, 'the clipboard does not hold the version')
  await page.getByText('Developed by Fahed Alhammadi').waitFor()
  await page.getByText('© 2026 Fahed Alhammadi', { exact: true }).waitFor()
  check((await page.getByText('All rights reserved').count()) === 0, 'About still says "All rights reserved"')
  for (const name of ['Support', 'Project', 'Legal']) await page.getByRole('heading', { name, exact: true }).waitFor()
  for (const name of ['Help and documentation', 'Send feedback', 'Official website', 'Source code', 'Privacy policy']) {
    check((await page.getByRole('link', { name: new RegExp('^' + name) }).getAttribute('target')) === '_blank', name + ' does not open in a new tab')
  }
  await page.getByRole('link', { name: /^Software license/ }).click()
  await page.getByText('Permission is hereby granted, free of charge').waitFor()
  await page.getByRole('link', { name: 'About Wabby', exact: true }).first().click()
  await page.getByRole('link', { name: /^Third-party licenses/ }).click()
  await page.getByText('IP Geolocation by DB-IP').first().waitFor()
  await page.getByRole('link', { name: 'About Wabby', exact: true }).first().click()
  await page.getByRole('link', { name: /^What's new/ }).click()
  await page.getByText('This version').waitFor()
  check((await page.getByRole('heading', { name: 'Unreleased' }).count()) === 0, 'the changelog page shows what is not released')
})

step('Insights: the small graphs and the legend never cover text, at any width', async () => {
  // A wavy sample in place of the real figures, so every tile has a graph and a long hint.
  let sample = 'the page never asked for the figures'
  await page.route('**/api/v1/insights/overview*', async (route) => {
   try {
    const j = await (await route.fetch()).json()
    const now = Math.floor(Date.now() / 1000)
    j.series = Array.from({ length: 97 }, (_, i) => {
      const w = Math.round(350 + 300 * Math.sin(i / 3))
      return { ts: now - (96 - i) * 900, requests: w, s2: w - 40, s3: 5, s4: 20, s5: 15, blocked: Math.round(w / 50), bytesOut: w * 2100, bytesIn: w * 300, p50Ms: 1 + (i % 4), p95Ms: 80 + (i % 9), detected: 0 }
    })
    Object.assign(j.total, { requests: 33950, blocked: 679, bytesOut: 71295000, errorRate: 4.3, p50Ms: 1, p95Ms: 84, visitors: 412 })
    Object.assign(j.previous, { requests: 0, blocked: 0, bytesOut: 0 })
    await route.fulfill({ json: j })
    sample = 'sent'
   } catch (e) {
    sample = 'failed: ' + String(e)
    await route.continue().catch(() => {})
   }
  })
  try {
    for (const width of [320, 340, 375, 768, 1024, 1280, 1536]) {
      await page.setViewportSize({ width, height: 900 })
      await page.evaluate(() => { history.pushState({}, '', '/analytics'); dispatchEvent(new PopStateEvent('popstate')) })
      // The 24 hours may still be in the page's memory from the dashboard. Seven days were never
      // loaded, so they are asked for now and get the sample.
      await page.getByRole('radio', { name: '7 days' }).click()
      await page.getByText('33,950').first().waitFor().catch(async () => {
        const tiles = await page.locator('#main .rounded-card').first().innerText().catch(() => '?')
        throw new Error(`at ${width} px the sample figures did not show (sample: ${sample}; first tile: ${tiles.replace(/\n/g, ' | ')})`)
      })
      await page.getByText('Nothing to compare yet').first().waitFor()
      await page.getByRole('button', { name: 'Requests', exact: true, pressed: true }).first().waitFor()
      await page.waitForTimeout(500)
      const found = await page.evaluate(() => {
        const out = []
        const hit = (a, b, gap = 0) => a.left < b.right + gap && b.left < a.right + gap && a.top < b.bottom + gap && b.top < a.bottom + gap
        let graphs = 0
        for (const svg of document.querySelectorAll('#main svg[width="84"]')) {
          graphs++
          const tile = svg.closest('.rounded-card')
          const g = svg.getBoundingClientRect()
          const walker = document.createTreeWalker(tile, NodeFilter.SHOW_TEXT)
          for (let n = walker.nextNode(); n; n = walker.nextNode()) {
            if (!n.textContent.trim()) continue
            const range = document.createRange()
            range.selectNodeContents(n)
            for (const r of range.getClientRects()) if (hit(r, g, 2)) out.push(`graph over "${n.textContent.trim()}"`)
          }
          const t = tile.getBoundingClientRect()
          if (g.right > t.right || g.bottom > t.bottom) out.push('a graph leaves its tile')
        }
        if (graphs < 5) out.push(`only ${graphs} small graphs were drawn`)
        for (const fig of document.querySelectorAll('#main figure')) {
          const canvas = fig.querySelector('canvas')
          const list = fig.querySelector('ul')
          if (!canvas || !list) continue
          const c = canvas.getBoundingClientRect()
          const card = fig.closest('.rounded-card')?.getBoundingClientRect()
          for (const b of list.querySelectorAll('button')) {
            const r = b.getBoundingClientRect()
            if (r.top < c.bottom - 1) out.push(`legend "${b.textContent}" lies on the plot`)
            if (card && (r.right > card.right || r.left < card.left)) out.push(`legend "${b.textContent}" leaves its card`)
          }
        }
        return out
      })
      check(found.length === 0, `at ${width} px: ${[...new Set(found)].join('; ')}`)
      check(!(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)), `at ${width} px the page scrolls sideways`)
    }
    // On the narrowest phone the last period can still be reached, and the top bar is not cut.
    await page.setViewportSize({ width: 320, height: 900 })
    await page.getByRole('radio', { name: '90 days' }).click()
    await page.getByRole('radio', { name: '7 days' }).click()
    const bar = await page.evaluate(() => {
      const badge = [...document.querySelectorAll('header span')].find((e) => /online|offline/.test(e.textContent) && e.className.includes('rounded-md')).getBoundingClientRect()
      const search = document.querySelector('header button[aria-label="Search"]').getBoundingClientRect()
      return badge.right <= search.left
    })
    check(bar, 'at 320 px the engine status runs under the search button')
    await page.setViewportSize({ width: 1280, height: 900 })
    await page.waitForTimeout(300)
    // A line of the chart is switched off and on again from the legend, also by keyboard.
    const key = page.locator('#main figure').first().getByRole('button', { name: 'Blocked', exact: true })
    await key.focus()
    await page.keyboard.press('Enter')
    check((await key.getAttribute('aria-pressed')) === 'false', 'the legend did not switch the line off')
    await page.keyboard.press('Enter')
    check((await key.getAttribute('aria-pressed')) === 'true', 'the legend did not switch the line on again')
    // The dashboard has tiles of its own, with a graph across the foot. Same rule there.
    await page.route('**/api/v1/insights/overview*', async (route) => {
      const j = await (await route.fetch()).json()
      const now = Math.floor(Date.now() / 1000)
      j.series = Array.from({ length: 97 }, (_, i) => { const w = Math.round(350 + 300 * Math.sin(i / 3)); return { ts: now - (96 - i) * 900, requests: w, s2: w - 40, s3: 5, s4: 20, s5: 15, blocked: Math.round(w / 50), bytesOut: w * 2100, bytesIn: w * 300, p50Ms: 2, p95Ms: 80, detected: 0 } })
      Object.assign(j.total, { requests: 33951, blocked: 679, bytesOut: 71295000, visitors: 412 })
      Object.assign(j.previous, { requests: 0, blocked: 0, bytesOut: 0 })
      await route.fulfill({ json: j })
    })
    for (const width of [320, 375, 768, 1024, 1280, 1536, 1700]) {
      await page.setViewportSize({ width, height: 900 })
      await page.evaluate(() => { history.pushState({}, '', '/'); dispatchEvent(new PopStateEvent('popstate')) })
      await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
      // The dashboard asks again every half minute and when it is opened with old figures.
      await page.getByText('33,951').first().waitFor({ timeout: 45000 })
      await page.waitForTimeout(400)
      const found = await page.evaluate(() => {
        const out = []
        let graphs = 0
        for (const svg of document.querySelectorAll('#main ul a svg[preserveAspectRatio="none"]')) {
          graphs++
          const tile = svg.closest('a')
          const g = svg.getBoundingClientRect()
          const walker = document.createTreeWalker(tile, NodeFilter.SHOW_TEXT)
          for (let n = walker.nextNode(); n; n = walker.nextNode()) {
            if (!n.textContent.trim()) continue
            const range = document.createRange()
            range.selectNodeContents(n)
            for (const r of range.getClientRects()) if (r.left < g.right && g.left < r.right && r.top < g.bottom && g.top < r.bottom - 1) out.push(`graph over "${n.textContent.trim()}"`)
          }
        }
        if (graphs < 3) out.push(`only ${graphs} small graphs were drawn`)
        return out
      })
      check(found.length === 0, `dashboard at ${width} px: ${[...new Set(found)].join('; ')}`)
    }
  } finally {
    await page.unroute('**/api/v1/insights/overview*')
    await page.setViewportSize({ width: 1280, height: 900 })
  }
})

step('security profile: app answers are hidden and checked', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/security/policies'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('cell', { name: /^Balanced/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Edit security profile' })
  await dialog.getByRole('tab', { name: 'App answers' }).click()
  await dialog.getByRole('switch', { name: 'Hide the server software' }).click()
  await dialog.getByRole('switch', { name: 'Hide app error pages' }).click()
  await dialog.getByRole('radiogroup', { name: 'Check answers for data leaks' }).getByRole('radio', { name: 'Block' }).click()
  await dialog.getByText('Each checked answer is held').waitFor()
  await dialog.getByLabel('Check answers up to').fill('256')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await dialog.waitFor({ state: 'hidden' })
  const p = await page.evaluate(() => fetch('/api/v1/profiles/balanced').then((r) => r.json()))
  const r = p.data.responses
  check(r && r.hideServer && r.hideErrors && r.inspect === 'block' && r.inspectLimitBytes === 256 * 1024, 'saved: ' + JSON.stringify(r))
})

step('the Deployments page is gone from the menu and sends old links to Files', async () => {
  check(!(await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Deployments' }).count()), 'the menu still has Deployments')
  await page.evaluate(() => { history.pushState({}, '', '/deployments'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.waitForURL((u) => u.pathname === '/files')
  await page.getByRole('heading', { name: 'Versions' }).waitFor()
})

step('a folder without a website is listed on Files and can be deleted', async () => {
  const dir = process.env.WABBY_WEB_SITES_DIR + '/left over.com'
  mkdirSync(dir, { recursive: true })
  writeFileSync(dir + '/index.html', 'old')
  // Open Files afresh inside the app (a full page load waits on the live stream).
  await page.evaluate(() => { history.pushState({}, '', '/sites'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('heading', { name: 'Websites', exact: true }).waitFor()
  await page.evaluate(() => { history.pushState({}, '', '/files'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('heading', { name: 'Folders without a website' }).waitFor()
  await page.getByText('left over.com', { exact: true }).waitFor()
  await page.getByRole('button', { name: 'Delete folder left over.com' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('heading', { name: 'Folders without a website' }).waitFor({ state: 'detached' })
  check(!existsSync(dir), 'the folder is still on disk')
})

// The console at the server's IP address on port 80, as on a new installation. It stays open from
// step to step, to see it being closed.
const atAddress = `http://192.0.2.20:${httpPort}`
const consoleName = 'console.example.test'
const consoleURL = `https://${consoleName}:${httpsPort}`
const within = (p, to) => p.evaluate((to) => { history.pushState({}, '', to); dispatchEvent(new PopStateEvent('popstate')) }, to)
const secureWindow = (p) => p.getByRole('dialog', { name: 'Secure Wabby' })
let plain
async function signInAt(url) {
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 }, ignoreHTTPSErrors: true })
  const p = await ctx.newPage()
  p.setDefaultTimeout(10000)
  p.on('pageerror', (e) => pageErrors.push(String(e)))
  await p.goto(url + '/login', { waitUntil: 'domcontentloaded' })
  await p.getByLabel('Username').fill('admin')
  await p.getByLabel('Password').fill(password)
  await p.getByRole('button', { name: 'Sign in', exact: true }).click()
  await p.getByRole('heading', { name: 'Dashboard' }).waitFor()
  return p
}
// No page may scroll on past its content, or sideways.
// Whether a text can be read now: on the screen, and under nothing else such as the save bar.
const readable = (locator) => locator.evaluate((el) => {
  const r = el.getBoundingClientRect()
  const top = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)
  return !!top && (el.contains(top) || top.contains(el))
})

async function fits(p, what) {
  for (const width of [1280, 390]) {
    await p.setViewportSize({ width, height: 900 })
    const over = await p.evaluate(() => {
      const main = document.querySelector('main')
      const last = Math.max(...[...main.querySelectorAll('*')].map((e) => e.getBoundingClientRect().bottom))
      const long = main.scrollHeight > main.clientHeight ? main.scrollHeight - main.scrollTop - (last - main.getBoundingClientRect().top) : 0
      return { document: document.documentElement.scrollHeight - innerHeight, side: Math.max(document.documentElement.scrollWidth - innerWidth, main.scrollWidth - main.clientWidth), long: Math.round(long) }
    })
    check(over.document <= 0 && over.side <= 0 && over.long <= 40, `${what} at ${width} px: ${JSON.stringify(over)}`)
  }
  await p.setViewportSize({ width: 1280, height: 900 })
}

step('the notice about plain HTTP shows only over the network, and "Not now" is remembered', async () => {
  await open('/')
  await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
  await page.waitForTimeout(500)
  const text = 'This connection is not encrypted'
  check((await page.getByText(text).count()) === 0, 'the notice shows on this computer itself, where a tunnel ends')
  plain = await signInAt(atAddress)
  const notice = plain.getByRole('status', { name: 'Connection' })
  await notice.getByText(text).waitFor()
  await fits(plain, 'the dashboard with the notice')
  await notice.getByRole('button', { name: 'Not now' }).click()
  await notice.waitFor({ state: 'detached' })
  await plain.reload({ waitUntil: 'domcontentloaded' })
  await plain.getByRole('heading', { name: 'Dashboard' }).waitFor()
  await plain.waitForTimeout(500)
  check((await notice.count()) === 0, 'the notice came back')
})

step('Secure Wabby: from the IP address to a name with HTTPS', async () => {
  // As on a new installation: an earlier step may have added a DNS provider.
  await plain.route('**/api/v1/dns-providers', (route) => route.fulfill({ json: [] }))
  await within(plain, '/setup')
  const first = plain.getByRole('listitem').filter({ hasText: 'Secure Wabby' })
  await fits(plain, 'Getting started')
  await first.getByRole('button', { name: 'Set up' }).click()
  const dialog = secureWindow(plain)
  const name = dialog.getByLabel('Name for Wabby')
  const next = dialog.getByRole('button', { name: 'Next' })
  await dialog.getByText('192.0.2.20').waitFor()
  check(await name.evaluate((el) => el === document.activeElement), 'the focus is not on the name')
  check(await next.isDisabled(), 'it goes on without a name')
  await name.fill('192.0.2.1')
  await dialog.getByText('Write a full name such as wabby.example.com, not an IP address.').waitFor()
  check(await next.isDisabled(), 'an IP address can be used as the name')
  await name.fill('shop.test')
  await dialog.getByText('“Shop” already uses this name.').waitFor()
  check(await next.isDisabled(), 'the name of a website can be used')
  await name.fill('https://Console.Example.test/')
  await next.click()
  const kinds = dialog.getByRole('group', { name: 'Certificate' })
  await kinds.getByText("Let's Encrypt, through DNS").click()

  // Everything Let's Encrypt needs is asked for here, and beside the key it says that others can read it.
  await dialog.getByRole('button', { name: 'Add a DNS provider' }).click()
  const provider = plain.getByRole('dialog', { name: 'New DNS provider' })
  await provider.getByText('This page is not encrypted yet').waitFor()
  await provider.getByRole('button', { name: 'Cancel' }).click()
  await dialog.getByLabel('Your email address').waitFor()
  // What is wrong has to be seen, also where the window scrolls.
  const wrong = dialog.getByText('Choose your DNS provider, or add one.')
  for (const [width, height] of [[375, 720], [1280, 800]]) {
    await plain.setViewportSize({ width, height })
    await dialog.getByRole('button', { name: 'Publish and test' }).click()
    await wrong.waitFor()
    await plain.waitForTimeout(200)
    const [at, foot] = [await wrong.boundingBox(), await dialog.getByRole('button', { name: 'Publish and test' }).boundingBox()]
    check(at.y > 0 && at.y + at.height <= foot.y, `the error is out of sight at ${width} px: ${at.y}, the button is at ${foot.y}`)
  }
  await plain.setViewportSize({ width: 1280, height: 900 })
  await kinds.getByText("Wabby's own certificate").click()
  check((await wrong.count()) === 0, 'the error of another certificate stays')
  await dialog.getByRole('button', { name: 'Back' }).click()
  check((await name.inputValue()).includes('Console.Example.test'), 'Back lost the name')
  await next.click()
  await kinds.getByText('A certificate you have').click()
  await dialog.getByRole('button', { name: 'Publish and test' }).click()
  const none = dialog.getByText(`Import a certificate that covers ${consoleName}, or choose another way.`)
  await none.waitFor()
  await dialog.getByRole('button', { name: 'Import a certificate' }).click()
  await none.waitFor({ state: 'detached' })
  const importing = plain.getByRole('dialog', { name: 'Import a certificate' })
  await importing.getByText("finish here with Wabby's own certificate first").waitFor()
  await importing.getByRole('button', { name: 'Cancel' }).click()
  await kinds.getByText("Wabby's own certificate").click()

  // Another change in the draft is shown before it goes live with this one.
  const { csrf } = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const other = await page.request.post(base + '/api/v1/redirects', { headers: { 'X-CSRF-Token': csrf }, data: { data: { name: 'Old shop', enabled: true, domains: ['old-shop.test'], to: 'http://shop.test', code: 302, preservePath: true, preserveQuery: true, tls: false } } })
  check(other.ok(), 'the redirect was not made: ' + (await other.text()))
  // A public address that somebody chose is not replaced without a question.
  const settings = await (await page.request.get(base + '/api/v1/settings')).json()
  const chosen = await page.request.put(base + '/api/v1/settings', { headers: { 'X-CSRF-Token': csrf }, data: { ...settings, publicUrl: 'https://old.example.test' } })
  check(chosen.ok(), 'the public address was not saved: ' + (await chosen.text()))
  await dialog.getByRole('button', { name: 'Publish and test' }).click()
  const review = plain.getByRole('dialog', { name: 'Review and publish' })
  await review.getByText('Old shop').waitFor()
  await review.getByRole('button', { name: 'Publish', exact: true }).click()

  // No DNS service knows the name. That is advice and does not stop anybody, but it is not a success.
  await dialog.getByText('The name is not known yet').waitFor()
  for (const line of ['The certificate is ready', 'The secure address opens', 'The sign-in page answers']) await dialog.getByText(line).waitFor()
  if (shots) await plain.screenshot({ path: `${shots}/secure-test.png` })
  await dialog.getByRole('button', { name: 'Back' }).waitFor()
  await dialog.getByRole('button', { name: 'Finish' }).click()
  const almost = plain.getByRole('dialog', { name: 'Almost done: the name does not lead here yet' })
  await almost.waitFor()
  if (shots) await plain.screenshot({ path: `${shots}/secure-almost.png` })
  const publicURL = async () => (await (await page.request.get(base + '/api/v1/settings')).json()).publicUrl
  check(await publicURL() === 'https://old.example.test', 'a name that nobody finds became the public address')
  // From here on the name is found.
  await plain.route('**/console-access/test', (route) => route.fulfill({ json: { name: consoleName, url: consoleURL, works: true, lines: ['name', 'certificate', 'address', 'page'].map((id) => ({ id, state: 'ok', text: 'Fine.' })) } }))
  await almost.getByRole('button', { name: 'Test again' }).click()
  await dialog.getByText('Fine.').first().waitFor()
  check((await dialog.getByRole('button', { name: 'Back' }).count()) === 0, 'a test that passed can still go back')
  await dialog.getByRole('button', { name: 'Finish' }).click()
  await plain.unroute('**/console-access/test')
  const ask = plain.getByRole('dialog', { name: 'Use this as the public address too?' })
  await ask.getByText('https://old.example.test').waitFor()
  check(await publicURL() === 'https://old.example.test', 'the public address was replaced without a question')
  await ask.getByRole('button', { name: 'Use the new address' }).click()
  const done = plain.getByRole('dialog', { name: 'Wabby is secure' })
  await done.getByText('Sign in once at the new address.').waitFor()
  check(await publicURL() === consoleURL, 'the public address is ' + (await publicURL()))
  check(await done.getByRole('link', { name: 'Open ' + consoleURL }).getAttribute('href') === consoleURL, 'the button does not open the new address')
  await done.getByRole('button', { name: 'Close' }).click()

  const site = (await (await page.request.get(base + '/api/v1/sites')).json()).find((x) => x.data.domains[0] === consoleName)
  check(site && site.data.type === 'console' && site.data.routes[0].action.type === 'console' && site.data.tls.enabled && site.data.certMode === 'internal',
    'console website: ' + JSON.stringify(site && site.data))
  // Not ticked before somebody signed in there.
  await first.getByText('and sign in there once to finish').waitFor()
  await first.getByRole('button', { name: 'Finish' }).waitFor()
  const notice = plain.getByRole('status', { name: 'Connection' })
  await notice.getByText('Wabby has a secure address').waitFor()

  // While the websites are off, that address is off too.
  const engine = await (await page.request.get(base + '/api/v1/engine/status')).json()
  await plain.route('**/api/v1/engine/status', (route) => route.fulfill({ json: { ...engine, status: { ...engine.status, withoutWebsites: true } } }))
  await plain.reload({ waitUntil: 'domcontentloaded' })
  await plain.getByText('All websites are off.').waitFor()
  await notice.waitFor({ state: 'detached' })
  await within(plain, '/settings/address')
  await plain.getByText('Off, like all websites').waitFor()
  await plain.unroute('**/api/v1/engine/status')
  await within(plain, '/setup')
  await plain.reload({ waitUntil: 'domcontentloaded' })
  await notice.waitFor()
})

step('a test that fails says so, and that nothing is broken', async () => {
  const lines = [
    { id: 'name', state: 'ok', text: 'The name leads to 192.0.2.20.' }, { id: 'certificate', state: 'waiting', text: 'On its way.' },
    { id: 'address', state: 'skipped', text: 'Not tested.' }, { id: 'page', state: 'skipped', text: 'Not tested.' }]
  let asked = 0
  // Waits for the certificate by itself, then fails.
  await plain.route('**/console-access/test', (route) => {
    if (++asked > 1) lines[1] = { id: 'certificate', state: 'failed', text: 'The certificate could not be issued.' }
    return route.fulfill({ json: { name: consoleName, url: consoleURL, works: false, lines } })
  })
  try {
    await plain.getByRole('listitem').filter({ hasText: 'Secure Wabby' }).getByRole('button', { name: 'Finish' }).click()
    const dialog = secureWindow(plain)
    await dialog.getByText('The certificate is on its way').waitFor()
    await dialog.getByText('There is no valid certificate').waitFor()
    await dialog.getByText(`Nothing is broken. Wabby still opens at ${atAddress}.`).waitFor()
    check((await dialog.getByRole('button', { name: 'Finish' }).count()) === 0, 'a failed test can be finished')
    await plain.waitForTimeout(3500)
    check(asked === 2, `a failed test was repeated by itself: ${asked}`)
    await dialog.getByRole('button', { name: 'Back' }).click()
    await dialog.getByRole('button', { name: 'Publish and test' }).waitFor()
    await dialog.getByRole('button', { name: 'Close' }).click()
    // The name leads somewhere else, perhaps to a proxy that Wabby does not know yet.
    await plain.unroute('**/console-access/test')
    await plain.route('**/console-access/test', (route) => route.fulfill({ json: { name: consoleName, url: consoleURL, works: true, lines: ['name', 'certificate', 'address', 'page'].map((id) => ({ id, state: id === 'name' ? 'unsure' : 'ok', text: 'Fine.' })) } }))
    await plain.getByRole('listitem').filter({ hasText: 'Secure Wabby' }).getByRole('button', { name: 'Finish' }).click()
    await dialog.getByRole('button', { name: 'Finish' }).click()
    const once = plain.getByRole('dialog', { name: 'Almost done: open the address once' })
    await once.getByText('Does the name lead to a proxy of your own?').waitFor()
    await once.getByRole('button', { name: 'Close' }).click()
  } finally {
    await plain.unroute('**/console-access/test')
  }
})

step('who can open the console: a list that shuts out its author is refused', async () => {
  await within(plain, '/settings/address')
  const nets = plain.getByRole('radio', { name: /Only trusted networks/ })
  // Here Wabby sees the machine itself, as when Docker hides the visitors.
  await plain.getByText('Trusted networks cannot be set from here').waitFor()
  check(await nets.isDisabled(), 'a list can be chosen although the address is hidden')
  await fits(plain, 'the page Secure address')
  // Every address of this test is one of the machine, so the state and the refusal are given here.
  const real = await plain.evaluate(() => fetch('/api/v1/console-access').then((r) => r.json()))
  const sent = []
  let seenAt = '2001:db8:7::20'
  let saved = {}
  await plain.route('**/api/v1/console-access', (route) => {
    if (route.request().method() === 'GET') return route.fulfill({ json: { ...real, yourAddress: seenAt, addressProblem: '', ...saved } })
    sent.push(route.request().postDataJSON())
    const why = 'Add your own address, 192.168.1.20, or its network. Without it you would lock yourself out.'
    if (sent.length === 1) return route.fulfill({ status: 422, json: { error: { code: 'validation', message: 'Your own address is not in the list.', fields: [{ field: 'networks', message: why }] } } })
    if (!sent.at(-1).proxyOnServer) return route.fulfill({ status: 409, json: { error: { code: 'proxy_on_server', message: '172.18.0.1 is a trusted proxy, and it is also this server or its gateway.' } } })
    saved = { networks: sent.at(-1).networks ?? saved.networks, proxies: '172.18.0.1/32', proxiesId: 'abc', proxiesChanged: !sent.at(-1).approveProxies }
    return route.fulfill({ json: { ...real, yourAddress: '192.168.1.20', addressProblem: '', ...saved } })
  })
  try {
    await plain.reload({ waitUntil: 'domcontentloaded' })
    await plain.getByText('Only trusted networks', { exact: true }).click()
    await plain.getByRole('button', { name: 'Add my network' }).click()
    await plain.getByRole('button', { name: 'Remove 2001:db8:7:0::/64' }).waitFor()
    seenAt = '192.168.1.20'
    await plain.reload({ waitUntil: 'domcontentloaded' })
    await plain.getByText('Only trusted networks', { exact: true }).click()
    const save = plain.getByRole('button', { name: 'Save', exact: true })
    const list = plain.getByLabel('Trusted networks', { exact: true })
    const empty = plain.getByText('Add at least your own network. Wabby sees you at 192.168.1.20.').first()
    for (const [width, height] of [[1280, 900], [390, 844]]) {
      await plain.setViewportSize({ width, height })
      await plain.evaluate(() => document.getElementById('main').scrollTo(0, 0))
      await save.click()
      await empty.waitFor()
      check(await readable(empty), `at ${width} px the reason for an empty list cannot be seen`)
      check(await list.evaluate((el) => el === document.activeElement), `at ${width} px the list is not chosen`)
    }
    check(sent.length === 0, 'an empty list was sent, which means everyone')
    await plain.getByText(/if your devices use both IPv4 and IPv6/).waitFor()
    await list.fill('203.0.113.0/24')
    await list.press('Enter')
    await plain.evaluate(() => document.getElementById('main').scrollTo(0, 0))
    await save.click()
    const refused = plain.getByText('Without it you would lock yourself out.').first()
    await refused.waitFor()
    check(await readable(refused), 'the reason for a refused list cannot be seen')
    await plain.setViewportSize({ width: 1280, height: 900 })
    check((await plain.getByText('networks:').count()) === 0, 'the error has the name of the field in the API')
    await plain.getByRole('button', { name: 'Add my network' }).click()
    await fits(plain, 'the list of trusted networks')
    // A proxy that looks like everybody whom Docker hides is only used after a question.
    const sure = plain.getByRole('dialog', { name: 'Does only your own proxy connect from there?' })
    await save.click()
    await sure.getByText(/^172\.18\.0\.1 is a trusted proxy/).waitFor()
    await sure.getByRole('button', { name: 'Cancel' }).click()
    check(sent.length === 2 && !sent[1].proxyOnServer, 'it was sent without an answer')
    await save.click()
    await sure.getByRole('button', { name: 'Yes, only my proxy' }).click()
    await plain.getByText('Saved. It applies at once.').waitFor()
    check(JSON.stringify(sent.at(-1)) === '{"networks":["203.0.113.0/24","192.168.1.0/24"],"proxyOnServer":true}', 'sent: ' + JSON.stringify(sent))
    await plain.getByText('The trusted proxies changed').waitFor()
    await plain.getByText('This page did not come through any of them').waitFor()
    await plain.getByRole('button', { name: 'Approve them' }).click()
    await sure.getByRole('button', { name: 'Yes, only my proxy' }).click()
    await plain.getByText('The trusted proxies changed').waitFor({ state: 'detached' })
    check(JSON.stringify(sent.at(-1)) === '{"approveProxies":"abc","proxyOnServer":true}', 'sent: ' + JSON.stringify(sent.at(-1)))
  } finally {
    await plain.unroute('**/api/v1/console-access')
  }
  // The other two switches, for real.
  await plain.reload({ waitUntil: 'domcontentloaded' })
  await plain.getByText('Single sign-on asks for no code here').waitFor()
  const save = plain.getByRole('button', { name: 'Save', exact: true })
  await plain.getByRole('switch', { name: 'Require a passkey or two-factor code' }).click()
  await save.click()
  await plain.getByText('Set up two-factor sign-in on your own account first.').first().waitFor()
  await plain.setViewportSize({ width: 390, height: 844 })
  const icons = await plain.locator('p:has-text("Set up two-factor sign-in on your own account first.") > svg').evaluateAll((l) => l.map((el) => el.getBoundingClientRect().width))
  check(icons.length === 1 && icons[0] > 12, `the sign beside the two-factor error is ${icons} px wide`)
  await plain.setViewportSize({ width: 1280, height: 900 })
  await plain.getByRole('button', { name: 'Undo changes' }).click()
  const keep = plain.getByRole('switch', { name: 'Keep the IP address open' })
  for (const on of [true, false]) {
    await keep.click()
    await save.click()
    await save.waitFor({ state: 'detached' })
    const now = await plain.evaluate(() => fetch('/api/v1/console-access').then((r) => r.json()))
    check(now.keepOpen === on, `keepOpen is ${now.keepOpen}`)
  }
})

step('the first sign-in at the name closes the IP address, and the open page there says where to go', async () => {
  const p = await signInAt(consoleURL)
  try {
    await plain.getByRole('heading', { name: 'Wabby has moved to its secure address' }).waitFor()
    check(await plain.getByRole('link', { name: 'Open ' + consoleURL }).getAttribute('href') === consoleURL, 'the page does not lead to the new address')
    check((await visitAs('192.0.2.20', '/login')).status === 404, 'the console still opens at the IP address')
    // The page on the console's own port still works, and stays as it is.
    check((await page.getByText('Wabby has moved').count()) === 0, 'the console says that it moved on its own port too')

    await within(p, '/setup')
    const steps = p.getByRole('listitem')
    await steps.filter({ hasText: 'Secure Wabby' }).getByLabel('Done').waitFor()
    check((await p.getByRole('status', { name: 'Connection' }).count()) === 0, 'the notice shows over HTTPS')
    await steps.filter({ hasText: 'Secure Wabby' }).getByRole('link', { name: 'Open' }).click()
    await p.getByText(`Closed since an administrator signed in at ${consoleName}.`).waitFor()
    await p.getByRole('button', { name: 'Show', exact: true }).click()
    await p.getByRole('dialog', { name: 'The secure address of Wabby' }).getByText(consoleURL).waitFor()
  } finally {
    await p.context().close()
    await plain.context().close()
  }
})

step('a new name for the console: the one in use stays until somebody signed in at the new one', async () => {
  const second = 'second.example.test'
  const secondURL = `https://${second}:${httpsPort}`
  const sites = async () => (await (await page.request.get(base + '/api/v1/sites')).json()).filter((s) => s.data.type === 'console')
  const { csrf } = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const [first] = await sites()
  const rule = await page.request.post(base + '/api/v1/ip-rules', { headers: { 'X-CSRF-Token': csrf }, data: { data: { cidr: '203.0.113.77', action: 'deny', siteId: first.id, reason: 'only here' } } })
  check(rule.ok(), 'the IP rule was not made: ' + (await rule.text()))
  const p = await signInAt(consoleURL)
  const answers = async (url) => {
    const tab = await p.context().newPage() // a new one, because only the browser finds these names
    const status = await tab.goto(url + '/api/healthz').then((r) => r.status(), () => 0)
    await tab.close()
    return status
  }
  let q
  try {
    await within(p, '/settings/address')
    await p.getByRole('button', { name: 'Show', exact: true }).click()
    await p.getByRole('button', { name: 'Change', exact: true }).click()
    const dialog = secureWindow(p)
    await dialog.getByLabel('Name for Wabby').fill(second)
    await dialog.getByText(`${consoleName} goes on to work.`).waitFor()
    await dialog.getByRole('button', { name: 'Next' }).click()
    await dialog.getByRole('button', { name: 'Publish and test' }).click()
    await dialog.getByText('The sign-in page answers').waitFor()
    check(await answers(consoleURL) === 200, 'the name in use is gone: ' + (await answers(consoleURL)))
    await dialog.getByRole('button', { name: 'Finish' }).click()
    const done = p.getByRole('dialog', { name: 'Almost done: the name does not lead here yet' })
    await done.getByRole('link', { name: 'Open ' + secondURL }).waitFor()
    await done.getByText('Sign in at the other address before you remove one.').waitFor()
    const rules = (await (await page.request.get(base + '/api/v1/ip-rules')).json()).filter((r) => r.data.cidr.startsWith('203.0.113.77'))
    check((await sites()).length === 2 && rules.length === 2 && rules[0].data.siteId !== rules[1].data.siteId, 'the new name has not the rules of the old one: ' + JSON.stringify(rules))

    q = await signInAt(secondURL)
    await within(q, '/settings/address')
    await q.getByText(`Closed since an administrator signed in at ${second}.`).waitFor()
    const also = q.getByRole('listitem').filter({ hasText: 'Also opens at' })
    await also.getByText(consoleName).waitFor()
    await also.getByRole('button', { name: 'Remove' }).waitFor()
    await fits(q, 'the page Secure address with two names')
    if (shots) await q.screenshot({ path: `${shots}/secure-two-names.png` })

    // Back to the first one, for the steps after this.
    await (await signInAt(consoleURL)).context().close()
    await within(p, '/')
    await p.reload({ waitUntil: 'domcontentloaded' })
    await within(p, '/settings/address')
    await p.getByRole('listitem').filter({ hasText: 'Also opens at' }).getByRole('button', { name: 'Remove' }).click()
    const review = p.getByRole('dialog', { name: 'Review and publish' })
    await review.getByText(second).first().waitFor()
    check((await review.getByText('can no longer be opened').count()) === 0, 'it warns although the other name goes on to work')
    await review.getByRole('button', { name: 'Publish', exact: true }).click()
    await review.waitFor({ state: 'detached' })
    check(await answers(secondURL) !== 200, 'the removed name still opens the console')
    // A page that is still open there says it, and does not go on as if nothing had happened.
    await q.getByRole('heading', { name: 'This address no longer leads to Wabby' }).waitFor({ timeout: 20000 })
    await q.getByRole('link', { name: 'Open ' + consoleURL }).waitFor()
    check(await answers(consoleURL) === 200 && (await sites()).length === 1, 'the other name was removed too')
    check((await visitAs('192.0.2.20', '/login')).status === 404, 'the IP address opened')
  } finally {
    await p.context().close()
    await q?.context().close()
  }
})

// Operators may write the default error page. It shows at addresses where others are signed in.
step('an error page cannot act as the website', async () => {
  const { csrf } = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const send = async (method, path, data) => {
    const r = await page.request.fetch(base + '/api/v1' + path, { method, headers: { 'X-CSRF-Token': csrf }, data })
    check(r.ok(), `${method} ${path}: ` + (await r.text()))
  }
  const { siteDefaults } = await (await page.request.get(base + '/api/v1/settings/engine')).json()
  const html = `<title>waits</title><script>(async () => {
    let cookies = 'no cookies', answers = 'no answers'
    try { document.cookie; cookies = 'cookies' } catch {}
    try { await (await fetch('/api/healthz')).text(); answers = 'answers' } catch {}
    document.title = 'ran: ' + cookies + ', ' + answers
  })()</script>`
  const p = await signInAt(consoleURL)
  try {
    await send('PUT', '/settings/engine', { siteDefaults: { ...siteDefaults, errorPage: { html } } })
    await send('POST', '/config/publish', { comment: 'an error page' })
    const tab = await p.context().newPage()
    await tab.goto(`http://nobody.example.test:${httpPort}/`)
    await tab.waitForFunction(() => document.title.startsWith('ran'))
    check((await tab.title()) === 'ran: no cookies, no answers', 'the page acts as the website: ' + (await tab.title()))
    await tab.goto(consoleURL + '/a%5Cb')
    check((await tab.title()) === 'This request cannot be handled', 'at the name of the console: ' + (await tab.title()))
    await tab.getByText('Request ID').waitFor()
    check((await tab.evaluate(() => getComputedStyle(document.body).display)) === 'grid', "the styles of Wabby's own page are refused")
    if (shots) await tab.screenshot({ path: `${shots}/error-page.png` })
  } finally {
    await p.context().close()
    await send('PUT', '/settings/engine', { siteDefaults })
    await send('POST', '/config/publish', { comment: 'the error page from before' })
  }
})

step("a certificate that was imported takes the place of Wabby's own one", async () => {
  const p = await signInAt(consoleURL)
  const dir = mkdtempSync(join(tmpdir(), 'wabby-cert-'))
  const { csrf } = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const send = async (method, path, data) => {
    const r = await page.request.fetch(base + '/api/v1' + path, { method, headers: { 'X-CSRF-Token': csrf }, data })
    check(r.ok(), `${method} ${path}: ${await r.text()}`)
    return r.status() === 204 ? null : r.json()
  }
  const issuer = () => new Promise((resolve, reject) => {
    const c = connect({ host: '127.0.0.1', port: Number(httpsPort), servername: consoleName, rejectUnauthorized: false }, () => (resolve(c.getPeerCertificate().issuer.CN), c.destroy()))
    c.on('error', reject)
  })
  try {
    // It ends long before the other one.
    for (const n of ['own', 'other']) execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '20', '-subj', '/CN=Imported', '-addext', `subjectAltName=DNS:${consoleName}`, '-keyout', join(dir, n + '.key'), '-out', join(dir, n + '.pem')], { stdio: 'ignore' })
    const text = (n) => readFileSync(join(dir, n), 'utf8')
    await within(p, '/settings/address')
    const show = p.getByRole('button', { name: 'Show', exact: true })
    await show.focus()
    await p.keyboard.press('Enter')
    await p.getByRole('dialog', { name: 'The secure address of Wabby' }).getByText("Wabby's own certificate").waitFor()
    await p.keyboard.press('Escape')
    await p.getByRole('dialog').waitFor({ state: 'detached' })
    await p.waitForTimeout(100)
    check(await show.evaluate((el) => el === document.activeElement), 'the focus is lost after a window is closed')
    await p.keyboard.press('Enter')
    await p.getByRole('button', { name: 'Change', exact: true }).click()
    const dialog = secureWindow(p)
    await dialog.getByRole('button', { name: 'Next' }).click()
    await dialog.getByRole('group', { name: 'Certificate' }).getByText('A certificate you have').click()
    await dialog.getByRole('button', { name: 'Import a certificate' }).click()
    const importing = p.getByRole('dialog', { name: 'Import a certificate' })
    await importing.getByLabel('Certificate with its chain (PEM)').fill(text('own.pem'))
    await importing.getByLabel('Private key (PEM, without a passphrase)').fill(text('other.key'))
    await importing.getByRole('button', { name: 'Import', exact: true }).click()
    await importing.getByText('does not belong').first().waitFor()
    check((await importing.getByText('keyPem').count()) === 0, 'the error has the name of the field in the API')
    await importing.getByLabel('Private key (PEM, without a passphrase)').fill(text('own.key'))
    await importing.getByLabel('Name (optional)').fill('Zz') // after Wabby's own one in the list
    await importing.getByRole('button', { name: 'Import', exact: true }).click()
    await dialog.getByText(`Wabby will use the certificate for ${consoleName}`).waitFor()
    await dialog.getByRole('button', { name: 'Publish and test' }).click()
    // Nobody knows who issued it, so the review says that browsers may refuse it.
    const review = p.getByRole('dialog', { name: 'Review and publish' })
    await review.getByText('This changes how you reach the console').waitFor()
    await review.getByRole('button', { name: 'Publish', exact: true }).click()
    await dialog.getByText('The sign-in page answers').waitFor()
    for (let i = 0; i < 40 && await issuer() !== 'Imported'; i++) await p.waitForTimeout(250)
    check(await issuer() === 'Imported', 'browsers still get ' + (await issuer()))
    await dialog.getByRole('button', { name: 'Close' }).click()
    await p.getByRole('listitem').filter({ hasText: 'Certificate' }).getByText('Your own certificate').waitFor()

    // The console's website is deleted from its own page: that says where to go.
    const site = (await send('GET', '/sites')).find((s) => s.data.type === 'console')
    await send('PUT', '/sites/' + site.id, { data: { ...site.data, certMode: 'internal' } })
    for (const c of (await send('GET', '/certificates')).filter((c) => c.source === 'imported' && c.domains.includes(consoleName))) await send('DELETE', '/certificates/' + c.id)
    const good = await send('POST', '/config/publish', { comment: 'back' })
    await (await signInAt(consoleURL)).context().close()
    await send('DELETE', '/sites/' + site.id)
    await p.reload({ waitUntil: 'domcontentloaded' })
    await p.getByRole('button', { name: 'Review & publish' }).click()
    await review.getByRole('button', { name: 'Publish', exact: true }).click()
    await p.getByRole('heading', { name: 'This address no longer leads to Wabby' }).waitFor({ timeout: 20000 })
    await p.getByText('Open it at http://SERVER-IP').waitFor()
    if (shots) await p.screenshot({ path: `${shots}/address-gone.png` })
    await send('POST', `/config/revisions/${good.name}/rollback`)
  } finally {
    rmSync(dir, { recursive: true, force: true })
    await p.context().close()
  }
  for (let i = 0; i < 40 && !(await issuer().catch(() => '')); i++) await page.waitForTimeout(250)
  await (await signInAt(consoleURL)).context().close()
})

step('the page Secure address: a file that cannot be read, and people who may not see it', async () => {
  await page.route('**/api/v1/console-access', async (route) => route.fulfill({ json: { ...(await (await route.fetch()).json()), damaged: true, shut: true } }))
  await open('/settings/address')
  await page.getByText('so now nobody can').waitFor()
  for (const c of ['docker exec wabby wabby-entrypoint rm /data/console/access.json', 'docker restart wabby', 'docker exec wabby wabby console open']) await page.getByText(c, { exact: true }).waitFor()
  await page.getByText('Closed to everyone').first().waitFor()
  check((await page.getByText('Open to everyone').count()) === 0, 'it says that everybody can open the console')
  if (shots) await page.screenshot({ path: `${shots}/access-damaged.png` })
  await page.unroute('**/api/v1/console-access')
  await page.route('**/api/v1/auth/me', async (route) => route.fulfill({ json: { ...(await (await route.fetch()).json()), role: 'operator' } }))
  await open('/settings/address')
  await page.getByText('You do not have access to this').waitFor()
  await page.unroute('**/api/v1/auth/me')
})

step('only administrators can forward TCP', async () => {
  const me = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const headers = { 'X-CSRF-Token': me.csrf }
  const ids = []
  for (const protocol of ['tcp', 'udp']) {
    const made = await page.request.post(base + '/api/v1/streams', { headers, data: { data: { name: `Forward ${protocol}`, enabled: false, protocol, listen: ':19432', upstreams: ['127.0.0.1:9'] } } })
    check(made.status() === 201, `the ${protocol} stream answered ${made.status()}`)
    ids.push((await made.json()).id)
  }
  try {
    await open('/streams')
    await page.getByRole('button', { name: 'Actions for Forward tcp' }).waitFor()
    await page.route('**/api/v1/auth/me', async (route) => route.fulfill({ json: { ...(await (await route.fetch()).json()), role: 'operator' } }))
    await open('/streams')
    await page.getByText('Only an administrator can create, change or delete a TCP stream').waitFor()
    await page.getByRole('button', { name: 'Actions for Forward udp' }).waitFor()
    check((await page.getByRole('button', { name: 'Actions for Forward tcp' }).count()) === 0, 'an operator can change the TCP stream')
    await page.getByRole('button', { name: 'New stream' }).click()
    await page.getByRole('dialog').getByText('UDP', { exact: true }).first().waitFor()
    check((await page.getByRole('dialog').getByText('TCP', { exact: true }).count()) === 0, 'an operator is offered TCP')
    if (shots) await page.screenshot({ path: `${shots}/streams-operator.png` })
    await page.keyboard.press('Escape')
  } finally {
    await page.unroute('**/api/v1/auth/me')
    for (const id of ids) await page.request.delete(base + `/api/v1/streams/${id}`, { headers })
  }
  await open('/')
})

step('a page whose address was closed says why', async () => {
  let told = { open: false, host: '', window: true }
  await page.route('**/api/healthz', (route) => route.fulfill({ status: 404 }))
  await page.route('**/api/v1/stream', (route) => route.fulfill({ contentType: 'text/event-stream', body: `event: access\ndata: ${JSON.stringify(told)}\n\n` }))
  try {
    await open('/')
    await page.getByRole('heading', { name: 'The time of the command is over' }).waitFor()
    await page.getByText('docker exec wabby wabby console open').waitFor()
    if (shots) await page.screenshot({ path: `${shots}/address-closed.png` })
    check((await page.getByText('Wabby has moved').count()) === 0, 'it speaks of a move after a window')
    told = { open: false, host: '' }
    await page.route('**/api/v1/console-access', async (route) => route.fulfill({ json: { ...(await (await route.fetch()).json()), confirmedHost: '' } }))
    await open('/')
    await page.getByRole('heading', { name: 'Wabby no longer opens at this address' }).waitFor()
  } finally {
    for (const url of ['**/api/healthz', '**/api/v1/stream', '**/api/v1/console-access']) await page.unroute(url)
  }
  await page.route('**/api/v1/console-access', async (route) => route.fulfill({ json: { ...(await (await route.fetch()).json()), windowUntil: new Date(Date.now() + 600000).toISOString() } }))
  await open('/settings/address')
  await page.getByText(/^Open until .* because somebody used the command/).waitFor()
  await page.unroute('**/api/v1/console-access')
})

step('the website that only leads to the console ticks no other step', async () => {
  // All other websites are taken out of the answer; only the console's own is left.
  await page.route('**/api/v1/sites', async (route) => {
    const r = await route.fetch()
    return route.fulfill({ json: (await r.json()).filter((s) => s.data.type === 'console') })
  })
  try {
    await open('/setup')
    await page.getByRole('listitem').filter({ hasText: 'Secure Wabby' }).getByLabel('Done').waitFor()
    for (const name of ['Create your first website', 'Publish', 'Protect a website']) {
      check((await page.getByRole('listitem').filter({ has: page.getByText(name, { exact: true }) }).getByLabel('Done').count()) === 0, `“${name}” is ticked by the console's own website`)
    }
    await menu('Dashboard')
    await page.getByRole('heading', { name: 'Create your first website' }).waitFor()
  } finally {
    await page.unroute('**/api/v1/sites')
  }
})

step("the dashboard does not ask for a security profile for the console's own website", async () => {
  // Beside it there is one other website, with a profile.
  let profileId = 'balanced'
  await page.route('**/api/v1/sites', async (route) => {
    const all = await (await route.fetch()).json()
    const own = all.find((s) => s.data.type === 'console')
    const other = all.find((s) => s.data.type !== 'console')
    return route.fulfill({ json: [own, { ...other, data: { ...other.data, enabled: true, profileId } }] })
  })
  try {
    await open('/')
    await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
    await page.waitForTimeout(1500)
    check((await page.getByText(/no security profile/).count()) === 0, "the dashboard complains about the console's own website")
    profileId = ''
    await open('/')
    await page.getByText(/ has no security profile$/).waitFor() // only the other one
  } finally {
    await page.unroute('**/api/v1/sites')
  }
})

step('publishing, going back and an import warn when the console loses its name', async () => {
  const warned = (where) => where.getByText(new RegExp(`this console can no longer be opened at https://${consoleName}`)).waitFor()
  await open('/revisions')
  const actions = page.getByRole('button', { name: 'Actions for r1', exact: true })
  await actions.scrollIntoViewIfNeeded() // it is the last row, and scrolling closes an open menu
  await page.waitForTimeout(300)
  await actions.click()
  await page.getByRole('menuitem', { name: 'Roll back to this' }).click()
  const back = page.getByRole('dialog', { name: 'Roll back to r1?' })
  await warned(back)
  await back.getByRole('button', { name: 'Cancel' }).click()

  const doc = await (await page.request.get(base + '/api/v1/config/export')).json()
  doc.config.resources.site = doc.config.resources.site.filter((s) => s.data.type !== 'console')
  await page.locator('input[type=file]').setInputFiles({ name: 'config.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(doc)) })
  await warned(page.getByRole('status').filter({ hasText: 'Before you publish the import' }))
  await page.getByRole('button', { name: 'Review & publish' }).click()
  const review = page.getByRole('dialog', { name: 'Review and publish' })
  await warned(review)
  await review.getByRole('button', { name: 'Discard draft' }).click()
  await page.getByText('Before you publish the import').waitFor({ state: 'detached' })
})

step('a page outside the trusted networks says so', async () => {
  const why = 'This console can only be opened from trusted networks. Your address, 203.0.113.9, is in none of them.'
  await page.route('**/api/v1/config/status', (route) => route.fulfill({ status: 403, json: { error: { code: 'network', message: why } } }))
  await open('/')
  await page.getByRole('heading', { name: 'You cannot open this console from here' }).waitFor()
  await page.getByText(why).waitFor()
  await page.unroute('**/api/v1/config/status')
  await page.getByRole('button', { name: 'Try again' }).click()
  await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
})

step('passkeys at an IP address: the Account page leads to the secure address', async () => {
  await within(page, '/settings/account')
  await page.getByText('The console has one:').waitFor()
  check(await page.getByRole('link', { name: consoleURL }).getAttribute('href') === consoleURL + '/settings/account', 'the link does not lead to the Account page')
  await page.getByRole('button', { name: 'Show the secure address' }).click()
  const dialog = page.getByRole('dialog', { name: 'The secure address of Wabby' })
  await dialog.getByText('Renews by itself').waitFor()
  await dialog.getByRole('button', { name: 'Close' }).click()
})

step('on a phone the menu is a drawer and has one button', async () => {
  await page.setViewportSize({ width: 375, height: 812 })
  await page.getByRole('button', { name: 'Open menu' }).waitFor()
  check(!(await page.getByRole('button', { name: /Collapse menu|Expand menu/ }).isVisible()), 'the collapse button shows on a phone')
  await page.getByRole('button', { name: 'Open menu' }).click()
  await menu('Certificates')
  await page.getByRole('heading', { name: 'Certificates', exact: true }).waitFor()
  check(!(await page.getByRole('link', { name: 'Dashboard' }).isVisible()), 'the drawer stayed open after choosing a page')
  const wide = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)
  check(!wide, 'the page scrolls sideways on a phone')
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.getByRole('button', { name: /Collapse menu|Expand menu/ }).waitFor()
})

// The six-digit code an authenticator app shows for this key.
function totp(secret) {
  let bits = ''
  for (const c of secret) bits += 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')
  const key = Buffer.from(bits.match(/.{8}/g).map((b) => parseInt(b, 2)))
  const counter = Buffer.alloc(8)
  counter.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30000)))
  const h = createHmac('sha1', key).update(counter).digest()
  return String((h.readUInt32BE(h[19] & 15) & 0x7fffffff) % 1e6).padStart(6, '0')
}
const keyOn = async (where) => (await where.locator('code, pre').filter({ hasText: /^[A-Z2-7 ]{32,}$/ }).first().innerText()).replace(/\s/g, '')

step('backup destination: the fields are checked and the connection is tried', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/backups'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByText('SFTP server', { exact: true }).click()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page.getByText('Write the name or address of the server.').first().waitFor()
  await page.getByText('S3 storage', { exact: true }).click()
  await page.getByLabel('Address', { exact: true }).fill('127.0.0.1:9') // nothing listens there
  await page.getByLabel('Bucket', { exact: true }).fill('backups')
  await page.getByLabel('Access key').fill('key')
  await page.getByLabel('Secret key').fill('secret')
  if (shots) await page.screenshot({ path: `${shots}/backup-destination.png`, fullPage: true })
  await page.getByRole('button', { name: 'Test the connection' }).click()
  await page.getByText('The test did not work').waitFor()
  await page.getByText('Nowhere else', { exact: true }).click()
  check((await page.getByLabel('Bucket', { exact: true }).count()) === 0, 'the fields stay after switching copies off')
  await page.getByRole('button', { name: 'Undo changes' }).click()
})

step('Users: an address somebody typed in themselves is confirmed for single sign-on', async () => {
  const me = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const made = await page.request.post(base + '/api/v1/users', { headers: { 'X-CSRF-Token': me.csrf }, data: { username: 'mia', role: 'operator', password: 'mia has a password', email: 'old@example.com' } })
  check(made.ok(), 'the user was not made')
  const ctx = await browser.newContext()
  try {
    await ctx.request.post(base + '/api/v1/auth/login', { data: { username: 'mia', password: 'mia has a password' } })
    const { csrf } = await (await ctx.request.get(base + '/api/v1/auth/me')).json()
    const changed = await ctx.request.put(base + '/api/v1/auth/profile', { headers: { 'X-CSRF-Token': csrf }, data: { firstName: 'Mia', theme: 'dark', email: 'mia@example.com', password: 'mia has a password' } })
    check(changed.ok(), 'mia could not change her address: ' + (await changed.text()))
  } finally {
    await ctx.close()
  }
  const trusted = async () => (await (await page.request.get(base + '/api/v1/users')).json()).find((u) => u.username === 'mia').emailTrusted
  await page.goto(base + '/users', { waitUntil: 'domcontentloaded' })
  const dialog = page.getByRole('dialog', { name: 'Edit mia' })
  // Saving something else confirms nothing.
  await page.getByText('mia@example.com').click()
  await dialog.getByLabel('Last name').fill('Example')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await dialog.waitFor({ state: 'hidden' })
  check((await trusted()) === false, 'the address was confirmed by saving another field')
  await page.getByText('mia@example.com').click()
  await dialog.getByRole('switch', { name: 'Use this address for single sign-on' }).click()
  if (shots) await page.screenshot({ path: `${shots}/confirm-email.png` })
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  await dialog.waitFor({ state: 'hidden' })
  check((await trusted()) === true, 'the address was not confirmed')
})

step('two-factor can be required: others see only the setup until they have done it', async () => {
  const go = (p, to) => p.evaluate((to) => { history.pushState({}, '', to); dispatchEvent(new PopStateEvent('popstate')) }, to)
  const me = await (await page.request.get(base + '/api/v1/auth/me')).json()
  const made = await page.request.post(base + '/api/v1/users', { headers: { 'X-CSRF-Token': me.csrf }, data: { username: 'second', role: 'admin', password: 'second has a password' } })
  check(made.ok(), 'the second administrator was not made')

  // The rule needs codes on the own account first.
  await go(page, '/settings/general')
  const choose = async (name) => {
    await page.getByRole('group', { name: 'Require two-factor sign-in' }).getByText(name, { exact: true }).click()
    await page.getByRole('button', { name: 'Save', exact: true }).click()
  }
  // Single sign-on needs the bare address.
  await page.getByLabel('Public address').fill('https://wabby.example.com/console')
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await page.getByText('Enter only the address, without anything after the name').first().waitFor()
  await page.getByLabel('Public address').fill('')
  await choose('Administrators')
  await page.getByText('Set up two-factor sign-in on your own account first.').first().waitFor()

  await go(page, '/settings/account')
  await page.getByRole('button', { name: 'Set up', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByLabel('Your password').fill(password)
  await dialog.getByRole('button', { name: 'Continue' }).click()
  await dialog.getByLabel('Code from the app').waitFor()
  await dialog.getByLabel('Code from the app').fill(totp(await keyOn(dialog)))
  await dialog.getByRole('button', { name: 'Turn on' }).click()
  await page.getByRole('button', { name: 'I have saved them' }).click()
  await go(page, '/settings/general')
  await choose('Administrators')
  await page.getByText('Settings saved.').first().waitFor()

  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } })
  const p = await ctx.newPage()
  p.setDefaultTimeout(10000)
  try {
    await p.goto(base + '/login', { waitUntil: 'domcontentloaded' })
    await p.getByLabel('Username').fill('second')
    await p.getByLabel('Password').fill('second has a password')
    await p.getByRole('button', { name: 'Sign in', exact: true }).click()
    await p.getByRole('heading', { name: 'Set up two-factor sign-in' }).waitFor()
    check((await p.getByRole('navigation').count()) === 0, 'the menu is there before the setup')
    if (shots) await p.screenshot({ path: `${shots}/two-factor-required.png` })
    await p.getByRole('button', { name: 'Set up', exact: true }).click()
    await p.getByLabel('Code from the app').waitFor()
    await p.getByLabel('Code from the app').fill(totp(await keyOn(p)))
    await p.getByRole('button', { name: 'Turn on' }).click()
    await p.getByRole('heading', { name: 'Save your recovery codes' }).waitFor()
    check(await p.getByRole('button', { name: 'Open the console' }).isDisabled(), 'the codes can be skipped')
    await p.getByLabel('I have saved the recovery codes').check()
    await p.getByRole('button', { name: 'Open the console' }).click()
    await p.getByRole('heading', { name: 'Dashboard' }).waitFor()
  } finally {
    await ctx.close()
  }

  // While the rule is on the codes stay on; then everything goes back for the next steps.
  await go(page, '/settings/account')
  await page.getByText('An administrator requires it for your account').waitFor()
  await go(page, '/settings/general')
  await choose('Off')
  await page.waitForFunction(async () => (await (await fetch('/api/v1/settings')).json()).requireTwoFactor === 'off')
  await page.reload()
  await go(page, '/settings/account')
  await page.getByRole('button', { name: 'Turn off', exact: true }).click()
  await page.getByRole('dialog').getByLabel('Your password').fill(password)
  await page.getByRole('dialog').getByRole('button', { name: 'Turn off' }).click()
  await page.getByText('Two-factor sign-in is off.').waitFor()
  await go(page, '/')
  await page.getByRole('heading', { name: 'Dashboard' }).waitFor()
})

step('the sign-in page: an administrator sets it up, a visitor joins and opens an app', async () => {
  const go = (to) => page.evaluate((to) => { history.pushState({}, '', to); dispatchEvent(new PopStateEvent('popstate')) }, to)
  const httpsPort = process.env.WABBY_WEB_HTTPS_PORT
  const api = async (method, path, data) => {
    const me = await (await page.request.get(base + '/api/v1/auth/me')).json()
    const r = await page.request.fetch(base + '/api/v1' + path, { method, headers: { 'X-CSRF-Token': me.csrf }, data })
    check(r.ok(), `${method} ${path}: ${r.status()} ${await r.text()}`)
    return r.json().catch(() => null)
  }
  // The page.
  await go('/security/sign-in')
  const album_ = await api('POST', '/sites', { data: { name: 'Album', enabled: true, type: 'static', domains: ['album.localhost'], certMode: 'internal', tls: { enabled: true, redirectHttp: true }, accessLog: true,
    routes: [{ match: { path: '/', pathType: 'prefix' }, action: { type: 'static', static: { root: '@managed', index: ['index.html'] } } }] } })
  await api('POST', '/config/publish', { comment: 'album' })
  await page.reload()
  const address = page.getByLabel('Where should people sign in?')
  await address.fill('nobody-knows-this.example.invalid')
  await page.getByText('nobody-knows-this.example.invalid is not known yet').waitFor()
  await address.fill('login.localhost')
  await page.getByText('This name leads to your server').waitFor()
  // No public certificate exists for such a name, so the built-in authority is the start.
  check(await page.getByRole('radio', { name: /^Internal CA/ }).isChecked(), 'the certificate source for a private name')
  await page.getByLabel(/^Album/).check()
  if (shots) await page.screenshot({ path: `${shots}/hub-start.png`, fullPage: true })
  await page.getByRole('button', { name: 'Set up and publish' }).click()
  await page.getByRole('dialog', { name: 'Review and publish' }).getByRole('button', { name: 'Publish', exact: true }).click()
  await page.getByText('People sign in here.').waitFor()
  await page.getByText('One step left: your own sign-in').waitFor()
  const mine = (await api('GET', '/access-policies')).filter((p) => p.data.type === 'signin')
  check(mine.length === 1 && mine[0].data.signIn.visitors.length === 1 && (await api('GET', '/sites/' + album_.id)).data.accessPolicyId === mine[0].id, 'only the administrator may open it at first: ' + JSON.stringify(mine))
  if (shots) await page.screenshot({ path: `${shots}/hub-first.png`, fullPage: true })
  await page.getByRole('button', { name: 'Make my link' }).click()
  await page.getByRole('dialog').getByText(/login\.localhost.*\/invite#/).waitFor()
  await page.getByRole('dialog').getByRole('button', { name: 'Done' }).click()
  // Two visitors with links.
  const invite = async (username, name, member) => {
    await go('/security/sign-in')
    await page.getByRole('button', { name: 'Add person' }).click()
    const d = page.getByRole('dialog')
    await d.getByLabel('Username').fill(username)
    await d.getByLabel('Name (optional)').fill(name)
    if (member) { // the group is made on the way
      await d.getByRole('button', { name: 'New group' }).click()
      await d.getByLabel('Name of the new group').fill('Family')
      await d.getByRole('button', { name: 'Add', exact: true }).click()
      await d.getByLabel('Family', { exact: true }).waitFor()
      check(await d.getByLabel('Family', { exact: true }).isChecked(), 'the new group is not chosen')
    }
    await d.getByRole('button', { name: 'Add and make the link' }).click()
    const link = (await d.locator('pre').innerText()).trim()
    check(link.startsWith(`https://login.localhost:${httpsPort}/invite#`), 'the link: ' + link)
    await d.getByRole('button', { name: 'Done' }).click()
    return link
  }
  const jane = await invite('jane', 'Jane Doe', true)
  const tom = await invite('tom', '', false)
  if (shots) await page.screenshot({ path: `${shots}/visitors.png` })
  // Who can open it. Nobody has to make a policy for that.
  const who = page.getByRole('combobox', { name: 'Who can open Album' })
  await who.click()
  await page.getByRole('option', { name: /Choose people/ }).click()
  const d = page.getByRole('dialog', { name: 'Who can open Album?' })
  await d.getByLabel('Jane Doe').check()
  await d.getByLabel('Paths without a sign-in (optional)').fill('/api')
  await d.getByLabel('Paths without a sign-in (optional)').press('Enter')
  await d.getByRole('button', { name: 'Save' }).click()
  await page.getByText('/api needs no sign-in.').waitFor()
  check((await who.innerText()).includes('Jane Doe'), 'chosen: ' + (await who.innerText()))
  await who.click()
  await page.getByRole('option', { name: /^Family/ }).click()
  await page.waitForFunction(() => /Family/.test(document.querySelector('[aria-label="Who can open Album"]')?.textContent ?? ''))
  const made = (await api('GET', '/access-policies')).filter((p) => p.data.type === 'signin')
  check(made.length === 1 && made[0].data.signIn.groups.length === 1 && made[0].data.auto, 'the policies: ' + JSON.stringify(made))
  const policy = made[0]
  if (shots) await page.screenshot({ path: `${shots}/hub.png`, fullPage: true })
  await page.getByRole('button', { name: 'Review & publish' }).first().click()
  await page.getByRole('dialog', { name: 'Review and publish' }).getByRole('button', { name: 'Publish', exact: true }).click()
  await page.getByText(/Published as/).last().waitFor()

  // The visitors. Their browser takes the test certificate for a real one, or it would refuse passkeys.
  const theirs = await chromium.launch({ channel: 'chrome', args: ['--ignore-certificate-errors'] })
  try {
    const visitor = async (size) => {
      const ctx = await theirs.newContext({ viewport: size })
      const p = await ctx.newPage()
      p.setDefaultTimeout(10000)
      p.on('pageerror', (e) => pageErrors.push('sign-in page: ' + e))
      p.on('console', (m) => { if (/Content Security Policy/i.test(m.text())) pageErrors.push('sign-in page: ' + m.text()) })
      const cdp = await ctx.newCDPSession(p)
      await cdp.send('WebAuthn.enable')
      await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } })
      return { p, ctx, shot: (n) => shots && p.screenshot({ path: `${shots}/signin-${n}.png` }), fits: async (where) => check(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1), where + ' scrolls sideways') }
    }
    const album = `https://album.localhost:${httpsPort}/`
    // Jane on a phone, with a passkey.
    const j = await visitor({ width: 375, height: 740 })
    for (let i = 0; ; i++) { // the certificate is made right after publishing
      try { await j.p.goto(album, { waitUntil: 'domcontentloaded' }); break } catch (e) { if (i > 20) throw e; await j.p.waitForTimeout(500) }
    }
    await j.p.getByRole('heading', { name: 'Sign in to continue' }).waitFor()
    await j.p.getByText('Album', { exact: true }).waitFor()
    await j.fits('the sign-in page')
    await j.shot('start-phone')
    await j.p.goto(jane, { waitUntil: 'domcontentloaded' })
    await j.p.getByRole('heading', { name: 'Welcome, Jane' }).waitFor()
    check(!j.p.url().includes('#'), 'the link stays in the address bar')
    // A phone may load the page again after a look at another app.
    await j.p.reload({ waitUntil: 'domcontentloaded' })
    await j.p.getByRole('heading', { name: 'Welcome, Jane' }).waitFor()
    check((await j.p.title()) === 'Welcome, Jane', 'the title of the tab: ' + (await j.p.title()))
    await j.p.getByRole('button', { name: 'Make a passkey' }).click()
    await j.p.getByRole('heading', { name: 'Your apps' }).waitFor()
    await j.fits('the list of apps')
    await j.shot('apps-phone')
    await j.p.getByRole('link', { name: /Album/ }).click()
    await j.p.waitForURL(album)
    await j.p.goto(`https://login.localhost:${httpsPort}/`, { waitUntil: 'domcontentloaded' })
    await j.p.getByRole('button', { name: 'Sign out' }).click()
    await j.p.getByRole('heading', { name: 'Sign in to continue' }).waitFor()
    await j.p.goto(album + 'later?x=1', { waitUntil: 'domcontentloaded' })
    await j.p.getByRole('button', { name: 'Sign in with a passkey' }).click()
    await j.p.waitForURL(album + 'later?x=1')
    await j.ctx.close()

    // Tom on a computer, with a password and codes, and without the group.
    const t = await visitor({ width: 1280, height: 800 })
    await t.p.goto(`https://login.localhost:${httpsPort}/invite`, { waitUntil: 'domcontentloaded' })
    await t.p.getByText('Open the link from your message again').waitFor()
    await t.p.goto(tom, { waitUntil: 'domcontentloaded' })
    await t.p.reload({ waitUntil: 'domcontentloaded' }) // only the part after the # differs from the page before
    await t.p.getByRole('button', { name: 'Choose a password' }).click()
    await t.p.getByLabel('New password').fill('tom has a password')
    await t.p.getByRole('button', { name: 'Save and sign in' }).click()
    await t.p.getByText('There is no app for you yet').waitFor()
    // The administrator sees who has only a password, with a link for each.
    await go('/security/sign-in/settings')
    await page.getByRole('button', { name: 'New link for tom' }).waitFor()
    if (shots) await page.screenshot({ path: `${shots}/signin-page.png`, fullPage: true })
    await go('/security/sign-in')
    await page.getByRole('button', { name: 'Groups', exact: true }).click()
    await page.getByRole('button', { name: 'Rename Family' }).click()
    await page.getByLabel('New name').fill('Household')
    await page.getByRole('dialog').getByRole('button', { name: 'Save' }).click()
    await page.getByRole('button', { name: 'Rename Household' }).waitFor()
    await page.getByRole('dialog', { name: 'Groups' }).getByRole('button', { name: 'Done' }).click()
    await page.getByRole('button', { name: 'Actions for tom' }).click()
    await page.getByRole('menuitem', { name: 'Sign out everywhere' }).waitFor()
    await page.keyboard.press('Escape')
    await page.getByRole('button', { name: 'Add person' }).click()
    await page.getByRole('dialog').getByLabel('Username').fill('half typed')
    await page.keyboard.press('Escape')
    await page.getByText('Discard changes?').waitFor()
    await page.getByRole('button', { name: 'Discard', exact: true }).click()
    const login = (await api('GET', '/signin-page')).siteId
    await go('/sites/' + login + '#settings')
    await page.getByText('This is the sign-in page').waitFor()
    check(!(await page.getByText('Maintenance mode').count()), 'the sign-in page offers settings that do nothing')
    await t.p.goto(album, { waitUntil: 'domcontentloaded' })
    await t.p.getByRole('heading', { name: 'You cannot open Album' }).waitFor()
    await t.shot('not-for-you')
    await t.p.getByRole('link', { name: 'Your apps' }).click()
    await t.p.getByRole('link', { name: 'Account' }).click()
    await t.p.getByText('Two-factor codes').click()
    await t.p.getByRole('group').filter({ hasText: 'Two-factor codes' }).getByLabel('Your password now').fill('tom has a password')
    await t.p.getByRole('button', { name: 'Set up', exact: true }).click()
    const key = (await t.p.locator('.key').innerText()).replace(/\s/g, '')
    await t.shot('codes')
    await t.p.getByLabel('Code from the app').fill(totp(key))
    await t.p.getByRole('button', { name: 'Turn on' }).click()
    await t.p.getByRole('heading', { name: 'Save your recovery codes' }).waitFor()
    const recovery = (await t.p.locator('pre').innerText()).split('\n')[0].trim()
    await t.p.getByLabel('I have saved the recovery codes').check()
    await t.p.getByRole('button', { name: 'Continue' }).click()
    // To another phone, with a recovery code in place of the old one.
    await t.p.getByText('Two-factor codes').click()
    await t.p.getByText('Recovery codes left: 10.').waitFor()
    await t.p.getByRole('button', { name: 'New phone or new recovery codes' }).click()
    const codes = t.p.getByRole('group').filter({ hasText: 'Two-factor codes' })
    await codes.getByLabel('Your password now').fill('tom has a password')
    await codes.getByLabel('A code of now, or a recovery code').fill(recovery)
    await codes.getByRole('button', { name: 'Next' }).click()
    await t.p.getByLabel('Code from the app').fill(totp((await t.p.locator('.key').innerText()).replace(/\s/g, '')))
    await t.p.getByRole('button', { name: 'Use this phone' }).click()
    await t.p.getByRole('heading', { name: 'Save your recovery codes' }).waitFor()
    const fresh = (await t.p.locator('pre').innerText()).split('\n')[0].trim()
    await t.p.getByLabel('I have saved the recovery codes').check()
    await t.p.getByRole('button', { name: 'Continue' }).click()
    await t.p.getByRole('button', { name: 'Sign out', exact: true }).last().click()
    await t.p.getByRole('heading', { name: 'Sign in to continue' }).waitFor()
    // In the group now: at once, and with the code.
    const id = (await api('GET', '/visitors')).visitors.find((v) => v.username === 'tom').id
    await api('PUT', '/visitors/' + id, { groups: policy.data.signIn.groups })
    await t.p.goto(album, { waitUntil: 'domcontentloaded' })
    await t.p.getByRole('button', { name: 'Use a password' }).click()
    await t.p.getByLabel('Username').fill('tom')
    await t.p.getByLabel('Password').fill('wrong')
    await t.p.getByRole('button', { name: 'Sign in', exact: true }).click()
    await t.p.getByText('Wrong username or password.').waitFor()
    await t.shot('password')
    await t.p.getByLabel('Password').fill('tom has a password')
    await t.p.getByRole('button', { name: 'Sign in', exact: true }).click()
    await t.p.getByRole('heading', { name: 'Two-factor code' }).waitFor()
    await t.p.getByLabel('Code').fill(fresh)
    await t.p.getByRole('button', { name: 'Verify' }).click()
    await t.p.waitForURL(album)
  } finally {
    await theirs.close()
  }
  await go('/')
})

step('the list of websites fits beside the menu, also with long names', async () => {
  // Made up in the answer, so nothing is saved.
  const list = ['Homeassistant', 'Music Assistant', 'Transmission'].map((name, i) => ({
    id: 'long' + i, name, version: 1, data: { name, type: 'proxy', enabled: true, domains: ['homeassistant.long-example.com'], certMode: 'manual', tls: { enabled: true, redirectHttp: true }, accessLog: true, profileId: 'balanced', routes: [] },
  }))
  await page.route('**/api/v1/sites', (route) => route.fulfill({ json: list }))
  const wide = []
  for (const width of [360, 768, 1024, 1280, 1366, 1440, 1536, 1920]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto(base + '/sites', { waitUntil: 'domcontentloaded' })
    await page.locator('#main table').getByRole('link', { name: /^Homeassistant/ }).first().waitFor()
    const over = await page.locator('#main table').evaluate((t) => t.parentElement.scrollWidth - t.parentElement.clientWidth)
    if (over > 0) wide.push(`${width} px: ${over} px too wide`)
  }
  await page.unroute('**/api/v1/sites')
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.goto(base + '/', { waitUntil: 'domcontentloaded' })
  check(!wide.length, 'the list is cut off at ' + wide.join(', '))
})

step('DNS records: UniFi is connected, and records are added, changed and deleted there and at Cloudflare', async () => {
  const a = (domain, ipv4Address, more) => ({ type: 'A_RECORD', domain, ipv4Address, ttlSeconds: 300, ...more })
  const unifi = await startUnifi([a('nas.example.com', '192.0.2.20'), a('printer.example.com', '192.0.2.31', { enabled: false }), { type: 'FORWARD_DOMAIN', domain: 'office.example.net', ipAddress: '192.0.2.53' },
    a('example.com', '192.0.2.5'), ...['cloud', 'auth'].map((n) => ({ type: 'CNAME_RECORD', domain: n + '.example.com', targetDomain: 'example.com', ttlSeconds: 300 }))])
  const dialog = (name) => page.getByRole('dialog', { name, exact: true })
  const records = page.getByRole('list', { name: 'Records' })
  let cloud
  try {
    await menu('DNS records')
    await page.getByRole('heading', { name: 'DNS records', level: 1 }).waitFor()
    await page.getByRole('button', { name: 'Connect UniFi' }).click()
    await dialog('Connect UniFi').getByLabel('Address of UniFi').fill('http://192.0.2.1')
    await dialog('Connect UniFi').getByLabel('API key').fill(unifiKey)
    await dialog('Connect UniFi').getByRole('button', { name: 'Connect', exact: true }).click()
    await page.getByText('The address must start with https://.').first().waitFor()
    await dialog('Connect UniFi').getByLabel('Address of UniFi').fill(unifi.address)
    await dialog('Connect UniFi').getByRole('button', { name: 'Connect', exact: true }).click()
    // Its certificate is shown before the key goes there.
    await page.getByText('Is this your UniFi?').waitFor()
    await page.getByText('unifi.local', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'Trust and connect' }).click()
    await page.getByText('UniFi is connected.').waitFor()
    await page.getByRole('list', { name: 'Names' }).getByText('nas.example.com', { exact: true }).waitFor()

    cloud = await pretendCloudflare(page, [
      { type: 'A', name: 'example.com', value: '203.0.113.10', proxied: true }, { type: 'MX', name: 'example.com', value: 'mail.example.net', priority: 10 },
      { type: 'CNAME', name: '*.apps.example.com', value: 'example.com' }, { type: 'CAA', name: 'example.com', value: '0 issue "letsencrypt.org"', locked: 'Wabby does not change records of this type. Change it at Cloudflare.' },
    ], ['example.com', 'cloud.example.com', 'auth.example.com', 'new.example.com'])
    await page.getByRole('button', { name: 'Read UniFi again' }).click()
    await page.getByRole('button', { name: 'Edit A example.com on the internet' }).waitFor()

    // A website without a record gets what the others have: here a name that leads to Wabby.
    await page.getByRole('region', { name: 'UniFi' }).getByText('3to Wabby').waitFor()
    await page.getByRole('tab', { name: /No record yet/ }).click()
    await page.getByRole('button', { name: 'Add new.example.com at home' }).click()
    check(await dialog('Add record').getByRole('radio', { name: 'CNAME' }).getAttribute('aria-checked') === 'true', 'not the type of the others')
    check(await dialog('Add record').getByLabel('Points to this name').inputValue() === 'example.com', 'not the target of the others')
    await dialog('Add record').getByRole('button', { name: 'Cancel' }).click()
    await page.getByRole('tab', { name: /All names/ }).click()

    // Both places in one window. Cloudflare refuses first: the record at home stays, and only the other one is sent again.
    await page.getByRole('button', { name: 'Add record' }).click()
    const add = dialog('Add record')
    await add.getByLabel('Name', { exact: true }).fill('Music.example.com')
    await add.getByLabel('IPv4 address at home').fill('192.0.2.300')
    await add.getByLabel('IPv4 address on the internet').fill('203.0.113.99')
    await add.getByRole('button', { name: 'Add both' }).click()
    await add.getByText('Enter an IPv4 address').first().waitFor()
    check(!unifi.records().some((r) => r.domain === 'music.example.com'), 'a wrong record went to UniFi')
    cloud.refuse('Not this address.')
    await add.getByLabel('IPv4 address at home').fill('192.0.2.5')
    await add.getByRole('button', { name: 'Add both' }).click()
    await add.getByText('The record at home was added').waitFor()
    await add.getByText('Not this address.').first().waitFor()
    cloud.refuse('')
    await add.getByLabel('IPv4 address on the internet').fill('203.0.113.10')
    await add.getByRole('button', { name: 'Add both' }).click()
    await add.waitFor({ state: 'detached' })
    check(unifi.records().filter((r) => r.domain === 'music.example.com').length === 1, 'not exactly one record at home')
    check(cloud.records().some((r) => r.name.toLowerCase() === 'music.example.com'), 'no record at Cloudflare')

    // A change shows old and new, and can be taken back.
    await page.getByRole('button', { name: 'Edit A nas.example.com at home' }).click()
    const edit = dialog('Edit record')
    check(await edit.getByRole('button', { name: 'Save now' }).isDisabled(), 'nothing changed, and it can be saved')
    await edit.getByLabel('IPv4 address').fill('192.0.2.21')
    await edit.locator('del', { hasText: '192.0.2.20' }).waitFor()
    await edit.getByRole('button', { name: 'Save now' }).click()
    await edit.waitFor({ state: 'detached' })
    check(unifi.records()[0].ipv4Address === '192.0.2.21', 'the change is not at UniFi')
    await page.getByRole('button', { name: 'Undo' }).last().click()
    await page.getByText('Changed back.').waitFor()
    check(unifi.records()[0].ipv4Address === '192.0.2.20', 'the change was not taken back')

    // The search stays when the view changes, and the view is remembered.
    await page.getByLabel('Search name or address').fill('printer')
    await page.getByRole('radio', { name: 'By place' }).click()
    await records.getByText('printer.example.com', { exact: true }).waitFor()
    check((await records.getByRole('listitem').count()) === 1, 'the search was lost')
    await records.getByRole('switch', { name: 'Active: A printer.example.com' }).click()
    await page.getByText('printer.example.com: on.').waitFor()
    check(unifi.records()[1].enabled === true, 'the record was not switched on')
    await open('/dns-records')
    await page.getByRole('tab', { name: /On the internet/ }).click()
    check((await records.getByRole('button', { name: 'Edit CAA example.com' }).count()) === 0, 'a record of a type that Wabby does not know can be changed')
    // The proxy asks first while Wabby does not know Cloudflare.
    await records.getByRole('switch', { name: 'Proxy: CNAME *.apps.example.com' }).click()
    await edit.getByText('Add Cloudflare to the proxies in front of Wabby first').waitFor()
    await edit.getByRole('button', { name: 'Cancel' }).click()

    await page.getByRole('tab', { name: /At home/ }).click()
    await records.getByRole('button', { name: 'Delete A music.example.com' }).click()
    await dialog('Delete this record?').getByRole('button', { name: 'Delete record' }).click()
    await page.getByText('Deleted music.example.com at UniFi.').waitFor()
    check(!unifi.records().some((r) => r.domain === 'music.example.com'), 'the record is still at UniFi')

    // Nothing sticks out, in both views.
    const wide = []
    for (const view of ['By place', 'By name']) {
      await page.getByRole('radio', { name: view }).click()
      for (const width of [320, 360, 768, 1024, 1280, 1600]) {
        await page.setViewportSize({ width, height: 900 })
        const over = await page.locator('#main').evaluate((m) => Math.max(m.scrollWidth - m.clientWidth, ...[...m.querySelectorAll('li, section')].map((x) => x.scrollWidth - x.clientWidth)))
        if (over > 1) wide.push(`${view} at ${width} px: ${over} px`)
        if (shots) await page.screenshot({ path: `${shots}/dns-${view === 'By name' ? 'name' : 'place'}-${width}.png` })
      }
    }
    await page.setViewportSize({ width: 1280, height: 900 })
    check(!wide.length, 'too wide: ' + wide.join(', '))
  } finally {
    await cloud?.stop()
    await unifi.stop()
  }
})

step('DNS records: a new website gets its record when it is published', async () => {
  const unifi = await startUnifi([])
  const call = (method, path, data) => page.evaluate(async ([method, path, data]) => {
    const me = await (await fetch('/api/v1/auth/me')).json()
    const r = await fetch('/api/v1' + path, { method, headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': me.csrf }, body: data && JSON.stringify(data) })
    return r.status === 204 ? null : r.json()
  }, [method, path, data])
  try {
    const { address, certificate } = await call('POST', '/dns/unifi/look', { address: unifi.address })
    await call('PUT', '/dns/unifi', { address, apiKey: unifiKey, fingerprint: certificate.fingerprint })
    await open('/sites/new')
    await page.getByText('Serve files').click()
    await page.getByLabel('Domains').fill('recipes.test')
    await page.keyboard.press('Enter')
    await page.getByRole('button', { name: 'Continue', exact: true }).click()
    await page.getByRole('heading', { name: 'DNS records' }).waitFor()
    await page.getByLabel('Wabby at home').fill('192.0.2.5')
    await page.getByText('recipes.test points to 192.0.2.5.').waitFor()
    if (shots) await page.screenshot({ path: `${shots}/dns-wizard.png`, fullPage: true })
    await page.getByRole('button', { name: 'Review website' }).click()
    await page.getByText('recipes.test at UniFi').waitFor()
    await page.getByRole('button', { name: 'Save as draft' }).click()
    await page.getByRole('heading', { name: /Recipes/ }).waitFor()
    check(unifi.records().length === 0, 'the record was made before the website was published')
    await call('POST', '/config/publish', { comment: 'test' })
    for (let i = 0; i < 50 && !unifi.records().length; i++) await page.waitForTimeout(100)
    check(unifi.records()[0]?.domain === 'recipes.test' && unifi.records()[0].ipv4Address === '192.0.2.5', 'the record was not made')
    // Leave things as they were.
    const site = (await call('GET', '/sites')).find((s) => s.data.domains.includes('recipes.test'))
    await call('DELETE', '/sites/' + site.id)
    await call('POST', '/config/publish', { comment: 'test' })
    await call('DELETE', '/dns/unifi')
  } finally {
    await unifi.stop()
    await open('/')
  }
})

step('sign out', async () => {
  await page.getByRole('button', { name: /Sign out|Log out/ }).click()
  await page.getByLabel('Password').waitFor()
  await open('/sites')
  await page.getByLabel('Password').waitFor()
})

step('a passkey is added on the Account page and signs in without the password', async () => {
  // Browsers give passkeys to localhost and to HTTPS only, never to an IP address. Chrome's
  // own virtual authenticator stands in for a fingerprint reader.
  const local = base.replace('127.0.0.1', 'localhost')
  const ctx = await browser.newContext({ viewport: { width: 1280, height: 900 } })
  const p = await ctx.newPage()
  p.setDefaultTimeout(10000)
  p.on('pageerror', (e) => pageErrors.push(String(e)))
  const cdp = await ctx.newCDPSession(p)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } })
  const passkeyButton = p.getByRole('button', { name: 'Sign in with a passkey' })
  try {
    await p.goto(local + '/login', { waitUntil: 'domcontentloaded' })
    await p.getByLabel('Username').fill('admin')
    check((await passkeyButton.count()) === 0, 'the passkey button shows before any passkey exists')
    await p.getByLabel('Password').fill(password)
    await p.getByRole('button', { name: 'Sign in', exact: true }).click()
    await p.getByRole('heading', { name: 'Dashboard' }).waitFor()
    await p.evaluate(() => { history.pushState({}, '', '/settings/account'); dispatchEvent(new PopStateEvent('popstate')) })
    await p.getByText('No passkeys yet.').waitFor()
    await p.getByRole('button', { name: 'Add a passkey' }).click()
    const dlg = p.getByRole('dialog')
    await dlg.getByLabel('Name of the passkey').fill('Test laptop')
    // A wrong password does not get as far as the device.
    await dlg.getByLabel('Your password').fill('not the password at all')
    await dlg.getByRole('button', { name: 'Continue' }).click()
    await dlg.getByText('The password is not correct.').first().waitFor()
    await dlg.getByLabel('Your password').fill(password)
    await dlg.getByRole('button', { name: 'Continue' }).click()
    await p.getByText(/Passkey "Test laptop" added/).waitFor()
    await p.getByText('Works at').waitFor()

    await p.getByRole('button', { name: 'Log out' }).first().click()
    await passkeyButton.waitFor()
    await passkeyButton.click()
    await p.getByRole('heading', { name: 'Dashboard' }).waitFor()

    await p.evaluate(() => { history.pushState({}, '', '/settings/account'); dispatchEvent(new PopStateEvent('popstate')) })
    await p.getByText(/last used/).waitFor()
    await p.getByRole('button', { name: 'Remove the passkey Test laptop' }).click()
    await p.getByRole('dialog').getByRole('button', { name: 'Remove passkey' }).click()
    await p.getByText('No passkeys yet.').waitFor()
  } catch (e) {
    if (shots) {
      mkdirSync(shots, { recursive: true })
      await p.screenshot({ path: `${shots}/failed-passkey.png` }).catch(() => {})
    }
    throw e
  } finally {
    await ctx.close()
  }
})

let failed = false
// WABBY_WEB_ONLY (a regular expression) runs the matching steps after the sign-in, while working on
// one of them. CI runs all of them.
const only = process.env.WABBY_WEB_ONLY && new RegExp(process.env.WABBY_WEB_ONLY)
for (const [name, fn] of steps.filter(([name], i) => !only || i < 2 || only.test(name))) {
  try {
    await fn()
    console.log('ok    ' + name)
  } catch (e) {
    failed = true
    console.log('FAIL  ' + name + '\n      ' + String(e.message).split('\n').slice(0, 6).join('\n      '))
    if (shots) {
      mkdirSync(shots, { recursive: true })
      await page.screenshot({ path: `${shots}/failed.png` }).catch(() => {})
    }
    break
  }
}
if (!failed && pageErrors.length) {
  failed = true
  console.log('FAIL  the page reported errors:\n      ' + pageErrors.slice(0, 5).join('\n      '))
}
await browser.close()
if (failed) process.exit(1)
console.log('\nBrowser tests passed.')
