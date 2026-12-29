import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router-dom'
import { AppWindow, ChevronDown, Construction, Download, Fingerprint, Globe, Link2, Pause, Play, Plug, ScrollText, Server, ShieldCheck, ShieldX, SlidersHorizontal, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get, qs } from '../api'
import type { LogEntry, Site } from '../api'
import { ShareBar } from '../miniCharts'
import { useList } from '../data'
import { cls, countryName, download, fmtBytes, fmtDate, fmtMs, fmtNum, fmtTime, toCSV, utc } from '../lib'
import { Badge, Button, Card, Dialog, EmptyState, ErrorState, Flag, PageHeader, SearchBox, Segmented, Select, Skeleton } from '../ui'
import { SiteTile } from './Sites'

const shieldLabel: Record<string, string> = { block: 'Firewall', waf: 'Firewall', detect: 'Detected only', 'waf-skip': 'Firewall skipped (large body)', ratelimit: 'Rate limit', bot: 'Bot rule', ip: 'IP rule', geo: 'Country rule', auth: 'Sign-in protection', ban: 'Banned', crowdsec: 'CrowdSec', conn: 'Connection limit', hook: 'Deploy webhook refused', rule: 'Custom rule', maintenance: 'Maintenance' }
const shieldShort: Record<string, string> = { detect: 'Detected', 'waf-skip': 'Not checked', auth: 'Sign-in', conn: 'Too many', hook: 'Webhook' }
/** What only took note of a request, or answered for another reason, did not stop it. */
const letThrough = ['detect', 'waf-skip', 'maintenance']

function ShieldBadge({ of }: { of: string }) {
  const label = shieldLabel[of] ?? of
  return <Badge tone={letThrough.includes(of) ? 'warn' : 'bad'} icon={of === 'maintenance' ? Construction : letThrough.includes(of) ? undefined : ShieldX} title={label}>{shieldShort[of] ?? label}</Badge>
}

function StatusCode({ code }: { code: number }) {
  const tone = code >= 500 ? 'bad' : code >= 400 ? 'warn' : code >= 300 ? 'info' : 'ok'
  return <Badge tone={tone} icon={false}><span className="px-0.5 font-semibold tnum">{code}</span></Badge>
}

export function StatusCell({ e }: { e: LogEntry }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <StatusCode code={e.status} />
      {e.shield ? <ShieldBadge of={e.shield} /> : null}
    </span>
  )
}

/** The browser or program behind a user agent, in words. The full text stays available beside it. */
export function agentName(ua: string): string {
  const named = ua.match(/\b([A-Za-z][\w-]*(?:bot|spider|crawler))\b/i)
  if (named) return named[1]
  if (!ua.startsWith('Mozilla/')) {
    const m = ua.match(/^([A-Za-z][\w.-]*)\/v?(\d+(?:\.\d+)*)/)
    return m ? `${m[1]} ${m[2]}` : ua
  }
  const os = /iPhone/.test(ua) ? 'iPhone' : /iPad/.test(ua) ? 'iPad' : /Android/.test(ua) ? 'Android' : /Windows/.test(ua) ? 'Windows' : /Mac OS X|Macintosh/.test(ua) ? 'macOS' : /CrOS/.test(ua) ? 'ChromeOS' : /Linux/.test(ua) ? 'Linux' : ''
  const app = /Edg(e|A|iOS)?\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /SamsungBrowser\//.test(ua) ? 'Samsung Internet' : /Firefox\/|FxiOS\//.test(ua) ? 'Firefox' : /Chrome\/|CriOS\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ''
  return app && os ? `${app} on ${os}` : app || (os ? `Unnamed browser on ${os}` : ua)
}

/** Method, host and path on one line, with the path as the part to read. */
export function RequestText({ method, host, path }: { method: string; host: string; path: string }) {
  return (
    <span className="flex min-w-0 items-baseline gap-2" title={`${method} ${host}${path}`}>
      <span className="shrink-0 font-mono text-[12px] text-muted">{method}</span>
      <span className="font-data min-w-0 truncate"><span className="text-muted">{host}</span>{path}</span>
    </span>
  )
}

// ---- parts of the drawer that shows one request or event ----

export function FactGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section>
      <h3 className="mb-2 text-[13.5px] font-semibold">{title}</h3>
      {children}
    </section>
  )
}

