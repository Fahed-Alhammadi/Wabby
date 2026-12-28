import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, Fingerprint, Globe, ImagePlus, KeyRound, Laptop, LogOut, Monitor, Moon, Plus, ScanFace, ShieldCheck, Smartphone, Sun, Trash2, UserRound } from 'lucide-react'
import { ApiError, api, del, get, post, put, upload } from '../api'
import { Avatar, displayName, squarePicture } from '../avatar'
import { createPasskey, passkeyError, passkeyProblem } from '../passkey'
import { applyTheme, useAuth } from '../data'
import { ago, fmtDate } from '../lib'
import { CategoryIcon } from '../CategoryIcon'
import { Badge, Button, Choice, Dialog, FormErrors, FormSection, Load, Notice, PageHeader, SaveBar, SaveError, TextField, errText, useToast } from '../ui'
import { Status } from '../status'
import { RecoveryCodes, TotpKey } from '../twofactor'
import { SecureDialog } from '../consoleAddress'
import { useConsoleAddress } from '../secure'
import { roleLabel } from './Users'

type Passkey = { id: string; name: string; rpId: string; synced: boolean; createdAt: string; lastUsedAt: string }
type Session = { id: string; createdAt: string; lastSeen: string; ip: string; userAgent: string; current: boolean }

