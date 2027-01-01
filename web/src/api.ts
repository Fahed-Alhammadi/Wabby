// The one place that talks to the console's API. Nothing sensitive is kept in browser storage:
// the session lives in an HttpOnly cookie and the CSRF token only in memory.

export type FieldError = { field: string; message: string }

export class ApiError extends Error {
  status: number
  code: string
  fields: FieldError[]
  constructor(status: number, code: string, message: string, fields: FieldError[] = []) {
    super(message)
    this.status = status
    this.code = code
    this.fields = fields
  }
}

// The console always answers an error with a message of its own. An answer without one came
// from something in front of it: a reverse proxy or its firewall.
function notFromConsole(status: number): string {
  if (status === 403) {
    return 'A proxy or firewall in front of the console refused this request (403). If that is Wabby itself, look at Security events. To get past it, use “docker exec wabby wabby console open” on the server and open the console at http://SERVER-IP.'
  }
  if (status === 502 || status === 503 || status === 504) return `The console could not be reached (${status}). It may be restarting; try again in a moment.`
  return `The console answered ${status}.`
}

let csrf = ''
let onSignedOut: (() => void) | null = null
let onTwoFactor: (() => void) | null = null
let onKeptOut: ((why: string) => void) | null = null
let onMoved: (() => void) | null = null

export function setCsrf(token: string) {
  csrf = token || ''
}
export function setSignedOutHandler(fn: () => void) {
  onSignedOut = fn
}

/** Called when the console refuses a request because two-factor sign-in must be set up first. */
export function setTwoFactorHandler(fn: () => void) {
  onTwoFactor = fn
}

/** Called when this address may not open the console, because only trusted networks may. */
export function setKeptOutHandler(fn: (why: string) => void) {
  onKeptOut = fn
}

/** Called when the engine says that the name of this page does not lead to the console any more (421). */
export function setMovedHandler(fn: (() => void) | null) {
  onMoved = fn
}

type Opts = { raw?: boolean; headers?: Record<string, string>; quiet401?: boolean; signal?: AbortSignal }

export async function api<T = any>(method: string, path: string, body?: unknown, opts: Opts = {}): Promise<T> {
  const headers: Record<string, string> = { ...(opts.headers ?? {}) }
  let payload: BodyInit | undefined
  if (body instanceof FormData || body instanceof Blob || body instanceof ArrayBuffer) {
    payload = body as BodyInit
  } else if (typeof body === 'string') {
    payload = body
    headers['Content-Type'] ??= 'text/plain; charset=utf-8'
  } else if (body !== undefined && body !== null) {
    payload = JSON.stringify(body)
    headers['Content-Type'] = 'application/json'
  }
  if (method !== 'GET' && csrf) headers['X-CSRF-Token'] = csrf
  let resp: Response
  try {
    resp = await fetch('/api/v1' + path, { method, headers, body: payload, credentials: 'same-origin', signal: opts.signal })
  } catch {
    throw new ApiError(0, 'network', 'The console cannot be reached. Check that it is running and that you are connected.')
  }
  if (resp.status === 401 && !opts.quiet401) onSignedOut?.()
  if (resp.status === 421) onMoved?.()
  if (!resp.ok) {
    let code = 'error'
    let message = notFromConsole(resp.status)
    let fields: FieldError[] = []
    try {
      const j = await resp.json()
      if (j?.error) {
        code = j.error.code ?? code
        message = j.error.message ?? message
        fields = j.error.fields ?? []
      }
    } catch {
      /* not JSON */
    }
    if (code === 'two_factor_required') onTwoFactor?.()
    if (resp.status === 403 && code === 'network') onKeptOut?.(message)
    throw new ApiError(resp.status, code, message, fields)
  }
  if (resp.status === 204) return undefined as T
  if (opts.raw) return (await resp.text()) as T
  const text = await resp.text()
  return (text ? JSON.parse(text) : undefined) as T
}

