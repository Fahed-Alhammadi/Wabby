import { Link } from 'react-router-dom'
import { useState } from 'react'
import { Globe, HeartPulse, Pencil, Plus, Server, Shuffle, Trash2 } from 'lucide-react'
import type { Pool, Res, Site } from '../api'
import { CategoryIcon } from '../CategoryIcon'
import { useAuth, useList } from '../data'
import { DeleteDialog, EditDialog, PoolFields, PoolStatus, ServerList, blankPool, useServerStates } from '../parts'
import { Button, Card, EmptyState, Load, PageHeader, RowMenu, SearchBox, Select } from '../ui'

export { HealthDots } from '../parts'

const spread: Record<string, string> = { round_robin: 'In turn', weighted: 'By weight', least_conn: 'Least busy', ip_hash: 'By visitor' }
const checks = (p: Pool) => (p.health ? `Requests ${p.health.path} every ${p.health.intervalSec} s` : p.noCheck ? 'Not checked' : 'Connects every 10 s')
const checkKind = (p: Pool) => (p.health ? 'Custom checks' : p.noCheck ? 'Checks off' : 'Default checks')
const sizeKind = (p: Pool) => (p.upstreams.length > 1 ? 'Multiple servers' : 'Single server')

export default function Pools() {
  const { canWrite } = useAuth()
  const pools = useList<Pool>('pools')
  const sites = useList<Site>('sites')
  const states = useServerStates()
  const [edit, setEdit] = useState<Res<Pool> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Pool> | null>(null)
  const [q, setQ] = useState('')
  const [check, setCheck] = useState('')
  const [size, setSize] = useState('')
  const reset = () => (setQ(''), setCheck(''), setSize(''))
  const usedBy = (id: string) => (sites.data ?? []).filter((s) => s.data.routes.some((r) => r.action.proxy?.poolId === id))
  const add = canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New pool</Button> : undefined
  return (
    <>
      <PageHeader title="Upstreams" description="The apps behind your reverse proxies. A pool is one app: one or more servers that answer the same requests." actions={add} />
      <Load q={pools}>
        {(rows) => {
          if (!rows.length) return <Card><EmptyState icon={Server} title="No upstream pools yet" action={add}>The reverse proxy wizard creates one for you; create one here to share it between routes.</EmptyState></Card>
          const kinds = [...new Set(rows.map((r) => checkKind(r.data)))].sort()
          const sizes = [...new Set(rows.map((r) => sizeKind(r.data)))].sort()
          const needle = q.trim().toLowerCase()
          const shown = rows
            .filter((r) => (!check || checkKind(r.data) === check) && (!size || sizeKind(r.data) === size) && (r.name + ' ' + r.data.upstreams.map((u) => u.url).join(' ')).toLowerCase().includes(needle))
            .sort((a, b) => a.name.localeCompare(b.name))
          const filtered = !!(needle || check || size)
          return (
            <>
              <div className="mb-4 flex flex-wrap items-center gap-2">
                <SearchBox value={q} onChange={setQ} placeholder="Search pool or server address" className="w-full max-w-xs" />
                {kinds.length > 1 || check ? <Select small label="All checks" value={check} onChange={setCheck} options={[{ value: '', label: 'All checks' }, ...kinds.map((v) => ({ value: v, label: v }))]} /> : null}
                {sizes.length > 1 || size ? <Select small label="All sizes" value={size} onChange={setSize} options={[{ value: '', label: 'All sizes' }, ...sizes.map((v) => ({ value: v, label: v }))]} /> : null}
                {filtered ? <button type="button" onClick={reset} className="px-2 text-[13px] font-medium text-primary-ink hover:underline">Reset</button> : null}
                <span className="ml-auto text-[12.5px] text-muted tnum" role="status">{filtered ? `${shown.length} of ${rows.length}` : `${rows.length} ${rows.length === 1 ? 'pool' : 'pools'}`}</span>
              </div>
              {shown.length === 0 ? <Card><p className="py-6 text-center text-muted">No matching results.</p></Card> : (
                <ul className="grid gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,460px),1fr))]">
                  {shown.map((r) => {
                    const used = usedBy(r.id)
                    return (
                      <li key={r.id} className="keep-card flex min-w-0 flex-col rounded-card border border-line bg-surface shadow-card">
                        <div className="flex items-center gap-3.5 px-5 pt-5 pb-4">
                          <CategoryIcon icon={Server} variant="metric" />
                          <div className="min-w-0 flex-1">
                            <h2 className="truncate text-[16px] leading-6 font-semibold">{canWrite ? <button type="button" className="max-w-full truncate text-left hover:underline" onClick={() => setEdit(r)}>{r.name}</button> : r.name}</h2>
                            <p className="w-hint">{r.data.upstreams.length === 1 ? '1 server' : `${r.data.upstreams.length} servers`}</p>
                          </div>
                          <Link title="View server checks" className="rounded-input" to={'/health?pool=' + encodeURIComponent(r.id)}><PoolStatus pool={r} /></Link>
                          {canWrite ? <RowMenu label={`Actions for ${r.name}`} items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null}
                        </div>
                        <div className="flex-1 border-t border-line px-5 py-4"><ServerList servers={states(r)} quiet={r.data.upstreams.length === 1} /></div>
                        <div className="w-hint flex flex-wrap gap-x-5 gap-y-1.5 border-t border-line px-5 py-3">
                          <span className="inline-flex items-center gap-1.5"><HeartPulse size={14} aria-hidden />{checks(r.data)}</span>
                          {r.data.upstreams.length > 1 ? <span className="inline-flex items-center gap-1.5"><Shuffle size={14} aria-hidden /><span className="sr-only">Load balancing: </span>{spread[r.data.strategy]}</span> : null}
                          {sites.data ? <span className="inline-flex min-w-0 items-center gap-1.5"><Globe size={14} className="shrink-0" aria-hidden /><span className="truncate">{used.length ? used.map((s) => s.name).join(', ') : 'Not used by a website'}</span></span> : null}
                        </div>
                      </li>
                    )
                  })}
                </ul>
              )}
            </>
          )
        }}
      </Load>
      <EditDialog kind="pools" item={edit} blank={blankPool} noun="upstream pool" icon={Server} description="One app, and the servers it runs on." onClose={() => setEdit(null)} width={720}>
        {(v, set) => <PoolFields value={v} set={set} />}
      </EditDialog>
      <DeleteDialog kind="pools" item={remove} noun="upstream pool" onClose={() => setRemove(null)}>A pool that a route still uses cannot be deleted; change the route first.</DeleteDialog>
    </>
  )
}
