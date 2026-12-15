import { useState } from 'react'
import { CircleUser, Pencil, Plus, Trash2, X } from 'lucide-react'
import type { AccessPolicy, Res, Site } from '../api'
import { useAuth, useList } from '../data'
import { DeleteDialog, EditDialog } from '../parts'
import { Badge, Button, Card, Choice, DataTable, EmptyState, IconButton, ListField, Load, Notice, NumberField, PageHeader, RowMenu, TextField } from '../ui'

const blank: AccessPolicy = { name: '', type: 'basic', realm: 'Restricted', users: [{ username: '', password: '' }], forward: null }

export default function AccessPolicies() {
  const { canWrite } = useAuth()
  const list = useList<AccessPolicy>('access-policies')
  const sites = useList<Site>('sites')
  const [edit, setEdit] = useState<Res<AccessPolicy> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<AccessPolicy> | null>(null)
  const usedBy = (id: string) => (sites.data ?? []).filter((s) => s.data.accessPolicyId === id || s.data.routes.some((r) => r.accessPolicyId === id)).length
  return (
    <>
      <PageHeader title="Sign-in protection" description="Put a sign-in in front of a website or a route that has none of its own, such as an admin tool. Assign a policy on the website's Security tab." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New policy</Button> : undefined} />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<AccessPolicy>>
              rows={rows}
              searchHint="Search sign-in policies"
              search={r => r.name}
              filters={{ 'All methods': r => r.data.type === 'basic' ? 'Username and password' : 'External service', 'All usage': r => usedBy(r.id) ? 'Assigned' : 'Unused' }}
              rowKey={(r) => r.id}
              onRowClick={canWrite ? setEdit : undefined}
              empty={<EmptyState icon={CircleUser} title="No policies yet" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New policy</Button> : undefined}>Websites are open to everyone unless a policy is assigned.</EmptyState>}
              columns={[
                { key: 'name', header: 'Policy', sort: r => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'type', header: 'Kind', cell: (r) => (r.data.type === 'basic' ? <Badge tone="muted" icon={false}>Username and password</Badge> : <Badge tone="muted" icon={false}>Sign-in service</Badge>) },
                { key: 'detail', header: 'Details', cell: (r) => (r.data.type === 'basic' ? `${r.data.users.length} user${r.data.users.length === 1 ? '' : 's'}` : <span className="font-mono text-[13px]">{r.data.forward?.url}</span>), hideBelow: 'md' },
                { key: 'used', header: 'Used by', sort: r => usedBy(r.id), cell: (r) => { const n = usedBy(r.id); return n ? `${n} website${n === 1 ? '' : 's'}` : <span className="text-muted">Not used</span> } },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="access-policies" item={edit} blank={blank} noun="sign-in policy" onClose={() => setEdit(null)} width={680}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} autoFocus />
            <Choice label="Kind" value={v.type} onChange={(x) => set({ type: x, forward: x === 'forward' ? (v.forward ?? { url: '', copyResponseHeaders: [], timeoutSec: 5 }) : null })} options={[
              { value: 'basic', title: 'Username and password', text: 'The browser asks with its own small sign-in window.' },
              { value: 'forward', title: 'Sign-in service', text: 'Each request is checked with Authelia, Authentik, oauth2-proxy or a similar service.' },
            ]} />
            {v.type === 'basic' ? (
              <>
                <TextField label="Text in the sign-in window" value={v.realm} onChange={(x) => set({ realm: x })} />
                <div>
                  <div className="mb-1 text-[12px] font-medium text-muted">Users</div>
                  <div className="space-y-2">
                    {v.users.map((u, i) => (
                      <div key={i} className="flex gap-2">
                        <input aria-label="Username" placeholder="Username" autoComplete="off" value={u.username} onChange={(e) => set({ users: v.users.map((x, j) => (j === i ? { ...x, username: e.target.value } : x)) })} className="h-9 w-2/5 rounded-input border border-line bg-bg px-2.5" />
                        <input aria-label="Password" type="password" autoComplete="new-password" placeholder={u.hasPassword ? '•••••••• (stored)' : 'Password'} value={u.password ?? ''} onChange={(e) => set({ users: v.users.map((x, j) => (j === i ? { ...x, password: e.target.value } : x)) })} className="h-9 flex-1 rounded-input border border-line bg-bg px-2.5" />
                        <IconButton icon={X} label="Remove user" onClick={() => set({ users: v.users.filter((_, j) => j !== i) })} />
                      </div>
                    ))}
                    <Button small icon={Plus} onClick={() => set({ users: [...v.users, { username: '', password: '' }] })}>Add user</Button>
                  </div>
                  <p className="mt-1 text-[12px] text-muted">Passwords are stored as hashes. Leave a stored password empty to keep it.</p>
                </div>
                <Notice tone="info">Use this only on websites with HTTPS; over plain HTTP the password travels unprotected.</Notice>
              </>
            ) : v.forward ? (
              <>
                <TextField label="Address Wabby asks" name="forward.url" hint="Wabby sends each request's headers here. An answer in the 200s lets the request through; anything else is passed back to the visitor (usually a redirect to the sign-in page)." value={v.forward.url} onChange={(x) => set({ forward: { ...v.forward!, url: x } })} placeholder="http://authelia:9091/api/authz/forward-auth" mono />
                <ListField label="Headers to pass on to the app" hint="Set by the sign-in service, for example Remote-User. The same headers sent by visitors are always removed first." value={v.forward.copyResponseHeaders} onChange={(x) => set({ forward: { ...v.forward!, copyResponseHeaders: x } })} rows={3} placeholder={'Remote-User\nRemote-Groups'} />
                <NumberField label="Give up after" suffix="s" min={1} max={60} hint="If the service does not answer, the request is refused." value={v.forward.timeoutSec ?? 5} onChange={(x) => set({ forward: { ...v.forward!, timeoutSec: x } })} className="max-w-48" />
              </>
            ) : null}
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="access-policies" item={remove} noun="sign-in policy" onClose={() => setRemove(null)}>A policy that a website or route still uses cannot be deleted.</DeleteDialog>
    </>
  )
}
