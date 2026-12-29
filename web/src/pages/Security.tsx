import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { ArrowRight, Ban, FileText, Globe2, Layers, ListOrdered, Network, ShieldAlert, ShieldCheck, ShieldX } from 'lucide-react'
import { get } from '../api'
import type { Profile, Site } from '../api'
import { SecurityChart } from '../charts'
import { Ranking, Ring, Sparkline } from '../miniCharts'
import { useEngine, useList } from '../data'
import { countryName, eventTypeLabel, fmtNum } from '../lib'
import { Card, DataTable, EmptyState, Flag, LinkButton, Load, Metric, PageHeader, Segmented } from '../ui'
import { Status } from '../status'
import { EventTile, ownRules, ruleName } from './SecurityEvents'
import { Domains, SiteTile } from './Sites'

type Sec = { hours: number; total: number; step: number; series: { ts: number; blocked: number; detected: number }[]; types: KC[]; rules: KC[]; clients: KC[]; countries: KC[]; paths: KC[] }
type KC = { key: string; count: number; country?: string }

const modes = { block: 'protected', detect: 'watching', off: 'unprotected' } as const

export default function Security() {
  const [hours, setHours] = useState('24')
  const q = useQuery({ queryKey: ['insights', 'security', hours], queryFn: () => get<Sec>(`/insights/security?hours=${hours}`), refetchInterval: 30000 })
  const sites = useList<Site>('sites')
  const profiles = useList<Profile>('profiles')
  const engine = useEngine()
  const blocked = q.data?.series.reduce((a, s) => a + s.blocked, 0) ?? 0
  const detected = q.data?.series.reduce((a, s) => a + s.detected, 0) ?? 0
  const enabledSites = (sites.data ?? []).filter((s) => s.data.enabled).length
  const unprotected = (sites.data ?? []).filter((s) => s.data.enabled && !s.data.profileId).length
  const profile = (id: string) => profiles.data?.find((p) => p.id === id)
  const own = ownRules(profiles.data, sites.data)
  const events = (p: string) => `/security/events?hours=${hours}&${p}`
  const shape = (key: 'blocked' | 'detected') => <Sparkline values={q.data?.series.map((s) => s[key]) ?? []} color={key === 'blocked' ? 'bad' : 'warn'} width={84} height={30} />
  return (
    <>
      <PageHeader title="Shield overview" description="What the protection stopped, and what it only noted. It counts the firewall, custom rules, rate limits, bot rules, IP and country rules, and sign-in protection." actions={<Segmented label="Period" value={hours} onChange={setHours} options={[{ value: '1', label: '1 hour' }, { value: '24', label: '24 hours' }, { value: '168', label: '7 days' }, { value: '720', label: '30 days' }]} />} />
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Metric label="Blocked" icon={ShieldX} value={q.data ? fmtNum(blocked) : '—'} hint={<Link className="text-primary-ink hover:underline" to={`/security/events?action=block&hours=${hours}`}>View blocked requests →</Link>} chart={shape('blocked')} />
        <Metric label="Detected only" icon={ShieldAlert} value={q.data ? fmtNum(detected) : '—'} hint={<Link className="text-primary-ink hover:underline" to={`/security/events?action=detect&hours=${hours}`}>View detections →</Link>} chart={shape('detected')} />
        <Metric label="Automatic bans" icon={Ban} value={engine.data?.status ? fmtNum(engine.data.status.activeBans) : '—'} hint={<Link to="/security/ip#bans" className="text-primary-ink hover:underline">Active right now →</Link>} />
        <Metric label="Websites without a profile" icon={ShieldCheck} value={sites.data ? unprotected : '—'} tone={unprotected ? 'warn' : undefined} hint={unprotected ? 'No firewall or limits apply to them' : 'Every enabled website has one'} chart={enabledSites ? <Ring part={(enabledSites - unprotected) / enabledSites} color={unprotected ? 'warn' : 'ok'} /> : undefined} />
      </div>
      {q.data?.total === 0 ? <Card className="mt-4"><EmptyState icon={ShieldCheck} title="Nothing was stopped or flagged" action={<LinkButton to="/security/policies">Review profiles</LinkButton>}>No security events recorded in this period.</EmptyState></Card> : <>
      <div className="mt-4 grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card title="Events over time" icon={ShieldAlert} actions={<Link to={"/security/events?hours=" + hours} className="flex items-center gap-1 text-[13px] text-primary-ink hover:underline">All events <ArrowRight size={14} aria-hidden /></Link>}>
          <Load q={q}>{(d) => <SecurityChart series={d.series} step={d.step} />}</Load>
        </Card>
        <Card title="By kind" icon={Layers}><Load q={q}>{(d) => <Ranking total={d.total} items={d.types.map((x) => ({ ...x, label: eventTypeLabel[x.key] ?? x.key, lead: <EventTile type={x.key} small />, to: events(`type=${encodeURIComponent(x.key)}`) }))} />}</Load></Card>
      </div>
      <div className="mt-4 grid gap-4 lg:grid-cols-2">
        <Card title="Rules that matched most" icon={ListOrdered}><Load q={q}>{(d) => <Ranking items={d.rules.map((x) => { const r = ruleName(x.key, own); return { ...x, label: r.name, sub: r.detail, title: x.key, to: events(`rule=${encodeURIComponent(x.key)}`) } })} />}</Load></Card>
        <Card title="Countries" icon={Globe2}><Load q={q}>{(d) => <Ranking shown={7} items={d.countries.map((x) => ({ ...x, label: countryName(x.key), lead: <Flag code={x.key} size={22} /> }))} empty="No country data. Install a country database under Security profiles, Countries." />}</Load></Card>
        <Card title="Addresses" icon={Network}><Load q={q}>{(d) => <Ranking items={d.clients.map((x) => ({ ...x, label: <span className="font-data">{x.key}</span>, lead: x.country !== undefined ? <Flag code={x.country} size={22} /> : undefined, to: events(`ip=${encodeURIComponent(x.key)}`) }))} />}</Load></Card>
        <Card title="Paths" icon={FileText}><Load q={q}>{(d) => <Ranking items={d.paths.map((x) => ({ ...x, label: <span className="font-data">{x.key}</span> }))} />}</Load></Card>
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
                { key: 'site', header: 'Website', cell: (s) => <span className="flex items-center gap-3"><SiteTile type={s.data.type} /><span className="min-w-0"><Link to={`/sites/${s.id}#security`} className="block font-semibold hover:underline">{s.name}</Link><span className="block text-[13px] text-muted [overflow-wrap:anywhere]"><Domains of={s.data.domains} /></span></span></span> },
                { key: 'profile', header: 'Profile', cell: (s) => (s.data.profileId ? (profile(s.data.profileId)?.name ?? s.data.profileId) : <Status of="noProfile" />) },
                { key: 'waf', header: 'Firewall', cell: (s) => <Status of={modes[profile(s.data.profileId)?.data.waf.mode as 'block'] ?? 'unprotected'} />, hideBelow: 'md' },
                { key: 'rates', header: 'Rate limits', cell: (s) => profile(s.data.profileId)?.data.rateLimits?.length || <span className="text-muted">None</span>, hideBelow: 700 },
                { key: 'bots', header: 'Bots', cell: (s) => <Status of={modes[profile(s.data.profileId)?.data.bots.mode as 'block'] ?? 'unprotected'} />, hideBelow: 'md' },
                { key: 'signin', header: 'Sign-in protection', cell: (s) => <Status of={s.data.accessPolicyId ? 'on' : 'off'}>{s.data.accessPolicyId ? 'On' : 'None'}</Status>, hideBelow: 'lg' },
              ]}
            />
          )}
        </Load>
      </Card>
    </>
  )
}
