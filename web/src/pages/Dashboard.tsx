import { CategoryIcon } from '../CategoryIcon'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Activity, AlertTriangle, ArrowRight, BarChart3, ChevronRight, Cpu, Globe, Globe2, Lock, Plus, Send, Server, ShieldCheck, ShieldX, Waypoints } from 'lucide-react'
import { get } from '../api'
import type { Certificate, SecEvent, Site, Summary } from '../api'
import { TrafficChart } from '../charts'
import { Donut, Ranking, Ring, Sparkline } from '../miniCharts'
import type { Hue } from '../miniCharts'
import { useAuth, useConfigStatus, useEngine, useList } from '../data'
import { ago, countryName, duration, eventTypeLabel, fmtBytes, fmtCompact, fmtDate, fmtMs, fmtNum, fmtPct, utc } from '../lib'
import { cls } from '../lib'
import { isConsoleSite, onlyConsole } from '../secure'
import { Badge, Card, DataTable, DefList, EmptyState, Flag, LinkButton, Load, PageHeader, Trend } from '../ui'
import { Status } from '../status'
import { EventTile } from './SecurityEvents'
import { Domains, SiteTile } from './Sites'

type Overview = { step: number; total: Summary; previous: { requests: number; blocked: number; bytesOut: number }; series: any[]; sites: (Summary & { id: string; name: string })[] }

export function certTone(c: Certificate) {
  if (c.status === 'failed' || c.status === 'expired') return 'bad' as const
  if (c.status !== 'valid') return 'info' as const
  return (c.daysLeft ?? 99) <= 14 ? ('warn' as const) : ('ok' as const)
}
export function certKey(c: Certificate) {
  if (c.status === 'expired') return 'certExpired' as const
  if (c.status === 'failed') return 'failed' as const
  if (c.status !== 'valid') return 'certPending' as const
  return (c.daysLeft ?? 99) <= 14 ? ('certExpiring' as const) : ('certValid' as const)
}
export function certLabel(c: Certificate) {
  if (c.status === 'valid') return (c.daysLeft ?? 99) <= 14 ? `Expires in ${c.daysLeft} days` : 'Valid'
  return { pending: 'Waiting', issuing: 'Being issued', failed: 'Failed', expired: 'Expired' }[c.status] ?? c.status
}

type Stage = { to: string; icon: LucideIcon; title: string; value: ReactNode; hint?: ReactNode; tone?: 'ok' | 'warn' | 'bad'; spark?: number[]; hue?: Hue; ring?: number }

const valueTone = (s: Stage) => cls(s.tone === 'bad' && 'text-bad', s.tone === 'warn' && 'text-warn')

/** Each metric links to its detailed report. */
function Figures({ stages }: { stages: Stage[] }) {
  return (
    <ul className="grid grid-cols-2 gap-4 md:grid-cols-3 xl:grid-cols-6">
      {stages.map((s) => (
        <li key={s.title}>
          <Link to={s.to} className="group relative flex h-full flex-col overflow-hidden rounded-card border border-line bg-surface p-4 shadow-card transition-colors duration-150 hover:!border-accent">
            <span className="flex items-center gap-2.5">
              <CategoryIcon icon={s.icon} variant="metric" />
              <span className="text-[13px] font-medium text-muted">{s.title}</span>
            </span>
            <span className={cls('display mt-3 block text-[28px] leading-9 font-semibold tnum')}>{s.value}</span>
            {s.hint ? <span className={cls("mt-1 block text-[12px]", valueTone(s) || "text-muted")}>{s.hint}</span> : null}
            {/* The small graph is a row of its own at the foot of the tile, below the text and
                never on top of it. */}
            {s.ring !== undefined ? <span className="mt-auto ml-auto block pt-2"><Ring part={s.ring} color={s.tone === 'bad' ? 'bad' : s.tone === 'warn' ? 'warn' : 'ok'} /></span> : null}
            {s.spark ? <span className="pointer-events-none -mx-1 mt-auto block pt-2 opacity-90"><Sparkline fluid values={s.spark} color={s.hue} width={200} height={22} /></span> : null}
          </Link>
        </li>
      ))}
    </ul>
  )
}

type Todo = { tone: 'bad' | 'warn'; text: string; detail?: string; to: string; action: string }

