import { useState } from 'react'
import { CircleUser, Pencil, Plus, Trash2, X } from 'lucide-react'
import type { AccessPolicy, Res, SignInPolicy, Site } from '../api'
import { useAuth, useList } from '../data'
import { DeleteDialog, EditDialog } from '../parts'
import { SignInNav, useGroups, useVisitors } from '../visitors'
import { Link } from 'react-router-dom'
import { Badge, Button, Card, Choice, DataTable, EmptyState, IconButton, ListField, Load, Notice, NumberField, PageHeader, RowMenu, TextField, Toggle } from '../ui'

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
      <PageHeader title="Policies" description="The rules behind the page “Who can open what”, and for more than it can do: a password window, a sign-in service, or a rule for one path. Assign a policy on the Security tab of a website." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New policy</Button> : undefined} />
      <SignInNav />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<Res<AccessPolicy>>
              rows={rows}
              searchHint="Search sign-in policies"
              search={r => r.name}
              filters={{ 'All methods': r => r.data.type === 'basic' ? 'Username and password' : r.data.type === 'signin' ? 'Sign-in page' : 'External service', 'All usage': r => usedBy(r.id) ? 'Assigned' : 'Unused' }}
              rowKey={(r) => r.id}
              onRowClick={canWrite ? setEdit : undefined}
              empty={<EmptyState icon={CircleUser} title="No policies yet" action={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New policy</Button> : undefined}>Websites are open to everyone unless a policy is assigned.</EmptyState>}
              columns={[
                { key: 'name', header: 'Policy', sort: r => r.name, cell: (r) => <span className="font-medium">{r.name}</span> },
                { key: 'type', header: 'Kind', cell: (r) => (r.data.type === 'basic' ? <Badge tone="muted" icon={false}>Username and password</Badge> : <Badge tone="muted" icon={false}>{r.data.type === 'signin' ? 'Wabby sign-in page' : 'Sign-in service'}</Badge>) },
                { key: 'detail', header: 'Details', cell: (r) => (r.data.type === 'basic' ? `${r.data.users.length} user${r.data.users.length === 1 ? '' : 's'}` : r.data.type === 'signin' ? <WhoMayPass policy={r.data.signIn} /> : <span className="font-mono text-[13px]">{r.data.forward?.url}</span>), hideBelow: 'md' },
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
            <Choice label="Kind" value={v.type} onChange={(x) => set({ type: x, signIn: x === 'signin' ? (v.signIn ?? { everyone: true }) : null, forward: x === 'forward' ? (v.forward ?? { url: '', copyResponseHeaders: [], timeoutSec: 5 }) : null })} options={[
              { value: 'signin', title: 'Wabby sign-in page', text: 'One sign-in for all your apps, with passkeys and two-factor codes. For the people you add under “Who can open what”.' },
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
            ) : v.type === 'signin' ? (
              <SignInFields value={v.signIn ?? {}} onChange={(p) => set({ signIn: { ...(v.signIn ?? {}), ...p } })} />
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

function WhoMayPass({ policy }: { policy?: SignInPolicy | null }) {
  const groups = useGroups()
  const visitors = useVisitors()
  if (!policy) return null
  if (policy.everyone) return <>Everybody who signs in</>
  const names = [
    ...(policy.groups ?? []).map((id) => groups.data?.find((g) => g.id === id)?.name ?? 'a group'),
    ...(policy.visitors ?? []).map((id) => visitors.data?.visitors.find((v) => v.id === id)?.username ?? 'a person'),
  ]
  return <>{names.join(', ')}</>
}

export function Ticks({ label, options, value, onChange }: { label: string; options: { id: string; name: string }[]; value: string[]; onChange: (v: string[]) => void }) {
  return (
    <fieldset>
      <legend className="mb-1.5 text-[13px] font-medium">{label}</legend>
      <div className="flex flex-wrap gap-2">
        {options.map((o) => (
          <label key={o.id} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-input border border-line px-3 hover:bg-raised">
            <input type="checkbox" className="h-4 w-4 accent-primary" checked={value.includes(o.id)} onChange={(e) => onChange(e.target.checked ? [...value, o.id] : value.filter((x) => x !== o.id))} />{o.name}
          </label>
        ))}
      </div>
    </fieldset>
  )
}

function SignInFields({ value, onChange }: { value: SignInPolicy; onChange: (p: SignInPolicy) => void }) {
  const groups = useGroups()
  const visitors = useVisitors()
  return (
    <>
      <Toggle label="Everybody who signs in" hint="All the people you added. Switch it off to choose groups or people." checked={!!value.everyone} onChange={(everyone) => onChange({ everyone })} />
      {value.everyone ? null : (
        <>
          {groups.data?.length ? <Ticks label="Groups" options={groups.data} value={value.groups ?? []} onChange={(g) => onChange({ groups: g })} /> : <p className="text-[13px] text-muted">There are no groups yet. <Link className="text-primary-ink hover:underline" to="/security/groups" target="_blank">Add one in a new tab</Link>, or choose people below.</p>}
          {visitors.data?.visitors.length ? <Ticks label="People" options={visitors.data.visitors.map((v) => ({ id: v.id, name: v.username }))} value={value.visitors ?? []} onChange={(x) => onChange({ visitors: x })} /> : null}
        </>
      )}
      <ListField label="Paths without a sign-in" hint="For phone apps and scripts that cannot show a page, for example /api. Everything below a path is open too, so only list paths the app protects itself." value={value.openPaths ?? []} onChange={(openPaths) => onChange({ openPaths })} mono placeholder="/api" />
      <Toggle label="Other addresses may write to this app" hint="Off, a page of another app cannot send changes here in somebody's name. Switch it on only if the app stops working without it." checked={!!value.allowCrossSite} onChange={(allowCrossSite) => onChange({ allowCrossSite })} />
      <Notice tone="info">The app is told who signed in with the headers Remote-User, Remote-Name, Remote-Email and Remote-Groups.</Notice>
    </>
  )
}
