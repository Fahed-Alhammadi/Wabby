import { useState } from 'react'
import { CornerUpRight, Pencil, Plus, Trash2 } from 'lucide-react'
import type { Redirect, Res } from '../api'
import { useAuth, useList } from '../data'
import { CertFields } from '../certs'
import { DeleteDialog, EditDialog, redirectCodes } from '../parts'
import { Badge, Button, Card, Code, DataTable, EmptyState, ListField, Load, PageHeader, RowMenu, SelectField, TextField, Toggle } from '../ui'

const blank: Redirect = { name: '', enabled: true, domains: [], to: '', code: 301, preservePath: true, preserveQuery: true, tls: false, certMode: 'auto', acmeChallenge: 'http-01', keyType: 'ec256', dnsProviderId: '' }

export default function Redirects() {
  const { canWrite } = useAuth()
  const list = useList<Redirect>('redirects')
  const [edit, setEdit] = useState<Res<Redirect> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<Redirect> | null>(null)
  return (
    <>
      <PageHeader title="Redirects" description="Send whole domains somewhere else, for example an old domain to the new one, or the bare domain to www." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New redirect</Button> : undefined} />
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
                { key: 'from', header: 'From', sort: (r) => r.data.domains[0] ?? '', cell: (r) => <span className="font-mono text-[13px]">{r.data.domains.join(', ')}</span> },
                { key: 'to', header: 'To', cell: (r) => <span className="font-mono text-[13px]">{r.data.to}</span> },
                { key: 'code', header: 'Kind', sort: r => r.data.code, cell: (r) => redirectCodes.find((c) => c.value === String(r.data.code))?.label ?? r.data.code, hideBelow: 'md' },
                { key: 'tls', header: 'HTTPS', cell: (r) => (r.data.tls ? <Badge tone="ok">On</Badge> : <Badge tone="muted">HTTP only</Badge>), hideBelow: 'md' },
                { key: 'state', header: 'State', cell: (r) => (r.data.enabled ? <Badge tone="ok">Enabled</Badge> : <Badge tone="muted">Disabled</Badge>) },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="redirects" item={edit} blank={blank} noun="redirect" onClose={() => setEdit(null)} width={680}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} autoFocus />
            <ListField label="Domains to redirect" name="domains" value={v.domains} onChange={(x) => set({ domains: x })} placeholder="old.example.com" />
            <TextField label="Send visitors to" name="to" value={v.to} onChange={(x) => set({ to: x })} placeholder="https://www.example.com" mono />
            <SelectField label="Kind" value={String(v.code)} onChange={(x) => set({ code: Number(x) })} options={redirectCodes} hint="Permanent redirects are remembered by browsers; use temporary while testing." />
            <Toggle label="Keep the path" hint="/about on the old domain goes to /about on the new one." checked={v.preservePath} onChange={(x) => set({ preservePath: x })} />
            <Toggle label="Keep the query string" checked={v.preserveQuery} onChange={(x) => set({ preserveQuery: x })} />
            <div className="grid gap-2 rounded-input border border-line bg-bg p-4 text-[13px] break-all">
              <b className="text-muted">Redirect preview · {v.code}</b><Code>http{v.tls ? 's' : ''}://{v.domains[0] || 'old.example.com'}/page?x=1</Code> <span className="text-primary-ink">↓ Destination</span> <Code>{(v.to || 'https://www.example.com').replace(/\/$/, '')}{v.preservePath ? '/page' : ''}{v.preserveQuery ? '?x=1' : ''}</Code>
            </div>
            <Toggle label="Also answer over HTTPS" hint="Needed when visitors may type https:// for the old domain. Wabby then needs a certificate for it." checked={v.tls} onChange={(x) => set({ tls: x })} />
            {v.tls ? <CertFields certMode={v.certMode} acmeChallenge={v.acmeChallenge} dnsProviderId={v.dnsProviderId} keyType={v.keyType} domains={v.domains} onChange={(p) => set(p)} /> : null}
            <Toggle label="Enabled" checked={v.enabled} onChange={(x) => set({ enabled: x })} />
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="redirects" item={remove} noun="redirect" onClose={() => setRemove(null)} />
    </>
  )
}
