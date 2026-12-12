import { useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import qrcode from 'qrcode-generator'
import { Lock, LogOut, Monitor, Save, ShieldCheck, Trash2 } from 'lucide-react'
import { api, del, get, post, put } from '../api'
import { applyTheme, useAuth } from '../data'
import { ago, download, fmtDate } from '../lib'
import { Badge, Button, Card, Code, CopyButton, DefList, Dialog, FormErrors, Load, Notice, PageHeader, SaveError, SelectField, TextField, errText, useToast } from '../ui'
import { roleLabel } from './Users'

type Session = { id: string; createdAt: string; lastSeen: string; ip: string; userAgent: string; current: boolean }

function browserName(ua: string) {
  const b = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ua.split('/')[0] || 'Unknown'
  const os = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${b} on ${os}` : b
}

function QR({ text }: { text: string }) {
  const svg = useMemo(() => {
    const q = qrcode(0, 'M')
    q.addData(text)
    q.make()
    return q.createSvgTag({ cellSize: 4, margin: 2, scalable: true })
  }, [text])
  return <div role="img" aria-label="QR code for your authenticator app" className="h-44 w-44 overflow-hidden rounded-lg bg-white p-1" dangerouslySetInnerHTML={{ __html: svg }} />
}

export default function Account() {
  const { user, role } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const [profile, setProfile] = useState({ name: user.name, email: user.email, theme: user.theme || 'system' })
  const [pw, setPw] = useState({ current: '', new: '', again: '' })
  const [setup, setSetup] = useState<{ secret: string; uri: string } | null>(null)
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const [off, setOff] = useState(false)
  const [gone, setGone] = useState(false)
  const [password, setPassword] = useState('')
  const sessions = useQuery({ queryKey: ['sessions'], queryFn: () => get<Session[]>('/auth/sessions') })
  const me = () => qc.invalidateQueries({ queryKey: ['me'] })

  const saveProfile = useMutation({ mutationFn: () => put('/auth/profile', profile), onSuccess: () => (applyTheme(profile.theme), me(), toast('Profile saved.')) })
  const savePw = useMutation({ mutationFn: () => put('/auth/password', { current: pw.current, new: pw.new }), onSuccess: () => (setPw({ current: '', new: '', again: '' }), qc.invalidateQueries({ queryKey: ['sessions'] }), toast('Password changed. Your other sessions were signed out.')) })
  const startTotp = useMutation({ mutationFn: () => post<{ secret: string; uri: string }>('/auth/totp/setup'), onSuccess: (r) => (setCode(''), enable.reset(), setSetup(r)), onError: (e) => toast(errText(e), 'bad') })
  const enable = useMutation({ mutationFn: () => post<{ recoveryCodes: string[] }>('/auth/totp/enable', { code }), onSuccess: (r) => (setSetup(null), setCodes(r.recoveryCodes), me()) })
  const disable = useMutation({ mutationFn: () => post('/auth/totp/disable', { password }), onSuccess: () => (setOff(false), setPassword(''), me(), toast('Two-factor sign-in is off.')) })
  const endSession = useMutation({ mutationFn: (id: string) => del('/auth/sessions/' + id), onSuccess: () => qc.invalidateQueries({ queryKey: ['sessions'] }), onError: (e) => toast(errText(e), 'bad') })
  const logout = useMutation({ mutationFn: () => post('/auth/logout'), onSuccess: () => (qc.clear(), window.location.assign('/login')) })
  const remove = useMutation({ mutationFn: () => api('DELETE', '/auth/account', { password }), onSuccess: () => (qc.clear(), window.location.assign('/login')) })
  const mismatch = pw.again !== '' && pw.new !== pw.again

  return (
    <>
      <PageHeader title="Account" crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'Account' }]} />
      <div className="max-w-[860px] space-y-4">
        <Card title="Details">
          <FormErrors error={saveProfile.error}>
            <div className="space-y-4">
              <DefList items={[['Username', user.username], ['Role', roleLabel[role] ?? role], ['Signs in with', user.sso ? 'Single sign-on or password' : 'Password'], ['Server', window.location.host]]} />
              <div className="grid gap-4 sm:grid-cols-2">
                <TextField label="Name" value={profile.name} onChange={(v) => setProfile({ ...profile, name: v })} autoComplete="name" />
                <TextField label="Email" type="email" value={profile.email} onChange={(v) => setProfile({ ...profile, email: v })} autoComplete="email" />
              </div>
              <SelectField label="Appearance" value={profile.theme} onChange={(v) => setProfile({ ...profile, theme: v })} options={[{ value: 'system', label: 'Same as this device' }, { value: 'dark', label: 'Dark' }, { value: 'light', label: 'Light' }]} className="max-w-64" />
              <Button variant="primary" icon={Save} busy={saveProfile.isPending} onClick={() => saveProfile.mutate()}>Save</Button>
              <SaveError error={saveProfile.error} />
            </div>
          </FormErrors>
        </Card>

        <Card title="Password" icon={Lock}>
          <FormErrors error={savePw.error}>
            <form className="space-y-4" onSubmit={(e) => (e.preventDefault(), !mismatch && savePw.mutate())}>
              <TextField label="Current password" name="current" type="password" autoComplete="current-password" value={pw.current} onChange={(v) => setPw({ ...pw, current: v })} className="max-w-96" />
              <div className="grid max-w-[640px] gap-4 sm:grid-cols-2">
                <TextField label="New password" name="password" type="password" autoComplete="new-password" hint="At least 12 characters." value={pw.new} onChange={(v) => setPw({ ...pw, new: v })} />
                <TextField label="New password again" type="password" autoComplete="new-password" error={mismatch ? 'The two passwords differ.' : undefined} value={pw.again} onChange={(v) => setPw({ ...pw, again: v })} />
              </div>
              <Button type="submit" busy={savePw.isPending} disabled={!pw.current || !pw.new || pw.new !== pw.again}>Change password</Button>
              <SaveError error={savePw.error} />
            </form>
          </FormErrors>
        </Card>

        <Card title="Two-factor sign-in" icon={ShieldCheck} actions={user.totpEnabled ? <Badge tone="ok">On</Badge> : <Badge tone="muted">Off</Badge>}>
          {user.totpEnabled ? (
            <div className="space-y-3">
              <p className="text-muted">After your password, Wabby asks for a code from your authenticator app.</p>
              <Button onClick={() => (disable.reset(), setPassword(''), setOff(true))}>Turn off</Button>
            </div>
          ) : (
            <div className="space-y-3">
              <p className="text-muted">Adds a six-digit code from an authenticator app (1Password, Aegis, Google Authenticator, PassAuth, …) to your sign-in. Recommended for every administrator.</p>
              <Button variant="primary" busy={startTotp.isPending} onClick={() => startTotp.mutate()}>Set up</Button>
            </div>
          )}
        </Card>

        <Card title="Where you are signed in" icon={Monitor} pad={false}>
          <Load q={sessions}>
            {(rows) => (
              <ul className="divide-y divide-line/60">
                {rows.map((s) => (
                  <li key={s.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                    <div className="min-w-0 flex-1">
                      <div className="font-medium">{browserName(s.userAgent)} {s.current ? <Badge tone="ok">This session</Badge> : null}</div>
                      <div className="text-[13px] text-muted"><span className="font-mono">{s.ip}</span> · active {ago(s.lastSeen)} · signed in {fmtDate(s.createdAt)}</div>
                    </div>
                    {s.current ? null : <Button small onClick={() => endSession.mutate(s.id)}>Sign out</Button>}
                  </li>
                ))}
              </ul>
            )}
          </Load>
        </Card>

        <Card>
          <div className="flex flex-wrap items-center gap-3">
            <Button icon={LogOut} busy={logout.isPending} onClick={() => logout.mutate()}>Log out</Button>
            <span className="text-[13px] text-muted">Ends this session on this device.</span>
          </div>
        </Card>

        <Card title="Delete account">
          <div className="space-y-3">
            <p className="text-muted">Removes your user, sessions and API tokens from this Wabby installation. Websites and their configuration stay. The last administrator cannot be deleted.</p>
            <Button variant="danger" icon={Trash2} onClick={() => (remove.reset(), setPassword(''), setGone(true))}>Delete my account</Button>
          </div>
        </Card>
      </div>

      <Dialog open={!!setup} onClose={() => setSetup(null)} title="Set up two-factor sign-in" footer={<><Button onClick={() => setSetup(null)}>Cancel</Button><Button variant="primary" busy={enable.isPending} disabled={code.replace(/\s/g, '').length < 6} onClick={() => enable.mutate()}>Turn on</Button></>}>
        {setup ? (
          <FormErrors error={enable.error}>
            <div className="space-y-4">
              <p className="text-muted">Scan this code with your authenticator app, or enter the key by hand.</p>
              <div className="flex flex-wrap items-start gap-4">
                <QR text={setup.uri} />
                <div className="min-w-0 flex-1 space-y-2">
                  <div className="text-[12px] font-medium text-muted">Key</div>
                  <Code block>{setup.secret.replace(/(.{4})/g, '$1 ').trim()}</Code>
                  <CopyButton text={setup.secret} label="Copy key" />
                </div>
              </div>
              <TextField label="Code from the app" name="code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={setCode} className="max-w-48" autoFocus />
              <SaveError error={enable.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
      <Dialog open={!!codes} onClose={() => setCodes(null)} title="Save your recovery codes" footer={<Button variant="primary" onClick={() => setCodes(null)}>I have saved them</Button>}>
        {codes ? (
          <div className="space-y-4">
            <Notice tone="warn">Two-factor sign-in is on. Each of these codes works once instead of a code from your app, for when you lose your phone. They are shown only now.</Notice>
            <Code block>{codes.join('\n')}</Code>
            <div className="flex gap-2"><CopyButton text={codes.join('\n')} label="Copy codes" /><Button small onClick={() => download('wabby-recovery-codes.txt', codes.join('\n') + '\n')}>Download</Button></div>
          </div>
        ) : null}
      </Dialog>
      <Dialog open={off} onClose={() => setOff(false)} title="Turn two-factor sign-in off" footer={<><Button onClick={() => setOff(false)}>Cancel</Button><Button variant="danger" busy={disable.isPending} disabled={!password} onClick={() => disable.mutate()}>Turn off</Button></>}>
        <FormErrors error={disable.error}>
          <div className="space-y-4">
            <p className="text-muted">Your account will be protected by the password alone.</p>
            <TextField label="Your password" name="password" type="password" autoComplete="current-password" value={password} onChange={setPassword} autoFocus />
            <SaveError error={disable.error} />
          </div>
        </FormErrors>
      </Dialog>
      <Dialog open={gone} onClose={() => setGone(false)} title="Delete your account?" footer={<><Button onClick={() => setGone(false)}>Cancel</Button><Button variant="danger" busy={remove.isPending} disabled={!password} onClick={() => remove.mutate()}>Delete account</Button></>}>
        <FormErrors error={remove.error}>
          <div className="space-y-4">
            <p className="text-muted">You are signed out at once and cannot sign in again. This cannot be undone.</p>
            <TextField label="Your password" name="password" type="password" autoComplete="current-password" value={password} onChange={setPassword} autoFocus />
            <SaveError error={remove.error} />
          </div>
        </FormErrors>
      </Dialog>
    </>
  )
}
