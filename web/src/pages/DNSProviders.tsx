import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { CloudCog, Pencil, Plus, Trash2 } from 'lucide-react'
import { get } from '../api'
import type { DNSProvider, DNSProviderType, Res } from '../api'
import { useAuth, useList } from '../data'
import { fmtDate } from '../lib'
import { DeleteDialog, EditDialog } from '../parts'
import { Badge, Button, Card, DataTable, EmptyState, Load, Notice, PageHeader, RowMenu, SecretField, SelectField, TextField } from '../ui'

// The field "token" lives on the provider itself, every other field under "credentials".
const fieldName = (key: string) => (key === 'token' ? 'token' : 'credentials.' + key)

// stored says whether every secret the type needs is saved for this provider.
function stored(p: DNSProvider, t: DNSProviderType | undefined) {
  if (!t) return !!p.tokenSet
  return t.fields.filter((f) => f.secret && !f.optional).every((f) => (f.key === 'token' ? p.tokenSet : p.credentials?.[f.key + 'Set']))
}

export default function DNSProviders() {
  const { canWrite } = useAuth()
  const list = useList<DNSProvider>('dns-providers')
  const types = useQuery({ queryKey: ['dns-provider-types'], queryFn: () => get<DNSProviderType[]>('/dns-provider-types'), staleTime: Infinity })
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
              rowKey={(r) => r.id}
              empty={<EmptyState icon={CloudCog} title="No DNS provider" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>Add provider</Button> : undefined}>Only needed for the DNS method. Certificates for ordinary public domains work without one.</EmptyState>}
              columns={[
                { key: 'name', header: 'Name', cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'type', header: 'Provider', cell: (r) => typeOf(r.data.type)?.label ?? r.data.type },
                { key: 'token', header: 'Credentials', cell: (r) => (stored(r.data, typeOf(r.data.type)) ? <Badge tone="ok">Stored</Badge> : <Badge tone="warn">Missing</Badge>) },
                { key: 'upd', header: 'Changed', cell: (r) => fmtDate(r.updatedAt), hideBelow: 'md' },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit or replace credentials', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="dns-providers" item={edit} blank={{ name: '', type: 'cloudflare', token: '', credentials: {} } as DNSProvider} noun="DNS provider" onClose={() => setEdit(null)}>
        {(v, set, isNew) => {
          const type = typeOf(v.type)
          const creds = v.credentials ?? {}
          return (
            <>
              <SelectField
                label="Provider"
                name="type"
                value={v.type}
                // Values of one provider mean nothing to another, so a change starts empty.
                onChange={(x) => set({ type: x, token: '', tokenSet: false, credentials: {} })}
                options={(types.data ?? [{ id: v.type, label: v.type }]).map((t) => ({ value: t.id, label: t.label }))}
                hint="Where the DNS records of your domain are managed. This is not always where the domain was bought."
              />
              <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} placeholder={type?.label} />
              {type?.fields.map((f) => {
                const value = String((f.key === 'token' ? v.token : creds[f.key]) ?? '')
                const change = (x: string) => (f.key === 'token' ? set({ token: x }) : set({ credentials: { ...creds, [f.key]: x } }))
                const label = f.optional ? `${f.label} (optional)` : f.label
                return f.secret ? (
                  <SecretField key={f.key} label={label} name={fieldName(f.key)} isSet={!isNew && !!(f.key === 'token' ? v.tokenSet : creds[f.key + 'Set'])} value={value} onChange={change} hint={f.hint} />
                ) : (
                  <TextField key={f.key} label={label} name={fieldName(f.key)} value={value} onChange={change} placeholder={f.placeholder} hint={f.hint} />
                )
              })}
              <Notice tone="info" title="Give Wabby as little access as possible">{type?.note ? type.note + ' ' : ''}Secret values are stored encrypted and never shown again. They are tested the first time a certificate is requested through this provider.</Notice>
            </>
          )
        }}
      </EditDialog>
      <DeleteDialog kind="dns-providers" item={remove} noun="DNS provider" onClose={() => setRemove(null)}>Certificates that renew through this provider will fail to renew.</DeleteDialog>
    </>
  )
}
