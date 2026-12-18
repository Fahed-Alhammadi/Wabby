import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router-dom'
import { Download, Pause, Play, ScrollText } from 'lucide-react'
import { get, qs } from '../api'
import type { LogEntry, Site } from '../api'
import { useList } from '../data'
import { cls, countryName, download, fmtBytes, fmtDate, fmtMs, fmtTime, toCSV, utc } from '../lib'
import { Badge, Button, Card, Code, Country, DefList, Dialog, EmptyState, ErrorState, Flag, PageHeader, SearchBox, Select, Skeleton } from '../ui'

const shieldLabel: Record<string, string> = { waf: 'Firewall', detect: 'Detected only', 'waf-skip': 'Firewall skipped (large body)', ratelimit: 'Rate limit', bot: 'Bot rule', ip: 'IP rule', geo: 'Country rule', auth: 'Sign-in protection', ban: 'Banned', crowdsec: 'CrowdSec', conn: 'Connection limit', hook: 'Deploy webhook refused', rule: 'Custom rule' }

export function StatusCell({ e }: { e: LogEntry }) {
  const tone = e.status >= 500 ? 'bad' : e.status >= 400 ? 'warn' : e.status >= 300 ? 'info' : 'ok'
  return (
    <span className="inline-flex items-center gap-1.5">
      <Badge tone={tone} icon={false}><span className="tnum">{e.status}</span></Badge>
      {e.shield ? <Badge tone="bad" title={shieldLabel[e.shield] ?? e.shield}>{(shieldLabel[e.shield] ?? e.shield).split(' ')[0]}</Badge> : null}
    </span>
  )
}

