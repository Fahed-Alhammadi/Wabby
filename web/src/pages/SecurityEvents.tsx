import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router-dom'
import { Ban, Bot, Download, Fingerprint, Gauge, GitBranch, Globe, Globe2, Info, ListFilter, ListOrdered, Lock, Network, Radio, Server, Settings2, ShieldAlert, ShieldCheck, ShieldOff, UserRoundCheck, UsersRound, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get, post, put, qs } from '../api'
import type { Profile, Res, SecEvent, Site } from '../api'
import { invalidateConfig, useAuth, useList } from '../data'
import { cls, countryName, download, eventTypeLabel, fmtDate, fmtTime, toCSV, utc } from '../lib'
import { Button, Card, Code, DataTable, Dialog, EmptyState, Flag, Load, Notice, PageHeader, SearchBox, Segmented, Select, TextField, errText, useToast } from '../ui'
import { Status } from '../status'
import type { Tone } from '../CategoryIcon'
import { ClientCard, FactGroup, Facts, RequestBlock } from './Logs'
import { SiteTile, SoftTile } from './Sites'

// What acted on a request. The same icon leads the row here, on Shield overview and on the dashboard.
export const eventLook: Record<string, [LucideIcon, Tone]> = {
  waf: [ShieldCheck, 'red'], ratelimit: [Gauge, 'amber'], bot: [Bot, 'orange'], ip: [Network, 'cyan'], geo: [Globe2, 'cyan'], auth: [UserRoundCheck, 'indigo'], hook: [GitBranch, 'indigo'],
  rule: [ListFilter, 'blue'], ban: [Ban, 'red'], crowdsec: [UsersRound, 'purple'], upstream: [Server, 'purple'], certificate: [Lock, 'green'], config: [Settings2, 'slate'], listener: [Radio, 'blue'],
}
export function EventTile({ type, small }: { type: string; small?: boolean }) {
  const [icon, tone] = eventLook[type] ?? [Info, 'slate' as Tone]
  return <SoftTile icon={icon} tone={tone} small={small} title={eventTypeLabel[type] ?? type} />
}

/** The parts of the core rule set, by the first three digits of a rule number. */
const families: Record<string, string> = {
  911: 'Method not allowed', 913: 'Scanner', 920: 'Broken HTTP', 921: 'Request smuggling', 922: 'Multipart attack', 930: 'File access', 931: 'Remote file', 932: 'Command injection', 933: 'PHP attack', 934: 'Code injection',
  941: 'Cross-site scripting', 942: 'SQL injection', 943: 'Session fixation', 944: 'Java attack', 950: 'Data leak', 951: 'SQL error leak', 952: 'Java error leak', 953: 'PHP error leak', 954: 'IIS error leak',
}
/** A rule ID in words. `own` gives the names of custom rules and rate limits. */
export function ruleName(id: string, own?: Map<string, string>): { name: string; detail: string } {
  const mine = own?.get(id)
  if (mine) return { name: mine, detail: 'Your own rule' }
  if (/^\d+(,\d+)*$/.test(id)) {
    const ids = id.split(',')
    const names = [...new Set(ids.map((x) => families[x.slice(0, 3)]).filter(Boolean))]
    return { name: names.join(', ') || (ids.length > 1 ? 'Firewall rules' : 'Firewall rule'), detail: ids.length > 1 ? `Rules ${ids.join(', ')}` : `Rule ${id}` }
  }
  const words: Record<string, string> = { 'body-limit': 'Request body too large', concurrency: 'Too many requests at once', crowdsec: 'CrowdSec decision', drop: 'Dropped connections', uploads: 'No room for uploads' }
  if (words[id]) return { name: words[id], detail: id }
  if (id.startsWith('scanner ')) return { name: `Scanner: ${id.slice(8)}`, detail: 'Bot rule' }
  if (/^[A-Z]{2}$/.test(id)) return { name: countryName(id), detail: 'Country rule' }
  return { name: id.replace(/^./, (c) => c.toUpperCase()), detail: '' }
}
/** Names of the custom rules and rate limits, so that a list never shows a bare ID. */
export function ownRules(profiles?: Res<Profile>[], sites?: Res<Site>[]) {
  const all = new Map<string, string>()
  for (const p of profiles ?? []) for (const r of [...(p.data.customRules ?? []), ...(p.data.rateLimits ?? [])]) if (r.id && r.name) all.set(r.id, r.name)
  for (const s of sites ?? []) for (const r of s.data.customRules ?? []) if (r.id && r.name) all.set(r.id, r.name)
  return all
}

