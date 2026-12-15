import { useState } from 'react'
import { ArrowLeftRight, Pencil, Plus, Trash2, X } from 'lucide-react'
import type { Res, Stream } from '../api'
import { useAuth, useEngine, useList } from '../data'
import { DeleteDialog, EditDialog } from '../parts'
import { Button, Card, DataTable, EmptyState, IconButton, ListField, Load, Notice, NumberField, PageHeader, RowMenu, Segmented, SelectField, TextField, Toggle } from '../ui'
import { Status } from '../status'

const blank: Stream = { name: '', enabled: true, protocol: 'tcp', listen: ':', upstreams: [], sniRoutes: [], proxyProtocol: '', idleTimeoutSec: 0, maxConnections: 0, allowCidrs: [] }

export default function Streams() {
  const { canWrite } = useAuth()
  const list = useList<Stream>('streams')
  const engine = useEngine()
  const [edit, setEdit] = useState<Res<Stream> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Stream> | null>(null)
  const listener = (id: string) => engine.data?.status?.listeners.find((l) => l.name === 'stream:' + id)
  return (
    <>
      <PageHeader title="TCP / UDP" description="Pass raw connections through to another server: databases, game servers, mail, or TLS traffic that must stay encrypted end to end." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New stream</Button> : undefined} />
      <div className="mb-4"><Notice tone="info" title="The port must also be opened in docker-compose.yaml">Add a line such as <code className="font-mono">"5432:5432"</code> under the engine's ports and start Wabby again. Streams skip the web firewall: only the allowed-addresses list protects them.</Notice></div>
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<Stream>>
              rows={rows}
              searchHint="Search stream, port or server"
              search={r => [r.name,r.data.listen,r.data.protocol,...r.data.upstreams].join(' ')}
              filters={{ 'All protocols': r => r.data.protocol.toUpperCase(), 'All states': r => !r.data.enabled ? 'Disabled' : listener(r.id)?.error ? 'Cannot listen' : listener(r.id) ? 'Listening' : 'Not published' }}
              rowKey={(r) => r.id}
              onRowClick={canWrite ? setEdit : undefined}
              empty={<EmptyState icon={ArrowLeftRight} title="No streams" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New stream</Button> : undefined}>Most installations never need one. Websites and reverse proxies are set up under Websites.</EmptyState>}
              columns={[
                { key: 'name', header: 'Stream', sort: r => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'listen', header: 'Listens on', sort: r => r.data.listen, cell: (r) => <span className="font-mono text-[13px]">{r.data.protocol.toUpperCase()} {r.data.listen}</span> },
                { key: 'to', header: 'Passes to', cell: (r) => <span className="font-mono text-[13px]">{r.data.upstreams.join(', ') || '—'}{r.data.sniRoutes?.length ? <span className="text-muted"> +{r.data.sniRoutes.length} by server name</span> : null}</span> },
                { key: 'state', header: 'State', cell: (r) => { const l = listener(r.id); return <Status of={!r.data.enabled ? 'disabled' : l?.error ? 'failed' : l ? 'listening' : 'notPublished'} title={l?.error}>{!r.data.enabled ? undefined : l?.error ? 'Cannot listen' : undefined}</Status> } },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="streams" item={edit} blank={blank} noun="stream" onClose={() => setEdit(null)} width={680}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} autoFocus />
            <div className="grid gap-4 sm:grid-cols-2">
              <div><div className="mb-2 text-[13px] font-medium">Protocol</div>
                <Segmented label="Protocol" value={v.protocol} onChange={protocol => set({protocol})} options={[{value:'tcp',label:'TCP'}, {value:'udp',label:'UDP'}]}/>
              </div>
              <TextField label="Listen on" name="listen" hint="A port as :5432, or address and port." value={v.listen} onChange={(x) => set({ listen: x })} mono />
            </div>
            <ListField label="Pass connections to" name="upstreams" hint="host:port, one per line. With several, each new connection goes to the next one." value={v.upstreams} onChange={(x) => set({ upstreams: x })} placeholder="192.168.1.30:5432" />
            <div className="flex flex-wrap items-center gap-3 rounded-input bg-raised p-3 text-[13px]">
              <b>{v.protocol.toUpperCase()}</b><code>{v.listen || 'Listen address'}</code>
              <span aria-hidden>→</span><span className="min-w-0 break-all">{v.upstreams.join(', ') || 'Add a destination'}</span>
            </div>
            <ListField label="Only allow these addresses" hint="Addresses or ranges such as 192.168.1.0/24. Empty allows everyone." value={v.allowCidrs} onChange={(x) => set({ allowCidrs: x })} rows={2} />
            {v.protocol === 'tcp' ? (
              <div>
                <div className="mb-1 text-[12px] font-medium text-muted">Choose the destination by TLS server name (optional)</div>
                <div className="space-y-2">
                  {(v.sniRoutes ?? []).map((s, i) => (
                    <div key={i} className="flex gap-2">
                      <input aria-label="Server name" placeholder="db.example.com" value={s.serverName} onChange={(e) => set({ sniRoutes: v.sniRoutes!.map((x, j) => (j === i ? { ...x, serverName: e.target.value } : x)) })} className="h-9 w-2/5 rounded-input border border-line bg-bg px-2.5 font-mono text-[13px]" />
                      <input aria-label="Destination" placeholder="10.0.0.5:5432" value={s.upstreams.join(', ')} onChange={(e) => set({ sniRoutes: v.sniRoutes!.map((x, j) => (j === i ? { ...x, upstreams: e.target.value.split(/[\s,]+/).filter(Boolean) } : x)) })} className="h-9 flex-1 rounded-input border border-line bg-bg px-2.5 font-mono text-[13px]" />
                      <IconButton icon={X} label="Remove" onClick={() => set({ sniRoutes: v.sniRoutes!.filter((_, j) => j !== i) })} />
                    </div>
                  ))}
                  <Button small icon={Plus} onClick={() => set({ sniRoutes: [...(v.sniRoutes ?? []), { serverName: '', upstreams: [] }] })}>Add server name</Button>
                </div>
                <p className="mt-1 text-[12px] text-muted">The connection stays encrypted; Wabby only reads the name the client asks for. Connections with another name go to the list above.</p>
              </div>
            ) : null}
            <div className="grid gap-4 sm:grid-cols-3">
              {v.protocol === 'tcp' ? <SelectField label="PROXY protocol to the server" hint="Tells the server the visitor's real address. The server must expect it." value={v.proxyProtocol ?? ''} onChange={(x) => set({ proxyProtocol: x })} options={[{ value: '', label: 'Off' }, { value: 'v1', label: 'Version 1' }, { value: 'v2', label: 'Version 2' }]} /> : null}
              <NumberField label="Close idle after" suffix="s" min={0} hint="0 uses the default." value={v.idleTimeoutSec ?? 0} onChange={(x) => set({ idleTimeoutSec: x })} />
              <NumberField label="Most connections" min={0} hint="0 means no limit." value={v.maxConnections ?? 0} onChange={(x) => set({ maxConnections: x })} />
            </div>
            <Toggle label="Enabled" checked={v.enabled} onChange={(x) => set({ enabled: x })} />
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="streams" item={remove} noun="stream" onClose={() => setRemove(null)} />
    </>
  )
}
