import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { ArrowRight, Ban, FileText, Globe2, Layers, ListOrdered, Network, ShieldAlert, ShieldCheck, ShieldX } from 'lucide-react'
import { get } from '../api'
import type { Profile, Site } from '../api'
import { SecurityChart } from '../charts'
import { useEngine, useList } from '../data'
import { eventTypeLabel, fmtNum } from '../lib'
import { Badge, Card, Country, DataTable, Load, Metric, PageHeader, Segmented, TopList } from '../ui'

type Sec = { hours: number; total: number; step: number; series: { ts: number; blocked: number; detected: number }[]; types: KC[]; rules: KC[]; clients: KC[]; countries: KC[]; paths: KC[] }
type KC = { key: string; count: number }

export default function Security() {
  const [hours, setHours] = useState('24')
  const q = useQuery({ queryKey: ['insights', 'security', hours], queryFn: () => get<Sec>(`/insights/security?hours=${hours}`), refetchInterval: 30000 })
  const sites = useList<Site>('sites')
  const profiles = useList<Profile>('profiles')
  const engine = useEngine()
  const blocked = q.data?.series.reduce((a, s) => a + s.blocked, 0) ?? 0
  const detected = q.data?.series.reduce((a, s) => a + s.detected, 0) ?? 0
  const unprotected = (sites.data ?? []).filter((s) => s.data.enabled && !s.data.profileId).length
  const profile = (id: string) => profiles.data?.find((p) => p.id === id)
  return (
    <>
      <PageHeader title="Shield overview" description="What Wabby's protection saw and did: firewall, rate limits, bot rules, IP and country rules." actions={<Segmented label="Period" value={hours} onChange={setHours} options={[{ value: '1', label: '1 hour' }, { value: '24', label: '24 hours' }, { value: '168', label: '7 days' }, { value: '720', label: '30 days' }]} />} />
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric label="Blocked" icon={ShieldX} value={q.data ? fmtNum(blocked) : '—'} hint={<Link className="text-primary-ink hover:underline" to={`/security/events?action=block&hours=${hours}`}>View blocked requests →</Link>} />
        <Metric label="Detected only" icon={ShieldAlert} value={q.data ? fmtNum(detected) : '—'} hint={<Link className="text-primary-ink hover:underline" to={`/security/events?action=detect&hours=${hours}`}>View detections →</Link>} />
        <Metric label="Automatic bans" icon={Ban} value={engine.data?.status ? fmtNum(engine.data.status.activeBans) : '—'} hint={<Link to="/security/ip" className="hover:underline">Active right now</Link>} />
        <Metric label="Websites without a profile" icon={ShieldCheck} value={sites.data ? unprotected : '—'} tone={unprotected ? 'warn' : undefined} hint={unprotected ? 'No firewall or limits apply to them' : 'Every enabled website has one'} />
      </div>
      {q.data?.total === 0 ? <div className="mt-4 flex items-center justify-between gap-4 rounded-card border border-line bg-surface px-5 py-4">
        <p className="text-muted">No security events recorded in this period.</p>
        <Link className="font-medium text-primary-ink" to="/security/policies">Review profiles →</Link>
      </div> : <>
      <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card title="Events over time" icon={ShieldAlert} actions={<Link to={"/security/events?hours=" + hours} className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All events <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={q}>{(d) => (d.total === 0 ? <p className="py-10 text-center text-muted">No security events in this period.</p> : <SecurityChart series={d.series} step={d.step} />)}</Load>
        </Card>
        <Card title="By kind" icon={Layers}><Load q={q}>{(d) => <TopList items={d.types} total={d.total} label={(k) => eventTypeLabel[k] ?? k} format={fmtNum} />}</Load></Card>
      </div>
      <div className="mt-4 grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        <Card title="Rules that matched most" icon={ListOrdered}><Load q={q}>{(d) => <TopList items={d.rules} format={fmtNum} label={(k) => <Link className="font-mono text-[13px] hover:underline" to={`/security/events?hours=${hours}&rule=${encodeURIComponent(k)}`}>{k}</Link>} />}</Load></Card>
        <Card title="Addresses" icon={Network}><Load q={q}>{(d) => <TopList items={d.clients} format={fmtNum} label={(k) => <Link className="font-mono text-[13px] hover:underline" to={`/security/events?hours=${hours}&ip=${encodeURIComponent(k)}`}>{k}</Link>} />}</Load></Card>
        <Card title="Paths" icon={FileText}><Load q={q}>{(d) => <TopList items={d.paths} format={fmtNum} label={(k) => <span className="font-mono text-[13px]">{k}</span>} />}</Load></Card>
        <Card title="Countries" icon={Globe2}><Load q={q}>{(d) => <TopList items={d.countries} format={fmtNum} label={(k) => <Country code={k} />} empty="No country data. Install a country database under Security profiles, Countries." />}</Load></Card>
      </div>
      </>}
      <Card title="Protection per website" icon={ShieldCheck} pad={false} className="mt-4">
        <Load q={sites}>
          {(rows) => (
            <DataTable
              rows={rows}
              searchHint="Search website or domain"
              search={s => [s.name,...s.data.domains].join(' ')}
              filters={{ 'All profiles': s => profile(s.data.profileId)?.name ?? 'No profile', 'All access': s => s.data.accessPolicyId ? 'Sign-in required' : 'Public access' }}
              rowKey={(s) => s.id}
              empty={<p className="p-8 text-center text-muted">No websites yet.</p>}
              columns={[
                { key: 'site', header: 'Website', cell: (s) => <Link to={`/sites/${s.id}#security`} className="font-medium hover:underline">{s.name}</Link> },
                { key: 'profile', header: 'Profile', cell: (s) => (s.data.profileId ? (profile(s.data.profileId)?.name ?? s.data.profileId) : <Badge tone="warn">None</Badge>) },
                { key: 'waf', header: 'Firewall', cell: (s) => { const m = profile(s.data.profileId)?.data.waf.mode; return m === 'block' ? <Badge tone="ok">Blocking</Badge> : m === 'detect' ? <Badge tone="info">Monitoring</Badge> : <Badge tone="muted">Off</Badge> } },
                { key: 'rates', header: 'Rate limits', cell: (s) => profile(s.data.profileId)?.data.rateLimits?.length ?? 0, hideBelow: 'md' },
                { key: 'bots', header: 'Bots', cell: (s) => { const m = profile(s.data.profileId)?.data.bots.mode; return m === 'block' ? 'Blocking' : m === 'detect' ? 'Monitoring' : 'Off' }, hideBelow: 'md' },
                { key: 'signin', header: 'Sign-in protection', cell: (s) => (s.data.accessPolicyId ? <Badge tone="ok">On</Badge> : <span className="text-muted">None</span>), hideBelow: 'lg' },
              ]}
            />
          )}
        </Load>
      </Card>
    </>
  )
}
