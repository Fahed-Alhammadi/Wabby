import { Link, useSearchParams } from 'react-router-dom'
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Crown, Eye, ImageOff, Pencil, Plus, Trash2, UserPlus, UserRound, Users as UsersIcon, Wrench } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { Avatar, displayName } from '../avatar'
import { del, get, post, put } from '../api'
import type { User } from '../api'
import { useAuth } from '../data'
import { ago, cls, fmtDate, utc } from '../lib'
import { Badge, Button, Card, Choice, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, Load, PageHeader, RowMenu, SaveError, TextField, Toggle, errText, useFieldError, useToast } from '../ui'
import { Status } from '../status'

const roles: { value: User['role']; title: string; icon: LucideIcon; tone: string; text: string }[] = [
  { value: 'viewer', title: 'Viewer', icon: Eye, tone: 'slate', text: 'Looks, changes nothing.' },
  { value: 'operator', title: 'Operator', icon: Wrench, tone: 'blue', text: 'Manages websites and protection.' },
  { value: 'admin', title: 'Administrator', icon: Crown, tone: 'purple', text: 'Everything, also users and roles.' },
]
export const roleLabel: Record<string, string> = { viewer: 'Viewer', operator: 'Operator', admin: 'Administrator' }
type Form = { id?: string; username: string; firstName: string; lastName: string; avatar?: string; email: string; role: string; password: string; disabled: boolean; canExportCerts: boolean; canManageFiles: boolean; resetTOTP: boolean; totpEnabled?: boolean; sso?: boolean; emailTrusted?: boolean; confirmEmail?: boolean; openedEmail?: string }
const blank: Form = { username: '', firstName: '', lastName: '', email: '', role: 'operator', password: '', disabled: false, canExportCerts: false, canManageFiles: true, resetTOTP: false }

