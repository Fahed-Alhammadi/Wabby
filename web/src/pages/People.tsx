import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link2, LogOut, Mail, Pencil, Plus, Trash2, UserRound, UsersRound } from 'lucide-react'
import { del, post, put } from '../api'
import type { Visitor, VisitorGroup } from '../api'
import { fmtDate } from '../lib'
import { Faces, Ticks, groupLead, membersOf, useGroups, useVisitors } from '../visitors'
import { Button, Code, ConfirmDialog, CopyButton, Dialog, errText, FormErrors, IconButton, Notice, RowMenu, SaveError, TextField, Toggle, useToast } from '../ui'

type Form = { id?: string; username: string; name: string; email: string; groups: string[]; disabled: boolean }
const blank: Form = { username: '', name: '', email: '', groups: [], disabled: false }
export type LinkInfo = { visitor: Visitor; link?: string; until?: string; sent?: boolean; problem?: string }

export const howTheySignIn = (v: Visitor) => [v.passkeys ? (v.passkeys === 1 ? 'Passkey' : `${v.passkeys} passkeys`) : '', v.hasPassword ? (v.totpEnabled ? 'Password and code' : 'Password') : ''].filter(Boolean).join(', ')

/** The form for a person, and the link that comes out of it, for every page that needs them. */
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
      else toast(r.pending ? 'Saved. The engine cannot be reached right now; it follows as soon as it is back.' : 'Saved.', r.pending ? 'bad' : undefined)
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
      <Dialog drawer dirty={!!form && JSON.stringify(form) !== start} open={!!form} onClose={() => setForm(null)} icon={UserRound} tone="purple" width={560} title={form?.id ? 'Edit person' : 'Add a person'} description={form?.id ? 'Changes count at once.' : 'You get a link for them. With it they choose a passkey or a password.'} footer={<><Button onClick={() => setForm(null)}>Cancel</Button><Button variant="primary" busy={save.isPending} disabled={!form?.username.trim()} onClick={() => save.mutate()}>{form?.id ? 'Save' : 'Add and make the link'}</Button></>}>
        {form ? (
          <FormErrors error={save.error}>
            <form className="space-y-6" onSubmit={(e) => (e.preventDefault(), save.mutate())}>
              <div className="grid gap-5 sm:grid-cols-2">
                <TextField label="Username" name="username" value={form.username} onChange={(v) => set({ username: v })} autoCapitalize="none" spellCheck={false} autoFocus />
                <TextField label="Name (optional)" name="name" value={form.name} onChange={(v) => set({ name: v })} />
                <TextField label="Email (optional)" name="email" type="email" value={form.email} onChange={(v) => set({ email: v })} hint="To send the link, and for apps that ask for it." className="sm:col-span-2" />
              </div>
              <div>
                {groups.data?.length ? <Ticks label="Groups" options={groups.data.map((g) => ({ id: g.id, name: g.name, lead: groupLead }))} value={form.groups} onChange={(v) => set({ groups: v })} /> : (
                  <>
                    <div className="mb-1 text-[13.5px] font-medium">Groups</div>
                    <p className="w-hint">No groups yet. With a group, such as Family, you allow several people at once.</p>
                  </>
                )}
                {adding === null ? <Button small className="mt-3" icon={Plus} onClick={() => setAdding('')}>New group</Button> : (
                  <div className="mt-3 flex items-end gap-2">
                    <div className="grow"><TextField label="Name of the new group" value={adding} onChange={setAdding} maxLength={64} autoFocus /></div>
                    <Button busy={group.isPending} disabled={!adding.trim()} onClick={() => group.mutate(adding)}>Add</Button>
                  </div>
                )}
              </div>
              {form.id ? <div className="rounded-card border border-line px-4 py-3.5"><Toggle label="Disabled" hint="Cannot sign in, and is signed out everywhere." checked={form.disabled} onChange={(v) => set({ disabled: v })} /></div> : null}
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

/** Everything that can be done with a person, as a menu, with the questions it asks. */
export function usePersonActions(edit: (v: Visitor) => void, show: (l: LinkInfo) => void) {
  const qc = useQueryClient()
  const toast = useToast()
  const [remove, setRemove] = useState<Visitor | null>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['visitors'] })
  const late = (r: { pending?: boolean }, text: string) => toast(r?.pending ? text + ' The engine cannot be reached right now; it follows as soon as it is back.' : text, r?.pending ? 'bad' : undefined)
  const invite = useMutation({
    mutationFn: ({ v, send }: { v: Visitor; send: boolean }) => post<LinkInfo>(`/visitors/${v.id}/invite`, { send }),
    onSuccess: (r) => (show(r), refresh()), onError: (e) => toast(errText(e), 'bad'),
  })
  const out = useMutation({ mutationFn: (id: string) => post<{ pending: boolean }>(`/visitors/${id}/signout`), onSuccess: (r) => (refresh(), late(r, 'Signed out everywhere.')), onError: (e) => toast(errText(e), 'bad') })
  const gone = useMutation({ mutationFn: (id: string) => del<{ pending: boolean }>('/visitors/' + id), onSuccess: (r) => (setRemove(null), refresh(), late(r, 'Person deleted.')) })
  const menu = (v: Visitor, live: boolean) => (
    <RowMenu label={`Actions for ${v.username}`} items={[
      { label: 'Edit', icon: Pencil, onClick: () => edit(v) },
      { label: 'New link', icon: Link2, onClick: () => invite.mutate({ v, send: false }), hidden: v.disabled || !live },
      { label: 'Send a new link by email', icon: Mail, onClick: () => invite.mutate({ v, send: true }), hidden: v.disabled || !v.email || !live },
      { label: 'Sign out everywhere', icon: LogOut, onClick: () => out.mutate(v.id), hidden: v.sessions === 0 },
      { label: 'Delete', icon: Trash2, danger: true, onClick: () => (gone.reset(), setRemove(v)) },
    ]} />
  )
  const element = <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete this person?" name={remove?.username} busy={gone.isPending} error={gone.error} onConfirm={() => remove && gone.mutate(remove.id)}>They are signed out everywhere and cannot sign in again.</ConfirmDialog>
  return { menu, invite, element }
}

