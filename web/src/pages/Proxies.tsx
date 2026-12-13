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
      <PageHeader title="Reverse proxies" description="Every route that passes requests on to an app, across all websites. A route belongs to a website; open it there to change it." actions={canWrite ? <LinkButton to="/routes/new" icon={Plus} variant="primary">New reverse proxy</LinkButton> : undefined} />
      <Card pad={false}>
        <Load q={sites}>
          {() => (
            <DataTable
              rows={rows}
              rowKey={(x) => x.s.id + x.i}
              search={(x) => `${x.s.name} ${x.s.data.domains.join(' ')} ${x.r.match.path} ${pools.data?.find((p) => p.id === x.r.action.proxy?.poolId)?.name ?? ''}`}
              onRowClick={(x) => navigate(`/sites/${x.s.id}#routes`)}
              empty={<EmptyState icon={Waypoints} title="No reverse proxies yet" action={canWrite ? <LinkButton to="/routes/new" icon={Plus} variant="primary">New reverse proxy</LinkButton> : undefined}>Put an app that runs on this server or elsewhere behind a domain, with HTTPS and protection in front.</EmptyState>}
              columns={[
                { key: 'from', header: 'From', sort: (x) => x.s.data.domains[0] ?? '', cell: (x) => <span className="font-mono text-[13px]">{x.s.data.tls.enabled ? 'https' : 'http'}://{x.s.data.domains[0]}{x.r.match.path}</span> },
                { key: 'to', header: 'To', cell: (x) => { const p = pools.data?.find((q) => q.id === x.r.action.proxy?.poolId); return p ? <span>{p.name} <span className="font-mono text-[12px] text-muted">{p.data.upstreams.map((u) => u.url).join(', ')}</span></span> : <Code>{x.r.action.proxy?.poolId}</Code> } },
                { key: 'site', header: 'Website', sort: (x) => x.s.name, cell: (x) => <Link to={`/sites/${x.s.id}`} className="hover:underline">{x.s.name}</Link>, hideBelow: 'md' },
                { key: 'health', header: 'Upstream', cell: (x) => health(x.r.action.proxy?.poolId ?? '') },
                { key: 'state', header: 'State', cell: (x) => (x.s.data.enabled ? <Badge tone="ok">Enabled</Badge> : <Badge tone="muted">Disabled</Badge>), hideBelow: 'md' },
              ]}
            />
          )}
        </Load>
      </Card>
    </>
  )
}