export const get = <T = any>(path: string, opts?: Opts) => api<T>('GET', path, undefined, opts)
export const post = <T = any>(path: string, body?: unknown, opts?: Opts) => api<T>('POST', path, body, opts)
export const put = <T = any>(path: string, body?: unknown, opts?: Opts) => api<T>('PUT', path, body, opts)
export const del = <T = any>(path: string, opts?: Opts) => api<T>('DELETE', path, undefined, opts)

/** Query string from an object; empty values are left out. */
export function qs(params: Record<string, string | number | boolean | undefined | null>) {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '' && v !== false) p.set(k, String(v))
  }
  const s = p.toString()
  return s ? '?' + s : ''
}

/** Upload with progress, for large files. */
export function upload(method: string, path: string, body: Blob | FormData, onProgress?: (pct: number) => void): Promise<any> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open(method, '/api/v1' + path)
    if (csrf) xhr.setRequestHeader('X-CSRF-Token', csrf)
    xhr.upload.onprogress = (e) => e.lengthComputable && onProgress?.(Math.round((e.loaded / e.total) * 100))
    xhr.onerror = () => reject(new ApiError(0, 'network', 'The upload was interrupted.'))
    xhr.onload = () => {
      let j: any
      try {
        j = xhr.responseText ? JSON.parse(xhr.responseText) : undefined
      } catch {
        j = undefined
      }
      if (xhr.status >= 200 && xhr.status < 300) resolve(j)
      else reject(new ApiError(xhr.status, j?.error?.code ?? 'error', j?.error?.message ?? notFromConsole(xhr.status), j?.error?.fields ?? []))
    }
    xhr.send(body)
  })
}

// ---- shapes ----

export type Res<T> = { id: string; name: string; version: number; createdAt: string; updatedAt: string; data: T }

export type User = {
  id: string; username: string; name: string; firstName: string; lastName: string; avatar: string; email: string; emailTrusted: boolean; role: 'viewer' | 'operator' | 'admin'
  totpEnabled: boolean; disabled: boolean; canExportCerts: boolean; canManageFiles: boolean
  theme: string; sso: boolean; hasPassword: boolean; createdAt: string; lastLoginAt: string
}

