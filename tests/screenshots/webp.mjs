// Turns the new screenshots into the files that are kept: WebP, because the soft colours behind the panels make a PNG
// three times as heavy. Run by run.sh. usage: node webp.mjs <folder with the PNG files>
import { createRequire } from 'node:module'
import { readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
const { chromium } = createRequire(new URL('../web/', import.meta.url))('playwright-core')
const root = fileURLToPath(new URL('../../', import.meta.url)), from = process.argv[2]
const browser = await chromium.launch({ channel: 'chrome' })
const page = await browser.newPage()
const save = async (name, file, width, type = 'image/webp', quality = 0.9) => {
  const data = await page.evaluate(async ([png, width, type, quality]) => {
    const image = new Image(); image.src = 'data:image/png;base64,' + png; await image.decode()
    const canvas = document.createElement('canvas'), w = width || image.width
    canvas.width = w; canvas.height = Math.round((image.height * w) / image.width)
    const c = canvas.getContext('2d'); c.imageSmoothingQuality = 'high'; c.drawImage(image, 0, 0, canvas.width, canvas.height)
    return canvas.toDataURL(type, quality).split(',')[1]
  }, [readFileSync(`${from}/${name}.png`, 'base64'), width, type, quality])
  writeFileSync(root + file, Buffer.from(data, 'base64'))
}
const names = readdirSync(from).filter((f) => f.endsWith('.png')).map((f) => f.slice(0, -4))
for (const n of names) await save(n, `screenshots/web/${n}.webp`)
// The website's copies have names without a number.
for (const n of ['16-backups', '08-certificates', '21-dashboard-light', '01-dashboard', '12-insights', '03-new-website', '15-revisions', '11-security-events', '09-shield', '02-websites',
  '07-upstreams', '24-request-certificate', '31-custom-rules', '30-ip-lists', '33-git-deploy', '35-visitor-sign-in', '37-who-can-open-what', '41-dns-records']) await save(n, `Website/assets/${n.slice(3)}.webp`, 1680)
await save('22-dashboard-phone', 'Website/assets/dashboard-phone.webp', 416)
await save('01-dashboard', 'Website/assets/social.jpg', 1200, 'image/jpeg', 0.88) // for previews of a shared link: not every app shows WebP
await browser.close()
console.log(`${names.length} screenshots saved`)
