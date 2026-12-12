import { useState } from 'react'
import { CloudCog, Pencil, Plus, Trash2 } from 'lucide-react'
import type { DNSProvider, Res } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate } from '../lib'
import { DeleteDialog, EditDialog } from '../parts'
import { Badge, Button, Card, DataTable, EmptyState, Load, Notice, PageHeader, RowMenu, SecretField, SelectField, TextField } from '../ui'

export default function DNSProviders() {
  const { canWrite } = useAuth()
  const list = useList<DNSProvider>('dns-providers')
  const [edit, setEdit] = useState<Res<DNSProvider> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<DNSProvider> | null>(null)
  return (
    <>
      <PageHeader title="DNS providers" description="Needed for wildcard certificates, and for domains that cannot be reached from the internet: Wabby proves ownership by adding a DNS record." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add provider</Button> : undefined} />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<DNSProvider>>
              rows={rows}
              rowKey={(r) => r.id}
              empty={<EmptyState icon={CloudCog} title="No DNS provider" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add provider</Button> : undefined}>Only needed for the DNS method. Certificates for ordinary public domains work without one.</EmptyState>}
              columns={[
                { key: 'name', header: 'Name', cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'type', header: 'Provider', cell: () => 'Cloudflare' },
                { key: 'token', header: 'Token', cell: (r) => (r.data.tokenSet ? <Badge tone="ok">Stored</Badge> : <Badge tone="warn">Missing</Badge>) },
                { key: 'upd', header: 'Changed', cell: (r) => fmtDate(r.updatedAt), hideBelow: 'md' },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit or replace token', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="dns-providers" item={edit} blank={{ name: '', type: 'cloudflare', token: '' }} noun="DNS provider" onClose={() => setEdit(null)}>
        {(v, set, isNew) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} placeholder="Cloudflare" autoFocus />
            <SelectField label="Provider" value={v.type} onChange={(x) => set({ type: x })} options={[{ value: 'cloudflare', label: 'Cloudflare' }]} hint="Cloudflare is the only provider in this version." />
            <SecretField label="API token" name="token" isSet={!isNew && (v as any).tokenSet} value={v.token} onChange={(x) => set({ token: x })} />
            <Notice tone="info" title="Give the token as little access as possible">In Cloudflare, create a token with the “Edit zone DNS” template, limited to the zones Wabby needs. The token is stored encrypted and is tested the first time a certificate is requested with it.</Notice>
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="dns-providers" item={remove} noun="DNS provider" onClose={() => setRemove(null)}>Certificates that renew through this provider will fail to renew.</DeleteDialog>
    </>
  )
}
