// Browser tests of the Wabby console. Run through run.sh, which starts the engine and the console.
// Each step is one thing a person does in the interface; a failing step stops the run and saves
// a picture of the page (set WABBY_WEB_SHOTS to a folder to keep it).
import { chromium } from 'playwright-core'
import { mkdirSync } from 'node:fs'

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
const menu = (name) => page.getByRole('link', { name, exact: true }).first()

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
  await page.getByText('Engine online').waitFor()
})

step('create a website with the wizard', async () => {
  await menu('Websites').click()
  await page.getByRole('link', { name: /New website/ }).first().click()
  await page.getByRole('heading', { name: 'New website' }).waitFor()
  await page.getByText('Serve files').click()
  const next = page.getByRole('button', { name: /^Next/ })
  await next.click()
  // Without a name and a domain the wizard does not go on.
  await next.click()
  await page.getByLabel('Name').waitFor()
  await page.getByLabel('Name').fill('Shop')
  await page.getByLabel('Domains').fill('shop.test')
  await next.click() // content
  await next.click() // HTTPS
  await page.getByText('Protection').first().waitFor()
  await next.click() // protection
  await next.click() // review
  // The address shows the port visitors really use.
  await page.getByText(`http://shop.test:${httpPort}/`).waitFor()
  await page.getByRole('button', { name: 'Create website' }).click()
  await page.getByRole('heading', { name: /Shop/ }).waitFor()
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
})

step('maintenance mode closes the website for visitors', async () => {
  await page.getByRole('tab', { name: 'Domains' }).click()
  await page.getByText('Maintenance mode').click()
  await page.getByLabel('Message').fill('Back at nine.')
  await page.getByRole('button', { name: 'Save to draft' }).click()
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

step('website defaults: the Wabby page for every website', async () => {
  await menu('Settings').click()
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
  await menu('Websites').click()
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
  await menu('Certificates').click()
  await page.getByRole('button', { name: 'Request certificate' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByText('Internal CA').click()
  await dialog.getByLabel('Domains').fill('*.home.test')
  await dialog.getByRole('button', { name: /^Request/ }).click()
  await page.getByRole('button', { name: 'Close' }).last().click()
  await page.getByText('Valid').first().waitFor()

  await menu('Websites').click()
  await page.getByRole('link', { name: /New website/ }).first().click()
  await page.getByText('Serve files').click()
  const next = page.getByRole('button', { name: /^Next/ })
  await next.click()
  await page.getByLabel('Name').fill('Wiki')
  await page.getByLabel('Domains').fill('wiki.home.test')
  await next.click() // content
  await next.click() // HTTPS
  await page.getByText('Use HTTPS').click()
  // The wizard chooses the certificate that is already there and asks for nothing more.
  await page.getByText(/Wabby will use the certificate \*\.home\.test/).waitFor()
  check(!(await page.getByLabel("How Let's Encrypt checks the domain").count()), 'the wizard still asks how to request a certificate')
  await next.click() // protection
  await next.click() // review
  await page.getByText('Existing certificate').first().waitFor()
  await page.getByRole('button', { name: 'Create website' }).click()
  await page.getByRole('heading', { name: /Wiki/ }).waitFor()
  await page.getByRole('button', { name: /Review & publish|Review and publish/ }).first().click()
  await page.getByRole('dialog').getByRole('button', { name: /^Publish/ }).click()
  await page.getByText(/Published as r\d+/).last().waitFor()
  // No second certificate was requested for the website.
  await menu('Certificates').click()
  await page.getByText('*.home.test').first().waitFor()
  await page.waitForTimeout(1500)
  check((await page.getByText('wiki.home.test').count()) === 0, 'a separate certificate was requested for the covered website')
})

step('a website has file tabs, a reverse proxy does not', async () => {
  await menu('Websites').click()
  await page.getByRole('link', { name: 'Shop', exact: true }).first().click()
  await page.getByRole('tab', { name: 'Files' }).click()
  await page.getByRole('button', { name: 'Upload folder' }).waitFor()
  // The folder on the server carries the website's name.
  await page.getByText('sites/shop', { exact: true }).waitFor()

  await menu('Reverse proxies').click()
  await page.getByRole('link', { name: /New reverse proxy/ }).first().click()
  const next = page.getByRole('button', { name: /^Next/ })
  await next.click()
  await page.getByLabel('Name').fill('Notes app')
  await page.getByLabel('Domains').fill('notes.test')
  await next.click()
  await page.getByLabel('Address of the app').fill('http://127.0.0.1:9')
  await next.click() // HTTPS
  await next.click() // protection
  await next.click() // review
  await page.getByRole('button', { name: 'Create website' }).click()
  await page.getByRole('heading', { name: /Notes app/ }).waitFor()
  await page.getByRole('tab', { name: 'Routes' }).waitFor()
  for (const name of ['Files', 'Releases', 'Git deploy']) {
    check(!(await page.getByRole('tab', { name }).count()), `a reverse proxy shows the ${name} tab`)
  }
})

step('the audit log filters by area', async () => {
  await menu('Audit log').click()
  await page.getByRole('heading', { name: 'Audit log' }).waitFor()
  await page.getByText('auth.login').first().waitFor()
  await page.getByLabel('Area').selectOption({ label: 'Websites, redirects, TCP / UDP' })
  await page.getByText('site.create').first().waitFor()
  await page.waitForFunction(() => !document.body.innerText.includes('auth.login'))
  check(!(await page.getByText('config.publish').count()), 'the Websites area lists a publish entry')
  await page.getByLabel('Area').selectOption({ label: 'Publishing and import' })
  await page.getByText('config.publish').first().waitFor()
  await page.waitForFunction(() => !document.body.innerText.includes('site.create'))
})

step('on a phone the menu is a drawer and has one button', async () => {
  await page.setViewportSize({ width: 375, height: 812 })
  await page.getByRole('button', { name: 'Open menu' }).waitFor()
  check(!(await page.getByRole('button', { name: /Collapse menu|Expand menu/ }).isVisible()), 'the collapse button shows on a phone')
  await page.getByRole('button', { name: 'Open menu' }).click()
  await menu('Certificates').click()
  await page.getByRole('heading', { name: 'Certificates', exact: true }).waitFor()
  check(!(await page.getByRole('link', { name: 'Dashboard' }).isVisible()), 'the drawer stayed open after choosing a page')
  const wide = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1)
  check(!wide, 'the page scrolls sideways on a phone')
  await page.setViewportSize({ width: 1280, height: 900 })
  await page.getByRole('button', { name: /Collapse menu|Expand menu/ }).waitFor()
})

step('sign out', async () => {
  await page.getByRole('button', { name: /Sign out|Log out/ }).click()
  await page.getByLabel('Password').waitFor()
  await open('/sites')
  await page.getByLabel('Password').waitFor()
})

let failed = false
for (const [name, fn] of steps) {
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
