import { useState } from 'react'
import type { ReactNode } from 'react'
import { ArrowDown, ArrowRight, CornerUpRight, Lock, Pencil, Plus, Trash2 } from 'lucide-react'
import type { Redirect, Res } from '../api'
import { useAuth, useList } from '../data'
import { CertFields, Tile } from '../certs'
import { DeleteDialog, EditDialog, redirectCodes } from '../parts'
import { Badge, Button, Card, DataTable, EmptyState, ListField, Load, PageHeader, RowMenu, SelectField, TextField, Toggle } from '../ui'
import { Status } from '../status'

const blank: Redirect = { name: '', enabled: true, domains: [], to: '', code: 301, preservePath: true, preserveQuery: true, tls: false, certMode: 'auto', acmeChallenge: 'http-01', keyType: 'ec256', dnsProviderId: '' }

const keeps = (r: Redirect) => (r.preservePath && r.preserveQuery ? 'Keeps the path and the query' : r.preservePath ? 'Keeps the path' : r.preserveQuery ? 'Keeps the query' : 'Always to this address')

/** What one request becomes, with an example path. The parts that are carried over stand out. */
function Preview({ v }: { v: Redirect }) {
  const kept = (on: boolean, text: string) => (on ? <b className="font-semibold text-primary-ink">{text}</b> : null)
  const row = (label: string, address: ReactNode) => (
    <div className="min-w-0 px-3 py-1.5">
      <div className="text-[12px] text-muted">{label}</div>
      <div className="font-data font-medium break-all">{address}</div>
    </div>
  )
  return (
    <div className="w-stage" role="group" aria-label="Redirect preview">
      {row('Someone opens', <>http{v.tls ? 's' : ''}://{v.domains[0] || 'old.example.com'}{v.preservePath ? kept(true, '/page') : <span className="text-muted">/page</span>}{v.preserveQuery ? kept(true, '?x=1') : <span className="text-muted">?x=1</span>}</>)}
      <div className="flex items-center gap-2 py-1.5 pl-3 text-[12.5px] text-muted"><ArrowDown size={16} className="text-primary-ink" aria-hidden />Answered with {v.code}</div>
      {row('And lands on', <>{(v.to || 'https://www.example.com').replace(/\/$/, '')}{kept(v.preservePath, '/page')}{kept(v.preserveQuery, '?x=1')}</>)}
    </div>
  )
}

export default function Redirects() {
  const { canWrite } = useAuth()
  const list = useList<Redirect>('redirects')
  const [edit, setEdit] = useState<Res<Redirect> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Redirect> | null>(null)
  return (
    <>
      <PageHeader title="Redirects" description="Send a whole domain somewhere else, such as an old name to the new one." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New redirect</Button> : undefined} />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<Redirect>>
              rows={rows}
              searchHint="Search name, domain or destination"
              filters={{ 'All codes': r => String(r.data.code), 'All states': r => r.data.enabled ? 'Enabled' : 'Disabled', 'All connections': r => r.data.tls ? 'HTTPS' : 'HTTP only' }}
              rowKey={(r) => r.id}
              search={(r) => r.name + ' ' + r.data.domains.join(' ') + ' ' + r.data.to}
              onRowClick={canWrite ? setEdit : undefined}
              empty={<EmptyState icon={CornerUpRight} title="No redirects yet" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New redirect</Button> : undefined} />}
              columns={[
                { key: 'from', header: 'From', sort: (r) => r.data.domains[0] ?? '', cell: (r) => (
                  <span className="flex items-center gap-3">
                    <Tile icon={CornerUpRight} tone={r.data.enabled ? 'amber' : 'slate'} />
                    <span className="min-w-0">
                      <span className="font-data block font-semibold" title={r.data.domains.join(', ')}>{r.data.domains[0]}{r.data.domains.length > 1 ? <span className="font-normal text-muted"> +{r.data.domains.length - 1}</span> : null}</span>
                      <span className="w-hint block">{r.name}{r.data.enabled ? null : <span className="@min-[620px]/list:hidden"> (disabled)</span>}</span>
                      <span className="font-data mt-1 flex items-center gap-1.5 text-[13px] break-all @min-[620px]/list:hidden"><ArrowRight size={14} className="shrink-0 text-muted" aria-hidden />{r.data.to}</span>
                    </span>
                  </span>
                ) },
                { key: 'to', header: 'To', cell: (r) => (
                  <span className="flex items-center gap-4">
                    <ArrowRight size={18} className="shrink-0 text-muted" aria-hidden />
                    <span className="min-w-0">
                      <span className="font-data block font-semibold break-all">{r.data.to}</span>
                      <span className="w-hint block">{keeps(r.data)}</span>
                    </span>
                  </span>
                ), hideBelow: 'md' },
                { key: 'code', header: 'Kind', sort: r => r.data.code, cell: (r) => { const label = redirectCodes.find((c) => c.value === String(r.data.code))?.label.replace(/^\d+ /, ''); return <span className="inline-flex items-center gap-2 whitespace-nowrap"><Badge icon={false}>{r.data.code}</Badge>{label}</span> }, hideBelow: 'lg' },
                { key: 'tls', header: 'HTTPS', cell: (r) => <Status of={r.data.tls ? 'https' : 'httpOnly'} />, hideBelow: 'lg' },
                { key: 'state', header: 'State', cell: (r) => <Status of={r.data.enabled ? 'enabled' : 'disabled'} />, hideBelow: 'md' },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="redirects" item={edit} blank={blank} noun="redirect" icon={CornerUpRight} onClose={() => setEdit(null)} width={680}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" hint="Shown in the console only." value={v.name} onChange={(x) => set({ name: x })} autoFocus />
            <ListField label="Domains to redirect" name="domains" value={v.domains} onChange={(x) => set({ domains: x })} placeholder="old.example.com" />
            <TextField label="Send visitors to" name="to" value={v.to} onChange={(x) => set({ to: x })} placeholder="https://www.example.com" mono />
            <Preview v={v} />
            <SelectField label="Kind" value={String(v.code)} onChange={(x) => set({ code: Number(x) })} options={redirectCodes} hint="Browsers remember a permanent redirect. Use temporary while testing." />
            <div className="divide-y divide-line rounded-card border border-line [&>*]:px-4 [&>*]:py-3.5">
              <Toggle label="Keep the path" hint="/about on the old domain goes to /about on the new one." checked={v.preservePath} onChange={(x) => set({ preservePath: x })} />
              <Toggle label="Keep the query string" hint="The part after the question mark, such as ?x=1." checked={v.preserveQuery} onChange={(x) => set({ preserveQuery: x })} />
              <Toggle label="Enabled" checked={v.enabled} onChange={(x) => set({ enabled: x })} />
            </div>
            <section className="space-y-5 rounded-card border border-line p-4">
              <div className="flex gap-3.5">
                <Tile icon={Lock} tone={v.tls ? 'green' : 'slate'} />
                <Toggle className="min-w-0 flex-1" label="Also answer over HTTPS" hint="Needed when visitors open the old domain with https://. Wabby then needs a certificate for it." checked={v.tls} onChange={(x) => set({ tls: x })} />
              </div>
              {v.tls ? <CertFields certMode={v.certMode} acmeChallenge={v.acmeChallenge} dnsProviderId={v.dnsProviderId} keyType={v.keyType} domains={v.domains} onChange={(p) => set(p)} /> : null}
            </section>
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="redirects" item={remove} noun="redirect" onClose={() => setRemove(null)} />
    </>
  )
}
