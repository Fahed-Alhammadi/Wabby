import { Link } from 'react-router-dom'
import { useState } from 'react'
import { Pencil, Plus, Server, Trash2 } from 'lucide-react'
import type { Pool, Res } from '../api'
import { useAuth, useEngine, useList } from '../data'
import { DeleteDialog, EditDialog, PoolFields, blankPool } from '../parts'
import { Badge, Button, Card, DataTable, EmptyState, Load, PageHeader, RowMenu } from '../ui'

export function HealthDots({ history }: { history?: boolean[] }) {
  if (!history?.length) return null
  return (
    <span className="inline-flex items-end gap-px" aria-label={`Last ${history.length} checks: ${history.filter(Boolean).length} passed`} role="img">
      {history.slice(-20).map((ok, i) => <span key={i} className={ok ? 'h-3 w-1 rounded-sm bg-ok' : 'h-3 w-1 rounded-sm bg-bad'} />)}
    </span>
  )
}

export default function Pools() {
  const { canWrite } = useAuth()
  const pools = useList<Pool>('pools')
  const engine = useEngine()
  const [edit, setEdit] = useState<Res<Pool> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Pool> | null>(null)
  const state = (p: Res<Pool>) => {
    const ups = engine.data?.status?.upstreams.filter((u) => u.poolId === p.id) ?? []
    if (!engine.data?.online) return <Badge tone="muted">Unknown</Badge>
    if (!ups.length) return <Badge tone="muted">Not published</Badge>
    if (ups.every((u) => !u.checked)) return p.data.health || !p.data.noCheck ? <Badge tone="muted">Checking</Badge> : <Badge tone="muted" title="Checks are turned off for this pool, so Wabby does not know.">Not checked</Badge>
    const up = ups.filter((u) => u.healthy).length
    return <span className="flex items-center gap-2">{up === ups.length ? <Badge tone="ok">{ups.length > 1 ? 'All up' : 'Up'}</Badge> : up === 0 ? <Badge tone="bad" title={ups[0]?.lastError}>{ups.length > 1 ? 'All down' : 'Down'}</Badge> : <Badge tone="warn">{up} of {ups.length} up</Badge>}<HealthDots history={ups[0]?.history} /></span>
  }
  return (
    <>
      <PageHeader title="Upstreams" description="A pool is one app: one or more servers that answer the same requests. Reverse proxy routes point to a pool." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New pool</Button> : undefined} />
      <Card pad={false}>
        <Load q={pools}>
          {(rows) => (
            <DataTable<Res<Pool>>
              rows={rows}
              searchHint="Search pool or server address"
              filters={{ 'All checks': r => r.data.health ? 'Custom checks' : r.data.noCheck ? 'Checks off' : 'Default checks', 'All sizes': r => r.data.upstreams.length > 1 ? 'Multiple servers' : 'Single server' }}
              rowKey={(r) => r.id}
              search={(r) => r.name + ' ' + r.data.upstreams.map((u) => u.url).join(' ')}
              onRowClick={canWrite ? setEdit : undefined}
              empty={<EmptyState icon={Server} title="No upstream pools yet" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New pool</Button> : undefined}>The reverse proxy wizard creates one for you; create one here to share it between routes.</EmptyState>}
              columns={[
                { key: 'name', header: 'Pool', sort: (r) => r.name.toLowerCase(), cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'servers', header: 'Servers', cell: (r) => <span className="font-mono text-[13px]">{r.data.upstreams.map((u) => u.url).join(', ')}</span> },
                { key: 'strategy', header: 'Load balancing', cell: (r) => (r.data.upstreams.length < 2 ? '—' : ({ round_robin: 'In turn', weighted: 'By weight', least_conn: 'Least busy', ip_hash: 'By visitor' } as Record<string, string>)[r.data.strategy]), hideBelow: 'lg' },
                { key: 'check', header: 'Checks', cell: (r) => (r.data.health ? `Every ${r.data.health.intervalSec} s on ${r.data.health.path}` : r.data.noCheck ? 'None' : 'Connection, every 10 s'), hideBelow: 'lg' },
                { key: 'state', header: 'Health', cell: r => <Link title="View server checks" to={'/health?pool=' + encodeURIComponent(r.id)}>{state(r)}</Link> },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="pools" item={edit} blank={blankPool} noun="upstream pool" onClose={() => setEdit(null)} width={720}>
        {(v, set) => <PoolFields value={v} set={set} />}
      </EditDialog>
      <DeleteDialog kind="pools" item={remove} noun="upstream pool" onClose={() => setRemove(null)}>A pool that a route still uses cannot be deleted; change the route first.</DeleteDialog>
    </>
  )
}
