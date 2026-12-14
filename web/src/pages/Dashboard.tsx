import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Activity, AlertTriangle, ArrowRight, BarChart3, ChevronRight, Cpu, Globe, Globe2, Lock, Plus, Send, Server, ShieldCheck, Waypoints } from 'lucide-react'
import { get } from '../api'
import type { Certificate, SecEvent, Site, Summary } from '../api'
import { Donut, Sparkline, TrafficChart } from '../charts'
import type { Hue } from '../charts'
import { useAuth, useConfigStatus, useEngine, useList } from '../data'
import { ago, duration, eventTypeLabel, fmtBytes, fmtCompact, fmtDate, fmtMs, fmtNum, fmtPct, utc } from '../lib'
import { cls } from '../lib'
import { Badge, Card, Country, DataTable, DefList, EmptyState, Flag, LinkButton, Load, PageHeader, TopList, Trend } from '../ui'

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

type Stage = { to: string; icon: LucideIcon; title: string; value: ReactNode; hint?: ReactNode; tone?: 'ok' | 'warn' | 'bad'; spark?: number[]; hue?: Hue }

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
          <Link to={s.to} className="group relative flex h-full flex-col overflow-hidden rounded-card border border-line bg-surface p-4 shadow-card transition-[transform,border-color] duration-150 hover:-translate-y-0.5 hover:border-muted/40">
            <span className="flex items-center gap-2.5">
              <span className={cls('flex h-9 w-9 items-center justify-center rounded-[11px] text-white', tiles[i % tiles.length])}><s.icon size={17} aria-hidden /></span>
              <span className="text-[13px] font-medium text-muted">{s.title}</span>
            </span>
            <span className={cls('display mt-3 block text-[28px] leading-9 font-bold tnum', valueTone(s))}>{s.value}</span>
            {s.hint ? <span className="mt-0.5 block text-[12px] text-muted">{s.hint}</span> : null}
            {/* The small graph is a row of its own at the foot of the tile, below the text and
                never on top of it. */}
            {s.spark ? <span className="pointer-events-none -mx-4 mt-auto -mb-4 block pt-2 opacity-70"><Sparkline fluid values={s.spark} color={s.hue} width={200} height={22} /></span> : null}
          </Link>
        </li>
      ))}
    </ul>
  )
}

type Todo = { tone: 'bad' | 'warn'; text: string; detail?: string; to: string; action: string }

