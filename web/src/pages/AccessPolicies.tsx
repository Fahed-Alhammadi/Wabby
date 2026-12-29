import { gloss } from '../CategoryIcon'
import { useState } from 'react'
import type { LucideIcon } from 'lucide-react'
import { AppWindow, CircleUser, DoorOpen, KeyRound, Pencil, Plus, RectangleEllipsis, ShieldCheck, Trash2, UserRound, UserRoundCheck, UsersRound, X } from 'lucide-react'
import type { AccessPolicy, Res, SignInPolicy, Site } from '../api'
import { useAuth, useList } from '../data'
import { DeleteDialog, EditDialog } from '../parts'
import { Face, SignInNav, Ticks, groupLead, membersOf, useGroups, useVisitors } from '../visitors'
import { Link } from 'react-router-dom'
import { Button, Card, Choice, DataTable, Disclosure, EmptyState, IconButton, ListField, Load, Notice, NumberField, PageHeader, RowMenu, TextField, Toggle } from '../ui'

const blank: AccessPolicy = { name: '', type: 'basic', realm: 'Restricted', users: [{ username: '', password: '' }], forward: null }

const kinds: Record<AccessPolicy['type'], { icon: LucideIcon; tone: string; name: string }> = {
  signin: { icon: DoorOpen, tone: 'indigo', name: 'Wabby sign-in page' },
  basic: { icon: RectangleEllipsis, tone: 'amber', name: 'Username and password' },
  forward: { icon: ShieldCheck, tone: 'teal', name: 'Sign-in service' },
}