export type Match = { path: string; pathType: 'prefix' | 'exact' | 'regex'; methods?: string[]; headers?: { name: string; value?: string }[] }
export type HeaderOps = { set?: Record<string, string>; remove?: string[] }
export type Action = {
  type: 'static' | 'proxy' | 'redirect' | 'fixed' | 'fastcgi' | 'console' | 'signin'
  signIn?: Record<string, never>
  static?: { root: string; index?: string[]; spa?: boolean; errorDocument?: string; cacheControl?: string; precompressed?: boolean; compress?: boolean; stripPrefix?: boolean }
  proxy?: { poolId: string; stripPrefix?: boolean; hostPolicy?: string; customHost?: string; connectTimeoutSec?: number; responseHeaderTimeoutSec?: number; idleTimeoutSec?: number; retries?: number; cache?: { ttlSec: number } | null }
  redirect?: { to: string; code: number; preservePath?: boolean; preserveQuery?: boolean }
  fixed?: { status: number; body?: string; contentType?: string }
  fastcgi?: { address: string; scriptRoot: string; root: string; index?: string; env?: Record<string, string>; timeoutSec?: number }
  console?: Record<string, never>
}
export type Route = {
  id?: string; name?: string; priority?: number; match: Match; action: Action
  profileId?: string; accessPolicyId?: string; maxBodyBytes?: number
  requestHeaders?: HeaderOps; responseHeaders?: HeaderOps
}
export type SiteTLS = { enabled: boolean; redirectHttp: boolean; hsts?: { maxAgeSec: number; includeSubdomains: boolean; preload: boolean } | null; minVersion?: string; clientAuth?: { mode: string; caPem: string } | null }
export type ErrorPage = { html?: string }
// Where a field is false the website follows the defaults under Settings.
export type SiteOwn = { https: boolean; errorPage: boolean }
export type SiteDefaults = { redirectHttp: boolean; hsts: boolean; hstsMaxAgeSec: number; errorPage: ErrorPage | null }
export type Site = {
  id?: string; name: string; enabled: boolean; type: 'static' | 'proxy' | 'php' | 'mixed' | 'console' | 'signin'; domains: string[]; tls: SiteTLS
  certMode: 'auto' | 'internal' | 'manual' | 'none'; acmeChallenge: string; dnsProviderId: string; keyType?: string; routes: Route[]
  profileId: string; accessPolicyId: string; responseHeaders?: Record<string, string>; allowEncodedSlashes: boolean; accessLog: boolean; notes: string
  maintenance?: { enabled: boolean; message?: string; allowCidrs?: string[] } | null; errorPage?: ErrorPage | null
  own?: SiteOwn | null
  deploy?: { repo: string; branch: string; subdir: string; token: string; tokenSet?: boolean; webhookSecret: string; webhookSecretSet?: boolean; autoActivate: boolean } | null
  customRules?: CustomRule[]
}
export type Upstream = { id?: string; url: string; weight?: number; backup?: boolean; drain?: boolean }
export type Pool = {
  id?: string; name: string; strategy: string; upstreams: Upstream[]
  health?: { path: string; host?: string; intervalSec: number; timeoutSec: number; expectMin: number; expectMax: number; unhealthyThreshold: number; healthyThreshold: number } | null
  noCheck?: boolean
  passive?: { maxFails: number; cooldownSec: number } | null
  tls?: { serverName?: string; caPem?: string; insecureSkipVerify?: boolean; clientCertPem?: string; clientKeyPem?: string; clientKeyPemSet?: boolean } | null
  h2c?: boolean; sticky?: { cookieName: string; ttlSec: number } | null
}
export type Redirect = { name: string; enabled: boolean; domains: string[]; to: string; code: number; preservePath: boolean; preserveQuery: boolean; tls: boolean; certMode: string; acmeChallenge: string; dnsProviderId: string; keyType?: string }
export type Stream = { name: string; enabled: boolean; protocol: 'tcp' | 'udp'; listen: string; upstreams: string[]; sniRoutes?: { serverName: string; upstreams: string[] }[]; proxyProtocol?: string; idleTimeoutSec?: number; maxConnections?: number; allowCidrs?: string[] }
export type RateLimit = { id?: string; name?: string; key: string; requests: number; windowSec: number; burst: number; pathPrefix?: string; methods?: string[]; action: string }
export type Profile = {
  id?: string; name: string
  waf: { mode: string; paranoiaLevel: number; inboundThreshold: number; disabledRules?: number[]; exclusions?: { ruleId: number; pathPrefix: string; reason?: string }[]; bodyLimitBytes: number; oversizeAction: string }
  rateLimits?: RateLimit[]; maxConnsPerIp?: number
  bots: { mode: string; blockAiCrawlers: boolean; blockScanners: boolean; blockEmptyUa: boolean; deny?: string[]; allow?: string[] }
  geo: { mode: string; countries?: string[]; unknown?: string }
  headers: { contentTypeOptions: boolean; referrerPolicy?: string; frameOptions?: string; csp?: string; cspReportOnly?: boolean; permissionsPolicy?: string; cors?: { allowOrigins: string[]; allowMethods?: string[]; allowHeaders?: string[]; allowCredentials?: boolean; maxAgeSec?: number } | null }
  autoBan?: { threshold: number; windowSec: number; banSec: number; escalate?: boolean } | null
  responses?: { hideServer: boolean; hideErrors: boolean; inspect?: string; inspectLimitBytes?: number }
  customRules?: CustomRule[]
}
export type AccessPolicy = { name: string; type: 'basic' | 'forward' | 'signin'; realm: string; users: { username: string; password?: string; hasPassword?: boolean }[]; forward?: { url: string; copyResponseHeaders?: string[]; timeoutSec?: number } | null; signIn?: SignInPolicy | null }
export type SignInPolicy = { everyone?: boolean; groups?: string[]; visitors?: string[]; openPaths?: string[]; allowCrossSite?: boolean }
export type Visitor = {
  id: string; username: string; name: string; email: string; groups: string[]; disabled: boolean; hasPassword: boolean; totpEnabled: boolean; passkeys: number; sessions: number
  createdAt: string; lastLoginAt: string; inviteUntil: string
}
export type VisitorGroup = { id: string; name: string; members: number }
export type SignInPage = {
  url: string; siteId: string; domain: string; enabled: boolean; withoutSecondFactor: string[]
  settings: { requireSecondFactor: boolean; sessionHours: number; idleHours: number }
}
export type IPRule = {
  cidr: string; listId?: string; action: 'allow' | 'deny'; siteId: string; profileId?: string; expiresAt?: string | null; reason: string
  createdBy?: string; skipFirewall?: boolean; drop?: boolean
}
export type IPList = {
  id: string; name: string; description: string; source: 'manual' | 'url'; urls: string[]; intervalHours: number; autoApply: boolean; preset?: string
  entries: number; updatedAt: string; syncedAt: string; checkedAt: string; syncError: string; createdAt: string; usedBy: string[]
  pending?: { entries: number; added: number; removed: number; at: string; note: string } | null
}
export type IPListPreset = { id: string; name: string; kind: 'cdn' | 'allow' | 'block'; description: string; urls: string[]; header?: string; intervalHours: number }
export type RuleCondition = { field: string; name?: string; op: string; value?: string; values?: string[]; listId?: string; caseSensitive?: boolean }
export type CustomRule = {
  id?: string; name: string; description?: string; enabled: boolean; groups: { conditions: RuleCondition[] }[]
  action: 'allow' | 'block' | 'log' | 'redirect'; status?: number; redirectTo?: string; redirectCode?: number
}
export type ProxyGroup = { name: string; ranges: string[]; lists?: string[]; header: string }
export type DNSPlace = 'home' | 'internet'
/** One record of UniFi (home) or Cloudflare (internet). `locked` says why Wabby only shows it. */
export type DNSRecord = {
  place: DNSPlace; id: string; zone?: string; type: string; name: string; value: string; ttl: number; priority: number; weight: number; port: number
  proxied: boolean; comment?: string; enabled: boolean; locked?: string
}
export type UnifiSite = { id: string; name: string }
export type DNSPlaceState = {
  connected: boolean; error?: string; code?: string
  address?: string; site?: string; siteId?: string; version?: string; fingerprint?: string
  providerId?: string; zones?: { id: string; name: string }[]
}
export type DNSOverview = {
  home: DNSPlaceState; internet: DNSPlaceState; records: DNSRecord[]; names: { name: string; kind: 'site' | 'redirect' | 'console' }[]; trustsCloudflare: boolean
}
export type DNSProvider = { name: string; type: string; token: string; tokenSet?: boolean; credentials?: Record<string, string | boolean> }
export type DNSField = { key: string; label: string; secret: boolean; optional: boolean; hint?: string; placeholder?: string }
export type DNSProviderType = { id: string; label: string; note?: string; fields: DNSField[] }
export type Channel = {
  name: string; type: 'smtp' | 'ntfy' | 'webhook'; enabled: boolean; minSeverity: string; kinds: string[]
  smtp?: { host: string; port: number; security: string; username: string; password: string; passwordSet?: boolean; from: string; to: string[] } | null
  ntfy?: { url: string; topic: string; token: string; tokenSet?: boolean } | null
  webhook?: { url: string; secret: string; secretSet?: boolean } | null
}
export type Certificate = {
  id: string; name: string; domains: string[]; source: 'acme' | 'internal' | 'imported'; issuer: string; challenge: string; dnsProviderId: string; keyType: string
  notBefore: string; notAfter: string; fingerprint: string; status: 'pending' | 'issuing' | 'valid' | 'failed' | 'expired'; autoRenew: boolean
  siteId: string; lastError: string; lastAttempt: string; nextAttempt: string; failures: number; createdAt: string; updatedAt: string; daysLeft: number | null
}
export type Job = { id: string; kind: string; status: 'queued' | 'running' | 'done' | 'failed'; progress: number; message: string; log?: string; targetId: string; author: string; createdAt: string; startedAt: string; finishedAt: string }
export type Revision = { id: number; name: string; createdAt: string; author: string; comment: string; status: string; error?: string; appliedAt?: string; warnings: string[]; active: boolean }
export type DiffEntry = { kind: string; label: string; id: string; name: string; change: 'added' | 'removed' | 'changed'; before: string; after: string; note?: string }
export type GeoInfo = { installed: boolean; source: '' | 'builtin' | 'uploaded'; builtinAvailable: boolean; type?: string; built?: string }
export type UpstreamStatus = { poolId: string; upstreamId: string; url: string; healthy: boolean; checked: boolean; lastCheck: string; lastChange: string; lastError?: string; latencyMs: number; active: number; fails: number; requests: number; failures: number; draining: boolean; backup: boolean; history?: boolean[] }
export type EngineStatus = {
  version: string; startedAt: string; revision: string; appliedAt: string; sites: number
  listeners: { name: string; address: string; error?: string }[]
  certificates: { id: string; domains: string[]; notAfter: string; issuer: string }[]
  upstreams: UpstreamStatus[]; activeConns: number; inFlight: number; goroutines: number; memoryBytes: number; cpuSeconds: number
  droppedLogs: number; activeBans: number; geoipLoaded: boolean; http3: boolean; siteRoots: string[]; lastGoodSaved: boolean; withoutWebsites: boolean
}
// How this console can be opened, and by whom.
export type ConsoleAccess = {
  mode: 'off' | 'setup' | 'closed'; open: boolean; keepOpen: boolean; confirmedHost: string; damaged: boolean
  networks: string[]; yourAddress: string; addressProblem: string; requireTwoFactor: 'off' | 'admins' | 'everyone'
  /** Damaged, and nobody can open the console because there was a list of networks. */
  shut: boolean
  /** The trusted proxies of the running configuration, and whether they are not the ones approved for the list. */
  proxies: string; proxiesId: string; proxiesChanged: boolean
  /** The trusted proxy that this page came through, if any. Of the others Wabby cannot see whether they pass addresses on. */
  throughProxy: string
  /** While the command `wabby console open` holds: when that ends. */
  windowUntil: string
}
export type AddressTest = {
  name: string; url: string; works: boolean
  lines: { id: 'name' | 'certificate' | 'address' | 'page'; state: 'ok' | 'waiting' | 'unsure' | 'missing' | 'failed' | 'skipped'; text: string }[]
}
export type Summary = {
  requests: number; bytesIn: number; bytesOut: number; status: Record<string, number>; errorRate: number
  latencyAvgMs: number; p50Ms: number; p95Ms: number; p99Ms: number; visitors: number; blocked: number
  [k: string]: any
}
export type LogEntry = {
  seq: number; time: string; id: string; siteId?: string; routeId?: string; host: string; method: string; path: string; status: number
  bytesIn: number; bytesOut: number; durationMs: number; clientIp: string; userAgent?: string; referer?: string; proto: string; tls?: string
  upstream?: string; upstreamStatus?: number; shield?: string; country?: string
}
export type SecEvent = { id: number; time: string; type: string; action: string; severity: string; siteId: string; siteName: string; routeId: string; host: string; path: string; method: string; requestId: string; clientIp: string; country: string; ruleId: string; message: string }