/** Shows the link a person sets up their sign-in with. */
export function LinkDialog({ link, onClose }: { link: LinkInfo | null; onClose: () => void }) {
  return (
    <Dialog open={!!link} onClose={onClose} icon={link?.sent ? Mail : Link2} tone="indigo" title={link?.sent ? 'The link was sent' : 'The link for ' + (link?.visitor.username ?? '')} footer={<Button variant="primary" onClick={onClose}>Done</Button>}>
      {link ? (
        <div className="space-y-5">
          {link.link ? (
            <>
              {link.problem ? <Notice tone="warn" title="The link was not sent">{link.problem}</Notice> : null}
              <p>{link.sent ? `Sent to ${link.visitor.email}. You can also pass it on yourself.` : 'Send this to them, for example in a message. With it they choose a passkey or a password.'}</p>
              <div className="space-y-2.5">
                <Code block>{link.link}</Code>
                <CopyButton text={link.link} label="Copy the link" />
              </div>
              <Notice tone="warn" title={`Whoever has it can sign in as ${link.visitor.username}`}>Send it only to them. It is shown only now, and works once, until {fmtDate(link.until!)}.{link.visitor.hasPassword || link.visitor.passkeys ? ' When it is used, the ways they sign in now stop working.' : ''}</Notice>
            </>
          ) : <p>{link.visitor.username} was added. Once the sign-in page is published, make a link with “New link”.</p>}
        </div>
      ) : null}
    </Dialog>
  )
}

/** Groups in one window: add, rename, delete. */
export function GroupsDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const groups = useGroups().data ?? []
  const people = useVisitors().data?.visitors ?? []
  const [edit, setEdit] = useState<{ id?: string; name: string } | null>(null)
  const [remove, setRemove] = useState<VisitorGroup | null>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['visitors'] })
  const save = useMutation({ mutationFn: () => (edit!.id ? put('/visitor-groups/' + edit!.id, edit) : post('/visitor-groups', edit)), onSuccess: () => (setEdit(null), refresh(), toast('Group saved.')) })
  const gone = useMutation({ mutationFn: (id: string) => del('/visitor-groups/' + id), onSuccess: () => (setRemove(null), refresh(), toast('Group deleted.')) })
  const form = edit ? (
    <FormErrors error={save.error}>
      <form className="space-y-3 px-4 py-4" onSubmit={(e) => (e.preventDefault(), save.mutate())}>
        <div className="flex items-end gap-2">
          <div className="grow"><TextField label={edit.id ? 'New name' : 'Name of the new group'} name="name" value={edit.name} onChange={(name) => setEdit({ ...edit, name })} maxLength={64} autoFocus /></div>
          <Button type="submit" variant="primary" busy={save.isPending} disabled={!edit.name.trim()}>Save</Button>
          <Button onClick={() => (save.reset(), setEdit(null))}>Cancel</Button>
        </div>
        <SaveError error={save.error} />
      </form>
    </FormErrors>
  ) : null
  return (
    <>
      <Dialog open={open} onClose={() => (save.reset(), setEdit(null), onClose())} icon={UsersRound} tone="purple" title="Groups" description="Choose a group for a website, and everybody in it may open it." footer={<Button variant="primary" onClick={() => (save.reset(), setEdit(null), onClose())}>Done</Button>}>
        {groups.length ? (
          <ul className="divide-y divide-line rounded-card border border-line">
            {groups.map((g) => {
              const members = people.filter((v) => v.groups.includes(g.id))
              return edit?.id === g.id ? <li key={g.id}>{form}</li> : (
                <li key={g.id} className="flex items-center gap-3 px-4 py-3">
                  <span className="w-tile-icon"><UsersRound size={17} aria-hidden /></span>
                  <div className="min-w-0 flex-1"><div className="font-semibold">{g.name}</div><div className="w-hint truncate">{membersOf(people, g.id) || 'Nobody yet'}</div></div>
                  <span className="hidden sm:flex" aria-hidden><Faces people={members} max={3} /></span>
                  <span className="flex">
                    <IconButton icon={Pencil} label={`Rename ${g.name}`} onClick={() => (save.reset(), setEdit(g))} />
                    <IconButton icon={Trash2} label={`Delete ${g.name}`} onClick={() => (gone.reset(), setRemove(g))} />
                  </span>
                </li>
              )
            })}
          </ul>
        ) : <p className="text-muted">There are no groups yet.</p>}
        {edit && !edit.id ? <div className="mt-3 rounded-card border border-line">{form}</div> : <Button small className="mt-3" icon={Plus} onClick={() => (save.reset(), setEdit({ name: '' }))}>New group</Button>}
        <p className="w-hint mt-4">You put people in groups when you edit them.</p>
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete group?" name={remove?.name} busy={gone.isPending} error={gone.error} onConfirm={() => remove && gone.mutate(remove.id)}>Its people stay, but lose what the group let them open.</ConfirmDialog>
    </>
  )
}
