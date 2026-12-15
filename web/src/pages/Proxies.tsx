import { Link, useNavigate } from 'react-router-dom'
import { Plus, Waypoints } from 'lucide-react'
import type { Pool, Site } from '../api'
import { useAuth, useEngine, useList } from '../data'
import { Badge, Card, Code, DataTable, EmptyState, LinkButton, Load, PageHeader } from '../ui'

export default function Proxies() {
  const { canWrite } = useAuth()
  const navigate = useNavigate()
  const sites = useList<Site>('sites')
  const pools = useList<Pool>('pools')
  const engine = useEngine()
  const rows = (sites.data ?? []).flatMap((s) => s.data.routes.map((r, i) => ({ s, r, i })).filter((x) => x.r.action.type === 'proxy'))
  const poolById = new Map(pools.data?.map(p => [p.id,p]))
  const health = (poolId: string) => {
    const ups = engine.data?.status?.upstreams.filter((u) => u.poolId === poolId) ?? []
    if (!engine.data?.online) return <Badge tone="muted">Unknown</Badge>
    if (ups.length === 0) return <Badge tone="muted">Not published</Badge>
    if (ups.every((u) => !u.checked)) return <Badge tone="muted" title="Wabby has not checked this app (yet), so it does not know.">Not checked</Badge>
    const up = ups.filter((u) => u.healthy).length
    return up === ups.length ? <Badge tone="ok">{ups.length > 1 ? `${up} of ${ups.length} up` : 'Reachable'}</Badge> : up === 0 ? <Badge tone="bad" title={ups[0]?.lastError}>Down</Badge> : <Badge tone="warn">{up} of {ups.length} up</Badge>
  }
  return (
    <>
      <PageHeader title="Reverse proxies" description="Open a row to edit the route. Select the upstream status to inspect its servers." actions={canWrite ? <LinkButton to="/routes/new" icon={Plus} variant="primary">New reverse proxy</LinkButton> : undefined} />
      <Card pad={false}>
        <Load q={sites}>
          {() => (
            <DataTable
              rows={rows}
              searchHint="Search domain, path or app"
              filters={{ 'All websites': x => x.s.name, 'All states': x => !x.s.data.enabled ? 'Disabled' : x.s.data.maintenance?.enabled ? 'Maintenance' : 'Enabled', 'All pools': x => poolById.get(x.r.action.proxy?.poolId ?? '')?.name ?? 'Unassigned' }}
              rowKey={(x) => x.s.id + x.i}
              search={(x) => `${x.s.name} ${x.s.data.domains.join(' ')} ${x.r.match.path} ${poolById.get(x.r.action.proxy?.poolId ?? '')?.name ?? ''}`}
              onRowClick={(x) => navigate(`/sites/${x.s.id}#routes`)}
              empty={<EmptyState icon={Waypoints} title="No reverse proxies yet" action={canWrite ? <LinkButton to="/routes/new" icon={Plus} variant="primary">New reverse proxy</LinkButton> : undefined}>Put an app that runs on this server or elsewhere behind a domain, with HTTPS and protection in front.</EmptyState>}
              columns={[
                { key: 'from', header: 'Incoming requests', sort: (x) => x.s.data.domains[0] ?? '', cell: (x) => <span className="font-mono text-[13px]">{x.s.data.tls.enabled ? 'https' : 'http'}://{x.s.data.domains[0]}{x.r.match.path}</span> },
                { key: 'to', header: 'Destination pool', cell: (x) => { const p = poolById.get(x.r.action.proxy?.poolId ?? ''); return p ? <span>{p.name} <span className="block font-mono text-[12px] text-muted">{p.data.upstreams.map((u) => u.url).join(', ')}</span></span> : <Code>{x.r.action.proxy?.poolId}</Code> } },
                { key: 'site', header: 'Website', sort: (x) => x.s.name, cell: (x) => <Link to={`/sites/${x.s.id}`} className="hover:underline">{x.s.name}</Link>, hideBelow: 'md' },
                { key: 'health', header: 'Upstream', cell: x => <Link title="View server checks" to={'/health?pool=' + encodeURIComponent(x.r.action.proxy?.poolId ?? '')}>{health(x.r.action.proxy?.poolId ?? '')}</Link> },
                { key: 'state', header: 'State', cell: (x) => (x.s.data.enabled && x.s.data.maintenance?.enabled ? <Badge tone="warn">Maintenance</Badge> : x.s.data.enabled ? <Badge tone="ok">Enabled</Badge> : <Badge tone="muted">Disabled</Badge>), hideBelow: 'md' },
              ]}
            />
          )}
        </Load>
      </Card>
    </>
  )
}
