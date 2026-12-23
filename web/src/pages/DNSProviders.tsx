import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { BadgeCheck, CloudCog, FileKey2, ListChecks, Pencil, Plus, Trash2 } from 'lucide-react'
import { get } from '../api'
import type { Certificate, DNSProvider, DNSProviderType, Res } from '../api'
import { DnsProviderDialog, ProviderMark, useProviderTypes } from '../certs'
import { useAuth, useList } from '../data'
import { RequestPath } from '../flow'
import { ago, fmtDate } from '../lib'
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
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const uses = (id: string) => certs.data?.filter((c) => c.dnsProviderId === id && c.challenge === 'dns-01').length ?? 0
  const typeOf = (id: string) => types.data?.find((t) => t.id === id)
  const [edit, setEdit] = useState<Res<DNSProvider> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<DNSProvider> | null>(null)
  return (
    <>
      <PageHeader title="DNS providers" description="Let Wabby prove that a domain is yours by adding a DNS record. Needed for wildcard certificates, and for domains the internet cannot reach." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add provider</Button> : undefined} />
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
              empty={<><EmptyState icon={CloudCog} title="No DNS provider" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add provider</Button> : undefined}>Only needed for wildcards, and for servers the internet cannot reach. You can also add one while you request a certificate.</EmptyState>
                <div className="px-5 pb-5"><RequestPath label="How the DNS method works" stops={[
                  { key: 'ask', icon: FileKey2, tone: 'slate', label: 'Wabby asks for a', value: 'Certificate', on: true },
                  { key: 'record', icon: CloudCog, tone: 'cyan', label: 'Adds a record at', value: 'Your DNS provider', on: true },
                  { key: 'check', icon: ListChecks, tone: 'blue', label: 'It is checked by', value: "Let's Encrypt", on: true },
                  { key: 'done', icon: BadgeCheck, tone: 'green', label: 'And issued as', value: 'Valid certificate', on: true },
                ]} /></div></>}
              columns={[
                { key: 'name', header: 'Name', sort: r => r.name, cell: (r) => { const label = typeOf(r.data.type)?.label ?? r.data.type; return <span className="flex items-center gap-3"><ProviderMark type={r.data.type} label={label} /><span className="min-w-0"><span className="block font-semibold">{r.name}</span>{r.name === label ? null : <span className="w-hint block">{label}</span>}</span></span> } },
                { key: 'use', header: 'Used for', sort: r => uses(r.id), cell: (r) => { const n = uses(r.id); return n ? `${n} ${n === 1 ? 'certificate' : 'certificates'}` : <span className="text-muted">No certificate yet</span> }, hideBelow: 'md' },
                { key: 'token', header: 'Credentials', cell: (r) => (stored(r.data, typeOf(r.data.type)) ? <Status of="stored" /> : <Status of="missing" />) },
                { key: 'upd', header: 'Changed', sort: r => r.updatedAt, cell: (r) => <span title={fmtDate(r.updatedAt)}>{ago(r.updatedAt)}</span>, hideBelow: 'md' },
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
