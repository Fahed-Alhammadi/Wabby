import { Link, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { AppWindow, BarChart3, ChartPie, Download, FileText, Globe, Globe2, Link2, ListChecks, Network, Send, ServerCrash, ShieldX, Timer, Users, Waypoints } from 'lucide-react'
import { get, qs } from '../api'
import type { Site, Summary } from '../api'
import { BandwidthChart, Donut, LatencyChart, Sparkline, StatusChart, TrafficChart } from '../charts'
import { useList } from '../data'
import { download, fmtBytes, fmtMs, fmtNum, fmtPct, toCSV } from '../lib'
import { describeRoute, useLookups } from '../parts'
import { Button, Card, Country, DataTable, Load, Metric, PageHeader, Segmented, Select, TopList, Trend } from '../ui'

type Overview = { start: number; end: number; step: number; total: Summary; previous: { requests: number; blocked: number; bytesOut: number }; series: any[]; sites: (Summary & { id: string; name: string })[] }
type KC = { key: string; count: number }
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
  const logsLink = <Link className="text-[13px] font-medium text-primary-ink" to={site ? "/logs?site=" + encodeURIComponent(site) : "/logs"}>Access logs →</Link>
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
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-3 2xl:grid-cols-6">
        <Metric label="Requests" icon={BarChart3} value={t ? fmtNum(t.requests) : '—'} hint={q.data ? <Trend now={t!.requests} before={q.data.previous.requests} /> : undefined} chart={shape('requests')} />
        <Metric label="Visitors (estimate)" icon={Users} value={t ? fmtNum(t.visitors) : '—'} hint="Distinct addresses" />
        <Metric label="Data sent" icon={Send} value={t ? fmtBytes(t.bytesOut) : '—'} hint={q.data ? <Trend now={t!.bytesOut} before={q.data.previous.bytesOut} /> : undefined} chart={shape('bytesOut')} />
        <Metric label="Server errors" icon={ServerCrash} value={t ? fmtPct(t.errorRate) : '—'} tone={t && t.errorRate > 5 ? 'bad' : undefined} hint={t ? `${fmtNum(t.status['5xx'])} responses` : undefined} chart={shape('s5')} />
        <Metric label="Typical response" icon={Timer} value={t ? fmtMs(t.p50Ms) : '—'} hint={t ? `95% under ${fmtMs(t.p95Ms)}` : undefined} chart={shape('p50Ms')} />
        <Metric label="Blocked" icon={ShieldX} value={t ? fmtNum(t.blocked) : '—'} hint={q.data ? <Trend now={t!.blocked} before={q.data.previous.blocked} invert /> : undefined} chart={shape('blocked')} />
      </div>
      <Load q={q}>
        {(d) => d.total.requests === 0 ? <Card className="mt-4"><div className="flex items-center justify-between gap-4 py-3"><span className="text-muted">No requests in this period.</span>{logsLink}</div></Card> : (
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
                <Card title="Routes of this website" icon={Waypoints} pad={false} actions={<Link to={`/sites/${site}#routes`} className="text-primary-ink">View routes →</Link>}>
                  <Load q={routes}>
                    {(rows) => <DataTable rows={rows} search={rows.length > 5 ? r => routeLabel(r.id) : undefined} searchHint="Search routes" rowKey={(r) => r.id} empty={<p className="p-8 text-center text-muted">No data.</p>} columns={[
                      { key: 'r', header: 'Route', cell: (r) => routeLabel(r.id) },
                      { key: 'n', header: 'Requests', align: 'right', sort: (r) => r.requests, cell: (r) => fmtNum(r.requests) },
                      { key: 'e', header: 'Server errors', align: 'right', sort: r => r.errorRate, cell: (r) => fmtPct(r.errorRate), hideBelow: 'md' },
                      { key: 'p', header: '95% under', align: 'right', sort: r => r.p95Ms, cell: (r) => fmtMs(r.p95Ms), hideBelow: 'md' },
                      { key: 'b', header: 'Data sent', align: 'right', cell: (r) => fmtBytes(r.bytesOut), hideBelow: 'md' },
                    ]} />}
                  </Load>
                </Card>
              ) : (
                <Card title="Websites" icon={Globe} pad={false}>
                  <DataTable rows={d.sites} search={d.sites.length > 5 ? r => r.name : undefined} searchHint="Search websites" rowKey={(r) => r.id || 'unknown'} columns={[
                    { key: 's', header: 'Website', cell: (r) => (r.id ? <button type="button" className="font-medium hover:underline" onClick={() => setSite(r.id)}>{r.name}</button> : <span className="text-muted">{r.name}</span>) },
                    { key: 'n', header: 'Requests', align: 'right', sort: (r) => r.requests, cell: (r) => fmtNum(r.requests) },
                    { key: 'v', header: 'Visitors', align: 'right', sort: r => r.visitors, cell: (r) => fmtNum(r.visitors), hideBelow: 'md' },
                    { key: 'e', header: 'Server errors', align: 'right', sort: r => r.errorRate, cell: (r) => fmtPct(r.errorRate), hideBelow: 'md' },
                    { key: 'p', header: '95% under', align: 'right', sort: r => r.p95Ms, cell: (r) => fmtMs(r.p95Ms), hideBelow: 'lg' },
                    { key: 'b', header: 'Data sent', align: 'right', sort: (r) => r.bytesOut, cell: (r) => fmtBytes(r.bytesOut) },
                  ]} />
                </Card>
              )}
            </div>
          </>
        )}
      </Load>
      <h2 className="mt-6 mb-1 text-[18px] font-semibold">Top in this period</h2>
      <p className="mb-3 text-[13px] text-muted">{recent.data ? `Of ${fmtNum(recent.data.sample)} requests since ${new Date(recent.data.from).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' })}, counted per whole hour.` : 'Counted per whole hour.'} Kept for the days set under Settings, Data retention.</p>
      {recent.error ? <Card><p className="py-6 text-center text-muted">The top lists cannot be read right now.</p></Card> : (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
          <Card title="Pages" icon={FileText}><Load q={recent}>{(r) => <TopList items={r.paths} total={r.sample} format={fmtNum} label={(k) => <span className="font-mono text-[13px]">{k}</span>} />}</Load></Card>
          <Card title="Clients" icon={Network}><Load q={recent}>{(r) => <TopList items={r.clients} total={r.sample} format={fmtNum} label={(k) => <span className="font-mono text-[13px]">{k}</span>} />}</Load></Card>
          <Card title="Browsers and tools" icon={AppWindow}><Load q={recent}>{(r) => <TopList items={r.userAgents} format={fmtNum} />}</Load></Card>
          <Card title="Countries" icon={Globe2}><Load q={recent}>{(r) => <TopList items={r.countries} total={r.sample} format={fmtNum} label={(k) => <Country code={k} />} empty="No country data yet. Country lookup is set under Security profiles, Countries." />}</Load></Card>
          <Card title="Referrers" icon={Link2} className="md:col-span-2 xl:col-span-4"><Load q={recent}>{(r) => <TopList items={r.referers} format={fmtNum} empty="No referrers. Browsers send one only when a visitor follows a link from another site." />}</Load></Card>
        </div>
      )}
    </>
  )
}