export default function AccessPolicies() {
  const { canWrite } = useAuth()
  const list = useList<AccessPolicy>('access-policies')
  const sites = useList<Site>('sites')
  const [edit, setEdit] = useState<Res<AccessPolicy> | 'new' | null>(null)
  const [remove, setRemove] = useState<Res<AccessPolicy> | null>(null)
  const users = (id: string) => (sites.data ?? []).filter((s) => s.data.accessPolicyId === id || s.data.routes.some((r) => r.accessPolicyId === id))
  const usedBy = (id: string) => users(id).length
  return (
    <>
      <PageHeader title="Policies" description="A password window, a sign-in service, or a rule for one path of a website. For what “Who can open what” cannot do. Assign a policy under Protection on the page of a website. The policies that page makes by itself are listed here too." actions={canWrite ? <Button variant="primary" icon={Plus} onClick={() => setEdit('new')}>New policy</Button> : undefined} />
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
                { key: 'name', header: 'Policy', sort: r => r.name, cell: (r) => { const k = kinds[r.data.type]; return <span className="flex items-center gap-3.5"><span aria-hidden className="grid size-9 shrink-0 place-items-center rounded-[10px] w-gloss max-sm:hidden" style={gloss(k.tone)}><k.icon size={17} /></span><span className="min-w-0"><span className="block font-semibold">{r.name}</span><span className="w-hint block">{k.name}</span></span></span> } },
                { key: 'detail', header: 'Who gets in', cell: (r) => (r.data.type === 'basic' ? <Chip icon={UserRound}>{`${r.data.users.length} user${r.data.users.length === 1 ? '' : 's'}`}</Chip> : r.data.type === 'signin' ? <WhoMayPass policy={r.data.signIn} /> : <span className="font-data break-all text-muted">{r.data.forward?.url}</span>), hideBelow: 'md' },
                { key: 'used', header: 'Used by', sort: r => usedBy(r.id), cell: (r) => { const u = users(r.id); return u.length ? <span title={u.map((s) => s.name).join('\n')} className="inline-flex items-center gap-2"><AppWindow size={15} className="shrink-0 text-muted" aria-hidden />{u.length === 1 ? u[0].name : `${u.length} websites`}</span> : <span className="text-muted">Not used</span> } },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (r) => canWrite ? <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => setEdit(r) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(r) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <EditDialog kind="access-policies" item={edit} blank={blank} noun="sign-in policy" icon={KeyRound} onClose={() => setEdit(null)} width={680}>
        {(v, set) => (
          <>
            <TextField label="Name" name="name" value={v.name} onChange={(x) => set({ name: x })} autoFocus />
            <Choice label="Kind" columns={3} value={v.type} onChange={(x) => set({ type: x, signIn: x === 'signin' ? (v.signIn ?? { everyone: true }) : null, forward: x === 'forward' ? (v.forward ?? { url: '', copyResponseHeaders: [], timeoutSec: 5 }) : null })} options={[
              { value: 'signin', icon: DoorOpen, title: 'Wabby sign-in page', text: 'One sign-in for all your apps, with passkeys. For the people under “Who can open what”.' },
              { value: 'basic', icon: RectangleEllipsis, title: 'Username and password', text: 'The browser asks in a small window of its own.' },
              { value: 'forward', icon: ShieldCheck, title: 'Sign-in service', text: 'Authelia, Authentik, oauth2-proxy or a similar service decides.' },
            ]} />
            {v.type === 'basic' ? (
              <>
                <Notice tone="warn">Use this only on websites with HTTPS. Over plain HTTP the password travels unprotected.</Notice>
                <div>
                  <div className="mb-2 text-[13.5px] font-medium">Users</div>
                  <div className="overflow-hidden rounded-card border border-line">
                    {v.users.map((u, i) => (
                      <div key={i} className="flex items-center gap-2 border-b border-line p-2.5">
                        <span aria-hidden className="grid size-8 shrink-0 place-items-center text-muted max-sm:hidden"><UserRound size={17} /></span>
                        <input aria-label="Username" placeholder="Username" autoComplete="off" value={u.username} onChange={(e) => set({ users: v.users.map((x, j) => (j === i ? { ...x, username: e.target.value } : x)) })} className="w-input h-(--w-ctl) min-w-0 flex-1 px-3" />
                        <input aria-label="Password" type="password" autoComplete="new-password" placeholder={u.hasPassword ? '•••••••• (stored)' : 'Password'} value={u.password ?? ''} onChange={(e) => set({ users: v.users.map((x, j) => (j === i ? { ...x, password: e.target.value } : x)) })} className="w-input h-(--w-ctl) min-w-0 flex-1 px-3" />
                        <IconButton icon={X} label="Remove user" onClick={() => set({ users: v.users.filter((_, j) => j !== i) })} />
                      </div>
                    ))}
                    <div className="p-1.5"><Button small variant="ghost" icon={Plus} onClick={() => set({ users: [...v.users, { username: '', password: '' }] })}>Add user</Button></div>
                  </div>
                  <p className="w-hint mt-1.5">Passwords are stored as hashes. Leave a stored password empty to keep it.</p>
                </div>
                <TextField label="Text in the sign-in window" value={v.realm} onChange={(x) => set({ realm: x })} />
              </>
            ) : v.type === 'signin' ? (
              <SignInFields value={v.signIn ?? {}} onChange={(p) => set({ signIn: { ...(v.signIn ?? {}), ...p } })} />
            ) : v.forward ? (
              <>
                <TextField label="Address Wabby asks" name="forward.url" hint="Wabby sends each request's headers here. An answer in the 200s lets the request through. Anything else is passed back to the visitor, usually a redirect to the sign-in page." value={v.forward.url} onChange={(x) => set({ forward: { ...v.forward!, url: x } })} placeholder="http://authelia:9091/api/authz/forward-auth" mono />
                <ListField label="Headers to pass on to the app" hint="Set by the sign-in service, for example Remote-User. The same headers sent by visitors are always removed first." value={v.forward.copyResponseHeaders} onChange={(x) => set({ forward: { ...v.forward!, copyResponseHeaders: x } })} rows={3} placeholder="Remote-User" />
                <NumberField label="Give up after" suffix="s" min={1} max={60} hint="If the service does not answer, the request is refused." value={v.forward.timeoutSec ?? 5} onChange={(x) => set({ forward: { ...v.forward!, timeoutSec: x } })} className="sm:max-w-72" />
              </>
            ) : null}
          </>
        )}
      </EditDialog>
      <DeleteDialog kind="access-policies" item={remove} noun="sign-in policy" onClose={() => setRemove(null)}>A policy that a website or route still uses cannot be deleted.</DeleteDialog>
    </>
  )
}

