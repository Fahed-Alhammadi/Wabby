// Fills the throwaway Wabby that run.sh started with sample data, through its API.
import { readFileSync } from 'node:fs'
import { randomBytes } from 'node:crypto'
const base = process.env.SHOT_CONSOLE + '/api/v1'
const pw = process.env.SHOT_PASSWORD
const geo = process.env.SHOT_GEO
let cookie = ''
let csrf = ''
async function api(method, path, body, raw) {
  const headers = { Cookie: cookie }
  if (csrf && method !== 'GET') headers['X-CSRF-Token'] = csrf
  let payload
  if (raw) payload = body
  else if (body !== undefined) (payload = JSON.stringify(body)), (headers['Content-Type'] = 'application/json')
  const r = await fetch(base + path, { method, headers, body: payload })
  const set = r.headers.getSetCookie?.() ?? []
  if (set.length) cookie = set.map((c) => c.split(';')[0]).join('; ')
  const text = await r.text()
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text.slice(0, 400)}`)
  return text ? JSON.parse(text) : undefined
}
const me = await api('POST', '/auth/login', { username: 'admin', password: pw })
csrf = me.csrf

{
  await api('PUT', '/auth/profile', { firstName: 'Fahed', lastName: 'Alhammadi', email: '', theme: 'dark' })
  await api('PUT', '/settings/geoip', readFileSync(geo), true)
  await api('PUT', '/settings/engine', { trustedProxies: ['127.0.0.1'], geoip: true })
  const pool = (name, urls, extra = {}) => api('POST', '/pools', { data: { name, strategy: 'round_robin', upstreams: urls.map((url) => ({ url, weight: 1 })), health: null, passive: { maxFails: 3, cooldownSec: 30 }, tls: null, h2c: false, sticky: null, ...extra } })
  const app = await pool('Notes app', ['http://127.0.0.1:19001'])
  const shop = await pool('Shop API', ['http://127.0.0.1:19001', 'http://127.0.0.1:19002'])
  const strict = { id: 'strict' } // the built-in Strict profile
  const site = (name, domains, routes, extra = {}) => api('POST', '/sites', { data: { name, enabled: true, type: 'static', domains, tls: { enabled: false, redirectHttp: false, hsts: null }, own: { https: false, errorPage: false }, certMode: 'auto', acmeChallenge: 'http-01', dnsProviderId: '', keyType: 'ec256', routes, profileId: 'balanced', accessPolicyId: '', allowEncodedSlashes: false, accessLog: true, notes: '', ...extra } })
  const stat = [{ match: { path: '/', pathType: 'prefix' }, action: { type: 'static', static: { root: '@managed', index: ['index.html'], compress: true } } }]
  const prox = (id) => [{ match: { path: '/', pathType: 'prefix' }, action: { type: 'proxy', proxy: { poolId: id } } }]
  await site('Shop', ['shop.localhost', 'www.shop.localhost'], [{ match: { path: '/api', pathType: 'prefix' }, action: { type: 'proxy', proxy: { poolId: shop.id, stripPrefix: true } } }, ...stat], { type: 'mixed', tls: { enabled: true, redirectHttp: false, hsts: null }, own: { https: true, errorPage: false }, certMode: 'internal', profileId: strict.id })
  await site('Blog', ['blog.localhost'], stat)
  await site('Notes app', ['notes.localhost'], prox(app.id), { type: 'proxy' })
  await site('Wiki', ['wiki.localhost'], prox(app.id), { type: 'proxy', profileId: '' })
  await site('Docs', ['docs.localhost'], stat, { maintenance: { enabled: true, message: 'Back at nine.' } })
  await api('POST', '/redirects', { data: { name: 'Old shop', enabled: true, domains: ['old-shop.localhost'], to: 'http://shop.localhost', code: 301, preservePath: true, preserveQuery: true, tls: false, certMode: 'auto', acmeChallenge: 'http-01', dnsProviderId: '', keyType: 'ec256' } }).catch((e) => console.log('redirect', e.message))
  await api('POST', '/ip-rules', { data: { cidr: '77.88.0.0/16', action: 'deny', siteId: '', reason: 'Scanning for admin pages' } }).catch((e) => console.log('iprule', e.message))
  // An IP list typed in, an allow rule for it, and custom rules on the Balanced profile.
  const office = await api('POST', '/ip-lists', { name: 'Office and VPN', description: 'Our own networks.', source: 'manual', urls: [], intervalHours: 0, autoApply: true, entries: '192.168.1.0/24\n10.8.0.0/24\n2001:db8:42::/48' })
  await api('POST', '/ip-rules', { data: { cidr: '', listId: office.list.id, action: 'allow', siteId: '', reason: 'Our own networks' } }).catch((e) => console.log('listrule', e.message))
  const bal = (await api('GET', '/profiles')).find((x) => x.id === 'balanced')
  await api('PUT', '/profiles/balanced', { version: bal.version, data: { ...bal.data, customRules: [
    { name: 'WordPress probes', description: 'None of our websites runs WordPress.', enabled: true, action: 'block', status: 404, groups: [{ conditions: [{ field: 'path', op: 'startsWith', value: '/wp-' }] }, { conditions: [{ field: 'path', op: 'endsWith', value: '.php' }] }] },
    { name: 'Hidden files', enabled: true, action: 'block', status: 403, groups: [{ conditions: [{ field: 'path', op: 'regex', value: '/\\.(env|git|svn)' }] }] },
    { name: 'Old pricing page', enabled: true, action: 'redirect', redirectTo: '/pricing', redirectCode: 301, groups: [{ conditions: [{ field: 'path', op: 'in', values: ['/prices', '/price-list'] }] }] },
    { name: 'Uptime monitor', enabled: true, action: 'log', groups: [{ conditions: [{ field: 'userAgent', op: 'contains', value: 'UptimeRobot' }, { field: 'method', op: 'in', values: ['GET', 'HEAD'] }] }] },
  ] } }).catch((e) => console.log('rules', e.message))
  console.log('publish', (await api('POST', '/config/publish', { comment: 'Five websites and their apps' })).name)
}

// Two more small changes, so the list of revisions is not a single line, and one backup.
for (const [name, notes, comment] of [['Blog', 'Static pages, built on the laptop and uploaded.', 'Note on the blog'], ['Wiki', 'Has its own sign-in. Profile still to choose.', 'Note on the wiki']]) {
  const s = (await api('GET', '/sites')).find((x) => x.name === name)
  await api('PUT', '/sites/' + s.id, { version: s.version, data: { ...s.data, notes } })
  console.log('publish', (await api('POST', '/config/publish', { comment })).name)
}
// The blog takes its files from a public Git repository (GitHub's own sample), deployed once for real.
{
  const s = (await api('GET', '/sites')).find((x) => x.name === 'Blog')
  await api('PUT', '/sites/' + s.id, { version: s.version, data: { ...s.data, deploy: { repo: 'https://github.com/octocat/Spoon-Knife.git', branch: 'main', subdir: '', token: '', webhookSecret: '', autoActivate: true } } })
  console.log('publish', (await api('POST', '/config/publish', { comment: 'Blog deploys from Git' })).name)
  try {
    const job = await api('POST', `/sites/${s.id}/deploy`)
    let j = job
    for (let i = 0; i < 60 && !['done', 'failed'].includes(j.status); i++) { await new Promise((r) => setTimeout(r, 500)); j = await api('GET', '/jobs/' + job.id) }
    console.log('git deploy', j.status, j.message)
  } catch (e) { console.log('git deploy', e.message) }
}
await api('POST', '/backups', { passphrase: randomBytes(18).toString('base64'), note: 'Before the update', includeSites: true })
console.log('backup started')
