import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router-dom'
import { Ban, Download, ShieldAlert, ShieldOff } from 'lucide-react'
import { get, post, put, qs } from '../api'
import type { Profile, Res, SecEvent, Site } from '../api'
import { invalidateConfig, useAuth, useList } from '../data'
import { countryName, download, eventTypeLabel, fmtDate, fmtTime, toCSV, utc } from '../lib'
import { Badge, Button, Card, Code, Country, DataTable, DefList, Dialog, EmptyState, Flag, Load, Notice, PageHeader, SearchBox, Select, TextField, errText, useToast } from '../ui'

export function actionBadge(e: { action: string; severity: string }) {
  return e.action === 'block' ? <Badge tone="bad">Blocked</Badge> : e.action === 'detect' || e.action === 'log' ? <Badge tone="warn">Detected</Badge> : <Badge tone="muted">Info</Badge>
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
  return (
    <>
      <PageHeader title="Security events" description="Every request the protection acted on or flagged. Paths are stored without their query string." actions={<Button icon={Download} disabled={!q.data?.length} onClick={() => download('wabby-security-events.csv', toCSV([['time', 'kind', 'action', 'website', 'method', 'host', 'path', 'client', 'country', 'rule', 'message', 'request id'], ...(q.data ?? []).map((e) => [e.time, e.type, e.action, e.siteName, e.method, e.host, e.path, e.clientIp, e.country, e.ruleId, e.message, e.requestId])]), 'text/csv')}>Export CSV</Button>} />
      <Card pad={false}>
        <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
          <SearchBox value={f.q} onChange={(v) => setF({ q: v })} placeholder="Search message, path, host or request ID" className="w-full max-w-xs" />
          <Select label="Kind" value={f.type} onChange={(v) => setF({ type: v })} options={[{ value: '', label: 'Every kind' }, ...Object.entries(eventTypeLabel).filter(([k]) => f.all || !['upstream', 'certificate', 'config', 'listener'].includes(k)).map(([value, label]) => ({ value, label }))]} />
          <Select label="Action" value={f.action} onChange={(v) => setF({ action: v })} options={[{ value: '', label: 'Any action' }, { value: 'block', label: 'Blocked' }, { value: 'detect', label: 'Detected' }]} />
          <Select label="Website" value={f.site} onChange={(v) => setF({ site: v })} options={[{ value: '', label: 'All websites' }, ...(sites.data ?? []).map((s) => ({ value: s.id, label: s.name }))]} />
          <Select label="Period" value={f.hours} onChange={(v) => setF({ hours: v })} options={[{ value: '1', label: 'Last hour' }, { value: '24', label: 'Last 24 hours' }, { value: '168', label: 'Last 7 days' }, { value: '720', label: 'Last 30 days' }]} />
          <Select label="Scope" value={f.all} onChange={(v) => setF({ all: v, type: '' })} options={[{ value: '', label: 'Security only' }, { value: '1', label: 'Include system events' }]} />
          {(Object.entries(f).some(([key,v]) => key === 'hours' ? v !== '24' : !!v)) &&
            <Button small onClick={() => { setParams({}, {replace: true}); setLimit(200) }}>Reset filters</Button>}
          {f.ip || f.rule ? <Button small onClick={() => setF({ ip: '', rule: '' })}>Clear {f.ip ? `address ${f.ip}` : `rule ${f.rule}`}</Button> : null}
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
                  { key: 't', header: 'Time', cell: (e) => <span title={utc(e.time)} className="whitespace-nowrap">{f.hours === '1' || f.hours === '24' ? fmtTime(e.time) : fmtDate(e.time)}</span>, width: '120px' },
                  { key: 'a', header: 'Action', cell: actionBadge, width: '110px' },
                  { key: 'k', header: 'Kind', cell: (e) => eventTypeLabel[e.type] ?? e.type, hideBelow: 'md' },
                  { key: 'm', header: 'What happened', cell: (e) => <div className="max-w-[520px]"><div className="truncate">{e.message}</div>{e.path ? <div className="truncate font-mono text-[12px] text-muted">{e.method} {e.host}{e.path}</div> : null}</div> },
                  { key: 'ip', header: 'Client', cell: (e) => <span className="inline-flex items-center gap-2 font-mono text-[13px]"><Flag code={e.country} /><span title={e.country ? `${countryName(e.country)} (by IP address)` : undefined}>{e.clientIp}</span></span>, hideBelow: 'md' },
                  { key: 's', header: 'Website', cell: (e) => e.siteName || <span className="text-muted">—</span>, hideBelow: 'lg' },
                ]}
              />
              {rows.length >= limit && limit < 500 ? <div className="border-t border-line p-3 text-center"><Button small onClick={() => setLimit(500)}>Load more</Button></div> : null}
            </>
          )}
        </Load>
      </Card>

      <Dialog drawer open={!!detail && !exclude} onClose={() => setDetail(null)} title="Security event" width={680} footer={
        <>
          {canWrite && detail?.clientIp ? <Button icon={Ban} onClick={() => block(detail)} className="mr-auto">Block this address for 7 days</Button> : null}
          {canWrite && detail?.type === 'waf' && Number(detail.ruleId) > 0 && p ? <Button icon={ShieldOff} onClick={() => setExclude({ e: detail, path: detail.path || '/', reason: '' })}>This was a false alarm</Button> : null}
          <Button onClick={() => setDetail(null)}>Close</Button>
        </>
      }>
        {detail ? (
          <DefList items={[
            ['Time', <span title={utc(detail.time)}>{fmtDate(detail.time)}</span>],
            ['Action', actionBadge(detail)],
            ['Kind', eventTypeLabel[detail.type] ?? detail.type],
            ['Message', detail.message],
            ['Rule', detail.ruleId ? <Code>{detail.ruleId}</Code> : '—'],
            ['Request', detail.path ? <Code>{detail.method} {detail.host}{detail.path}</Code> : '—'],
            ['Client', <span className="flex flex-wrap items-center gap-x-3 gap-y-1"><span className="font-mono text-[13px]">{detail.clientIp || '—'}</span>{detail.country ? <Country code={detail.country} /> : null}</span>],
            ['Website', detail.siteId ? <Link className="text-primary-ink hover:underline" to={`/sites/${detail.siteId}`}>{detail.siteName || detail.siteId}</Link> : '—'],
            ['Profile', p?.name ?? '—'],
            ['Request ID', detail.requestId ? <Link className="font-mono text-[13px] text-primary-ink hover:underline" to={`/logs?q=${detail.requestId}`}>{detail.requestId}</Link> : '—'],
          ]} />
        ) : null}
      </Dialog>
      <Dialog open={!!exclude} onClose={() => setExclude(null)} title="Exclude a firewall rule" width={560} footer={<><Button onClick={() => setExclude(null)}>Cancel</Button><Button variant="primary" busy={busy} disabled={!exclude?.reason.trim() || !exclude?.path.startsWith('/')} onClick={addExclusion}>Add exclusion</Button></>}>
        {exclude ? (
          <div className="space-y-4">
            <p className="text-muted">Rule <Code>{exclude.e.ruleId}</Code> will no longer apply to paths that start with the one below, in the profile <b>{profileOf(exclude.e)?.name}</b>. Every other rule keeps applying.</p>
            <TextField label="Paths starting with" hint="Keep this as narrow as the app allows." value={exclude.path} onChange={(v) => setExclude({ ...exclude, path: v })} mono />
            <TextField label="Reason" hint="Required, so the next person knows why the rule is off here." value={exclude.reason} onChange={(v) => setExclude({ ...exclude, reason: v })} />
            <Notice tone="warn">Exclude only what you know is a legitimate request of your app. The change is saved to the draft and needs publishing.</Notice>
          </div>
        ) : null}
      </Dialog>
    </>
  )
}
