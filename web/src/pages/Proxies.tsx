import { Link, useNavigate } from 'react-router-dom'
import { ArrowRight, Lock, LockOpen, Plus, Waypoints } from 'lucide-react'
import type { Pool, Site } from '../api'
import { useAuth, useList } from '../data'
import { PoolStatus } from '../parts'
import { Card, Code, DataTable, EmptyState, LinkButton, Load, PageHeader } from '../ui'
import { Status } from '../status'

export default function Proxies() {
  const { canWrite } = useAuth()
  const navigate = useNavigate()
  const sites = useList<Site>('sites')
  const pools = useList<Pool>('pools')
  const rows = (sites.data ?? []).flatMap((s) => s.data.routes.map((r, i) => ({ s, r, i })).filter((x) => x.r.action.type === 'proxy'))
  const poolById = new Map(pools.data?.map(p => [p.id,p]))
  const add = canWrite ? <LinkButton to="/routes/new" icon={Plus} variant="primary">New reverse proxy</LinkButton> : undefined
  return (
    <>
      <PageHeader title="Reverse proxies" description="Which address leads to which app." actions={add} />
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
              empty={<EmptyState icon={Waypoints} title="No reverse proxies yet" action={add}>Put an app that runs on this server or elsewhere behind a domain, with HTTPS and protection in front.</EmptyState>}
              columns={[
                {
                  key: 'from', header: 'Incoming requests', sort: (x) => x.s.data.domains[0] ?? '',
                  cell: (x) => {
                    const https = x.s.data.tls.enabled, ink = `var(--tone-${https ? 'green' : 'slate'}-ink)`
                    const more = x.s.data.domains.length - 1
                    return (
                      <span className="flex items-center gap-3">
                        <span className="w-tile-icon" title={https ? 'HTTPS' : 'HTTP only'} style={{ color: ink, background: `color-mix(in srgb, ${ink} 13%, transparent)` }}>{https ? <Lock size={17} aria-hidden /> : <LockOpen size={17} aria-hidden />}</span>
                        <span className="min-w-0">
                          <span className="font-data block font-semibold break-all">{x.s.data.domains[0]}{x.r.match.path === '/' ? '' : x.r.match.path}{more > 0 ? <span className="font-normal text-muted" title={x.s.data.domains.slice(1).join(', ')}> +{more}</span> : null}</span>
                          <span className="w-hint block">{https ? 'HTTPS' : 'HTTP'} · <Link to={`/sites/${x.s.id}`} className="hover:text-ink hover:underline">{x.s.name}</Link></span>
                          <span className="w-hint block @min-[620px]/list:hidden">to {poolById.get(x.r.action.proxy?.poolId ?? '')?.name ?? x.r.action.proxy?.poolId}</span>
                        </span>
                      </span>
                    )
                  },
                },
                {
                  key: 'to', header: 'Goes to', hideBelow: 'md',
                  cell: (x) => {
                    const p = poolById.get(x.r.action.proxy?.poolId ?? '')
                    const urls = p?.data.upstreams.map((u) => u.url) ?? []
                    return (
                      <span className="flex items-center gap-4">
                        <ArrowRight size={16} className="shrink-0 text-muted" aria-hidden />
                        {p ? <span className="min-w-0"><span className="block font-medium">{p.name}</span><span className="w-hint block" title={urls.join(', ')}>{urls[0]?.replace(/^http:\/\//, '')}{urls.length > 1 ? ` +${urls.length - 1}` : ''}</span></span> : <Code>{x.r.action.proxy?.poolId}</Code>}
                      </span>
                    )
                  },
                },
                { key: 'health', header: 'App', cell: x => <Link title="View server checks" to={'/health?pool=' + encodeURIComponent(x.r.action.proxy?.poolId ?? '')}><PoolStatus pool={poolById.get(x.r.action.proxy?.poolId ?? '')} one="Reachable" /></Link> },
                { key: 'state', header: 'Website', cell: (x) => <Status of={x.s.data.enabled && x.s.data.maintenance?.enabled ? 'maintenance' : x.s.data.enabled ? 'enabled' : 'disabled'} />, hideBelow: 'md' },
              ]}
            />
          )}
        </Load>
      </Card>
    </>
  )
}
