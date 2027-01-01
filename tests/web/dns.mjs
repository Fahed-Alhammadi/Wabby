// Stand-ins for the two services whose DNS records the console changes, for the browser tests.
import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { createServer } from 'node:https'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

export const unifiKey = 'example-unifi-key'
const site = '11111111-2222-3333-4444-555555555555'

/** A UniFi console with a certificate of its own, on a port of this machine. */
export async function startUnifi(records) {
  const dir = mkdtempSync(join(tmpdir(), 'wabby-unifi-'))
  let tls
  try {
    execFileSync('openssl', ['req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '20', '-subj', '/CN=unifi.local', '-keyout', join(dir, 'key'), '-out', join(dir, 'pem')], { stdio: 'ignore' })
    tls = { key: readFileSync(join(dir, 'key')), cert: readFileSync(join(dir, 'pem')) }
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
  let n = 0
  const all = new Map()
  const add = (r) => {
    const id = `aaaaaaaa-0000-0000-0000-${String(++n).padStart(12, '0')}`
    all.set(id, { ...r, id, metadata: { origin: 'USER_DEFINED' } })
    return all.get(id)
  }
  for (const r of records) add({ enabled: true, ...r })
  const server = createServer(tls, async (req, res) => {
    const send = (status, v) => { res.writeHead(status, { 'Content-Type': 'application/json' }); res.end(JSON.stringify(v ?? {})) }
    let text = ''
    for await (const part of req) text += part
    const path = new URL(req.url, 'https://unifi').pathname.replace('/proxy/network/integration/v1', '')
    const id = path.split('/dns/policies/')[1]
    const list = (data) => send(200, { offset: 0, limit: 200, count: data.length, totalCount: data.length, data })
    if (req.headers['x-api-key'] !== unifiKey) return send(401, { message: 'Unauthorized' })
    if (path === '/info') return send(200, { applicationVersion: '10.5.67' })
    if (path === '/sites') return list([{ id: site, internalReference: 'default', name: 'Default' }])
    if (path === `/sites/${site}/dns/policies`) return req.method === 'POST' ? send(201, add(JSON.parse(text))) : list([...all.values()])
    if (!all.has(id)) return send(404, { message: 'not found' })
    if (req.method === 'DELETE') all.delete(id)
    else if (req.method === 'PUT') all.set(id, { ...JSON.parse(text), id, metadata: { origin: 'USER_DEFINED' } })
    send(200, all.get(id))
  })
  await new Promise((done) => server.listen(0, '127.0.0.1', done))
  return { address: `https://127.0.0.1:${server.address().port}`, records: () => [...all.values()], stop: () => { server.closeAllConnections(); return new Promise((done) => server.close(done)) } }
}

/** Cloudflare has one fixed address, so its part of the console's answers is made up in the page. */
export async function pretendCloudflare(page, records, sites, home = {}) {
  let n = 0
  const zone = '0123456789abcdef0123456789abcdef'
  const add = (r) => ({ place: 'internet', id: String(++n).padStart(32, '0'), zone, ttl: 0, priority: 0, weight: 0, port: 0, proxied: false, enabled: true, ...r })
  let all = records.map(add)
  let refuse = ''
  await page.route('**/api/v1/dns/records', async (route) => {
    if (route.request().method() === 'GET') {
      const resp = await route.fetch()
      const d = await resp.json()
      return route.fulfill({ json: { ...d, home: { ...d.home, ...home }, names: sites.map((name) => ({ name, kind: 'site' })), internet: { connected: true, zones: [{ id: zone, name: 'example.com' }, { id: zone, name: 'example.org' }] }, records: [...d.records, ...all] } })
    }
    const r = route.request().postDataJSON()
    if (r.place !== 'internet') return route.continue()
    if (refuse) return route.fulfill({ status: 422, json: { error: { code: 'validation', message: 'The record is not complete.', fields: [{ field: 'value', message: refuse }] } } })
    const made = add({ ...r, name: r.name.toLowerCase(), id: undefined, zone })
    made.id = String(++n).padStart(32, '0')
    all.push(made)
    return route.fulfill({ status: 201, json: made })
  })
  await page.route('**/api/v1/dns/records/*', (route) => {
    const { was, record } = route.request().postDataJSON()
    if (was.place !== 'internet') return route.continue()
    all = all.filter((r) => r.id !== was.id)
    if (!record) return route.fulfill({ status: 204 })
    all.push(record)
    return route.fulfill({ json: record })
  })
  return { records: () => all, refuse: (why) => { refuse = why }, stop: async () => { await page.unroute('**/api/v1/dns/records'); await page.unroute('**/api/v1/dns/records/*') } }
}
