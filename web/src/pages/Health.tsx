import { useState } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import type { ReactNode } from 'react'
import { ArrowRight, Cable, Cpu, Globe, HeartPulse, Info, Lock, MemoryStick, Plug, Server } from 'lucide-react'
import type { Pool, UpstreamStatus } from '../api'
import { useEngine, useList } from '../data'
import { ago, duration, fmtBytes, fmtDate, fmtMs, fmtNum, utc } from '../lib'
import { Card, DataTable, Dialog, Button, EmptyState, Load, Metric, Notice, PageHeader } from '../ui'
import { Status } from '../status'
import { HealthDots } from './Pools'

// Facts side by side: a quiet label and what it is. `wide` ones take a row of their own.
function Facts({ items, className }: { items: { label: string; value: ReactNode; wide?: boolean }[]; className: string }) {
  return (
    <dl className={'grid gap-x-8 gap-y-5 ' + className}>
      {items.map((f) => (
        <div key={f.label} className={'min-w-0 ' + (f.wide ? 'col-span-full' : '')}>
          <dt className="text-[13px] text-muted">{f.label}</dt>
          <dd className="mt-0.5 font-medium [overflow-wrap:anywhere] tnum">{f.value}</dd>
        </div>
      ))}
    </dl>
  )
}

export default function Health() {
  const engine = useEngine(3000)
  const pools = useList<Pool>('pools')
  const st = engine.data?.status
  const ups = st?.upstreams ?? []
  const [params, setParams] = useSearchParams()
  const filterPool = params.get('pool')
  const onlyDown = params.get('state') === 'down'
  const [selected, setSelected] = useState<UpstreamStatus | null>(null)
  const current = selected && ups.find(u => u.poolId === selected.poolId && u.upstreamId === selected.upstreamId)
  const down = ups.filter(u => !u.draining && u.checked && !u.healthy)
  const healthy = ups.filter(u => !u.draining && u.checked && u.healthy).length
  const visible = (onlyDown ? down : ups).filter(u => !filterPool || u.poolId === filterPool)
  const poolName = (id: string) => pools.data?.find((p) => p.id === id)?.name ?? id
  const state = (u: UpstreamStatus) => u.draining ? <Status of="draining" /> : !u.checked ? <Status of="notChecked" title="Nothing checks this server, so Wabby does not know." /> : u.healthy ? <Status of="up">Healthy</Status> : <Status of="down" title={u.lastError} />
  return (
    <>
      <PageHeader title="Health checks" description="The engine and every server behind it, refreshed every few seconds." />
      {engine.data && !engine.data.online ? <div className="mb-6"><Notice tone="bad" title="The engine is not reachable">{engine.data.message}</Notice></div> : null}
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        <Metric label="Engine" icon={Cpu} value={st ? 'Online' : engine.isLoading ? '—' : 'Offline'} tone={st ? 'ok' : engine.isLoading ? undefined : 'bad'} hint={st ? `Running for ${duration((Date.now() - new Date(st.startedAt).getTime()) / 1000)}` : undefined} />
        <Metric label="Healthy upstreams" icon={HeartPulse} value={st ? `${healthy} / ${ups.length}` : '—'} tone={down.length ? 'bad' : undefined} />
        <Metric label="Open connections" icon={Cable} value={st ? fmtNum(st.activeConns) : '—'} hint={st ? `${fmtNum(st.inFlight)} requests in progress` : undefined} />
        <Metric label="Memory" icon={MemoryStick} value={st ? fmtBytes(st.memoryBytes) : '—'} hint={st ? `${fmtNum(st.goroutines)} tasks` : undefined} />
      </div>
      <Card title="Upstream servers" icon={HeartPulse} actions={<div className="flex items-center gap-4">
        {filterPool || onlyDown ? <Button small onClick={() => setParams({})}>Clear {filterPool ? poolName(filterPool) : 'down servers'} filter</Button> :
          !!down.length && <Button small onClick={() => setParams({state:'down'})}>Show {down.length} down</Button>}
        <Link className="inline-flex items-center gap-1 text-[13px] font-medium text-primary-ink hover:underline" to="/pools">Upstreams <ArrowRight size={14} aria-hidden /></Link>
      </div>} pad={false} className="mt-5">
        <Load q={engine}>
          {() => (
            <DataTable<UpstreamStatus>
              rows={visible}
              onRowClick={setSelected}
              searchHint="Search pool or server address"
              search={u => [poolName(u.poolId),u.url,u.lastError].join(' ')}
              filters={{ 'All states': u => u.draining ? 'Draining' : !u.checked ? 'Not checked' : u.healthy ? 'Healthy' : 'Down', 'All pools': u => poolName(u.poolId) }}
              rowKey={(u) => u.poolId + u.upstreamId}
              empty={filterPool || onlyDown ? <p className="p-6 text-center text-muted">No servers match this view.</p> : <EmptyState icon={HeartPulse} title="No upstream servers">They appear here once a reverse proxy is published.</EmptyState>}
              columns={[
                { key: 'pool', header: 'Server', sort: (u) => poolName(u.poolId) + ' ' + u.url, cell: (u) => (
                  <span className="flex items-center gap-3">
                    <span className="w-tile-icon"><Server size={17} aria-hidden /></span>
                    <span className="min-w-0">
                      <span className="block font-semibold">{poolName(u.poolId)}</span>
                      <span className="w-hint block [overflow-wrap:anywhere]">{u.url}{u.backup ? ' (backup)' : ''}</span>
                    </span>
                  </span>
                ) },
                { key: 'state', header: 'State', sort: (u) => (u.healthy ? 1 : 0), cell: (u) => <>{state(u)}<span className="mt-0.5 hidden text-[13px] text-muted @min-[620px]/list:block" title={utc(u.lastChange)}>since {ago(u.lastChange)}</span></> },
                { key: 'hist', header: 'Recent checks', cell: (u) => (u.checked ? <HealthDots history={u.history} /> : <span className="text-[13px] text-muted">Checks are off</span>), hideBelow: 'md' },
                { key: 'last', header: 'Last check', cell: (u) => (u.checked ? <span title={utc(u.lastCheck)}><span className="block font-medium tnum">{fmtMs(u.latencyMs)}</span><span className="block text-[13px] text-muted">{ago(u.lastCheck)}</span></span> : '—'), hideBelow: 'lg' },
                { key: 'req', header: 'Requests', align: 'right', sort: u => u.requests, cell: (u) => <span><span className="block font-medium">{fmtNum(u.requests)}</span>{u.failures ? <span className="block text-[13px] text-bad">{fmtNum(u.failures)} failed</span> : null}</span>, hideBelow: 'lg' },
                { key: 'more', header: '', align: 'right', cell: u => <Button small onClick={() => setSelected(u)}>Details</Button> },
              ]}
            />
          )}
        </Load>
      </Card>
      {st ? (
        <div className="mt-5 grid items-start gap-5 xl:grid-cols-[minmax(300px,2fr)_5fr]">
          <Card title="Listeners" icon={Plug} pad={false}>
            <ul className="w-rows">
              {st.listeners.map((l) => (
                <li key={l.name}>
                  <span className="w-tile-icon">{l.name.startsWith('https') ? <Lock size={17} aria-hidden /> : <Globe size={17} aria-hidden />}</span>
                  <div className="min-w-0 flex-1">
                    <div className="font-semibold">{l.name}</div>
                    <div className="w-hint [overflow-wrap:anywhere]">{l.address}</div>
                    {l.error ? <div className="text-[13px] text-bad [overflow-wrap:anywhere]">{l.error}</div> : null}
                  </div>
                  {l.error ? <Status of="failed" title={l.error} /> : <Status of="listening" />}
                </li>
              ))}
            </ul>
          </Card>
          <Card title="Engine details" icon={Info}>
            <Facts className="grid-cols-2 lg:grid-cols-4" items={[
              { label: 'Version', value: st.version },
              { label: 'Configuration', value: `${st.revision || 'none'}, applied ${ago(st.appliedAt)}` },
              { label: 'Websites served', value: fmtNum(st.sites) },
              { label: 'Certificates loaded', value: fmtNum(st.certificates.length) },
              { label: 'Started', value: fmtDate(st.startedAt) },
              { label: 'HTTP/3', value: st.http3 ? 'On' : 'Off' },
              { label: 'Country database', value: st.geoipLoaded ? 'Loaded' : 'Not loaded' },
              { label: 'Log lines dropped', value: st.droppedLogs ? `${fmtNum(st.droppedLogs)} (the log writer could not keep up)` : 'None' },
              { label: 'Last good configuration', value: st.lastGoodSaved ? 'Saved; used if the engine restarts while the console is away' : 'Not saved yet', wide: true },
              { label: 'Folders it may serve', value: st.siteRoots.join(', '), wide: true },
            ]} />
          </Card>
        </div>
      ) : null}
      <Dialog drawer icon={Server} open={!!selected} onClose={() => setSelected(null)} title="Server details" description={current ? poolName(current.poolId) : undefined}>
        {current ? <div className="space-y-5">
          <div className="rounded-card border border-line p-4">
            <p className="mb-3 text-[16px] font-semibold break-all">{current.url}</p>
            <div className="flex flex-wrap items-center gap-x-5 gap-y-2">{state(current)}{current.checked ? <HealthDots history={current.history} /> : null}</div>
          </div>
          {current.lastError && <Notice tone="warn" title="Last problem"><span className="break-words">{current.lastError}</span></Notice>}
          <Facts className="grid-cols-2" items={[
            { label: 'Requests', value: fmtNum(current.requests) }, { label: 'Failures', value: fmtNum(current.failures) },
            { label: 'Active', value: fmtNum(current.active) }, { label: 'Response time', value: current.checked ? fmtMs(current.latencyMs) : '—' },
            { label: 'Last check', value: current.checked ? fmtDate(current.lastCheck) : 'No checks yet' }, { label: 'Server', value: current.backup ? 'Backup' : 'Primary' },
          ]} />
          <Link to="/pools" className="inline-flex items-center gap-1.5 font-medium text-primary-ink hover:underline">View upstream pools <ArrowRight size={15} aria-hidden /></Link>
        </div> : <p>This server is no longer available.</p>}
      </Dialog>
    </>
  )
}