/** What needs a person, most urgent first. Shown only when there is something. */
function Attention({ items }: { items: Todo[] }) {
  if (!items.length) return null
  return (
    <section aria-label="Needs your attention" className="mb-4 overflow-hidden rounded-card border border-line bg-surface shadow-card">
      <h2 className="flex items-center gap-2 border-b border-line/70 px-5 py-2.5 text-[13px] font-semibold">
        <AlertTriangle size={15} className="text-warn" aria-hidden />
        Needs your attention
        <span className="rounded-full bg-raised px-1.5 py-0.5 text-[11px] font-medium text-muted tnum">{items.length}</span>
      </h2>
      <ul className="divide-y divide-line/60">
        {items.map((it) => (
          <li key={it.text}>
            <Link to={it.to} className="flex items-center gap-3 px-5 py-2.5 hover:bg-raised/50">
              <span className={cls('h-2 w-2 shrink-0 rounded-full', it.tone === 'bad' ? 'bg-bad' : 'bg-warn')} aria-hidden />
              <span className="min-w-0 flex-1">
                <span className="font-medium">{it.text}</span>
                {it.detail ? <span className="block text-[13px] text-muted sm:ml-2 sm:inline">{it.detail}</span> : null}
              </span>
              <span className="flex shrink-0 items-center gap-0.5 text-[13px] font-medium text-primary-ink">{it.action}<ChevronRight size={15} aria-hidden /></span>
            </Link>
          </li>
        ))}
      </ul>
    </section>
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
  const recent = useQuery({ queryKey: ['insights', 'recent', ''], queryFn: () => get<{ sample: number; countries: { key: string; count: number }[] }>('/insights/recent'), refetchInterval: 30000, retry: false })
  // The shape of a figure over the day, for the small chart in its tile.
  const lastHours = (key: string) => overview.data?.series.map((p) => Number(p[key]) || 0)
  const account = useQuery({ queryKey: ['certificates', 'account'], queryFn: () => get<{ ready: boolean }>('/certificates/account') })
  const needsAccount = !!account.data && !account.data.ready && (sites.data ?? []).some((s) => s.data.enabled && s.data.tls.enabled && s.data.certMode === 'auto')
  const unprotected = (sites.data ?? []).filter((s) => s.data.enabled && !s.data.profileId)
  const failedCerts = certs.data?.filter((c) => certTone(c) === 'bad') ?? []
  const expiring = certs.data?.filter((c) => certTone(c) === 'warn') ?? []
  const todo: Todo[] = [
    ...(engine.data && !engine.data.online ? [{ tone: 'bad' as const, text: 'The engine is not reachable', detail: 'Websites may still be served, but nothing can be published.', to: '/health', action: 'Health' }] : []),
    ...(down ? [{ tone: 'bad' as const, text: down === 1 ? '1 upstream server is down' : `${down} upstream servers are down`, detail: ups.filter((u) => u.checked && !u.healthy).map((u) => u.url).slice(0, 3).join(', '), to: '/health', action: 'See which' }] : []),
    ...(failedCerts.length ? [{ tone: 'bad' as const, text: failedCerts.length === 1 ? `The certificate for ${failedCerts[0].domains[0]} failed` : `${failedCerts.length} certificates failed`, detail: failedCerts[0].lastError, to: '/certificates', action: 'Certificates' }] : []),
    ...(needsAccount ? [{ tone: 'warn' as const, text: "A website waits for a Let's Encrypt certificate", detail: 'Wabby needs a contact email and your agreement to the terms before it can ask for one.', to: '/certificates?setup=1', action: 'Finish setup' }] : []),
    ...(expiring.length ? [{ tone: 'warn' as const, text: expiring.length === 1 ? `The certificate for ${expiring[0].domains[0]} expires in ${expiring[0].daysLeft} days` : `${expiring.length} certificates expire soon`, to: '/certificates', action: 'Certificates' }] : []),
    ...(unprotected.length ? [{ tone: 'warn' as const, text: unprotected.length === 1 ? `${unprotected[0].name} has no security profile` : `${unprotected.length} websites have no security profile`, detail: unprotected.length === 1 ? 'No firewall, rate limit or bot rule applies to it.' : 'No firewall, rate limit or bot rule applies to them.', to: unprotected.length === 1 ? `/sites/${unprotected[0].id}` : '/security', action: 'Review' }] : []),
  ]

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
      <Attention items={todo} />
      <Figures
        stages={[
          { to: '/analytics', icon: BarChart3, title: 'Requests', value: t ? fmtCompact(t.requests) : '—', hint: overview.data ? <Trend now={t!.requests} before={overview.data.previous.requests} /> : undefined, spark: lastHours('requests'), hue: 'primary' },
          { to: '/certificates', icon: Lock, title: 'Certificates', value: certs.data ? certs.data.length : '—', tone: certProblems ? 'warn' : certs.data?.length ? 'ok' : undefined, hint: certs.data ? (certProblems ? `${certProblems} need attention` : certs.data.length ? 'All valid' : 'None yet') : undefined },
          { to: '/security', icon: ShieldCheck, title: 'Blocked', value: t ? fmtCompact(t.blocked) : '—', hint: overview.data ? <Trend now={t!.blocked} before={overview.data.previous.blocked} invert /> : undefined, spark: lastHours('blocked'), hue: 'bad' },
          { to: '/sites', icon: Globe, title: 'Websites', value: sites.data ? enabled.length : '—', hint: sites.data ? `${sites.data.length - enabled.length} disabled` : undefined },
          { to: '/health', icon: Server, title: 'Upstreams', value: st ? `${ups.length - down} / ${ups.length}` : '—', tone: down ? 'bad' : st && ups.length ? 'ok' : undefined, hint: st ? (ups.length === 0 ? 'None configured' : down ? `${down} down` : 'All reachable') : 'Engine offline' },
          { to: '/analytics', icon: Send, title: 'Data sent', value: t ? fmtBytes(t.bytesOut) : '—', hint: t ? `${fmtCompact(t.visitors)} visitor${t.visitors === 1 ? '' : 's'} (estimate)` : undefined, spark: lastHours('bytesOut'), hue: 'accent' },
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
              <Donut label="events" parts={s.types.slice(0, 5).map((x, i) => ({ name: eventTypeLabel[x.key] ?? x.key, value: x.count, color: (['bad', 'warn', 'primary', 'accent', 'violet'] as const)[i] }))} />
            ))}
          </Load>
        </Card>
      </div>

      <div className="mt-4 grid gap-4 xl:grid-cols-3">
        <Card title="Where visitors come from" icon={Globe2} actions={<Link to="/analytics" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">Insights <ArrowRight size={14} aria-hidden /></Link>}>
          {recent.error ? <p className="py-6 text-center text-muted">The engine is not reachable, so there is no recent sample.</p> : (
            <Load q={recent} rows={5}>
              {(r) => (
                <>
                  <TopList items={r.countries.slice(0, 7)} total={r.sample} format={fmtNum} label={(k) => <Country code={k} />} empty="No countries yet. They show once visitors arrive and country lookup is on." />
                  {r.countries.length ? <p className="mt-3 text-[12px] text-muted">Of the last {fmtNum(r.sample)} requests. The country is looked up from the IP address.</p> : null}
                </>
              )}
            </Load>
          )}
        </Card>
        <Card title="Certificates" icon={Lock} pad={false} actions={<Link to="/certificates" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All certificates <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={certs}>
            {(rows) => (
              <DataTable
                rows={[...rows].sort((a, b) => (a.daysLeft ?? 9999) - (b.daysLeft ?? 9999)).slice(0, 6)}
                rowKey={(r) => r.id}
                empty={<p className="p-6 text-center text-muted">No certificates yet. They appear when a website uses HTTPS.</p>}
                columns={[
                  { key: 'd', header: 'Domain', cell: (r) => <span className="font-mono text-[13px]">{r.domains[0]}{r.domains.length > 1 ? <span className="text-muted"> +{r.domains.length - 1}</span> : null}</span> },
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
                      <div className="truncate text-[12px] text-muted"><span className="inline-flex items-center gap-1.5">{eventTypeLabel[e.type] ?? e.type}{e.siteName ? ` · ${e.siteName}` : ''}{e.clientIp ? <> · {e.country ? <Flag code={e.country} size={15} /> : null}<span className="font-mono">{e.clientIp}</span></> : null}</span></div>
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
