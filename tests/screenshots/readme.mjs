// Makes the pictures of the README from the screenshots: the header, and the features cut down
// to what they show. Run by run.sh after the screenshots; by hand: node tests/screenshots/readme.mjs
import { createRequire } from 'node:module'
import { writeFileSync } from 'node:fs'
import { fileURLToPath, pathToFileURL } from 'node:url'
const { chromium } = createRequire(new URL('../web/', import.meta.url))('playwright-core')
const root = fileURLToPath(new URL('../../', import.meta.url)), url = (p) => pathToFileURL(root + p).href
const browser = await chromium.launch({ channel: 'chrome' })
const page = await browser.newPage({ viewport: { width: 1280, height: 560 }, deviceScaleFactor: 1.5 })
await page.goto(url('Website/404.html')) // a page of its own origin, so that local files may be shown
const draw = async (html, file) => {
  await page.setContent(`<style>*{box-sizing:border-box;margin:0}body{background:transparent}</style>${html}`, { waitUntil: 'load' })
  await page.evaluate(() => Promise.all([document.fonts.ready, ...[...document.images].map((i) => i.decode())]))
  const png = (await page.locator('#c').screenshot({ omitBackground: true })).toString('base64')
  const webp = await page.evaluate(async (data) => {
    const image = new Image(); image.src = 'data:image/png;base64,' + data; await image.decode()
    const canvas = document.createElement('canvas'); canvas.width = image.width; canvas.height = image.height
    canvas.getContext('2d').drawImage(image, 0, 0)
    return canvas.toDataURL('image/webp', 0.92).split(',')[1]
  }, png)
  writeFileSync(root + 'docs/assets/' + file, Buffer.from(webp, 'base64'))
}
await draw(`<style>
@font-face{font-family:Jakarta;src:url(${url('Website/assets/plus-jakarta-sans-latin.woff2')});font-weight:200 800}
#c{position:relative;width:1280px;height:560px;background:radial-gradient(48% 62% at 4% 0%,#12408f 0,transparent 72%),radial-gradient(46% 60% at 100% 0%,#33308c 0,transparent 72%),radial-gradient(52% 60% at 96% 100%,#0a5564 0,transparent 72%),radial-gradient(50% 56% at 16% 100%,#122f70 0,transparent 72%),#070d1a;border-radius:22px;overflow:hidden;font-family:Jakarta;color:#f2f5fc;-webkit-font-smoothing:antialiased}
svg{position:absolute;inset:0}.b{position:absolute;left:64px;top:52px;display:flex;align-items:center;gap:14px;font-weight:700;font-size:27px;letter-spacing:-.01em}
.v{position:absolute;left:204px;top:158px;display:grid;gap:22px}.v div{height:82px}.v strong{font-size:58px;line-height:62px;letter-spacing:-.035em}.v p{font-size:16.5px;color:#c3cde2;margin-top:1px}
.s{position:absolute;left:712px;top:92px;width:900px;border-radius:18px;border:1px solid rgba(180,208,255,.28);box-shadow:0 30px 80px -20px #000;display:block}</style>
<div id="c"><svg viewBox="0 0 1280 560" fill="none" stroke-width="3" stroke-linecap="round"><path d="M-10 293H60C125 293 110 189 182 189" stroke="#6ea8ff"/><path d="M-10 293H182" stroke="#b49bff"/><path d="M-10 293H60C125 293 110 397 182 397" stroke="#4ade80"/><path d="M-10 293H62" stroke="#f4f5f7"/><circle cx="182" cy="189" r="5" fill="#6ea8ff"/><circle cx="182" cy="293" r="5" fill="#b49bff"/><circle cx="182" cy="397" r="5" fill="#4ade80"/></svg>
<div class="b"><img src="${url('Website/favicon.svg')}" width="46">Wabby</div>
<div class="v"><div><strong>Serve<span style="color:#6ea8ff">.</span></strong><p>Websites from a folder, an upload or Git</p></div><div><strong>Route<span style="color:#b49bff">.</span></strong><p>Every domain to the app behind it</p></div><div><strong>Protect<span style="color:#4ade80">.</span></strong><p>HTTPS, a firewall and one sign-in</p></div></div>
<img class="s" src="${url('screenshots/web/01-dashboard.webp')}"></div>`, 'header.webp')
// The screenshots are 1440 wide in CSS pixels; the menu takes the first 268 and the top bar the first 74. height: how much is worth showing.
for (const [shot, file, height] of [['02-websites', 'serve', 430], ['07-upstreams', 'route', 320], ['37-who-can-open-what', 'protect', 600], ['11-security-events', 'watch', 480]]) {
  await draw(`<div id="c" style="width:1172px;height:${height}px;overflow:hidden;border-radius:20px;background:#070d1a;position:relative"><img src="${url(`screenshots/web/${shot}.webp`)}" style="position:absolute;width:1440px;left:-268px;top:-74px"></div>`, file + '.webp')
}
await browser.close()
