import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link2, LogOut, Mail, Pencil, Plus, Trash2, Users, UsersRound } from 'lucide-react'
import { del, post, put } from '../api'
import type { Visitor, VisitorGroup } from '../api'
import { useAuth } from '../data'
import { ago, fmtDate } from '../lib'
import { NotForViewers, SignInNav, useGroups, useSignInPage, useVisitors } from '../visitors'
import { Badge, Button, Card, Code, ConfirmDialog, CopyButton, DataTable, Dialog, EmptyState, FormErrors, Load, Notice, PageHeader, RowMenu, SaveError, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'

type Form = { id?: string; username: string; name: string; email: string; groups: string[]; disabled: boolean }
const blank: Form = { username: '', name: '', email: '', groups: [], disabled: false }
export type LinkInfo = { visitor: Visitor; link?: string; until?: string; sent?: boolean; problem?: string }

export const howTheySignIn = (v: Visitor) => [v.passkeys ? (v.passkeys === 1 ? 'Passkey' : `${v.passkeys} passkeys`) : '', v.hasPassword ? (v.totpEnabled ? 'Password and code' : 'Password') : ''].filter(Boolean).join(', ')

/** The form for a visitor, and the link that comes out of it, for every page that needs them. */
export function useVisitorForm() {
  const qc = useQueryClient()
  const toast = useToast()
  const groups = useGroups()
  const [form, setForm] = useState<Form | null>(null)
  const [start, setStart] = useState('')
  const [adding, setAdding] = useState<string | null>(null)
  const [link, setLink] = useState<LinkInfo | null>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['visitors'] })
  const save = useMutation({
    mutationFn: () => (form!.id ? put<LinkInfo & { pending?: boolean }>('/visitors/' + form!.id, form) : post<LinkInfo & { pending?: boolean }>('/visitors', form)),
    onSuccess: (r) => {
      const made = !form!.id
      setForm(null)
      refresh()
      if (made) setLink(r)
      else toast(r.pending ? 'Saved. The engine cannot be reached right now; it follows as soon as it is back.' : 'Visitor saved.', r.pending ? 'bad' : undefined)
    },
  })
  const group = useMutation({
    mutationFn: (name: string) => post<VisitorGroup>('/visitor-groups', { name }),
    onSuccess: (g) => (setAdding(null), set({ groups: [...(form?.groups ?? []), g.id] }), refresh()), onError: (e) => toast(errText(e), 'bad'),
  })
  const set = (p: Partial<Form>) => setForm((f) => f && { ...f, ...p })
  const open = (f: Partial<Form>) => {
    const full = { ...blank, ...f }
    save.reset()
    setAdding(null)
    setStart(JSON.stringify(full))
    setForm(full)
  }
  const element = (
    <>
      <Dialog drawer dirty={!!form && JSON.stringify(form) !== start} open={!!form} onClose={() => setForm(null)} title={form?.id ? 'Edit visitor' : 'Add a visitor'} footer={<><Button onClick={() => setForm(null)}>Cancel</Button><Button variant="primary" busy={save.isPending} disabled={!form?.username.trim()} onClick={() => save.mutate()}>{form?.id ? 'Save' : 'Add and make the link'}</Button></>}>
        {form ? (
          <FormErrors error={save.error}>
            <form className="space-y-4" onSubmit={(e) => (e.preventDefault(), save.mutate())}>
              <TextField label="Username" name="username" value={form.username} onChange={(v) => set({ username: v })} autoCapitalize="none" spellCheck={false} autoFocus />
              <TextField label="Name (optional)" name="name" value={form.name} onChange={(v) => set({ name: v })} />
              <TextField label="Email (optional)" name="email" type="email" value={form.email} onChange={(v) => set({ email: v })} hint="To send the link, and for apps that ask for it." />
              <fieldset>
                <legend className="mb-1.5 text-[13px] font-medium">Groups</legend>
                {groups.data?.length ? (
                  <div className="flex flex-wrap gap-2">
                    {groups.data.map((g) => (
                      <label key={g.id} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-input border border-line px-3 hover:bg-raised">
                        <input type="checkbox" className="h-4 w-4 accent-primary" checked={form.groups.includes(g.id)} onChange={(e) => set({ groups: e.target.checked ? [...form.groups, g.id] : form.groups.filter((x) => x !== g.id) })} />{g.name}
                      </label>
                    ))}
                  </div>
                ) : <p className="text-[13px] text-muted">No groups yet. With a group, such as Family, you allow several people at once.</p>}
                {adding === null ? <Button small className="mt-2" icon={Plus} onClick={() => setAdding('')}>New group</Button> : (
                  <div className="mt-2 flex items-end gap-2">
                    <div className="grow"><TextField label="Name of the new group" value={adding} onChange={setAdding} maxLength={64} autoFocus /></div>
                    <Button busy={group.isPending} disabled={!adding.trim()} onClick={() => group.mutate(adding)}>Add</Button>
                  </div>
                )}
              </fieldset>
              {form.id ? <Toggle label="Disabled" hint="Cannot sign in, and is signed out everywhere." checked={form.disabled} onChange={(v) => set({ disabled: v })} /> : null}
              <SaveError error={save.error} />
            </form>
          </FormErrors>
        ) : null}
      </Dialog>

      <LinkDialog link={link} onClose={() => setLink(null)} />
    </>
  )
  return { open, setLink, element }
}