export function actionBadge(e: { action: string; severity: string }) {
  return <Status of={e.action === 'block' ? 'blocked' : e.action === 'detect' || e.action === 'log' ? 'detected' : 'info'} />
}

export default function SecurityEvents() {
  const { canWrite } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const [params, setParams] = useSearchParams()
  const f = { type: params.get('type') ?? '', action: params.get('action') ?? '', site: params.get('site') ?? '', ip: params.get('ip') ?? '', rule: params.get('rule') ?? '', q: params.get('q') ?? '', hours: params.get('hours') ?? '24', all: params.get('all') ?? '' }
  const setF = (p: Partial<typeof f>) => setParams(Object.fromEntries(Object.entries({ ...f, ...p }).filter(([, v]) => v !== '')), { replace: true })
  const [limit, setLimit] = useState(200)
  const q = useQuery({ queryKey: ['events', f, limit], queryFn: () => get<SecEvent[]>('/events' + qs({ ...f, all: undefined, security: f.all ? undefined : 1, limit })), refetchInterval: 15000 })
  const sites = useList<Site>('sites')
  const profiles = useList<Profile>('profiles')
  const [detail, setDetail] = useState<SecEvent | null>(null)
  const [exclude, setExclude] = useState<{ e: SecEvent; path: string; reason: string } | null>(null)
  const [busy, setBusy] = useState(false)

  const profileOf = (e: SecEvent): Res<Profile> | undefined => {
    const site = sites.data?.find((s) => s.id === e.siteId)
    const route = site?.data.routes.find((r) => r.id === e.routeId)
    return profiles.data?.find((p) => p.id === (route?.profileId || site?.data.profileId))
  }
  const addExclusion = async () => {
    if (!exclude) return
    const p = profileOf(exclude.e)
    if (!p) return
    setBusy(true)
    try {
      await put(`/profiles/${p.id}`, { version: p.version, data: { ...p.data, waf: { ...p.data.waf, exclusions: [...(p.data.waf.exclusions ?? []), { ruleId: Number(exclude.e.ruleId), pathPrefix: exclude.path, reason: exclude.reason }] } } })
      invalidateConfig(qc)
      toast(`Exclusion added to ${p.name}. Publish to make it live.`)
      setExclude(null)
      setDetail(null)
    } catch (err) {
      toast(errText(err), 'bad')
    } finally {
      setBusy(false)
    }
  }
  const block = async (e: SecEvent) => {
    try {
      await post('/ip-rules', { data: { cidr: e.clientIp, action: 'deny', siteId: '', reason: `Blocked from a security event (${eventTypeLabel[e.type] ?? e.type})`, expiresAt: new Date(Date.now() + 7 * 86400000).toISOString() } })
      qc.invalidateQueries({ queryKey: ['res', 'ip-rules'] })
      toast(`${e.clientIp} is blocked for 7 days. Change or remove this under IP rules.`)
      setDetail(null)
    } catch (err) {
      toast(errText(err), 'bad')
    }
  }
  const p = detail ? profileOf(detail) : undefined
  const own = ownRules(profiles.data, sites.data)
  const when = (e: SecEvent) => (f.hours === '1' || f.hours === '24' ? fmtTime(e.time) : fmtDate(e.time))
  return (
    <>
      <PageHeader title="Security events" description="Every request the protection stopped or flagged. Paths are stored without their query string." actions={<>
        <Segmented label="Period" value={f.hours} onChange={(v) => setF({ hours: v })} options={[{ value: '1', label: '1 hour' }, { value: '24', label: '24 hours' }, { value: '168', label: '7 days' }, { value: '720', label: '30 days' }]} />
        <Button icon={Download} disabled={!q.data?.length} onClick={() => download('wabby-security-events.csv', toCSV([['time', 'kind', 'action', 'website', 'method', 'host', 'path', 'client', 'country', 'rule', 'message', 'request id'], ...(q.data ?? []).map((e) => [e.time, e.type, e.action, e.siteName, e.method, e.host, e.path, e.clientIp, e.country, e.ruleId, e.message, e.requestId])]), 'text/csv')}>Export CSV</Button>
      </>} />
      <Card pad={false}>
        <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <SearchBox value={f.q} onChange={(v) => setF({ q: v })} placeholder="Search events" className="w-full sm:w-72 [&_input]:h-(--w-ctl)" />
          <Select label="Kind" value={f.type} onChange={(v) => setF({ type: v })} options={[{ value: '', label: 'Every kind' }, ...Object.entries(eventTypeLabel).filter(([k]) => f.all || !['upstream', 'certificate', 'config', 'listener'].includes(k)).map(([value, label]) => ({ value, label }))]} />
          <Select label="Action" value={f.action} onChange={(v) => setF({ action: v })} options={[{ value: '', label: 'Any action' }, { value: 'block', label: 'Blocked' }, { value: 'detect', label: 'Detected' }]} />
          <Select label="Website" value={f.site} onChange={(v) => setF({ site: v })} options={[{ value: '', label: 'All websites' }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name }))]} />
          <Select label="Scope" value={f.all} onChange={(v) => setF({ all: v, type: '' })} options={[{ value: '', label: 'Security only' }, { value: '1', label: 'Include system events' }]} />
          {f.ip || f.rule ? <Button icon={X} title={f.rule || undefined} onClick={() => setF({ ip: '', rule: '' })}>Clear {f.ip ? `address ${f.ip}` : `rule ${ruleName(f.rule, own).name}`}</Button> : null}
          {(Object.entries(f).some(([key,v]) => key === 'hours' ? v !== '24' : !!v)) &&
            <Button variant="ghost" onClick={() => { setParams({}, {replace: true}); setLimit(200) }}>Reset filters</Button>}
          {q.data?.length ? <span role="status" className="ml-auto px-2 text-[13px] text-muted tnum">{q.data.length >= limit ? `Latest ${q.data.length}` : q.data.length === 1 ? '1 event' : `${q.data.length} events`}</span> : null}
        </div>
        <Load q={q}>
          {(rows) => (
            <>
              <DataTable<SecEvent>
                rows={rows}
                rowKey={(e) => e.id}
                pageSize={50}
                onRowClick={setDetail}
                empty={<EmptyState icon={ShieldAlert} title="No events match">Nothing was flagged in this period with these filters.</EmptyState>}
                columns={[
                  { key: 'm', header: 'What happened', width: '52%', cell: (e) => (
                    <div className="flex w-0 min-w-full items-center gap-3.5">
                      <EventTile type={e.type} />
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-semibold" title={e.message}>{e.message}</div>
                        <div className="font-data truncate text-[13px] text-muted"><span className={cls('font-medium @min-[620px]/list:hidden', e.action === 'block' && 'text-bad')}>{e.action === 'block' ? 'Blocked' : e.action === 'info' ? 'Info' : 'Detected'} · </span>{eventTypeLabel[e.type] ?? e.type}{e.path ? <> · {e.method} {e.host}<span className="text-ink">{e.path}</span></> : null}</div>
                        <div className="mt-1 flex items-center gap-2 text-[13px] text-muted @min-[620px]/list:hidden">{e.clientIp ? <><Flag code={e.country} size={16} /><span className="font-data truncate">{e.clientIp}</span></> : null}<span className="ml-auto shrink-0 tnum">{when(e)}</span></div>
                      </div>
                    </div>
                  ) },
                  { key: 'ip', header: 'Client', cell: (e) => (e.clientIp ? <span className="flex items-center gap-3"><Flag code={e.country} size={24} /><span><span className="font-data block font-medium whitespace-nowrap">{e.clientIp}</span><span className="block text-[12.5px] text-muted" title={e.country ? 'By IP address' : undefined}>{e.country ? countryName(e.country) : 'Unknown country'}</span></span></span> : <span className="text-muted">—</span>), hideBelow: 'md' },
                  { key: 's', header: 'Website', cell: (e) => <span className="whitespace-nowrap">{e.siteName || <span className="text-muted">—</span>}</span>, hideBelow: 'lg' },
                  { key: 'a', header: 'Action', cell: actionBadge, hideBelow: 'md' },
                  { key: 't', header: 'Time', align: 'right', cell: (e) => <span title={utc(e.time)} className="text-[13px] whitespace-nowrap text-muted">{when(e)}</span>, hideBelow: 'md' },
                ]}
              />
              {rows.length >= limit && limit < 500 ? <div className="border-t border-line p-3 text-center"><Button small onClick={() => setLimit(500)}>Load more</Button></div> : null}
            </>
          )}
        </Load>
      </Card>

      <Dialog drawer open={!!detail && !exclude} onClose={() => setDetail(null)} title="Security event" description={detail ? fmtDate(detail.time) : undefined} icon={detail ? eventLook[detail.type]?.[0] ?? Info : undefined} tone={detail ? eventLook[detail.type]?.[1] : undefined} width={680} footer={
        <>
          {canWrite && detail?.clientIp ? <Button icon={Ban} onClick={() => block(detail)} className="mr-auto">Block this address for 7 days</Button> : null}
          {canWrite && detail?.type === 'waf' && Number(detail.ruleId) > 0 && p ? <Button icon={ShieldOff} onClick={() => setExclude({ e: detail, path: encodeURI(detail.path || '/'), reason: '' })}>This was a false alarm</Button> : null}
          <Button onClick={() => setDetail(null)}>Close</Button>
        </>
      }>
        {detail ? (
          <div className="space-y-6">
            <div>
              <p className="mb-2.5 text-[17px] leading-6 font-semibold">{detail.message}</p>
              <div className="mb-4 flex flex-wrap items-center gap-x-4 gap-y-2">{actionBadge(detail)}<span className="text-[13px] text-muted">{eventTypeLabel[detail.type] ?? detail.type}</span></div>
              {detail.path ? <RequestBlock method={detail.method} host={detail.host} path={detail.path} /> : null}
            </div>
            {detail.clientIp ? <FactGroup title="From"><ClientCard ip={detail.clientIp} country={detail.country} action={<Button small onClick={() => (setF({ ip: detail.clientIp }), setDetail(null))}>Show its events</Button>} /></FactGroup> : null}
            <FactGroup title="Details">
              <Facts items={[
                [ListOrdered, 'Rule', detail.ruleId ? <><span className="block font-medium">{ruleName(detail.ruleId, own).name}</span>{ruleName(detail.ruleId, own).detail ? <span className="w-hint block">{ruleName(detail.ruleId, own).detail}</span> : null}</> : '—'],
                [Globe, 'Website', detail.siteId ? <Link className="inline-flex items-center gap-2 font-medium text-primary-ink hover:underline" to={`/sites/${detail.siteId}`}><SiteTile type={sites.data?.find((s) => s.id === detail.siteId)?.data.type} small />{detail.siteName || detail.siteId}</Link> : '—'],
                [ShieldCheck, 'Profile', p?.name ?? '—'],
                [Fingerprint, 'Request ID', detail.requestId ? <Link className="font-mono text-[13px] break-all text-primary-ink hover:underline" to={`/logs?q=${detail.requestId}`}>{detail.requestId}</Link> : '—'],
              ]} />
            </FactGroup>
          </div>
        ) : null}
      </Dialog>
      <Dialog open={!!exclude} onClose={() => setExclude(null)} title="Exclude a firewall rule" icon={ShieldOff} tone="amber" width={560} footer={<><Button onClick={() => setExclude(null)}>Cancel</Button><Button variant="primary" busy={busy} disabled={!exclude?.reason.trim() || !exclude?.path.startsWith('/')} onClick={addExclusion}>Add exclusion</Button></>}>
        {exclude ? (
          <div className="space-y-5">
            <Notice tone="warn">Exclude only what you know is a legitimate request of your app. The change is saved to the draft and needs publishing.</Notice>
            <p className="text-muted">Rule <Code>{exclude.e.ruleId}</Code> will no longer apply to paths that start with the one below, in the profile <b>{profileOf(exclude.e)?.name}</b>. Every other rule keeps applying.</p>
            <TextField label="Paths starting with" hint="Keep this as narrow as the app allows." value={exclude.path} onChange={(v) => setExclude({ ...exclude, path: v })} mono />
            <TextField label="Reason" hint="Required. It tells the next person why the rule is off here." value={exclude.reason} onChange={(v) => setExclude({ ...exclude, reason: v })} />
          </div>
        ) : null}
      </Dialog>
    </>
  )
}