export default function Logs() {
  const [params, setParams] = useSearchParams()
  const f = { site: params.get('site') ?? '', q: params.get('q') ?? '', status: params.get('status') ?? '', method: params.get('method') ?? '', ip: params.get('ip') ?? '', shield: params.get('shield') ?? '', source: params.get('source') ?? '' }
  const setF = (p: Partial<typeof f>) => {
    setPaused(false)
    setParams(Object.fromEntries(Object.entries({ ...f, ...p }).filter(([, v]) => v !== '')), { replace: true })
  }
  const [more, setMore] = useState(!!(f.method || f.shield || f.ip))
  const extra = Number(!!f.method) + Number(!!f.shield) + Number(!!f.ip)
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
  const siteName = (id?: string) => sites.data?.find((s) => s.id === id)?.name
  const exportCSV = () => download('wabby-access-log.csv', toCSV([['time (UTC)', 'status', 'method', 'host', 'path', 'client', 'country', 'bytes sent', 'duration ms', 'protocol', 'upstream', 'shield', 'user agent', 'request id'], ...rows.map((e) => [e.time, e.status, e.method, e.host, e.path, e.clientIp, e.country ?? '', e.bytesOut, e.durationMs.toFixed(1), e.proto, e.upstream ?? '', e.shield ?? '', e.userAgent ?? '', e.id])]), 'text/csv')
  return (
    <>
      <PageHeader
        title="Access logs"
        description="Requests as they arrive. Query strings, cookies and authorization headers are never recorded."
        actions={<>
          {live ? <Button icon={paused ? Play : Pause} onClick={() => setPaused(!paused)}>{paused ? 'Resume' : 'Pause'}</Button> : null}
          <Button icon={Download} disabled={!rows.length} onClick={exportCSV}>Export CSV</Button>
        </>}
      />
      <Card pad={false}>
        <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <SearchBox value={f.q} onChange={(v) => setF({ q: v })} placeholder="Search requests" className="w-full max-w-xs" />
          <Select label="Website" value={f.site} onChange={(v) => setF({ site: v })} options={[{ value: '', label: 'All websites' }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name, hint: s.data.domains.join(', '), keywords: s.data.domains.join(' ') }))]} />
          <Select label="Status" value={f.status} onChange={(v) => setF({ status: v })} options={[{ value: '', label: 'Any status' }, { value: '2xx', label: '2xx Success' }, { value: '3xx', label: '3xx Redirect' }, { value: '4xx', label: '4xx Client error' }, { value: '5xx', label: '5xx Server error' }, { value: '403', label: '403' }, { value: '404', label: '404' }, { value: '429', label: '429' }, { value: '502', label: '502' }]} />
          <Select label="Source" value={f.source} onChange={(v) => (setPaused(false), setF({ source: v }))} options={[{ value: '', label: 'Live (engine memory)' }, { value: 'file', label: 'Log file (older requests)' }]} />
          <Button small onClick={() => setMore(!more)} aria-expanded={more}>More filters{extra ? ' (' + extra + ')' : ''} {more ? '−' : '+'}</Button>
          {Object.values(f).some(Boolean) && <button className="px-2 text-[13px] text-primary-ink" onClick={() => { setPaused(false); setParams({}, {replace: true}) }}>Reset</button>}
          <span className="ml-auto flex items-center gap-1.5 text-[12px] text-muted" role="status">
            <span className={cls('h-2 w-2 rounded-full', live && !paused && !q.error ? 'bg-ok' : 'bg-muted')} aria-hidden />
            {!live ? 'From the log file' : paused ? 'Paused' : q.error ? 'Disconnected' : 'Live'}
          </span>
        </div>
        {more && <div className="flex flex-wrap items-center gap-3 border-b border-line bg-raised/30 p-3">
          <Select label="Method" value={f.method} onChange={(v) => setF({ method: v })} options={[{ value: '', label: 'Any method' }, ...['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS'].map((m) => ({ value: m, label: m }))]} />
          <Select label="Protection" value={f.shield} onChange={(v) => setF({ shield: v })} options={[{ value: '', label: 'All requests' }, { value: 'any', label: 'Only where protection acted' }]} />
          {f.ip ? <Button small onClick={() => setF({ ip: '' })}>Clear address {f.ip}</Button> : null}
        </div>}
        {q.isLoading ? <Skeleton rows={8} /> : q.error && !rows.length ? <ErrorState error={q.error} retry={q.refetch} /> : rows.length === 0 ? (
          <EmptyState icon={ScrollText} title="No requests match">{live ? 'The engine keeps the latest requests in memory. Older ones are in the log file.' : 'The log file has no matching lines.'}</EmptyState>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full border-collapse text-left">
              <thead>
                <tr className="border-b border-line text-[12px] text-muted">
                  {['Time', 'Status', 'Request', 'Client', 'Size', 'Took'].map((h, i) => <th key={h} scope="col" className={cls('px-4 py-2.5 font-medium whitespace-nowrap', i >= 4 && 'text-right', (i === 3 || i === 4) && 'hidden md:table-cell')}>{h}</th>)}
                </tr>
              </thead>
              <tbody>
                {rows.map((e) => (
                  <tr key={e.seq + e.id} tabIndex={0} className="cursor-pointer border-b border-line/50 last:border-0 hover:bg-raised/60" onClick={() => setDetail(e)} onKeyDown={(ev) => ev.key === 'Enter' && setDetail(e)}>
                    <td className="px-4 py-1.5 whitespace-nowrap tnum" title={utc(e.time)}>{live ? fmtTime(e.time) : fmtDate(e.time)}</td>
                    <td className="px-4 py-1.5"><StatusCell e={e} /></td>
                    <td className="max-w-[560px] px-4 py-1.5"><div className="truncate font-mono text-[13px]"><span className="text-muted">{e.method}</span> {e.host}{e.path}</div></td>
                    <td className="hidden px-4 py-1.5 font-mono text-[13px] whitespace-nowrap md:table-cell"><span className="inline-flex items-center gap-2"><Flag code={e.country} /><span title={e.country ? `${countryName(e.country)} (by IP address)` : undefined}>{e.clientIp}</span></span></td>
                    <td className="hidden px-4 py-1.5 text-right whitespace-nowrap tnum md:table-cell">{fmtBytes(e.bytesOut)}</td>
                    <td className="px-4 py-1.5 text-right whitespace-nowrap tnum">{fmtMs(e.durationMs)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
      <Dialog drawer open={!!detail} onClose={() => setDetail(null)} title="Request" width={680} footer={<>{detail ? <Button className="mr-auto" onClick={() => (setF({ ip: detail.clientIp }), setDetail(null))}>Show only this client</Button> : null}<Button onClick={() => setDetail(null)}>Close</Button></>}>
        {detail ? (
          <DefList items={[
            ['Time', <span title={utc(detail.time)}>{fmtDate(detail.time)}</span>],
            ['Request', <Code>{detail.method} {detail.host}{detail.path}</Code>],
            ['Status', <StatusCell e={detail} />],
            ['Protection', detail.shield ? (shieldLabel[detail.shield] ?? detail.shield) : 'Passed'],
            ['Website', detail.siteId ? <Link className="text-primary-ink hover:underline" to={`/sites/${detail.siteId}`}>{siteName(detail.siteId) ?? detail.siteId}</Link> : 'No website matched this host'],
            ['Client', <span className="flex flex-wrap items-center gap-x-3 gap-y-1"><span className="font-mono text-[13px]">{detail.clientIp}</span>{detail.country ? <Country code={detail.country} /> : null}</span>],
            ['Protocol', `${detail.proto}${detail.tls ? ` · ${detail.tls}` : ' · not encrypted'}`],
            ['Took', fmtMs(detail.durationMs)],
            ['Size', `${fmtBytes(detail.bytesOut)} sent, ${fmtBytes(detail.bytesIn)} received`],
            ['Upstream', detail.upstream ? <span className="font-mono text-[13px]">{detail.upstream}{detail.upstreamStatus ? ` answered ${detail.upstreamStatus}` : ''}</span> : '—'],
            ['User agent', detail.userAgent || '—'],
            ['Referrer', detail.referer || '—'],
            ['Request ID', <Code>{detail.id}</Code>],
          ]} />
        ) : null}
      </Dialog>
    </>
  )
}