export function Facts({ items }: { items: ([LucideIcon, string, ReactNode] | false)[] }) {
  return (
    <dl className="divide-y divide-line rounded-card border border-line">
      {items.filter((x) => x !== false).map(([Icon, k, v]) => (
        <div key={k} className="grid gap-x-4 px-4 py-3 sm:grid-cols-[150px_minmax(0,1fr)]">
          <dt className="flex items-center gap-2.5 self-start text-muted"><Icon size={16} className="shrink-0" aria-hidden />{k}</dt>
          <dd className="min-w-0 pl-[26px] break-words sm:pl-0">{v}</dd>
        </div>
      ))}
    </dl>
  )
}

/** The address a request came from: flag, address and country, then what can be done with it. */
export function ClientCard({ ip, country, action }: { ip: string; country?: string; action?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-card border border-line px-4 py-3.5">
      <Flag code={country} size={34} />
      <div className="min-w-0 flex-1">
        <div className="font-data text-[16px] font-semibold break-all">{ip || 'Unknown'}</div>
        <div className="text-[13px] text-muted">{country ? countryName(country) : 'Private, or not in the country database'}</div>
      </div>
      {action}
    </div>
  )
}

export function RequestBlock({ method, host, path }: { method: string; host: string; path: string }) {
  return <div className="rounded-card bg-raised px-4 py-3 font-mono text-[13px] leading-5 break-all"><span className="mr-2 font-semibold text-primary-ink">{method}</span>{host}{path}</div>
}

/** What the listed requests add up to. */
function AtAGlance({ rows }: { rows: LogEntry[] }) {
  const of = (c: number) => rows.filter((e) => Math.floor(e.status / 100) === c).length
  const times = rows.map((e) => e.durationMs).sort((a, b) => a - b)
  const figures = [
    ['Blocked', fmtNum(rows.filter((e) => e.shield && !letThrough.includes(e.shield)).length)],
    ['Typical time', fmtMs(times[Math.floor(times.length / 2)])],
    ['Addresses', fmtNum(new Set(rows.map((e) => e.clientIp)).size)],
  ]
  return (
    <section aria-label="The listed requests at a glance" className="mb-4 grid gap-x-10 gap-y-5 rounded-card border border-line bg-surface px-5 py-4 shadow-card lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
      <div>
        <h2 className="mb-3 font-semibold">{rows.length === 1 ? 'The request listed below' : `The ${fmtNum(rows.length)} requests listed below`}</h2>
        <ShareBar parts={[{ name: 'Success', value: of(2), color: 'ok' }, { name: 'Redirect', value: of(3), color: 'accent' }, { name: 'Client error', value: of(4), color: 'warn' }, { name: 'Server error', value: of(5), color: 'bad' }]} />
      </div>
      <dl className="grid grid-cols-3 content-center gap-4 border-line max-lg:border-t max-lg:pt-4 lg:border-l lg:pl-8">
        {figures.map(([k, v]) => <div key={k} className="flex flex-col gap-1"><dt className="text-[13px] text-muted">{k}</dt><dd className="display text-[24px] leading-8 font-semibold tnum">{v}</dd></div>)}
      </dl>
    </section>
  )
}