export default function Visitors() {
  return useAuth().canWrite ? <List /> : <NotForViewers title="Visitors" />
}

function List() {
  const { isAdmin, user } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useVisitors()
  const groups = useGroups()
  const page = useSignInPage()
  const { open, setLink, element } = useVisitorForm()
  const [remove, setRemove] = useState<Visitor | null>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['visitors'] })
  const late = (r: { pending?: boolean }, text: string) => toast(r?.pending ? text + ' The engine cannot be reached right now; it follows as soon as it is back.' : text, r?.pending ? 'bad' : undefined)
  const invite = useMutation({
    mutationFn: ({ v, send }: { v: Visitor; send: boolean }) => post<LinkInfo>(`/visitors/${v.id}/invite`, { send }),
    onSuccess: (r) => (setLink(r), refresh()), onError: (e) => toast(errText(e), 'bad'),
  })
  const out = useMutation({ mutationFn: (id: string) => post<{ pending: boolean }>(`/visitors/${id}/signout`), onSuccess: (r) => (refresh(), late(r, 'Signed out everywhere.')), onError: (e) => toast(errText(e), 'bad') })
  const gone = useMutation({ mutationFn: (id: string) => api(id), onSuccess: (r) => (setRemove(null), refresh(), late(r, 'Visitor deleted.')) })
  const groupName = (id: string) => groups.data?.find((g) => g.id === id)?.name ?? '?'
  return (
    <>
      <PageHeader title="Visitors" description="People who may open websites behind the sign-in page. They have no access to this console. Changes count at once, without publishing." actions={isAdmin ? <>
        {list.data && !list.data.visitors.some((v) => v.username.toLowerCase() === user.username.toLowerCase()) ? <Button onClick={() => open({ ...blank, username: user.username, name: user.name, email: user.email })}>Add myself</Button> : null}
        <Button variant="primary" icon={Plus} onClick={() => open(blank)}>Add visitor</Button>
      </> : undefined} />
      <SignInNav />
      {page.data && !page.data.url ? <div className="mb-4"><Notice tone="info" title="There is no sign-in page yet" actions={<Link to="/security/sign-in" className="text-[13px] font-medium text-primary-ink hover:underline">Set it up</Link>}>Visitors need its address to sign in. You can add them already and make their links afterwards.</Notice></div> : null}
      {list.data?.pending ? <div className="mb-4"><Notice tone="warn">The engine does not have the latest changes yet. Wabby keeps trying.</Notice></div> : null}
      <Card pad={false}>
        <Load q={list}>
          {({ visitors }) => (
            <DataTable<Visitor>
              rows={visitors}
              rowKey={(v) => v.id}
              searchHint="Search visitors"
              search={(v) => [v.username, v.name, v.email, ...v.groups.map(groupName)].join(' ')}
              onRowClick={isAdmin ? (v) => open({ ...v }) : undefined}
              empty={<EmptyState icon={Users} title="No visitors yet" action={isAdmin ? <Button variant="primary" icon={Plus} onClick={() => open(blank)}>Add visitor</Button> : undefined}>Add the people who should open your apps. Each gets a link to set up their sign-in.</EmptyState>}
              columns={[
                { key: 'name', header: 'Visitor', sort: (v) => v.username.toLowerCase(), cell: (v) => <span><span className="font-medium">{v.name || v.username}</span>{v.name ? <span className="block text-[12px] text-muted">{v.username}</span> : null}</span> },
                { key: 'groups', header: 'Groups', cell: (v) => v.groups.length ? <span className="flex flex-wrap gap-1">{v.groups.map((g) => <Badge key={g} tone="muted" icon={false}>{groupName(g)}</Badge>)}</span> : <span className="text-muted">None</span>, hideBelow: 'md' },
                { key: 'how', header: 'Signs in with', cell: (v) => howTheySignIn(v) || <span className="text-muted">{v.inviteUntil ? `Link waits until ${fmtDate(v.inviteUntil)}` : 'Nothing yet, needs a link'}</span> },
                { key: 'last', header: 'Last sign-in', sort: (v) => v.lastLoginAt, cell: (v) => v.lastLoginAt ? <span title={fmtDate(v.lastLoginAt)}>{ago(v.lastLoginAt)}</span> : <span className="text-muted">Never</span>, hideBelow: 'lg' },
                { key: 'state', header: 'State', cell: (v) => <Status of={v.disabled ? 'userDisabled' : 'userActive'} />, hideBelow: 'md' },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (v) => isAdmin ? <RowMenu items={[
                  { label: 'Edit', icon: Pencil, onClick: () => open({ ...v }) },
                  { label: 'New link', icon: Link2, onClick: () => invite.mutate({ v, send: false }), hidden: v.disabled },
                  { label: 'Send a new link by email', icon: Mail, onClick: () => invite.mutate({ v, send: true }), hidden: v.disabled || !v.email },
                  { label: 'Sign out everywhere', icon: LogOut, onClick: () => out.mutate(v.id), hidden: v.sessions === 0 },
                  { label: 'Delete', icon: Trash2, danger: true, onClick: () => (gone.reset(), setRemove(v)) },
                ]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>

      {element}
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete visitor?" name={remove?.username} busy={gone.isPending} error={gone.error} onConfirm={() => remove && gone.mutate(remove.id)}>They are signed out everywhere and cannot sign in again.</ConfirmDialog>
    </>
  )
}
/** Shows the link a visitor sets up their sign-in with. */
export function LinkDialog({ link, onClose }: { link: LinkInfo | null; onClose: () => void }) {
  return (
      <Dialog open={!!link} onClose={onClose} title={link?.sent ? 'The link was sent' : 'The link for ' + (link?.visitor.username ?? '')} footer={<Button variant="primary" onClick={onClose}>Done</Button>}>
      {link ? (
        <div className="space-y-4">
          {link.link ? (
            <>
              {link.problem ? <Notice tone="warn" title="The link was not sent">{link.problem}</Notice> : null}
              <p>{link.sent ? `Sent to ${link.visitor.email}. You can also pass it on yourself.` : 'Send this to them, for example in a message. With it they choose a passkey or a password.'}</p>
              <Code block>{link.link}</Code>
              <CopyButton text={link.link} label="Copy the link" />
              <Notice tone="warn">It works once, until {fmtDate(link.until!)}. Whoever has it can sign in as {link.visitor.username}, so send it only to them. It is shown only now.{link.visitor.hasPassword || link.visitor.passkeys ? ' When it is used, the ways they sign in now stop working.' : ''}</Notice>
            </>
          ) : <p>{link.visitor.username} was added. Set up the sign-in page, then make a link here with “New link”.</p>}
        </div>
      ) : null}
    </Dialog>
  )
}
const api = (id: string) => del<{ pending: boolean }>('/visitors/' + id)

export function VisitorGroups() {
  return useAuth().canWrite ? <Groups /> : <NotForViewers title="Groups" />
}

function Groups() {
  const { isAdmin } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useGroups()
  const [edit, setEdit] = useState<{ id?: string; name: string } | null>(null)
  const [remove, setRemove] = useState<VisitorGroup | null>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['visitors'] })
  const save = useMutation({ mutationFn: () => (edit!.id ? put('/visitor-groups/' + edit!.id, edit) : post('/visitor-groups', edit)), onSuccess: () => (setEdit(null), refresh(), toast('Group saved.')) })
  const gone = useMutation({ mutationFn: (id: string) => del('/visitor-groups/' + id), onSuccess: () => (setRemove(null), refresh(), toast('Group deleted.')) })
  const add = isAdmin ? <Button variant="primary" icon={Plus} onClick={() => (save.reset(), setEdit({ name: '' }))}>Add group</Button> : undefined
  return (
    <>
      <PageHeader title="Groups" description="A policy says which groups may open a website. Put visitors in groups instead of naming each of them." actions={add} />
      <SignInNav />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<VisitorGroup>
              rows={rows} rowKey={(g) => g.id} searchHint="Search groups" search={(g) => g.name}
              onRowClick={isAdmin ? (g) => (save.reset(), setEdit(g)) : undefined}
              empty={<EmptyState icon={UsersRound} title="No groups yet" action={add}>For example Family, or Friends.</EmptyState>}
              columns={[
                { key: 'name', header: 'Group', sort: (g) => g.name.toLowerCase(), cell: (g) => <span className="font-medium">{g.name}</span> },
                { key: 'n', header: 'Visitors', align: 'right', sort: (g) => g.members, cell: (g) => g.members },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (g) => isAdmin ? <RowMenu items={[{ label: 'Rename', icon: Pencil, onClick: () => (save.reset(), setEdit(g)) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => (gone.reset(), setRemove(g)) }]} /> : null },
              ]}
            />
          )}
        </Load>
      </Card>
      <Dialog open={!!edit} onClose={() => setEdit(null)} title={edit?.id ? 'Rename the group' : 'Add a group'} footer={<><Button onClick={() => setEdit(null)}>Cancel</Button><Button variant="primary" busy={save.isPending} disabled={!edit?.name.trim()} onClick={() => save.mutate()}>Save</Button></>}>
        {edit ? <FormErrors error={save.error}><form className="space-y-4" onSubmit={(e) => (e.preventDefault(), save.mutate())}><TextField label="Name" name="name" value={edit.name} onChange={(name) => setEdit({ ...edit, name })} maxLength={64} autoFocus /><SaveError error={save.error} /></form></FormErrors> : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete group?" name={remove?.name} busy={gone.isPending} error={gone.error} onConfirm={() => remove && gone.mutate(remove.id)}>Its visitors stay, but lose what the group let them open.</ConfirmDialog>
    </>
  )
}
