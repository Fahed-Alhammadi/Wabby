import { useState } from 'react'
import { CloudCog, Pencil, Plus, Trash2 } from 'lucide-react'
import type { DNSProvider, DNSProviderType, Res } from '../api'
import { DnsProviderDialog, useProviderTypes } from '../certs'
import { useAuth, useList } from '../data'
import { fmtDate } from '../lib'
import { DeleteDialog } from '../parts'
import { Button, Card, DataTable, EmptyState, Load, PageHeader, RowMenu } from '../ui'
import { Status } from '../status'

// stored says whether every secret the type needs is saved for this provider.
function stored(p: DNSProvider, t: DNSProviderType | undefined) {
  if (!t) return !!p.tokenSet
  return t.fields.filter((f) => f.secret && !f.optional).every((f) => (f.key === 'token' ? p.tokenSet : p.credentials?.[f.key + 'Set']))
}

export default function DNSProviders() {
  const { canWrite } = useAuth()
  const list = useList<DNSProvider>('dns-providers')
  const types = useProviderTypes()
  const typeOf = (id: string) => types.data?.find((t) => t.id === id)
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
              searchHint="Search name or provider"
              search={r => r.name + ' ' + (typeOf(r.data.type)?.label ?? r.data.type)}
              filters={{ 'All providers': r => typeOf(r.data.type)?.label ?? r.data.type, 'All credentials': r => stored(r.data,typeOf(r.data.type)) ? 'Stored' : 'Missing' }}
              rowKey={(r) => r.id}
              onRowClick={canWrite ? setEdit : undefined}
              empty={<EmptyState icon={CloudCog} title="No DNS provider" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add provider</Button> : undefined}>Only needed for the DNS method. Certificates for ordinary public domains work without one. You can also add one while you request a certificate.</EmptyState>}
              columns={[
                { key: 'name', header: 'Name', sort: r => r.name, cell: (r) => <span className="flex items-center gap-2.5 font-medium"><CloudCog size={16} className="text-muted" aria-hidden />{r.name}</span> },
                { key: 'type', header: 'Provider', cell: (r) => typeOf(r.data.type)?.label ?? r.data.type },
                { key: 'token', header: 'Credentials', cell: (r) => (stored(r.data, typeOf(r.data.type)) ? <Status of="stored" /> : <Status of="missing" />) },
                { key: 'upd', header: 'Changed', sort: r => r.updatedAt, cell: (r) => fmtDate(r.updatedAt), hideBelow: 'md' },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit or replace credentials', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <DnsProviderDialog item={edit} onClose={() => setEdit(null)} />
      <DeleteDialog kind="dns-providers" item={remove} noun="DNS provider" onClose={() => setRemove(null)}>Certificates that renew through this provider will fail to renew.</DeleteDialog>
    </>
  )
}
