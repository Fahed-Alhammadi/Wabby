import { useSearchParams } from 'react-router-dom'
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ImageOff, Pencil, Plus, Trash2, Users as UsersIcon } from 'lucide-react'
import { Avatar, displayName } from '../avatar'
import { del, get, post, put } from '../api'
import type { User } from '../api'
import { useAuth } from '../data'
import { ago, fmtDate, utc } from '../lib'
import { Button, Card, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, Load, PageHeader, RowMenu, SaveError, SelectField, TextField, Toggle, errText, useToast } from '../ui'
import { Status } from '../status'

const roles = [
  {value: 'viewer', label: 'Viewer', hint: 'View the console without making changes.'},
  {value: 'operator', label: 'Operator', hint: 'Manage websites and protection.'},
  {value: 'admin', label: 'Administrator', hint: 'Manage the console, including users and roles.'},
]
export const roleLabel: Record<string, string> = { viewer: 'Viewer', operator: 'Operator', admin: 'Administrator' }
type Form = { id?: string; username: string; firstName: string; lastName: string; avatar?: string; email: string; role: string; password: string; disabled: boolean; canExportCerts: boolean; canManageFiles: boolean; resetTOTP: boolean; totpEnabled?: boolean; sso?: boolean }
const blank: Form = { username: '', firstName: '', lastName: '', email: '', role: 'operator', password: '', disabled: false, canExportCerts: false, canManageFiles: true, resetTOTP: false }

export default function Users() {
  const [params] = useSearchParams()
  const { user: me, twoFactorRequired } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const list = useQuery({ queryKey: ['users'], queryFn: () => get<User[]>('/users') })
  const [form, setForm] = useState<Form | null>(null)
  const [remove, setRemove] = useState<User | null>(null)
  const set = (p: Partial<Form>) => setForm((f) => (f ? { ...f, ...p } : f))
  const refresh = () => qc.invalidateQueries({ queryKey: ['users'] })
  const save = useMutation({ mutationFn: (f: Form) => (f.id ? put(`/users/${f.id}`, f) : post('/users', f)), onSuccess: () => (toast(form?.id ? 'User saved.' : 'User created.'), setForm(null), refresh()) })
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
              onRowClick={(u) => (save.reset(), setForm({ ...blank, ...u, password: '', resetTOTP: false }))}
              empty={<EmptyState icon={UsersIcon} title="No users" />}
              columns={[
                { key: 'user', header: 'User', sort: (u) => u.username, cell: (u) => <span className="flex items-center gap-3"><Avatar user={u} size="md" /><span className="min-w-0"><span className="font-medium">{displayName(u)}</span>{u.id === me.id ? <span className="text-muted"> (you)</span> : null}<span className="block text-[12px] text-muted">{u.username}{u.email ? ` · ${u.email}` : ''}</span></span></span> },
                { key: 'role', header: 'Role', sort: u => u.role, cell: (u) => roleLabel[u.role] ?? u.role },
                { key: '2fa', header: 'Two-factor', cell: (u) => <Status of={u.totpEnabled ? 'on' : 'off'} />, hideBelow: 'md' },
                { key: 'sso', header: 'Signs in with', cell: (u) => (u.sso ? 'Single sign-on' : 'Password'), hideBelow: 'lg' },
                { key: 'last', header: 'Last sign-in', sort: u => u.lastLoginAt ?? '', cell: (u) => (u.lastLoginAt ? <span title={utc(u.lastLoginAt)}>{ago(u.lastLoginAt)}</span> : 'Never'), hideBelow: 'md' },
                { key: 'state', header: 'State', cell: (u) => <Status of={u.disabled ? 'userDisabled' : 'userActive'} /> },
                { key: 'menu', header: '', align: 'right', width: '56px', cell: (u) => <RowMenu items={[{ label: 'Edit', icon: Pencil, onClick: () => (save.reset(), setForm({ ...blank, ...u, password: '', resetTOTP: false })) }, { label: 'Delete', icon: Trash2, danger: true, onClick: () => (doRemove.reset(), setRemove(u)), hidden: u.id === me.id }]} /> },
              ]}
            />
          )}
        </Load>
      </Card>
      <Dialog drawer open={!!form} onClose={() => setForm(null)} title={form?.id ? `Edit ${form.username}` : 'Add user'} footer={<><Button onClick={() => setForm(null)}>Cancel</Button><Button variant="primary" busy={save.isPending} onClick={() => form && save.mutate(form)}>{form?.id ? 'Save' : 'Create user'}</Button></>}>
        {form ? (
          <FormErrors error={save.error}>
            <div className="space-y-4">
              {form.id ? null : <TextField label="Username" name="username" hint="Used to sign in. Cannot be changed later." value={form.username} onChange={(v) => set({ username: v })} autoComplete="off" autoFocus />}
              {form.id && form.avatar ? (
                <div className="flex items-center gap-3">
                  <Avatar user={{ ...form, name: '', avatar: form.avatar }} size="lg" />
                  <Button small icon={ImageOff} busy={dropPicture.isPending} onClick={() => dropPicture.mutate(form.id!)}>Remove picture</Button>
                </div>
              ) : null}
              <div className="grid gap-4 sm:grid-cols-2">
                <TextField label="First name" name="firstName" value={form.firstName} onChange={(v) => set({ firstName: v })} autoComplete="off" maxLength={60} />
                <TextField label="Last name" name="lastName" value={form.lastName} onChange={(v) => set({ lastName: v })} autoComplete="off" maxLength={60} />
              </div>
              <TextField label="Email" name="email" type="email" hint="Also links a single sign-on account to this user." value={form.email} onChange={(v) => set({ email: v })} />
              <SelectField label="Role" name="role" value={form.role} onChange={(v) => set({ role: v })} options={roles} hint={roles.find(r => r.value === form.role)?.hint} />
              <TextField label={form.id ? 'New password (empty keeps the current one)' : 'Password'} name="password" type="password" autoComplete="new-password" hint="At least 12 characters. Tell it to the user in person; they can change it under their account." value={form.password} onChange={(v) => set({ password: v })} />
              <Toggle label="May upload and change website files" checked={form.canManageFiles} onChange={(v) => set({ canManageFiles: v })} disabled={form.role === 'viewer'} />
              <Toggle label="May download certificates with their private keys" hint="Administrators only. Whoever has a private key can impersonate the website." checked={form.canExportCerts} onChange={(v) => set({ canExportCerts: v })} disabled={form.role !== 'admin'} />
              {form.id && form.totpEnabled && !(twoFactorRequired && form.id === me.id) ? <Toggle label="Turn their two-factor sign-in off" hint="For a user who lost their phone. They can set it up again afterwards." checked={form.resetTOTP} onChange={(v) => set({ resetTOTP: v })} /> : null}
              {form.id ? <Toggle label="Disabled" hint="Cannot sign in; API tokens stop working. Nothing is deleted." checked={form.disabled} onChange={(v) => set({ disabled: v })} disabled={form.id === me.id} /> : null}
              {form.id ? <p className="text-[12px] text-muted">Created {fmtDate((form as any).createdAt)}.</p> : null}
              <SaveError error={save.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete user?" name={remove?.username} busy={doRemove.isPending} error={doRemove.error} onConfirm={() => remove && doRemove.mutate(remove.id)}>Their sessions and API tokens end at once. Their entries in the audit log stay.</ConfirmDialog>
    </>
  )
}
