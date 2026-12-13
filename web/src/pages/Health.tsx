import { HeartPulse, Radio } from 'lucide-react'
import type { Pool, UpstreamStatus } from '../api'
import { useEngine, useList } from '../data'
import { ago, duration, fmtBytes, fmtDate, fmtMs, fmtNum, utc } from '../lib'
import { Badge, Card, DataTable, DefList, EmptyState, Load, Metric, Notice, PageHeader } from '../ui'
import { HealthDots } from './Pools'

export default function Health() {
  const engine = useEngine(3000)
  const pools = useList<Pool>('pools')
  const st = engine.data?.status
  const ups = st?.upstreams ?? []
  const down = ups.filter((u) => u.checked && !u.healthy)
  const poolName = (id: string) => pools.data?.find((p) => p.id === id)?.name ?? id
  const state = (u: UpstreamStatus) => u.draining ? <Badge tone="muted">Draining</Badge> : !u.checked ? <Badge tone="muted" title="Nothing checks this server, so Wabby does not know.">Not checked</Badge> : u.healthy ? <Badge tone="ok">Healthy</Badge> : <Badge tone="bad" title={u.lastError}>Down</Badge>
  return (
    <>
      <PageHeader title="Health checks" description="The engine's own state and what it knows about each upstream server, refreshed every few seconds." />
      {engine.data && !engine.data.online ? <div className="mb-4"><Notice tone="bad" title="The engine is not reachable">{engine.data.message}</Notice></div> : null}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <Metric label="Engine" icon={Radio} value={st ? 'Online' : engine.isLoading ? '—' : 'Offline'} tone={st ? 'ok' : engine.isLoading ? undefined : 'bad'} hint={st ? `Running for ${duration((Date.now() - new Date(st.startedAt).getTime()) / 1000)}` : undefined} />
        <Metric label="Upstream servers up" icon={HeartPulse} value={st ? `${ups.length - down.length} / ${ups.length}` : '—'} tone={down.length ? 'bad' : undefined} />
        <Metric label="Open connections" value={st ? fmtNum(st.activeConns) : '—'} hint={st ? `${fmtNum(st.inFlight)} requests in progress` : undefined} />
        <Metric label="Memory" value={st ? fmtBytes(st.memoryBytes) : '—'} hint={st ? `${fmtNum(st.goroutines)} tasks` : undefined} />
      </div>
      <Card title="Upstream servers" icon={HeartPulse} pad={false} className="mt-4">
        <Load q={engine}>
          {() => (
            <DataTable<UpstreamStatus>
              rows={ups}
              rowKey={(u) => u.poolId + u.upstreamId}
              empty={<EmptyState icon={HeartPulse} title="No upstream servers">They appear here once a reverse proxy is published.</EmptyState>}
              columns={[
                { key: 'pool', header: 'Pool', sort: (u) => poolName(u.poolId), cell: (u) => <span className="font-medium">{poolName(u.poolId)}</span> },
                { key: 'url', header: 'Server', cell: (u) => <span className="font-mono text-[13px]">{u.url}{u.backup ? <span className="text-muted"> (backup)</span> : null}</span> },
                { key: 'state', header: 'State', sort: (u) => (u.healthy ? 1 : 0), cell: state },
                { key: 'hist', header: 'Recent checks', cell: (u) => (u.checked ? <HealthDots history={u.history} /> : <span className="text-[12px] text-muted">Checks are off</span>), hideBelow: 'md' },
                { key: 'last', header: 'Last check', cell: (u) => (u.checked ? <span title={utc(u.lastCheck)}>{ago(u.lastCheck)} · {fmtMs(u.latencyMs)}</span> : '—'), hideBelow: 'md' },
                { key: 'since', header: 'In this state since', cell: (u) => <span title={utc(u.lastChange)}>{ago(u.lastChange)}</span>, hideBelow: 'lg' },
                { key: 'req', header: 'Requests', align: 'right', cell: (u) => <span>{fmtNum(u.requests)}{u.failures ? <span className="text-bad"> · {fmtNum(u.failures)} failed</span> : null}</span>, hideBelow: 'lg' },
                { key: 'err', header: 'Last problem', cell: (u) => (u.lastError ? <span className="text-[13px] text-muted">{u.lastError}</span> : '—'), hideBelow: 'lg' },
              ]}
            />
          )}
        </Load>
      </Card>
      {st ? (
        <div className="mt-4 grid gap-4 xl:grid-cols-2">
          <Card title="Listeners">
            <ul className="space-y-2">
              {st.listeners.map((l) => (
                <li key={l.name} className="flex flex-wrap items-center gap-2">
                  {l.error ? <Badge tone="bad">Failed</Badge> : <Badge tone="ok">Listening</Badge>}
                  <span className="font-medium">{l.name}</span>
                  <span className="font-mono text-[13px] text-muted">{l.address}</span>
                  {l.error ? <span className="text-[13px] text-bad">{l.error}</span> : null}
                </li>
              ))}
            </ul>
          </Card>
          <Card title="Engine details">
            <DefList items={[
              ['Version', st.version],
              ['Started', fmtDate(st.startedAt)],
              ['Configuration', `${st.revision || 'none'}, applied ${ago(st.appliedAt)}`],
              ['Last good configuration', st.lastGoodSaved ? 'Saved; used if the engine restarts while the console is away' : 'Not saved yet'],
              ['Websites served', fmtNum(st.sites)],
              ['Certificates loaded', fmtNum(st.certificates.length)],
              ['HTTP/3', st.http3 ? 'On' : 'Off'],
              ['Country database', st.geoipLoaded ? 'Loaded' : 'Not loaded'],
              ['Log lines dropped', st.droppedLogs ? `${fmtNum(st.droppedLogs)} (the log writer could not keep up)` : 'None'],
              ['Folders it may serve', <span className="font-mono text-[13px]">{st.siteRoots.join(', ')}</span>],
            ]} />
          </Card>
        </div>
      ) : null}
    </>
  )
}
