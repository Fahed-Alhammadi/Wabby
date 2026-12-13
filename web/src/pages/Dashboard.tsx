import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Activity, ArrowRight, BarChart3, Cpu, Globe, Lock, Plus, Send, Server, ShieldCheck, Waypoints } from 'lucide-react'
import { get } from '../api'
import type { Certificate, SecEvent, Site, Summary } from '../api'
import { TrafficChart, Donut } from '../charts'
import { useAuth, useConfigStatus, useEngine, useList } from '../data'
import { ago, duration, eventTypeLabel, fmtBytes, fmtCompact, fmtDate, fmtMs, fmtNum, fmtPct, utc } from '../lib'
import { cls } from '../lib'
import { Badge, Card, DataTable, DefList, EmptyState, LinkButton, Load, PageHeader, TopList, Trend } from '../ui'

type Overview = { step: number; total: Summary; previous: { requests: number; blocked: number; bytesOut: number }; series: any[]; sites: (Summary & { id: string; name: string })[] }

export function certTone(c: Certificate) {
  if (c.status === 'failed' || c.status === 'expired') return 'bad' as const
  if (c.status !== 'valid') return 'info' as const
  return (c.daysLeft ?? 99) <= 14 ? ('warn' as const) : ('ok' as const)
}
export function certLabel(c: Certificate) {
  if (c.status === 'valid') return (c.daysLeft ?? 99) <= 14 ? `Expires in ${c.daysLeft} days` : 'Valid'
  return { pending: 'Waiting', issuing: 'Being issued', failed: 'Failed', expired: 'Expired' }[c.status] ?? c.status
}

type Stage = { to: string; icon: LucideIcon; title: string; value: ReactNode; hint?: ReactNode; tone?: 'ok' | 'warn' | 'bad' }

const valueTone = (s: Stage) => cls(s.tone === 'bad' && 'text-bad', s.tone === 'warn' && 'text-warn')

/** The six figures of the dashboard in the order a request meets them: it arrives, HTTPS,
    Shield, the website, the app behind it, the answer. Each one opens its own page.
    Each keeps its colour. */
function Figures({ stages }: { stages: Stage[] }) {
  // Colour-coded tiles: each figure keeps its colour wherever it shows.
  const tiles = ['bg-[#2563eb]', 'bg-[#16a34a]', 'bg-[#dc2626]', 'bg-[#0891b2]', 'bg-[#7c3aed]', 'bg-[#ea580c]']
  return (
    <ul className="grid grid-cols-2 gap-4 md:grid-cols-3 xl:grid-cols-6">
      {stages.map((s, i) => (
        <li key={s.title}>
          <Link to={s.to} className="block h-full rounded-card border border-line bg-surface p-4 shadow-card transition-transform duration-150 hover:-translate-y-0.5">
            <span className={cls('flex h-10 w-10 items-center justify-center rounded-[12px] text-white', tiles[i % tiles.length])}><s.icon size={19} aria-hidden /></span>
            <span className="mt-3.5 block text-[13px] font-medium text-muted">{s.title}</span>
            <span className={cls('display mt-0.5 block text-[28px] leading-9 font-bold tnum', valueTone(s))}>{s.value}</span>
            {s.hint ? <span className="mt-0.5 block text-[12px] text-muted">{s.hint}</span> : null}
          </Link>
        </li>
      ))}
    </ul>
  )
}