export default function Users() {
  const [params] = useSearchParams()
  const { user: me } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['users'], queryFn: () => get<User[]>('/users') })
  const [form, setForm] = useState<Form | null>(null)
  const [remove, setRemove] = useState<User | null>(null)
  const set = (p: Partial<Form>) => setForm((f) => (f ? { ...f, ...p } : f))
  const refresh = () => qc.invalidateQueries({ queryKey: ['users'] })
  const edit = (u: User) => setForm({ ...blank, ...u, password: '', resetTOTP: false, openedEmail: u.email })
  // An address nobody touched is left out: the person may have changed it while this form was open.
  const save = useMutation({ mutationFn: (f: Form) => (f.id ? put(`/users/${f.id}`, f.id === me.id ? { ...f, email: undefined, password: undefined, resetTOTP: undefined } : f.email === f.openedEmail && !f.confirmEmail ? { ...f, email: undefined } : f) : post('/users', f)), onSuccess: () => (toast(form?.id ? 'User saved.' : 'User created.'), setForm(null), refresh()) })
  const dropPicture = useMutation({ mutationFn: (id: string) => del<User>(`/users/${id}/avatar`), onSuccess: () => (set({ avatar: '' }), refresh(), toast('Picture removed.')), onError: (e) => toast(errText(e), 'bad') })
  const doRemove = useMutation({ mutationFn: (id: string) => del('/users/' + id), onSuccess: () => (setRemove(null), refresh(), toast('User deleted.')) })
  return (
    <>
      <PageHeader title="Users" crumbs={params.get('from') === 'settings' ? [{ label: 'Settings', to: '/settings' }, { label: 'Users' }] : undefined} description="People who can sign in to this console. Visitors of your websites are not users here." actions={<Button variant="primary" icon={Plus} onClick={() => (save.reset(), setForm({ ...blank }))}>Add user</Button>} />
      <Card pad={false}>
        <Load q={list}>
          {(rows) => (
            <DataTable<User>
              rows={rows}
              searchHint="Search username, name or email"
              filters={{ 'All roles': u => roleLabel[u.role] ?? u.role, 'All states': u => u.disabled ? 'Disabled' : 'Active', 'Two-factor': u => u.totpEnabled ? '2FA on' : '2FA off' }}
              rowKey={(u) => u.id}
              search={(u) => `${u.username} ${displayName(u)} ${u.email}`}
              onRowClick={(u) => (save.reset(), edit(u))}
              empty={<EmptyState icon={UsersIcon} title="No users" />}
              columns={[
                { key: 'user', header: 'User', sort: (u) => u.username, cell: (u) => (
                  <span className={cls('flex items-center gap-3.5', u.disabled && 'opacity-60')}>
                    <Avatar user={u} size="md" className="!size-11 !text-[15px]" />
                    <span className="min-w-0">
                      <span className="flex items-center gap-2 text-[15px] font-semibold [overflow-wrap:anywhere]">{displayName(u)}{u.id === me.id ? <Badge icon={false} tone="info">You</Badge> : null}</span>
                      <span className="w-hint block [overflow-wrap:anywhere]">{u.username}{u.email ? ` · ${u.email}` : ''}{u.disabled ? <span className="@min-[620px]/list:hidden"> · disabled</span> : null}</span>
                    </span>
                  </span>
                ) },
                { key: 'role', header: 'Role', sort: u => u.role, cell: (u) => {
                  const r = roles.find((x) => x.value === u.role)
                  return r ? <span className="flex items-center gap-2.5"><r.icon size={17} aria-hidden style={{ color: `var(--tone-${r.tone}-ink)` }} /><span><span className="block font-medium">{r.title}</span><span className="w-hint hidden @min-[1000px]/list:block">{r.text}</span></span></span> : u.role
                } },
                { key: '2fa', header: 'Sign-in', cell: (u) => <span><span className="block font-medium">{u.sso ? 'Single sign-on' : 'Password'}</span><span className={cls('block text-[13px]', u.totpEnabled ? 'text-ok' : 'text-muted')}>{u.totpEnabled ? 'Two-factor on' : 'Two-factor off'}</span></span>, hideBelow: 'lg' },
                { key: 'last', header: 'Last sign-in', sort: u => u.lastLoginAt ?? '', cell: (u) => (u.lastLoginAt ? <span title={utc(u.lastLoginAt)}>{ago(u.lastLoginAt)}</span> : 'Never'), hideBelow: 'lg' },
                { key: 'state', header: 'State', cell: (u) => <Status of={u.disabled ? 'userDisabled' : 'userActive'} />, hideBelow: 'md' },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (u) => <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => (save.reset(), edit(u)) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => (doRemove.reset(), setRemove(u)), hidden: u.id === me.id }]} /> },
              ]}
            />
          )}
        </Load>
      </Card>
      <Dialog drawer width={600} icon={form?.id ? UserRound : UserPlus} tone="purple" description={form?.id ? `Created ${fmtDate((form as any).createdAt)}` : undefined} open={!!form} onClose={() => setForm(null)} title={form?.id ? `Edit ${form.username}` : 'Add user'} footer={<><Button onClick={() => setForm(null)}>Cancel</Button><Button variant="primary" busy={save.isPending} onClick={() => form && save.mutate(form)}>{form?.id ? 'Save' : 'Create user'}</Button></>}>
        {form ? (
          <FormErrors error={save.error}>
            <div className="space-y-5">
              {form.id && form.avatar ? (
                <div className="flex items-center gap-4">
                  <Avatar user={{ ...form, name: '', avatar: form.avatar }} size="xl" />
                  <Button small icon={ImageOff} busy={dropPicture.isPending} onClick={() => dropPicture.mutate(form.id!)}>Remove picture</Button>
                </div>
              ) : null}
              <div className="grid gap-x-4 gap-y-5 sm:grid-cols-2">
                {form.id ? null : <TextField className="sm:col-span-2" label="Username" name="username" hint="Used to sign in. Cannot be changed later." value={form.username} onChange={(v) => set({ username: v })} autoComplete="off" autoFocus />}
                <TextField label="First name" name="firstName" value={form.firstName} onChange={(v) => set({ firstName: v })} autoComplete="off" maxLength={60} />
                <TextField label="Last name" name="lastName" value={form.lastName} onChange={(v) => set({ lastName: v })} autoComplete="off" maxLength={60} />
                {form.id === me.id ? !me.hasPassword ? <p className="w-hint sm:col-span-2">Your account has no password. Another administrator can set one for you, or you add a passkey on the <Link className="text-primary-ink hover:underline" to="/settings/account">Account page</Link>.</p> : <p className="w-hint sm:col-span-2">You change your own email address, password and two-factor codes on the <Link className="text-primary-ink hover:underline" to="/settings/account">Account page</Link>.</p> : <>
                <TextField className="sm:col-span-2" label="Email" name="email" type="email" hint={form.id && !form.sso && !form.emailTrusted && form.email === form.openedEmail ? undefined : 'Also links a single sign-on account to this user.'} value={form.email} onChange={(v) => set({ email: v, confirmEmail: false })} />
                {form.id && !form.sso && form.email && !form.emailTrusted && form.email === form.openedEmail ? <div className="sm:col-span-2"><Toggle label="Use this address for single sign-on" hint="They entered it themselves, and whoever has it at your sign-in provider could then open this account. Check that it is theirs." checked={!!form.confirmEmail} onChange={(v) => set({ confirmEmail: v })} /></div> : null}
                <TextField className="sm:col-span-2" label={form.id ? 'New password (empty keeps the current one)' : 'Password'} name="password" type="password" autoComplete="new-password" hint="At least 12 characters. Tell it to the user in person; they can change it under their account." value={form.password} onChange={(v) => set({ password: v })} />
                </>}
              </div>
              <RoleField value={form.role} onChange={(v) => set({ role: v })} />
              <div>
                <h3 className="mb-2 text-[13.5px] font-medium">Permissions</h3>
                <div className="divide-y divide-line rounded-card border border-line">
                  <Toggle className="px-4 py-3.5" label="May upload and change website files" hint={form.role === 'viewer' ? 'Not for viewers.' : undefined} checked={form.canManageFiles} onChange={(v) => set({ canManageFiles: v })} disabled={form.role === 'viewer'} />
                  <Toggle className="px-4 py-3.5" label="May download certificates with their private keys" hint="Whoever has a private key can impersonate the website. Only for administrators." checked={form.canExportCerts} onChange={(v) => set({ canExportCerts: v })} disabled={form.role !== 'admin'} />
                </div>
              </div>
              {form.id ? (
                <div>
                  <h3 className="mb-2 text-[13.5px] font-medium">Access</h3>
                  <div className="divide-y divide-line rounded-card border border-line">
                    {form.totpEnabled && form.id !== me.id ? <Toggle className="px-4 py-3.5" label="Turn their two-factor sign-in off" hint="For a user who lost their phone. They can set it up again afterwards." checked={form.resetTOTP} onChange={(v) => set({ resetTOTP: v })} /> : null}
                    <Toggle className="px-4 py-3.5" label="Disabled" hint="Cannot sign in; API tokens stop working. Nothing is deleted." checked={form.disabled} onChange={(v) => set({ disabled: v })} disabled={form.id === me.id} />
                  </div>
                </div>
              ) : null}
              <SaveError error={save.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete user?" name={remove?.username} busy={doRemove.isPending} error={doRemove.error} onConfirm={() => remove && doRemove.mutate(remove.id)}>Their sessions and API tokens end at once. Their entries in the audit log stay.</ConfirmDialog>
    </>
  )
}

/** The three roles as tiles. An error of the server about the role shows below them. */
function RoleField({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const error = useFieldError('role')
  return (
    <div>
      <Choice label="Role" columns={3} value={value} onChange={onChange} options={roles} />
      {error ? <p role="alert" className="mt-1.5 text-[13px] text-bad">{error}</p> : null}
    </div>
  )
}
