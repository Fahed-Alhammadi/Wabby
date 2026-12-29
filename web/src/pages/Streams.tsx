import { gloss } from '../CategoryIcon'
import { Fragment, useState } from 'react'
import { ArrowLeftRight, ArrowRight, Cable, DoorOpen, LockKeyhole, Pencil, Plus, Server, Trash2, UsersRound, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Res, Stream } from '../api'
import type { Tone } from '../CategoryIcon'
import { useAuth, useEngine, useList } from '../data'
import { DeleteDialog, EditDialog } from '../parts'
import { Button, Card, DataTable, Disclosure, EmptyState, Hint, IconButton, ListField, Load, Notice, NumberField, PageHeader, RowMenu, Segmented, SelectField, TextField, Toggle } from '../ui'
import { Status } from '../status'

const blank: Stream = { name: '', enabled: true, protocol: 'tcp', listen: ':', upstreams: [], sniRoutes: [], proxyProtocol: '', idleTimeoutSec: 0, maxConnections: 0, allowCidrs: [] }

const blankUDP: Stream = { ...blank, protocol: 'udp' }

const some = (list: string[] | undefined, none: string) => (!list?.length ? none : list.length === 1 ? list[0] : `${list[0]} +${list.length - 1}`)
const port = (s: Stream) => (s.listen.replace(/^:$/, '') ? `${s.protocol.toUpperCase()} ${s.listen}` : '')

/** Who connects, where Wabby listens and which server gets the connection. */
function StreamPath({ stream: s }: { stream: Stream }) {
  const stops: { icon: LucideIcon; tone: Tone; label: string; value: string; on: boolean }[] = [
    s.allowCidrs?.length ? { icon: LockKeyhole, tone: 'green', label: 'From', value: some(s.allowCidrs, ''), on: true } : { icon: UsersRound, tone: 'slate', label: 'From', value: 'Everyone', on: true },
    { icon: DoorOpen, tone: 'blue', label: 'Wabby listens on', value: port(s) || 'No port yet', on: !!port(s) },
    { icon: Server, tone: 'purple', label: 'Passes to', value: some(s.upstreams, 'No server yet'), on: s.upstreams.length > 0 },
  ]
  return (
    <div className="w-stage">
      <div role="group" aria-label="The way a connection takes" className="flex items-start justify-between gap-2 py-2">
        {stops.map((x, i) => (
          <Fragment key={x.label}>
            {i > 0 ? <ArrowRight size={16} className="mt-3.5 shrink-0 text-muted" aria-hidden /> : null}
            <div className="w-path-node min-w-0 flex-1 !flex-col !gap-2 !p-0 text-center before:!hidden" data-state={x.on ? 'on' : 'off'}>
              <span className="w-path-icon w-gloss" style={gloss(x.tone)}><x.icon size={20} aria-hidden /></span>
              <span className="w-full min-w-0">
                <span className="block text-[12.5px] text-muted">{x.label}</span>
                <span className="font-data line-clamp-2 font-semibold break-all" title={x.value}>{x.value}</span>
              </span>
            </div>
          </Fragment>
        ))}
      </div>
    </div>
  )
}