export default function Logs() {
  const [params, setParams] = useSearchParams()
  const f = { site: params.get('site') ?? '', q: params.get('q') ?? '', status: params.get('status') ?? '', method: params.get('method') ?? '', ip: params.get('ip') ?? '', shield: params.get('shield') ?? '', source: params.get('source') ?? '' }
  const setF = (p: Partial<typeof f>) => {
    setPaused(false)
    setParams(Object.fromEntries(Object.entries({ ...f, ...p }).filter(([, v]) => v !== '')), { replace: true })
  }
  const [more, setMore] = useState(!!(f.method || f.shield))
  const extra = Number(!!f.method) + Number(!!f.shield)
  const [paused, setPaused] = useState(false)
  const [detail, setDetail] = useState<LogEntry | null>(null)
  const [frozen, setFrozen] = useState<LogEntry[] | null>(null)
  const sites = useList<Site>('sites')
  const live = f.source !== 'file'
  const q = useQuery({ queryKey: ['logs', f], queryFn: () => get<{ entries: LogEntry[] }>('/logs' + qs({ ...f, limit: 300 })), refetchInterval: live && !paused ? 2500 : false, retry: false })
  const last = useRef<LogEntry[]>([])
  if (q.data) last.current = q.data.entries
  useEffect(() => {
    setFrozen(paused ? last.current : null)
  }, [paused])
  const rows = (paused ? frozen : null) ?? q.data?.entries ?? []
  const siteOf = (id?: string) => sites.data?.find((s) => s.id === id)
  const exportCSV = () => download('wabby-access-log.csv', toCSV([['time (UTC)', 'status', 'method', 'host', 'path', 'client', 'country', 'bytes sent', 'duration ms', 'protocol', 'upstream', 'shield', 'user agent', 'request id'], ...rows.map((e) => [e.time, e.status, e.method, e.host, e.path, e.clientIp, e.country ?? '', e.bytesOut, e.durationMs.toFixed(1), e.proto, e.upstream ?? '', e.shield ?? '', e.userAgent ?? '', e.id])]), 'text/csv')
  return (
    <>
      <PageHeader
        title="Access logs"
        description="Requests as they arrive. Query strings, cookies and authorization headers are never recorded. Live shows the latest requests, which the engine keeps in memory. The log file also has older ones."
        actions={<>
          <Segmented label="Source" value={f.source === 'file' ? 'file' : 'live'} onChange={(v) => setF({ source: v === 'file' ? 'file' : '' })} options={[{ value: 'live', label: 'Live' }, { value: 'file', label: 'Log file' }]} />
          {live ? <Button icon={paused ? Play : Pause} onClick={() => setPaused(!paused)}>{paused ? 'Resume' : 'Pause'}</Button> : null}
          <Button icon={Download} disabled={!rows.length} onClick={exportCSV}>Export CSV</Button>
        </>}
      />
      {rows.length ? <AtAGlance rows={rows} /> : null}
      <Card pad={false}>
        <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <SearchBox value={f.q} onChange={(v) => setF({ q: v })} placeholder="Search requests" className="w-full sm:w-72 [&_input]:h-(--w-ctl)" />
          <Select label="Website" value={f.site} onChange={(v) => setF({ site: v })} options={[{ value: '', label: 'All websites' }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name, hint: s.data.domains.join(', '), keywords: s.data.domains.join(' ') }))]} />
          <Select label="Status" value={f.status} onChange={(v) => setF({ status: v })} options={[{ value: '', label: 'Any status' }, { value: '2xx', label: '2xx Success' }, { value: '3xx', label: '3xx Redirect' }, { value: '4xx', label: '4xx Client error' }, { value: '5xx', label: '5xx Server error' }, { value: '403', label: '403' }, { value: '404', label: '404' }, { value: '429', label: '429' }, { value: '502', label: '502' }]} />
          <Button variant="ghost" icon={SlidersHorizontal} onClick={() => setMore(!more)} aria-expanded={more}>More filters{extra ? ' (' + extra + ')' : ''}<ChevronDown size={15} aria-hidden className={cls('text-muted transition-transform', more && 'rotate-180')} /></Button>
          {f.ip ? <Button icon={X} onClick={() => setF({ ip: '' })}>Clear address {f.ip}</Button> : null}
          {Object.values(f).some(Boolean) && <button type="button" className="px-2 text-[13px] font-medium text-primary-ink hover:underline" onClick={() => { setPaused(false); setParams({}, {replace: true}) }}>Reset</button>}
          <span className="ml-auto flex items-center gap-2 px-2 text-[13px] text-muted" role="status">
            <span className={cls('size-2 rounded-full', live && !paused && !q.error ? 'bg-ok' : 'bg-muted')} aria-hidden />
            {!live ? 'From the log file' : paused ? 'Paused' : q.error ? 'Disconnected' : 'Live'}
          </span>
        </div>
        {more && <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <Select label="Method" value={f.method} onChange={(v) => setF({ method: v })} options={[{ value: '', label: 'Any method' }, ...['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'].map((m) => ({ value: m, label: m }))]} />
          <Select label="Protection" value={f.shield} onChange={(v) => setF({ shield: v })} options={[{ value: '', label: 'All requests' }, { value: 'any', label: 'Only where protection acted' }]} />
        </div>}
        {q.isLoading ? <Skeleton rows={8} /> : q.error && !rows.length ? <ErrorState error={q.error} retry={q.refetch} /> : rows.length === 0 ? (
          <EmptyState icon={ScrollText} title="No requests match">{live ? 'The engine keeps the latest requests in memory. Older ones are in the log file.' : 'The log file has no matching lines.'}</EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left">
              <thead>
                <tr className="border-b border-line text-[12.5px]">
                  {['Time', 'Status', 'Request', 'Client', 'Size', 'Took'].map((h, i) => <th key={h} scope="col" className={cls('px-3 py-2.5 font-medium whitespace-nowrap first:pl-5 last:pr-5', h === 'Request' && 'w-full', i >= 4 && 'text-right', h !== 'Request' && h !== 'Status' && 'hidden md:table-cell')}>{h}</th>)}
                </tr>
              </thead>
              <tbody>
                {rows.map((e) => (
                  <tr key={e.seq + e.id} tabIndex={0} className="cursor-pointer border-b border-line/50 last:border-0 [&>td]:px-3 [&>td]:!py-2 [&>td:first-child]:pl-5 [&>td:last-child]:pr-5" onClick={() => setDetail(e)} onKeyDown={(ev) => ev.key === 'Enter' && setDetail(e)}>
                    <td className="hidden text-[13px] whitespace-nowrap text-muted tnum md:table-cell" title={utc(e.time)}>{live ? fmtTime(e.time) : fmtDate(e.time)}</td>
                    <td className="max-md:pl-5"><StatusCode code={e.status} /></td>
                    <td>
                      {/* No width of its own: a long path is cut and never pushes the table wide. */}
                      <div className="w-0 min-w-full">
                        <div className="flex items-center justify-between gap-3"><RequestText method={e.method} host={e.host} path={e.path} />{e.shield ? <ShieldBadge of={e.shield} /> : null}</div>
                        <div className="mt-1 flex items-center gap-2 text-[12.5px] text-muted md:hidden"><Flag code={e.country} size={16} /><span className="font-data truncate">{e.clientIp}</span><span className="ml-auto shrink-0 tnum">{live ? fmtTime(e.time) : fmtDate(e.time)}</span></div>
                      </div>
                    </td>
                    <td className="font-data hidden whitespace-nowrap md:table-cell"><span className="inline-flex items-center gap-2.5" title={e.country ? `${countryName(e.country)} (by IP address)` : undefined}><Flag code={e.country} size={20} />{e.clientIp}</span></td>
                    <td className="hidden text-right whitespace-nowrap text-muted tnum md:table-cell">{fmtBytes(e.bytesOut)}</td>
                    <td className={cls('hidden text-right whitespace-nowrap tnum md:table-cell', e.durationMs >= 1000 && 'font-medium text-warn')}>{fmtMs(e.durationMs)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <Dialog drawer icon={ScrollText} open={!!detail} onClose={() => setDetail(null)} title="Request" description={detail ? fmtDate(detail.time) : undefined} width={680} footer={<>{detail ? <Button className="mr-auto" onClick={() => (setF({ ip: detail.clientIp }), setDetail(null))}>Show only this client</Button> : null}<Button onClick={() => setDetail(null)}>Close</Button></>}>
        {detail ? (
          <div className="space-y-6">
            <div className="space-y-3">
              <RequestBlock method={detail.method} host={detail.host} path={detail.path} />
              <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                {([['Status', <StatusCode code={detail.status} />], ['Took', fmtMs(detail.durationMs)], ['Sent', fmtBytes(detail.bytesOut)], ['Received', fmtBytes(detail.bytesIn)]] as const).map(([k, v]) => (
                  <div key={k} className="rounded-card border border-line px-4 py-3"><dt className="text-[13px] text-muted">{k}</dt><dd className="mt-1 flex h-7 items-center text-[17px] font-semibold tnum">{v}</dd></div>
                ))}
              </dl>
            </div>
            <FactGroup title="From"><ClientCard ip={detail.clientIp} country={detail.country} /></FactGroup>
            <FactGroup title="Details">
              <Facts items={[
                [ShieldCheck, 'Protection', detail.shield ? <span className="font-medium">{shieldLabel[detail.shield] ?? detail.shield}</span> : 'Passed'],
                [Globe, 'Website', detail.siteId ? <Link className="inline-flex items-center gap-2 font-medium text-primary-ink hover:underline" to={`/sites/${detail.siteId}`}><SiteTile type={siteOf(detail.siteId)?.data.type} small />{siteOf(detail.siteId)?.name ?? detail.siteId}</Link> : 'No website matched this host'],
                [Server, 'Upstream', detail.upstream ? <><span className="font-data">{detail.upstream}</span>{detail.upstreamStatus ? <span className="text-muted"> answered {detail.upstreamStatus}</span> : ''}</> : '—'],
                [Plug, 'Protocol', `${detail.proto}${detail.tls ? ` · ${detail.tls}` : ' · not encrypted'}`],
                [AppWindow, 'User agent', detail.userAgent ? <><span className="block font-medium">{agentName(detail.userAgent)}</span>{agentName(detail.userAgent) !== detail.userAgent ? <span className="w-hint block break-all">{detail.userAgent}</span> : null}</> : '—'],
                [Link2, 'Referrer', <span className="break-all">{detail.referer || '—'}</span>],
                [Fingerprint, 'Request ID', <span className="font-mono text-[13px] break-all">{detail.id}</span>],
              ]} />
            </FactGroup>
          </div>
        ) : null}
      </Dialog>
    </>
  )
}
