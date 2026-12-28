// Browser tests of the Wabby console. Run through run.sh, which starts the engine and the console.
// Each step is one thing a person does in the interface; a failing step stops the run and saves
// a picture of the page (set WABBY_WEB_SHOTS to a folder to keep it).
import { chromium } from 'playwright-core'
import { createHmac } from 'node:crypto'
import { existsSync, mkdirSync, writeFileSync } from 'node:fs'

const base = process.env.WABBY_WEB_BASE
const sites = process.env.WABBY_WEB_SITES
const httpPort = process.env.WABBY_WEB_HTTP_PORT
const password = process.env.WABBY_WEB_PASSWORD
const shots = process.env.WABBY_WEB_SHOTS
if (!base || !sites || !password) throw new Error('run this through tests/web/run.sh')

const browser = await chromium.launch({ channel: 'chrome' })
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
  const group = { Certificates: 'HTTPS', "Let's Encrypt account": 'HTTPS', 'Reverse proxies': 'Hosting', Redirects: 'Hosting', 'Audit log': 'Administration', 'Configuration history': 'Administration' }[name]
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
    await bar.getByRole('button', { name: 'Start without the websites' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByText(/^All websites stay off until/).waitFor()
    check(asked.length === 0, 'the websites were switched off without a question')
    await dialog.getByRole('button', { name: 'Start without the websites' }).click()
    await bar.getByText(/at its next try/).waitFor()
    check((await bar.getByRole('button', { name: 'Start without the websites' }).count()) === 0, 'it can be asked for twice')

    const real = await (await context.request.get(base + '/api/v1/engine/status?real')).json()
    state = { online: true, status: { ...real.status, revision: 'empty', withoutWebsites: true } }
    await open('/')
    const off = page.getByRole('alert').filter({ hasText: 'All websites are off.' })
    await off.getByRole('link', { name: 'Earlier revisions' }).click()
    await page.getByRole('heading', { name: 'Configuration history' }).waitFor()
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

step('passkeys at an IP address: the console gets a secure address of its own', async () => {
  await page.evaluate(() => { history.pushState({}, '', '/settings/account'); dispatchEvent(new PopStateEvent('popstate')) })
  await page.getByRole('button', { name: 'Set up a secure address' }).click()
  const dialog = page.getByRole('dialog', { name: 'A secure address for the console' })
  await dialog.getByLabel('Name').fill('192.0.2.1')
  await dialog.getByText('Write a full name such as wabby.example.com').waitFor()
  check(await dialog.getByRole('button', { name: 'Create the website' }).isDisabled(), 'an IP address can be used as the name')
  await dialog.getByLabel('Name').fill('https://Console.Example.test/')
  await dialog.getByRole('group', { name: 'Certificate source' }).getByText('Internal CA', { exact: true }).click()
  await dialog.getByRole('button', { name: 'Create the website' }).click()
  await dialog.getByText('In the draft, not published yet').waitFor()
  await dialog.getByText('https://console.example.test').first().waitFor()
  await dialog.getByRole('button', { name: 'Review & publish' }).click()
  const review = page.getByRole('dialog', { name: 'Review and publish' })
  await review.getByRole('button', { name: 'Publish', exact: true }).click()
  await dialog.getByText('Published', { exact: true }).waitFor()
  const open = dialog.getByRole('link', { name: /Open https:\/\/console\.example\.test/ })
  await open.waitFor()
  check((await open.getAttribute('href')).endsWith('/settings/account'), 'the link does not lead to the Account page')
  const sites = await page.evaluate(() => fetch('/api/v1/sites').then((r) => r.json()))
  const site = sites.find((x) => x.data.domains[0] === 'console.example.test')
  check(site && site.data.type === 'console' && site.data.routes[0].action.type === 'console' && site.data.tls.enabled && site.data.certMode === 'internal',
    'console website: ' + JSON.stringify(site && site.data))
  await dialog.getByText('Close', { exact: true }).click()
  await page.getByText('The console has one:').waitFor()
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