export default function Streams() {
  const { canWrite, isAdmin } = useAuth()
  // The server refuses TCP to everybody else: such a connection can carry the console's cookies.
  const mayChange = (s: Stream) => canWrite && (isAdmin || s.protocol === 'udp')
  const list = useList<Stream>('streams')
  const engine = useEngine()
  const [edit, setEdit] = useState<Res<Stream> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Stream> | null>(null)
  const listener = (id: string) => engine.data?.status?.listeners.find((l) => l.name === 'stream:' + id)
  return (
    <>
      <PageHeader title="TCP / UDP" description="Pass raw connections on to another server. For databases, game servers, mail, or TLS traffic that must stay encrypted end to end." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New stream</Button> : undefined} />
      <div className="mb-5"><Notice tone="info" title="Streams skip the web firewall">Only the list of allowed addresses protects them. Each port must also be opened in docker-compose.yaml: add a line such as <code className="font-mono text-ink">"5432:5432"</code> under ports and start Wabby again.{canWrite && !isAdmin ? ' Only an administrator can create, change or delete a TCP stream.' : ''}</Notice></div>
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<Stream>>
              rows={rows}
              searchHint="Search stream, port or server"
              search={r => [r.name,r.data.listen,r.data.protocol,...r.data.upstreams].join(' ')}
              filters={{ 'All protocols': r => r.data.protocol.toUpperCase(), 'All states': r => !r.data.enabled ? 'Disabled' : listener(r.id)?.error ? 'Cannot listen' : listener(r.id) ? 'Listening' : 'Not published' }}
              rowKey={(r) => r.id}
              onRowClick={canWrite ? (r) => { if (mayChange(r.data)) setEdit(r) } : undefined}
              empty={<EmptyState icon={ArrowLeftRight} title="No streams" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New stream</Button> : undefined}>Most installations never need one. Websites and reverse proxies are set up under Websites.</EmptyState>}
              columns={[
                { key: 'name', header: 'Stream', sort: r => r.name, cell: (r) => <span className="flex items-center gap-3"><span className="w-tile-icon" style={{ color: 'var(--tone-purple-ink)', background: 'color-mix(in srgb, var(--tone-purple-ink) 13%, transparent)' }}><Cable size={17} aria-hidden /></span><span className="min-w-0"><span className="block font-semibold">{r.name}</span><span className="w-hint font-data block">{r.data.protocol.toUpperCase()} {r.data.listen}</span><span className="w-hint font-data block @min-[620px]/list:hidden">to {some(r.data.upstreams, '—')}</span></span></span> },
                { key: 'to', header: 'Passes to', cell: (r) => <span className="flex items-center gap-4"><ArrowRight size={16} className="shrink-0 text-muted" aria-hidden /><span className="min-w-0"><span className="font-data block font-medium" title={r.data.upstreams.join(', ')}>{some(r.data.upstreams, '—')}</span>{r.data.sniRoutes?.length ? <span className="w-hint block">+{r.data.sniRoutes.length} by server name</span> : null}</span></span>, hideBelow: 'md' },
                { key: 'from', header: 'Open to', cell: (r) => <span className="font-data" title={r.data.allowCidrs?.join(', ')}>{some(r.data.allowCidrs, 'Everyone')}</span>, hideBelow: 'md' },
                { key: 'state', header: 'State', cell: (r) => { const l = listener(r.id); return <Status of={!r.data.enabled ? 'disabled' : l?.error ? 'failed' : l ? 'listening' : 'notPublished'} title={l?.error}>{!r.data.enabled ? undefined : l?.error ? 'Cannot listen' : undefined}</Status> } },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => mayChange(r.data) ? <RowMenu label={`Actions for ${r.name}`} items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="streams" item={edit} blank={isAdmin ? blank : blankUDP} noun="stream" icon={ArrowLeftRight} tone="purple" onClose={() => setEdit(null)} width={680}>
        {(v, set) => {
          const limits = [v.proxyProtocol && v.protocol === 'tcp' ? `PROXY protocol ${v.proxyProtocol}` : '', v.idleTimeoutSec ? `${v.idleTimeoutSec} s idle` : '', v.maxConnections ? `${v.maxConnections} connections` : ''].filter(Boolean).join(' · ')
          return (
          <>
            <StreamPath stream={v} />
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} placeholder="Database" autoFocus />
            <div className="grid gap-4 sm:grid-cols-[auto_1fr] sm:gap-6">
              <div><div className="field-label mb-[7px] text-[13.5px] leading-5 font-medium">Protocol</div>
                <Segmented label="Protocol" value={v.protocol} onChange={protocol => set({protocol})} options={[...(isAdmin ? [{value:'tcp' as const,label:'TCP'}] : []), {value:'udp' as const,label:'UDP'}]}/>
              </div>
              <TextField label="Listen on" name="listen" hint="A port as :5432, or address and port." value={v.listen} onChange={(x) => set({ listen: x })} mono />
            </div>
            <ListField label="Pass connections to" name="upstreams" hint="Write host:port. With several servers, each new connection goes to the next one." value={v.upstreams} onChange={(x) => set({ upstreams: x })} placeholder="192.168.1.30:5432" />
            <ListField label="Only allow these addresses" hint="Empty allows everyone. Write addresses or ranges such as 192.168.1.0/24." value={v.allowCidrs} onChange={(x) => set({ allowCidrs: x })} rows={2} />
            <Toggle label="Enabled" checked={v.enabled} onChange={(x) => set({ enabled: x })} />
            <div className="space-y-2.5">
              {v.protocol === 'tcp' ? (
                <Disclosure title="Route by TLS server name" hint={v.sniRoutes?.length ? some(v.sniRoutes.map((x) => x.serverName || 'New name'), '') : 'Optional'}>
                  <Hint>The connection stays encrypted; Wabby only reads the name the client asks for. Connections with another name go to the servers above.</Hint>
                  <div className="space-y-2">
                    {(v.sniRoutes ?? []).map((s, i) => (
                      <div key={i} className="flex items-center gap-2">
                        <input aria-label="Server name" placeholder="db.example.com" value={s.serverName} onChange={(e) => set({ sniRoutes: v.sniRoutes!.map((x, j) => (j === i ? { ...x, serverName: e.target.value } : x)) })} className="w-input h-(--w-ctl) min-w-0 flex-1 px-3" />
                        <ArrowRight size={15} className="shrink-0 text-muted" aria-hidden />
                        <input aria-label="Destination" placeholder="10.0.0.5:5432" value={s.upstreams.join(', ')} onChange={(e) => set({ sniRoutes: v.sniRoutes!.map((x, j) => (j === i ? { ...x, upstreams: e.target.value.split(/[\s,]+/).filter(Boolean) } : x)) })} className="w-input h-(--w-ctl) min-w-0 flex-1 px-3" />
                        <IconButton icon={X} label="Remove" onClick={() => set({ sniRoutes: v.sniRoutes!.filter((_, j) => j !== i) })} />
                      </div>
                    ))}
                    <Button small icon={Plus} onClick={() => set({ sniRoutes: [...(v.sniRoutes ?? []), { serverName: '', upstreams: [] }] })}>Add server name</Button>
                  </div>
                </Disclosure>
              ) : null}
              <Disclosure title={v.protocol === 'tcp' ? 'Limits and PROXY protocol' : 'Limits'} hint={limits || 'Defaults'}>
                <div className="grid gap-4 sm:grid-cols-2">
                  <NumberField label="Close idle after" suffix="s" min={0} hint="0 uses the default." value={v.idleTimeoutSec ?? 0} onChange={(x) => set({ idleTimeoutSec: x })} />
                  <NumberField label="Most connections" min={0} hint="0 means no limit." value={v.maxConnections ?? 0} onChange={(x) => set({ maxConnections: x })} />
                </div>
                {v.protocol === 'tcp' ? <SelectField label="PROXY protocol to the server" hint="Only turn this on when the server expects it. It tells the server the visitor's real address." value={v.proxyProtocol ?? ''} onChange={(x) => set({ proxyProtocol: x })} options={[{ value: '', label: 'Off' }, { value: 'v1', label: 'Version 1' }, { value: 'v2', label: 'Version 2' }]} /> : null}
              </Disclosure>
            </div>
          </>
          )
        }}
      </EditDialog>
      <DeleteDialog kind="streams" item={remove} noun="stream" onClose={() => setRemove(null)} />
    </>
  )
}