/** What needs a person, most urgent first, in one line. Shown only when there is something. */
function Attention({ items }: { items: Todo[] }) {
  if (!items.length) return null
  return (
    <section aria-label="Needs your attention" className="mb-4 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-[26px] border border-(--w-edge) bg-surface px-2 py-2 shadow-card">
      <h2 className="flex items-center gap-2 pl-3 text-[13.5px] font-semibold max-sm:w-full max-sm:pt-1">
        <AlertTriangle size={16} className="text-warn" aria-hidden />
        Needs your attention
      </h2>
      <ul className="flex min-w-0 flex-wrap gap-2 max-sm:w-full">
        {items.map((it) => (
          <li key={it.text} className="min-w-0">
            <Link to={it.to} title={it.detail} className={cls('flex min-h-9 items-center gap-2 rounded-[18px] px-3 py-1.5 transition-colors', it.tone === 'bad' ? 'bg-bad/12 hover:bg-bad/20' : 'bg-warn/14 hover:bg-warn/22')}>
              <span className={cls('size-2 shrink-0 rounded-full', it.tone === 'bad' ? 'bg-bad' : 'bg-warn')} aria-hidden />
              <span className="min-w-0 font-medium">{it.text}</span>
              <span className="sr-only">{it.detail ? it.detail + ' ' : ''}{it.action}</span>
              <ChevronRight size={15} className="shrink-0" aria-hidden />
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
  const down = ups.filter(u => !u.draining && u.checked && !u.healthy).length
  const healthy = ups.filter(u => !u.draining && u.checked && u.healthy).length
  const t = overview.data?.total
  const enabled = sites.data?.filter((s) => s.data.enabled) ?? []
  const certProblems = certs.data?.filter((c) => certTone(c) !== 'ok').length ?? 0
  const perSite = new Map(overview.data?.sites.map((s) => [s.id, s]))
  const recent = useQuery({ queryKey: ['insights', 'top', '24h', ''], queryFn: () => get<{ sample: number; countries: { key: string; count: number }[] }>('/insights/top?range=24h'), refetchInterval: 30000, retry: false })
  // The shape of a figure over the day, for the small chart in its tile.
  const lastHours = (key: string) => overview.data?.series.map((p) => Number(p[key]) || 0)
  const account = useQuery({ queryKey: ['certificates', 'account'], queryFn: () => get<{ ready: boolean }>('/certificates/account') })
  const needsAccount = !!account.data && !account.data.ready && (sites.data ?? []).some((s) => s.data.enabled && s.data.tls.enabled && s.data.certMode === 'auto')
  const unprotected = (sites.data ?? []).filter((s) => s.data.enabled && !s.data.profileId && !onlyConsole(s))
  const failedCerts = certs.data?.filter((c) => certTone(c) === 'bad') ?? []
  const expiring = certs.data?.filter((c) => certTone(c) === 'warn') ?? []
  const todo: Todo[] = [
    ...(engine.data && !engine.data.online ? [{ tone: 'bad' as const, text: 'The engine is not reachable', detail: 'While it is stopped, your websites are off and nothing can be published.', to: '/health', action: 'Health' }] : []),
    ...(down ? [{ tone: 'bad' as const, text: down === 1 ? '1 upstream server is down' : `${down} upstream servers are down`, detail: ups.filter(u => !u.draining && u.checked && !u.healthy).map(u => u.url).slice(0, 3).join(', '), to: '/health?state=down', action: 'View servers' }] : []),
    ...(failedCerts.length ? [{ tone: 'bad' as const, text: failedCerts.length === 1 ? `The certificate for ${failedCerts[0].domains[0]} failed` : `${failedCerts.length} certificates failed`, detail: failedCerts[0].lastError, to: '/certificates', action: 'Certificates' }] : []),
    ...(needsAccount ? [{ tone: 'warn' as const, text: "A website waits for a Let's Encrypt certificate", detail: 'Wabby needs a contact email and your agreement to the terms before it can ask for one.', to: '/certificates?setup=1', action: 'Finish setup' }] : []),
    ...(expiring.length ? [{ tone: 'warn' as const, text: expiring.length === 1 ? `The certificate for ${expiring[0].domains[0]} expires in ${expiring[0].daysLeft} days` : `${expiring.length} certificates expire soon`, to: '/certificates', action: 'Certificates' }] : []),
    ...(unprotected.length ? [{ tone: 'warn' as const, text: unprotected.length === 1 ? `${unprotected[0].name} has no security profile` : `${unprotected.length} websites have no security profile`, detail: unprotected.length === 1 ? 'No firewall, rate limit or bot rule applies to it.' : 'No firewall, rate limit or bot rule applies to them.', to: unprotected.length === 1 ? `/sites/${unprotected[0].id}` : '/security', action: 'Review' }] : []),
  ]

  // The website that only leads to this console is not a first website.
  if (sites.data?.every(isConsoleSite) && canWrite) {
    return (
      <>
        <PageHeader title="Dashboard" description="Get your first website online." />
        <Attention items={todo} />
        <div className="w-hero relative mb-6 overflow-hidden rounded-window shadow-card">
          <div className="relative z-10 max-w-[60%] p-9">
            <div className="mb-4 text-[12px] font-bold tracking-widest text-blue-200">GETTING STARTED</div>
            <h2 className="display text-[29px] font-bold">Create your first website</h2>
            <p className="mt-3 mb-6 max-w-md leading-6 text-zinc-300">Serve files, host a PHP website or connect a domain to an app. You can review every change before it goes live.</p>
            <div className="flex flex-wrap items-center gap-5">
              <LinkButton to="/sites/new" icon={Plus} variant="primary">New website</LinkButton>
              <Link to="/routes/new" className="flex items-center gap-2 font-semibold hover:underline"><Waypoints size={16} />New reverse proxy</Link>
            </div>
          </div>
          <div className="w-grid absolute inset-y-0 right-0 flex w-[39%] items-center justify-center" aria-hidden>
            <svg viewBox="0 0 330 198" className="w-full max-w-[355px]" fill="none" stroke="#89bcff" strokeWidth="1.7">
              <path d="M64 98H142M181 98H218V39H262M218 98H262M218 98V157H262" strokeDasharray="4 4" />
              <g transform="translate(48 98)"><circle r="28" fill="#16396c"/><circle r="17"/><ellipse rx="8" ry="17"/><path d="M-17 0H17"/></g>
              <rect x="119" y="63" width="70" height="70" rx="19" fill="#2868e8" stroke="#8ebfff"/>
              <path d="M135 84L145 112L154 94L163 112L173 84" stroke="white" strokeWidth="6" strokeLinejoin="round"/>
              {[39,98,157].map(y => <g key={y} transform={'translate(255 '+y+')'}><rect x="0" y="-15" width="54" height="30" rx="7" fill="#16396c"/><circle cx="12" r="3" fill="#58ebc6" stroke="none"/><path d="M24 0H44"/></g>)}
            </svg>
          </div>
        </div>
        <div className="mb-4 flex items-center justify-between"><h2 className="text-lg font-semibold">Setup guide</h2><Link className="flex items-center gap-2 font-medium text-primary-ink" to="/setup">Full checklist <ArrowRight size={15}/></Link></div>
        <div className="grid gap-4 lg:grid-cols-3">
          {[
            { icon: Globe, title: 'Choose a destination', text: 'Connect your domain to a folder or an upstream app.', to: '/sites/new' },
            { icon: Lock, title: 'Configure HTTPS', text: 'Manage certificates for public or internal domains.', to: '/certificates' },
            { icon: ShieldCheck, title: 'Review protection', text: 'Compare security profiles before assigning one.', to: '/security/policies' },
          ].map(({icon: Icon, title, text, to}) => (
            <Link key={to} to={to} className="group rounded-card border border-line bg-surface p-5 shadow-card hover:border-primary">
              <div className="mb-4 flex items-center justify-between text-primary-ink"><CategoryIcon icon={Icon} variant="metric" /><ArrowRight size={16} className="transition-transform group-hover:translate-x-1"/></div>
              <h3 className="font-semibold">{title}</h3><p className="mt-2 text-[13px] leading-5 text-muted">{text}</p>
            </Link>
          ))}
        </div>
        <div className="mt-5 flex items-center gap-3 rounded-card border border-line bg-surface px-5 py-4 shadow-card"><Cpu size={18} className="text-muted"/>Engine <Status of={engine.data?.online ? 'up' : engine.isLoading ? 'checking' : 'down'}>{engine.data?.online ? 'Online' : engine.isLoading ? 'Checking' : 'Offline'}</Status><Link className="ml-auto text-primary-ink" to="/health">Health checks →</Link></div>
      </>
    )
  }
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
          { to: '/certificates', icon: Lock, title: 'Certificates', ring: certs.data?.length ? (certs.data.length - certProblems) / certs.data.length : undefined, value: certs.data ? certs.data.length : '—', tone: certProblems ? 'warn' : certs.data?.length ? 'ok' : undefined, hint: certs.data ? (certProblems ? `${certProblems} need attention` : certs.data.length ? 'All valid' : 'None yet') : undefined },
          { to: '/security', icon: ShieldX, title: 'Blocked', value: t ? fmtCompact(t.blocked) : '—', hint: overview.data ? <Trend now={t!.blocked} before={overview.data.previous.blocked} invert /> : undefined, spark: lastHours('blocked'), hue: 'bad' },
          { to: '/sites', icon: Globe, title: 'Websites', value: sites.data ? sites.data.length : '—', hint: sites.data ? `${enabled.length} enabled · ${enabled.filter(s => s.data.maintenance?.enabled).length} maintenance` : undefined },
          { to: '/health', icon: Server, title: 'Upstreams', ring: st && ups.length ? healthy / ups.length : undefined, value: st ? `${healthy} / ${ups.length}` : '—', tone: down ? 'bad' : st && ups.length && healthy === ups.length ? 'ok' : undefined, hint: st ? (ups.length === 0 ? 'None configured' : down ? `${down} down` : healthy === ups.length ? 'All reachable' : 'Unchecked or draining') : 'Engine offline' },
          { to: '/analytics', icon: Send, title: 'Data sent', value: t ? fmtBytes(t.bytesOut) : '—', hint: t ? `${fmtCompact(t.visitors)} visitor${t.visitors === 1 ? '' : 's'} (estimate)` : undefined, spark: lastHours('bytesOut'), hue: 'accent' },
        ]}
      />

      <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card title="Websites" icon={Globe} pad={false} actions={<Link to="/sites" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All websites <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={sites}>
            {(rows) => (
              <DataTable
                rows={rows}
                pageSize={10}
                search={rows.length > 10 ? r => [r.name,...r.data.domains].join(" ") : undefined}
                rowKey={(r) => r.id}
                empty={<p className="p-6 text-center text-muted">No websites yet.</p>}
                columns={[
                  { key: 'name', header: 'Website', sort: r => r.name, cell: (r) => <span className="flex items-center gap-3"><span className="max-sm:hidden"><SiteTile type={r.data.type} small /></span><Link to={`/sites/${r.id}`} className="font-semibold hover:underline">{r.name}</Link></span> },
                  { key: 'domain', header: 'Domain', cell: (r) => <Domains of={r.data.domains} />, hideBelow: 'md' },
                  { key: 'req', header: 'Requests (24 h)', align: 'right', sort: r => perSite.get(r.id)?.requests ?? 0, cell: r => <Link className="text-primary-ink hover:underline" to={'/analytics?site=' + encodeURIComponent(r.id)}>{fmtNum(perSite.get(r.id)?.requests ?? 0)}</Link> },
                  { key: 'status', header: 'State', cell: (r) => <Status of={r.data.enabled && r.data.maintenance?.enabled ? 'maintenance' : r.data.enabled ? 'enabled' : 'disabled'} /> },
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
                ['State', <Status of="up">Online</Status>],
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
            <div className="space-y-2"><Status of="down">Offline</Status><p className="text-muted">{engine.data?.message ?? 'The engine is not reachable.'}</p></div>
          )}
        </Card>
      </div>

      <div className="mt-4 grid gap-4 xl:grid-cols-3">
        <Card title="Where visitors come from" icon={Globe2} actions={<Link to="/analytics" className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">Insights <ArrowRight size={14} aria-hidden /></Link>}>
          {recent.error ? <p className="py-6 text-center text-muted">The top lists cannot be read right now.</p> : (
            <Load q={recent} rows={5}>
              {(r) => (
                <>
                  <Ranking items={r.countries.slice(0, 7).map((c) => ({ ...c, label: countryName(c.key), lead: <Flag code={c.key} size={20} /> }))} shown={7} total={r.sample} empty="No countries yet. They show once visitors arrive and country lookup is on." />
                  {r.countries.length ? <p className="mt-3 text-[12px] text-muted">Of {fmtNum(r.sample)} requests in the last 24 hours. The country is looked up from the IP address.</p> : null}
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
                  { key: 'd', header: 'Domain', cell: (r) => <span className="font-medium"><Domains of={r.domains} /></span> },
                  { key: 'e', header: 'Expires', cell: (r) => (r.notAfter ? <span title={utc(r.notAfter)}>{r.daysLeft} days</span> : '—') },
                  { key: 'st', header: 'State', cell: (r) => <Status of={certKey(r)} title={r.lastError}>{certLabel(r)}</Status> },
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
                  <li key={e.id} className="flex items-center gap-3 px-5 py-2.5">
                    <EventTile type={e.type} />
                    <div className="min-w-0 flex-1">
                      <div className="truncate font-medium" title={e.message}>{e.message}</div>
                      <div className="flex min-w-0 items-center gap-1.5 text-[12.5px] text-muted">
                        {e.clientIp ? <><Flag code={e.country} size={16} /><span className="font-data shrink-0">{e.clientIp}</span></> : null}
                        <span className="truncate">{e.clientIp ? '· ' : ''}{e.siteName || eventTypeLabel[e.type] || e.type}</span>
                      </div>
                    </div>
                    <span className="shrink-0 text-right text-[12.5px]"><span className={cls('block font-medium', e.action === 'block' ? 'text-bad' : e.action === 'detect' ? 'text-warn' : 'text-muted')}>{e.action === 'block' ? 'Blocked' : e.action === 'detect' ? 'Detected' : 'Info'}</span><span className="block text-muted" title={fmtDate(e.time)}>{ago(e.time)}</span></span>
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