export default function Dashboard() {
  const { canWrite } = useAuth()
  const overview = useQuery({ queryKey: ['insights', 'overview', '24h', ''], queryFn: () => get<Overview>('/insights/overview?range=24h'), refetchInterval: 30000 })
  const security = useQuery({ queryKey: ['insights', 'security', 24], queryFn: () => get<{ total: number; types: { key: string; count: number }[] }>('/insights/security?hours=24'), refetchInterval: 30000 })
  const events = useQuery({ queryKey: ['events', 'recent'], queryFn: () => get<SecEvent[]>('/events?limit=6'), refetchInterval: 30000 })
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const sites = useList<Site>('sites')
  const engine = useEngine()
  const status = useConfigStatus()
  const st = engine.data?.status
  const ups = st?.upstreams ?? []
  const down = ups.filter((u) => u.checked && !u.healthy).length
  const t = overview.data?.total
  const enabled = sites.data?.filter((s) => s.data.enabled) ?? []
  const certProblems = certs.data?.filter((c) => certTone(c) !== 'ok').length ?? 0
  const perSite = new Map(overview.data?.sites.map((s) => [s.id, s]))

  return (
    <>
      <PageHeader
        title="Dashboard"
        description="What Wabby is serving right now, and how the last 24 hours went."
        actions={canWrite ? <><LinkButton to="/routes/new" icon={Waypoints}>New reverse proxy</LinkButton><LinkButton to="/sites/new" icon={Plus} variant="primary">New website</LinkButton></> : undefined}
      />
      {sites.data && sites.data.length === 0 ? (
        <Card className="mb-4">
          <EmptyState icon={Globe} title="Nothing is being served yet" action={canWrite ? <LinkButton to="/sites/new" icon={Plus} variant="primary">Create your first website</LinkButton> : undefined}>
            A website can serve a folder of files, pass requests on to an app, or both. The wizard takes about a minute.
          </EmptyState>
        </Card>
      ) : null}
      <Figures
            stages={[
              { to: '/analytics', icon: BarChart3, title: 'Requests', value: t ? fmtCompact(t.requests) : '—', hint: overview.data ? <Trend now={t!.requests} before={overview.data.previous.requests} /> : undefined },
              { to: '/certificates', icon: Lock, title: 'Certificates', value: certs.data ? certs.data.length : '—', tone: certProblems ? 'warn' : certs.data?.length ? 'ok' : undefined, hint: certs.data ? (certProblems ? `${certProblems} need attention` : certs.data.length ? 'All valid' : 'None yet') : undefined },
              { to: '/security', icon: ShieldCheck, title: 'Blocked', value: t ? fmtCompact(t.blocked) : '—', hint: overview.data ? <Trend now={t!.blocked} before={overview.data.previous.blocked} invert /> : undefined },
              { to: '/sites', icon: Globe, title: 'Websites', value: sites.data ? enabled.length : '—', hint: sites.data ? `${sites.data.length - enabled.length} disabled` : undefined },
              { to: '/health', icon: Server, title: 'Upstreams', value: st ? `${ups.length - down} / ${ups.length}` : '—', tone: down ? 'bad' : st && ups.length ? 'ok' : undefined, hint: st ? (ups.length === 0 ? 'None configured' : down ? `${down} down` : 'All reachable') : 'Engine offline' },
              { to: '/analytics', icon: Send, title: 'Data sent', value: t ? fmtBytes(t.bytesOut) : '—', hint: t ? `${fmtCompact(t.visitors)} visitor${t.visitors === 1 ? '' : 's'} (estimate)` : undefined },
            ]}
      />

      <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card title="Traffic, last 24 hours" icon={BarChart3} actions={<Link to="/analytics" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">Insights <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={overview}>
            {(d) => (
              <>
                <div className="mb-3 grid grid-cols-2 gap-4 sm:grid-cols-4">
                  {([['Requests', fmtNum(d.total.requests)], ['Server errors', fmtPct(d.total.errorRate)], ['Typical response', fmtMs(d.total.p50Ms)], ['Slow responses (95%)', fmtMs(d.total.p95Ms)]] as const).map(([k, v]) => (
                    <div key={k}><div className="text-[12px] text-muted">{k}</div><div className="text-[18px] font-semibold tnum">{v}</div></div>
                  ))}
                </div>
                {d.total.requests === 0 ? <p className="py-10 text-center text-muted">No requests in the last 24 hours.</p> : <TrafficChart series={d.series} step={d.step} />}
              </>
            )}
          </Load>
        </Card>
        <Card title="Engine" icon={Cpu} actions={<Link to="/health" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">Health <ArrowRight size={14} aria-hidden /></Link>}>
          {st ? (
            <DefList
              items={[
                ['State', <Badge tone="ok">Online</Badge>],
                ['Configuration', <span>{st.revision || 'none'}{status.data?.pending ? <span className="text-muted"> · {status.data.changes} unpublished</span> : null}</span>],
                ['Running for', duration((Date.now() - new Date(st.startedAt).getTime()) / 1000)],
                ['Open connections', fmtNum(st.activeConns)],
                ['Requests in progress', fmtNum(st.inFlight)],
                ['Memory', fmtBytes(st.memoryBytes)],
                ['Listeners', <span className="flex flex-wrap gap-1">{st.listeners.map((l) => <Badge key={l.name} tone={l.error ? 'bad' : 'muted'} icon={l.error ? undefined : false} title={l.error}>{l.name} {l.address}</Badge>)}</span>],
                ['Automatic bans', fmtNum(st.activeBans)],
                ['Version', st.version],
              ]}
            />
          ) : engine.isLoading ? <p className="text-muted">Loading…</p> : (
            <div className="space-y-2"><Badge tone="bad">Offline</Badge><p className="text-muted">{engine.data?.message ?? 'The engine is not reachable.'}</p></div>
          )}
        </Card>
      </div>

      <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card title="Websites" icon={Globe} pad={false} actions={<Link to="/sites" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All websites <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={sites}>
            {(rows) => (
              <DataTable
                rows={rows.slice(0, 8)}
                rowKey={(r) => r.id}
                empty={<p className="p-6 text-center text-muted">No websites yet.</p>}
                columns={[
                  { key: 'name', header: 'Website', cell: (r) => <Link to={`/sites/${r.id}`} className="font-medium hover:underline">{r.name}</Link> },
                  { key: 'domain', header: 'Domain', cell: (r) => <span className="font-mono text-[13px]">{r.data.domains[0]}{r.data.domains.length > 1 ? <span className="text-muted"> +{r.data.domains.length - 1}</span> : null}</span>, hideBelow: 'md' },
                  { key: 'req', header: 'Requests (24 h)', align: 'right', cell: (r) => fmtNum(perSite.get(r.id)?.requests ?? 0) },
                  { key: 'status', header: 'State', cell: (r) => (r.data.enabled ? <Badge tone="ok">Enabled</Badge> : <Badge tone="muted">Disabled</Badge>) },
                ]}
              />
            )}
          </Load>
        </Card>
        <Card title="Security, last 24 hours" icon={ShieldCheck} actions={<Link to="/security" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">Shield <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={security}>
            {(s) => (s.total === 0 ? <p className="py-6 text-center text-muted">No security events. Either nothing suspicious came in, or no website has a security profile yet.</p> : (
              <div className="grid items-center gap-4 sm:grid-cols-[150px_1fr] xl:grid-cols-1 2xl:grid-cols-[150px_1fr]">
                <Donut center={fmtCompact(s.total)} height={150} parts={s.types.slice(0, 5).map((x, i) => ({ name: eventTypeLabel[x.key] ?? x.key, value: x.count, color: (['bad', 'warn', 'primary', 'accent', 'violet'] as const)[i] }))} />
                <TopList items={s.types} total={s.total} label={(k) => eventTypeLabel[k] ?? k} format={fmtNum} />
              </div>
            ))}
          </Load>
        </Card>
      </div>

      <div className="mt-4 grid gap-4 xl:grid-cols-2">
        <Card title="Certificates" icon={Lock} pad={false} actions={<Link to="/certificates" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All certificates <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={certs}>
            {(rows) => (
              <DataTable
                rows={[...rows].sort((a, b) => (a.daysLeft ?? 9999) - (b.daysLeft ?? 9999)).slice(0, 6)}
                rowKey={(r) => r.id}
                empty={<p className="p-6 text-center text-muted">No certificates yet. They appear when a website uses HTTPS.</p>}
                columns={[
                  { key: 'd', header: 'Domain', cell: (r) => <span className="font-mono text-[13px]">{r.domains[0]}{r.domains.length > 1 ? <span className="text-muted"> +{r.domains.length - 1}</span> : null}</span> },
                  { key: 's', header: 'From', cell: (r) => ({ acme: "Let's Encrypt", internal: 'Internal CA', imported: 'Imported' })[r.source], hideBelow: 'md' },
                  { key: 'e', header: 'Expires', cell: (r) => (r.notAfter ? <span title={utc(r.notAfter)}>{r.daysLeft} days</span> : '—') },
                  { key: 'st', header: 'State', cell: (r) => <Badge tone={certTone(r)} title={r.lastError}>{certLabel(r)}</Badge> },
                ]}
              />
            )}
          </Load>
        </Card>
        <Card title="Recent events" icon={Activity} pad={false} actions={<Link to="/security/events" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All events <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={events}>
            {(rows) => rows.length === 0 ? <p className="p-6 text-center text-muted">No events recorded.</p> : (
              <ul className="divide-y divide-line/60">
                {rows.map((e) => (
                  <li key={e.id} className="flex items-start gap-3 px-4 py-2.5">
                    <Badge tone={e.action === 'block' ? 'bad' : e.severity === 'warning' || e.severity === 'error' || e.severity === 'critical' ? 'warn' : 'muted'}>{e.action === 'block' ? 'Blocked' : e.action === 'detect' ? 'Detected' : 'Info'}</Badge>
                    <div className="min-w-0 flex-1">
                      <div className="truncate">{e.message}</div>
                      <div className="truncate text-[12px] text-muted">{eventTypeLabel[e.type] ?? e.type}{e.siteName ? ` · ${e.siteName}` : ''}{e.clientIp ? ` · ${e.clientIp}` : ''}</div>
                    </div>
                    <span className="shrink-0 text-[12px] text-muted" title={fmtDate(e.time)}>{ago(e.time)}</span>
                  </li>
                ))}
              </ul>
            )}
          </Load>
        </Card>
      </div>
    </>
  )
}