function browserName(ua: string) {
  const b = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : ua.split('/')[0] || 'Unknown'
  const os = /iPhone|iPad/.test(ua) ? 'iOS' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${b} on ${os}` : b
}

/** One way to sign in, or one place where you are signed in: an icon, what it is, and what you can do. */
function Line({ icon, title, text, children }: { icon: ReactNode; title: ReactNode; text: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
      <span className="w-tile-icon">{icon}</span>
      <div className="min-w-0 flex-1 basis-52">
        <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 font-semibold">{title}</div>
        <div className="w-hint">{text}</div>
      </div>
      {children ? <div className="flex flex-wrap items-center gap-2.5 max-sm:pl-[52px]">{children}</div> : null}
    </div>
  )
}

export default function Account() {
  const { user, role, isAdmin, twoFactorRequired } = useAuth()
  const { site: consoleSite, url: consoleURL } = useConsoleAddress()
  const [secureAddress, setSecureAddress] = useState(false)
  const qc = useQueryClient()
  const toast = useToast()
  const [profile, setProfile] = useState({ firstName: user.firstName, lastName: user.lastName, email: user.email, theme: user.theme || 'system' })
  const fileInput = useRef<HTMLInputElement>(null)
  const [pw, setPw] = useState({ current: '', new: '', again: '' })
  const [pwOpen, setPwOpen] = useState(false)
  const [setup, setSetup] = useState<{ secret: string; uri: string } | null>(null)
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const [allSessions, setAllSessions] = useState(false)
  const [off, setOff] = useState(false)
  const [gone, setGone] = useState(false)
  const [password, setPassword] = useState('')
  const [emailPw, setEmailPw] = useState('')
  const [setupAsk, setSetupAsk] = useState(false)
  const sessions = useQuery({ queryKey: ['sessions'], queryFn: () => get<Session[]>('/auth/sessions') })
  const me = () => qc.invalidateQueries({ queryKey: ['me'] })
  const passkeys = useQuery({ queryKey: ['passkeys'], queryFn: () => get<Passkey[]>('/auth/passkeys') })
  const [pkAdd, setPkAdd] = useState<{ name: string; password: string } | null>(null)
  const [pkGone, setPkGone] = useState<Passkey | null>(null)
  const pkProblem = passkeyProblem()
  const pkChanged = () => (qc.invalidateQueries({ queryKey: ['passkeys'] }), qc.invalidateQueries({ queryKey: ['state'] }))
  const addPasskey = useMutation({
    mutationFn: async () => {
      const o = await post('/auth/passkeys/options', { password: pkAdd!.password })
      try {
        const credential = await createPasskey(o.publicKey)
        return await post<Passkey>('/auth/passkeys', { state: o.state, name: pkAdd!.name, credential })
      } catch (e) {
        if (e instanceof ApiError) throw e
        throw new Error(passkeyError(e) ?? 'No passkey was made. Start again when you are ready.')
      }
    },
    onSuccess: (p) => (setPkAdd(null), pkChanged(), toast(`Passkey "${p.name}" added. You can sign in with it from now on.`)),
  })
  const removePasskey = useMutation({ mutationFn: (id: string) => del('/auth/passkeys/' + id), onSuccess: () => (setPkGone(null), pkChanged(), toast('Passkey removed.')), onError: (e) => toast(errText(e), 'bad') })

  const setPicture = useMutation({
    mutationFn: async (f: File) => upload('PUT', '/auth/avatar', await squarePicture(f)),
    onSuccess: () => (me(), toast('Picture saved.')),
    onError: (e) => toast(errText(e), 'bad'),
  })
  const dropPicture = useMutation({ mutationFn: () => del('/auth/avatar'), onSuccess: () => (me(), toast('Picture removed.')), onError: (e) => toast(errText(e), 'bad') })
  const saveProfile = useMutation({ mutationFn: () => put('/auth/profile', newEmail ? { ...profile, password: emailPw } : profile), onSuccess: () => (setEmailPw(''), applyTheme(profile.theme), setProfile((p) => ({ ...p, firstName: p.firstName.trim(), lastName: p.lastName.trim(), email: p.email.trim() })), me(), toast('Profile saved.')) })
  const savePw = useMutation({ mutationFn: () => put('/auth/password', { current: pw.current, new: pw.new }), onSuccess: () => (setPw({ current: '', new: '', again: '' }), setPwOpen(false), qc.invalidateQueries({ queryKey: ['sessions'] }), toast('Password changed. Your other sessions were signed out.')) })
  const startTotp = useMutation({ mutationFn: () => post<{ secret: string; uri: string }>('/auth/totp/setup', { password }), onSuccess: (r) => (setSetupAsk(false), setPassword(''), setCode(''), enable.reset(), setSetup(r)) })
  const enable = useMutation({ mutationFn: () => post<{ recoveryCodes: string[] }>('/auth/totp/enable', { code }), onSuccess: (r) => (setSetup(null), setCodes(r.recoveryCodes), me()) })
  const disable = useMutation({ mutationFn: () => post('/auth/totp/disable', { password }), onSuccess: () => (setOff(false), setPassword(''), me(), toast('Two-factor sign-in is off.')) })
  const endSession = useMutation({ mutationFn: (id: string) => del('/auth/sessions/' + id), onSuccess: () => qc.invalidateQueries({ queryKey: ['sessions'] }), onError: (e) => toast(errText(e), 'bad') })
  const logout = useMutation({ mutationFn: () => post('/auth/logout'), onSuccess: () => (qc.clear(), window.location.assign('/login')) })
  const remove = useMutation({ mutationFn: () => api('DELETE', '/auth/account', { password }), onSuccess: () => (qc.clear(), window.location.assign('/login')) })
  // The button in the top bar changes the theme too; that is not an unsaved change here.
  useEffect(() => setProfile((p) => ({ ...p, theme: user.theme || 'system' })), [user.theme])
  const saved = { firstName: user.firstName, lastName: user.lastName, email: user.email, theme: user.theme || 'system' }
  // A new address is a new way in with single sign-on, so the console asks for the password.
  // Compared as the console does it: only A to Z have small letters here.
  const plain = (email: string) => email.trim().replace(/[A-Z]/g, (c) => c.toLowerCase())
  const newEmail = plain(profile.email) !== plain(user.email)
  const dirty = JSON.stringify(profile) !== JSON.stringify(saved)
  const methods = [user.sso ? 'Single sign-on' : '', user.hasPassword ? 'Password' : '', passkeys.data?.length ? 'Passkey' : ''].filter(Boolean).join(', ') || 'Password'
  // This session first, so it is there when only the first few show.
  const places = [...(sessions.data ?? [])].sort((a, b) => Number(b.current) - Number(a.current))
  const mismatch = pw.again !== '' && pw.new !== pw.again

  return (
    <div className="mx-auto max-w-[1000px]">
      <PageHeader title="Account" icon={<CategoryIcon icon={UserRound} variant="page" />} crumbs={[{ label: 'Settings', to: '/settings' }, { label: 'Account' }]} />
      <section className="mb-8 flex flex-wrap items-center gap-x-6 gap-y-5 rounded-card border border-line bg-surface p-6 shadow-card">
        <Avatar user={user} size="lg" />
        <div className="min-w-0 flex-1 basis-60">
          <h2 className="display text-[22px] leading-7 font-semibold [overflow-wrap:anywhere]">{displayName(user)}</h2>
          <p className="mt-0.5 text-muted [overflow-wrap:anywhere]">{user.username} · {roleLabel[role] ?? role}</p>
          <div className="mt-3 flex flex-wrap items-center gap-2">
            <Button small icon={ImagePlus} busy={setPicture.isPending} title="PNG, JPEG or WebP. Cut to a square and made small in your browser before it is sent." onClick={() => fileInput.current?.click()}>{user.avatar ? 'Change picture' : 'Add picture'}</Button>
            {user.avatar ? <Button small variant="ghost" icon={Trash2} busy={dropPicture.isPending} onClick={() => dropPicture.mutate()}>Remove</Button> : null}
          </div>
        </div>
        <dl className="grid grid-cols-[auto_1fr] gap-x-5 gap-y-1.5 text-[13px]">
          <dt className="text-muted">Signs in with</dt><dd className="font-medium">{methods}</dd>
          <dt className="text-muted">Server</dt><dd className="font-medium [overflow-wrap:anywhere]">{window.location.host}</dd>
        </dl>
        <Button icon={LogOut} title="Ends this session on this device." busy={logout.isPending} onClick={() => logout.mutate()}>Log out</Button>
        <input
          ref={fileInput}
          type="file"
          accept="image/png,image/jpeg,image/webp"
          className="hidden"
          aria-label="Profile picture"
          onChange={(e) => {
            const f = e.target.files?.[0]
            e.target.value = ''
            if (f) setPicture.mutate(f)
          }}
        />
      </section>

      <FormErrors error={saveProfile.error}>
        <FormSection title="Profile" icon={UserRound} tone="purple" description="How you appear in this console.">
          <TextField label="First name" name="firstName" value={profile.firstName} onChange={(v) => setProfile({ ...profile, firstName: v })} autoComplete="given-name" maxLength={60} />
          <TextField label="Last name" name="lastName" value={profile.lastName} onChange={(v) => setProfile({ ...profile, lastName: v })} autoComplete="family-name" maxLength={60} />
          <TextField label="Email" name="email" type="email" value={profile.email} onChange={(v) => setProfile({ ...profile, email: v })} autoComplete="email" />
          {newEmail && user.hasPassword ? <TextField label="Your password" name="password" type="password" autoComplete="current-password" hint="Needed to change your email address." value={emailPw} onChange={setEmailPw} /> : null}
          <Choice label="Appearance" columns={3} value={profile.theme} onChange={(v) => setProfile({ ...profile, theme: v })} options={[
            { value: 'system', icon: Monitor, title: 'Same as this device', text: 'Follows its light and dark mode.' }, { value: 'dark', icon: Moon, title: 'Dark', text: 'Always dark.' }, { value: 'light', icon: Sun, title: 'Light', text: 'Always light.' },
          ]} />
          {saveProfile.error ? <div><SaveError error={saveProfile.error} /></div> : null}
        </FormSection>
      </FormErrors>

      <FormSection title="How you sign in" icon={KeyRound} tone="amber" description="A passkey or a second factor keeps others out, even when they know your password.">
        {user.hasPassword ? <Line icon={<KeyRound size={17} aria-hidden />} title="Password" text="Changing it signs out your other sessions.">
          <Button small onClick={() => (savePw.reset(), setPw({ current: '', new: '', again: '' }), setPwOpen(true))}>Change password</Button>
        </Line> : <Line icon={<KeyRound size={17} aria-hidden />} title="Single sign-on" text="Your account has no password. Your identity provider signs you in, and asks for a second factor if it is set up there." />}
        {user.hasPassword || user.totpEnabled ? <Line icon={<Smartphone size={17} aria-hidden />} title="Two-factor sign-in"
          text={!user.hasPassword ? 'Your account has no password, so these codes are never asked. You can turn them off.' : user.totpEnabled ? (twoFactorRequired ? 'An administrator requires it for your account, so it stays on.' : 'After your password, Wabby asks for a code from your authenticator app.') : 'A six-digit code from an app on your phone, on top of the password. Recommended for every administrator.'}>
          <Status of={user.totpEnabled ? 'on' : 'off'} />
          {user.totpEnabled
            ? twoFactorRequired ? null : <Button small onClick={() => (disable.reset(), setPassword(''), setOff(true))}>Turn off</Button>
            : <Button small variant="primary" onClick={() => (startTotp.reset(), setPassword(''), setSetupAsk(true))}>Set up</Button>}
        </Line> : null}
        <div>
          <Line icon={<Fingerprint size={17} aria-hidden />} title="Passkeys" text="Your fingerprint, your face or the PIN of your device instead of the password. No two-factor code is asked after it.">
            {pkProblem ? null : <Button small icon={Plus} onClick={() => (addPasskey.reset(), setPkAdd({ name: browserName(navigator.userAgent), password: '' }))}>Add a passkey</Button>}
          </Line>
          <div className="mt-3 sm:ml-[52px]">
            {pkProblem ? (
              <Notice tone="info">
                {pkProblem}{' '}
                {consoleSite
                  ? <>The console has one: <a className="inline-flex items-center gap-1 text-primary-ink hover:underline" href={`${consoleURL}/settings/account`} target="_blank" rel="noreferrer">{consoleURL} <ExternalLink size={12} aria-hidden /></a></>
                  : isAdmin ? 'Wabby can give the console a name and HTTPS itself.' : 'An administrator can set up a secure address for the console.'}
                {isAdmin ? <div className="mt-3"><Button small icon={Globe} onClick={() => setSecureAddress(true)}>{consoleSite ? 'Show the secure address' : 'Set up a secure address'}</Button></div> : null}
              </Notice>
            ) : null}
            <Load q={passkeys} rows={1}>
              {(rows) => rows.length === 0 ? <p className={'text-[13px] text-muted' + (pkProblem ? ' mt-3' : '')}>No passkeys yet.</p> : (
                <ul className={'divide-y divide-line rounded-card border border-line' + (pkProblem ? ' mt-3' : '')}>
                  {rows.map((p) => (
                    <li key={p.id} className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                      <ScanFace size={18} className="shrink-0 text-muted" aria-hidden />
                      <div className="min-w-0 flex-1 basis-52">
                        <div className="flex flex-wrap items-center gap-2 font-semibold">{p.name}{p.rpId !== window.location.hostname ? <Badge tone="muted">Other address</Badge> : null}</div>
                        <div className="w-hint">Works at {p.rpId} · {p.lastUsedAt ? `last used ${ago(p.lastUsedAt)}` : 'not used yet'} · {p.synced ? 'kept in a password manager' : 'on one device'} · added {fmtDate(p.createdAt)}</div>
                      </div>
                      <Button small aria-label={`Remove the passkey ${p.name}`} onClick={() => setPkGone(p)}>Remove</Button>
                    </li>
                  ))}
                </ul>
              )}
            </Load>
          </div>
        </div>
      </FormSection>

      <FormSection title="Where you are signed in" icon={Laptop} tone="teal" description={user.hasPassword ? 'Sign out what you do not know, then change your password.' : 'Sign out what you do not know.'}>
        {sessions.data ? (allSessions ? places : places.slice(0, 5)).map((s) => (
          <Line key={s.id} icon={/iPhone|Android/.test(s.userAgent) ? <Smartphone size={17} aria-hidden /> : <Laptop size={17} aria-hidden />}
            title={<>{browserName(s.userAgent)}{s.current ? <Badge tone="ok">This session</Badge> : null}</>}
            text={<>{s.ip} · active {ago(s.lastSeen)} · signed in {fmtDate(s.createdAt)}</>}>
            {s.current ? null : <Button small onClick={() => endSession.mutate(s.id)}>Sign out</Button>}
          </Line>
        )) : <div><Load q={sessions} rows={2}>{() => null}</Load></div>}
        {!allSessions && (sessions.data?.length ?? 0) > 5 ? <div><button type="button" className="text-[13px] font-medium text-primary-ink hover:underline" onClick={() => setAllSessions(true)}>Show all {sessions.data!.length} sessions</button></div> : null}
      </FormSection>

      <FormSection title="Delete account" icon={Trash2} tone="red">
        <Line icon={<Trash2 size={17} className="text-bad" aria-hidden />} title="Remove yourself from this Wabby" text="Your user, sessions and API tokens go. Websites and their configuration stay. The last administrator cannot be deleted.">
          <Button small variant="danger" icon={Trash2} onClick={() => (remove.reset(), setPassword(''), setGone(true))}>Delete my account</Button>
        </Line>
      </FormSection>
      <SaveBar dirty={dirty} busy={saveProfile.isPending} label="Save" onSave={() => saveProfile.mutate()} onUndo={() => (saveProfile.reset(), setEmailPw(''), setProfile(saved))} />

      <Dialog open={pwOpen} onClose={() => setPwOpen(false)} icon={KeyRound} title="Change password" description="Your other sessions are signed out." width={480} footer={<><Button onClick={() => setPwOpen(false)}>Cancel</Button><Button type="submit" form="change-password" variant="primary" busy={savePw.isPending} disabled={!pw.current || !pw.new || pw.new !== pw.again}>Change password</Button></>}>
        <FormErrors error={savePw.error}>
          <form id="change-password" className="space-y-5" onSubmit={(e) => (e.preventDefault(), !mismatch && savePw.mutate())}>
            <TextField label="Current password" name="current" type="password" autoComplete="current-password" value={pw.current} onChange={(v) => setPw({ ...pw, current: v })} autoFocus />
            <TextField label="New password" name="password" type="password" autoComplete="new-password" hint="At least 12 characters." value={pw.new} onChange={(v) => setPw({ ...pw, new: v })} />
            <TextField label="New password again" type="password" autoComplete="new-password" error={mismatch ? 'The two passwords differ.' : undefined} value={pw.again} onChange={(v) => setPw({ ...pw, again: v })} />
            <SaveError error={savePw.error} />
          </form>
        </FormErrors>
      </Dialog>
      <Dialog icon={Smartphone} width={480} open={setupAsk} onClose={() => setSetupAsk(false)} title="Set up two-factor sign-in" footer={<><Button onClick={() => setSetupAsk(false)}>Cancel</Button><Button type="submit" form="start-two-factor" variant="primary" busy={startTotp.isPending} disabled={!password}>Continue</Button></>}>
        <FormErrors error={startTotp.error}>
          <form id="start-two-factor" className="space-y-4" onSubmit={(e) => (e.preventDefault(), password && startTotp.mutate())}>
            <p className="text-muted">Have an authenticator app ready on your phone.</p>
            <TextField label="Your password" name="password" type="password" autoComplete="current-password" hint="Asked again, so nobody else can do this at your screen." value={password} onChange={setPassword} autoFocus />
            <SaveError error={startTotp.error} />
          </form>
        </FormErrors>
      </Dialog>
      <Dialog icon={Smartphone} open={!!setup} onClose={() => setSetup(null)} title="Set up two-factor sign-in" footer={<><Button onClick={() => setSetup(null)}>Cancel</Button><Button variant="primary" busy={enable.isPending} disabled={code.replace(/\s/g, '').length < 6} onClick={() => enable.mutate()}>Turn on</Button></>}>
        {setup ? (
          <FormErrors error={enable.error}>
            <div className="space-y-4">
              <TotpKey setup={setup} code={code} onCode={setCode} />
              <SaveError error={enable.error} />
            </div>
          </FormErrors>
        ) : null}
      </Dialog>
      <Dialog icon={ShieldCheck} tone="green" open={!!codes} onClose={() => setCodes(null)} title="Save your recovery codes" footer={<Button variant="primary" onClick={() => setCodes(null)}>I have saved them</Button>}>
        {codes ? (
          <div className="space-y-4">
            <RecoveryCodes codes={codes} />
          </div>
        ) : null}
      </Dialog>
      <Dialog icon={Smartphone} width={480} open={off} onClose={() => setOff(false)} title="Turn two-factor sign-in off" footer={<><Button onClick={() => setOff(false)}>Cancel</Button><Button variant="danger" busy={disable.isPending} disabled={user.hasPassword && !password} onClick={() => disable.mutate()}>Turn off</Button></>}>
        <FormErrors error={disable.error}>
          <div className="space-y-4">
            <p className="text-muted">{user.hasPassword ? 'Your account will be protected by the password alone.' : 'Nothing changes in how you sign in: your account has no password, so the codes were never asked.'}</p>
            {user.hasPassword ? <TextField label="Your password" name="password" type="password" autoComplete="current-password" value={password} onChange={setPassword} autoFocus /> : null}
            <SaveError error={disable.error} />
          </div>
        </FormErrors>
      </Dialog>
      {isAdmin ? <SecureDialog open={secureAddress} onClose={() => setSecureAddress(false)} /> : null}
      <Dialog icon={Fingerprint} open={!!pkAdd} onClose={() => setPkAdd(null)} title="Add a passkey" footer={<><Button onClick={() => setPkAdd(null)}>Cancel</Button><Button variant="primary" icon={Fingerprint} busy={addPasskey.isPending} disabled={user.hasPassword && !pkAdd?.password} onClick={() => addPasskey.mutate()}>Continue</Button></>}>
        {pkAdd ? (
          <FormErrors error={addPasskey.error}>
            <form className="space-y-4" onSubmit={(e) => (e.preventDefault(), (!user.hasPassword || pkAdd.password) && addPasskey.mutate())}>
              <p className="text-muted">Your browser asks next where to keep the passkey: this device, your phone, a password manager or a security key. It works only at <b className="font-semibold text-ink">{window.location.hostname}</b>.</p>
              <TextField label="Name of the passkey" name="name" hint="So you can tell your passkeys apart." value={pkAdd.name} onChange={(v) => setPkAdd({ ...pkAdd, name: v })} maxLength={60} />
              {user.hasPassword ? <TextField label="Your password" name="password" type="password" autoComplete="current-password" hint="Asked again, so nobody else can add a passkey at your screen." value={pkAdd.password} onChange={(v) => setPkAdd({ ...pkAdd, password: v })} autoFocus /> : null}
              <SaveError error={addPasskey.error} />
            </form>
          </FormErrors>
        ) : null}
      </Dialog>
      <Dialog icon={Fingerprint} tone="red" width={480} open={!!pkGone} onClose={() => setPkGone(null)} title="Remove this passkey?" footer={<><Button onClick={() => setPkGone(null)}>Cancel</Button><Button variant="danger" busy={removePasskey.isPending} onClick={() => pkGone && removePasskey.mutate(pkGone.id)}>Remove passkey</Button></>}>
        <p className="text-muted">You can no longer sign in with <b className="text-ink">{pkGone?.name}</b>. {user.hasPassword ? 'Your password keeps working.' : 'Single sign-on keeps working.'} The passkey may stay listed on your device or in your password manager: delete it there too.</p>
      </Dialog>
      <Dialog icon={Trash2} width={480} open={gone} onClose={() => setGone(false)} title="Delete your account?" footer={<><Button onClick={() => setGone(false)}>Cancel</Button><Button variant="danger" busy={remove.isPending} disabled={user.hasPassword && !password} onClick={() => remove.mutate()}>Delete account</Button></>}>
        <FormErrors error={remove.error}>
          <div className="space-y-4">
            <p className="text-muted">You are signed out at once and this account is gone. This cannot be undone.</p>
            {user.hasPassword ? <TextField label="Your password" name="password" type="password" autoComplete="current-password" value={password} onChange={setPassword} autoFocus /> : null}
            <SaveError error={remove.error} />
          </div>
        </FormErrors>
      </Dialog>
    </div>
  )
}
