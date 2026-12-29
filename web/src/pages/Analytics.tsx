import { Link, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { AppWindow, BarChart3, ChartPie, Download, FileText, Globe, Globe2, Link2, ListChecks, Network, Send, ServerCrash, ShieldX, Timer, Users, Waypoints } from 'lucide-react'
import { get, qs } from '../api'
import type { Site, Summary } from '../api'
import { BandwidthChart, LatencyChart, StatusChart, TrafficChart } from '../charts'
import { Donut, Ranking, Sparkline } from '../miniCharts'
import { useList } from '../data'
import { countryName, download, fmtBytes, fmtMs, fmtNum, fmtPct, toCSV } from '../lib'
import { describeRoute, useLookups } from '../parts'
import { Button, Card, DataTable, EmptyState, Flag, Load, Metric, PageHeader, Segmented, Select, Trend } from '../ui'
import { agentName } from './Logs'
import { SiteTile } from './Sites'

type Overview = { start: number; end: number; step: number; total: Summary; previous: { requests: number; blocked: number; bytesOut: number }; series: any[]; sites: (Summary & { id: string; name: string })[] }
type KC = { key: string; count: number; country?: string }
type Recent = { sample: number; from: string; to: string; paths: KC[]; clients: KC[]; userAgents: KC[]; countries: KC[]; referers: KC[]; statuses: KC[] }

const ranges = [{ value: '1h', label: '1 hour' }, { value: '6h', label: '6 hours' }, { value: '24h', label: '24 hours' }, { value: '7d', label: '7 days' }, { value: '30d', label: '30 days' }, { value: '90d', label: '90 days' }]

export default function Analytics() {
  const [params, setParams] = useSearchParams()
  const range = ranges.find(r => r.value === params.get('range'))?.value ?? '24h'
  const site = params.get('site') ?? ''
  const setRange = (range: string) => setParams(site ? {site, range} : {range})
  const setSite = (site: string) => setParams(site ? {site, range} : {range})
  const sites = useList<Site>('sites')
  const look = useLookups()
  const q = useQuery({ queryKey: ['insights', 'overview', range, site], queryFn: () => get<Overview>('/insights/overview' + qs({ range, site })), refetchInterval: 30000 })
  const routes = useQuery({ queryKey: ['insights', 'routes', range, site], queryFn: () => get<(Summary & { id: string })[]>('/insights/routes' + qs({ range, site })), enabled: !!site })
  const recent = useQuery({ queryKey: ['insights', 'top', range, site], queryFn: () => get<Recent>('/insights/top' + qs({ range, site })), refetchInterval: 30000 })
  const t = q.data?.total
  const shape = (key: string) => <Sparkline values={q.data?.series.map((p) => Number(p[key]) || 0) ?? []} color={key === 'blocked' || key === 's5' ? 'bad' : key === 'bytesOut' ? 'accent' : key === 'p50Ms' ? 'ok' : 'primary'} width={84} height={30} />
  const exportCSV = () => q.data && download(`wabby-traffic-${range}.csv`, toCSV([['time (UTC)', 'requests', '2xx', '3xx', '4xx', '5xx', 'blocked', 'bytes sent', 'bytes received', 'p95 ms'], ...q.data.series.map((s) => [new Date(s.ts * 1000).toISOString(), s.requests, s.s2, s.s3, s.s4, s.s5, s.blocked, s.bytesOut, s.bytesIn, Math.round(s.p95Ms)])]), 'text/csv')
  const logsLink = <Link className="text-[13px] text-primary-ink hover:underline" to={site ? "/logs?site=" + encodeURIComponent(site) : "/logs"}>Access logs →</Link>
  const siteData = sites.data?.find((s) => s.id === site)
  const routeLabel = (id: string) => {
    const r = siteData?.data.routes.find((x) => x.id === id)
    return r ? `${r.match.path} · ${describeRoute(r, look.poolName)}` : id || 'No route matched'
  }
  return (
    <>
      <PageHeader
        title="Insights"
        description="Traffic figures kept on this server. Nothing is sent anywhere, and visitors are counted without storing their addresses."
        actions={<>
          <Select label="Website" value={site} onChange={setSite} options={[{ value: '', label: 'All websites' }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name, hint: s.data.domains.join(', '), keywords: s.data.domains.join(' ') }))]} />
          <Segmented label="Period" value={range} onChange={setRange} options={ranges} />
          <Button icon={Download} disabled={!q.data} onClick={exportCSV}>Export CSV</Button>
        </>}
      />
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-3 2xl:grid-cols-6">
        <Metric label="Requests" icon={BarChart3} value={t ? fmtNum(t.requests) : '—'} hint={q.data ? <Trend now={t!.requests} before={q.data.previous.requests} /> : undefined} chart={shape('requests')} />
        <Metric label="Visitors (estimate)" icon={Users} value={t ? fmtNum(t.visitors) : '—'} hint="Distinct addresses" />
        <Metric label="Data sent" icon={Send} value={t ? fmtBytes(t.bytesOut) : '—'} hint={q.data ? <Trend now={t!.bytesOut} before={q.data.previous.bytesOut} /> : undefined} chart={shape('bytesOut')} />
        <Metric label="Server errors" icon={ServerCrash} value={t ? fmtPct(t.errorRate) : '—'} tone={t && t.errorRate > 5 ? 'bad' : undefined} hint={t ? `${fmtNum(t.status['5xx'])} responses` : undefined} chart={shape('s5')} />
        <Metric label="Typical response" icon={Timer} value={t ? fmtMs(t.p50Ms) : '—'} hint={t ? `95% under ${fmtMs(t.p95Ms)}` : undefined} chart={shape('p50Ms')} />
        <Metric label="Blocked" icon={ShieldX} value={t ? fmtNum(t.blocked) : '—'} hint={q.data ? <Trend now={t!.blocked} before={q.data.previous.blocked} invert /> : undefined} chart={shape('blocked')} />
      </div>
      <Load q={q}>
        {(d) => d.total.requests === 0 ? <Card className="mt-4"><EmptyState icon={BarChart3} title="No requests in this period" action={logsLink} /></Card> : (
          <>
            <div className="mt-4 grid gap-4 xl:grid-cols-2">
              <Card title="Requests" icon={BarChart3} actions={logsLink}><TrafficChart series={d.series} step={d.step} /></Card>
              <Card title="Responses by status" icon={ListChecks}><StatusChart series={d.series} step={d.step} /></Card>
              <Card title="Data transferred" icon={Send}><BandwidthChart series={d.series} step={d.step} /></Card>
              <Card title="Response time" icon={Timer}><LatencyChart series={d.series} step={d.step} /></Card>
            </div>
            <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
              <Card title="Status classes" icon={ChartPie}>
                <Donut label="succeeded" center={fmtPct(d.total.requests ? (d.total.status['2xx'] / d.total.requests) * 100 : 0, 0)} parts={[{ name: '2xx Success', value: d.total.status['2xx'], color: 'ok' }, { name: '3xx Redirect', value: d.total.status['3xx'], color: 'accent' }, { name: '4xx Client error', value: d.total.status['4xx'], color: 'warn' }, { name: '5xx Server error', value: d.total.status['5xx'], color: 'bad' }]} />
              </Card>
              {site ? (
                <Card title="Routes of this website" icon={Waypoints} pad={false} actions={<Link to={`/sites/${site}#routes`} className="text-[13px] text-primary-ink hover:underline">View routes →</Link>}>
                  <Load q={routes}>
                    {(rows) => <DataTable rows={rows} search={rows.length > 5 ? r => routeLabel(r.id) : undefined} searchHint="Search routes" rowKey={(r) => r.id} empty={<p className="p-8 text-center text-muted">No data.</p>} columns={[
                      { key: 'r', header: 'Route', cell: (r) => <span className="font-data font-medium">{routeLabel(r.id)}</span> },
                      { key: 'n', header: 'Requests', align: 'right', sort: (r) => r.requests, cell: (r) => fmtNum(r.requests) },
                      { key: 'e', header: 'Server errors', align: 'right', sort: r => r.errorRate, cell: (r) => <span className={r.errorRate > 5 ? 'font-medium text-bad' : undefined}>{fmtPct(r.errorRate)}</span>, hideBelow: 'md' },
                      { key: 'p', header: '95% under', align: 'right', sort: r => r.p95Ms, cell: (r) => fmtMs(r.p95Ms), hideBelow: 'md' },
                      { key: 'b', header: 'Data sent', align: 'right', cell: (r) => fmtBytes(r.bytesOut), hideBelow: 'md' },
                    ]} />}
                  </Load>
                </Card>
              ) : (
                <Card title="Websites" icon={Globe} pad={false}>
                  <DataTable rows={d.sites} search={d.sites.length > 5 ? r => r.name : undefined} searchHint="Search websites" rowKey={(r) => r.id || 'unknown'} columns={[
                    { key: 's', header: 'Website', cell: (r) => <span className="flex items-center gap-3"><SiteTile type={sites.data?.find((s) => s.id === r.id)?.data.type} small />{r.id ? <button type="button" className="text-left font-semibold hover:underline" onClick={() => setSite(r.id)}>{r.name}</button> : <span className="text-muted">{r.name}</span>}</span> },
                    { key: 'n', header: 'Requests', align: 'right', sort: (r) => r.requests, cell: (r) => fmtNum(r.requests) },
                    { key: 'v', header: 'Visitors', align: 'right', sort: r => r.visitors, cell: (r) => fmtNum(r.visitors), hideBelow: 'md' },
                    { key: 'e', header: 'Server errors', align: 'right', sort: r => r.errorRate, cell: (r) => <span className={r.errorRate > 5 ? 'font-medium text-bad' : undefined}>{fmtPct(r.errorRate)}</span>, hideBelow: 'md' },
                    { key: 'p', header: '95% under', align: 'right', sort: r => r.p95Ms, cell: (r) => fmtMs(r.p95Ms), hideBelow: 'lg' },
                    { key: 'b', header: 'Data sent', align: 'right', sort: (r) => r.bytesOut, cell: (r) => fmtBytes(r.bytesOut) },
                  ]} />
                </Card>
              )}
            </div>
          </>
        )}
      </Load>
      <div className="mt-8 mb-3">
        <h2 className="display text-[19px] font-semibold">Top in this period</h2>
        <p className="w-hint">{recent.data ? `Of ${fmtNum(recent.data.sample)} requests since ${new Date(recent.data.from).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })}, counted per whole hour.` : 'Counted per whole hour.'} Kept for the days set under Settings, Data retention.</p>
      </div>
      {recent.error ? <Card><p className="py-6 text-center text-muted">The top lists cannot be read right now.</p></Card> : (
        <div className="grid gap-4 lg:grid-cols-2 xl:grid-cols-6">
          <Card title="Pages" icon={FileText} className="xl:col-span-3"><Load q={recent}>{(r) => <Ranking total={r.sample} items={r.paths.map((x) => { const cut = x.key.indexOf('/'); return { ...x, label: <span className="font-data"><span className="text-muted">{cut > 0 ? x.key.slice(0, cut) : ''}</span>{cut > 0 ? x.key.slice(cut) : x.key}</span> } })} />}</Load></Card>
          <Card title="Countries" icon={Globe2} className="xl:col-span-3"><Load q={recent}>{(r) => <Ranking total={r.sample} items={r.countries.map((x) => ({ ...x, label: countryName(x.key), lead: <Flag code={x.key} size={22} /> }))} empty="No country data yet. Country lookup is set under Security profiles, Countries." />}</Load></Card>
          <Card title="Clients" icon={Network} className="xl:col-span-2"><Load q={recent}>{(r) => <Ranking total={r.sample} items={r.clients.map((x) => ({ ...x, label: <span className="font-data">{x.key}</span>, lead: x.country !== undefined ? <Flag code={x.country} size={22} /> : undefined }))} />}</Load></Card>
          <Card title="Browsers and tools" icon={AppWindow} className="xl:col-span-2"><Load q={recent}>{(r) => <Ranking items={r.userAgents.map((x) => ({ ...x, label: agentName(x.key) }))} />}</Load></Card>
          <Card title="Referrers" icon={Link2} className="lg:col-span-2"><Load q={recent}>{(r) => <Ranking items={r.referers.map((x) => ({ ...x, label: x.key.replace(/^https?:\/\//, '').replace(/\/$/, '') }))} empty="No referrers. Browsers send one only when a visitor follows a link from another site." />}</Load></Card>
        </div>
      )}
    </>
  )
}