function Chip({ icon: Icon, children }: { icon: LucideIcon; children: string }) {
  return <span className="inline-flex items-center gap-1.5 rounded-input border border-line bg-raised/60 px-2 py-0.5 text-[13px]"><Icon size={13} className="shrink-0 text-muted" aria-hidden />{children}</span>
}

function WhoMayPass({ policy }: { policy?: SignInPolicy | null }) {
  const groups = useGroups()
  const visitors = useVisitors()
  if (!policy) return null
  if (policy.everyone) return <Chip icon={UserRoundCheck}>Everybody who signs in</Chip>
  return (
    <span className="flex flex-wrap gap-1.5">
      {(policy.groups ?? []).map((id) => <Chip key={id} icon={UsersRound}>{groups.data?.find((g) => g.id === id)?.name ?? 'a group'}</Chip>)}
      {(policy.visitors ?? []).map((id) => <Chip key={id} icon={UserRound}>{visitors.data?.visitors.find((v) => v.id === id)?.username ?? 'a person'}</Chip>)}
    </span>
  )
}

function SignInFields({ value, onChange }: { value: SignInPolicy; onChange: (p: SignInPolicy) => void }) {
  const groups = useGroups()
  const visitors = useVisitors()
  const people = visitors.data?.visitors ?? []
  // Exceptions that are set are in sight from the start.
  const [open] = useState(!!value.openPaths?.length || !!value.allowCrossSite)
  return (
    <>
      <div className="rounded-card border border-line px-4 py-3.5"><Toggle label="Everybody who signs in" hint="All the people you added. Switch it off to choose groups or people." checked={!!value.everyone} onChange={(everyone) => onChange({ everyone })} /></div>
      {value.everyone ? null : (
        <>
          {groups.data?.length ? <Ticks label="Groups" options={groups.data.map((g) => ({ id: g.id, name: g.name, hint: membersOf(people, g.id) || 'Nobody yet', lead: groupLead }))} value={value.groups ?? []} onChange={(g) => onChange({ groups: g })} /> : <p className="w-hint">There are no groups yet. <Link className="text-primary-ink hover:underline" to="/security/groups" target="_blank">Add one in a new tab</Link>, or choose people below.</p>}
          {people.length ? <Ticks label="People" options={people.map((v) => ({ id: v.id, name: v.username, lead: <Face person={v} size="sm" /> }))} value={value.visitors ?? []} onChange={(x) => onChange({ visitors: x })} /> : null}
        </>
      )}
      <Disclosure title="For the app" hint="Open paths, writing from other addresses, headers" open={open}>
        <ListField label="Paths without a sign-in" hint="Everything below a path is open too, so only list paths the app protects itself. For phone apps and scripts that cannot show a page, for example /api." value={value.openPaths ?? []} onChange={(openPaths) => onChange({ openPaths })} mono placeholder="/api" />
        <Toggle label="Other addresses may write to this app" hint="Keep it off unless the app stops working without it. Off, a page of another app cannot send changes here in somebody's name." checked={!!value.allowCrossSite} onChange={(allowCrossSite) => onChange({ allowCrossSite })} />
        <p className="w-hint">The app is told who signed in with the headers <span className="text-ink">Remote-User, Remote-Name, Remote-Email</span> and <span className="text-ink">Remote-Groups</span>.</p>
      </Disclosure>
    </>
  )
}
