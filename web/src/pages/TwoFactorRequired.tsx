import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { LogOut, ShieldCheck, Smartphone } from 'lucide-react'
import { CategoryIcon } from '../CategoryIcon'
import { ApiError, post } from '../api'
import { RecoveryCodes, TotpKey } from '../twofactor'
import type { TotpStart } from '../twofactor'
import { Button, FormErrors, Logo, SaveError, TextField } from '../ui'

/** What someone sees instead of the console while an administrator requires two-factor sign-in
 *  and they have not set it up. The console refuses everything else until then. */
export default function TwoFactorRequired({ username, onDone }: { username: string; onDone: () => void }) {
  const qc = useQueryClient()
  const [setup, setSetup] = useState<TotpStart | null>(null)
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const [saved, setSaved] = useState(false)
  // Not asked right after signing in. In a session that was open before, the console wants it.
  const [ask, setAsk] = useState(false)
  const [password, setPassword] = useState('')
  const start = useMutation({
    mutationFn: () => post<TotpStart>('/auth/totp/setup', { password }),
    onSuccess: setSetup,
    onError: (e) => e instanceof ApiError && e.fields.some((f) => f.field === 'password') && setAsk(true),
  })
  const enable = useMutation({ mutationFn: () => post<{ recoveryCodes: string[] }>('/auth/totp/enable', { code }), onSuccess: (r) => setCodes(r.recoveryCodes) })
  const logout = useMutation({ mutationFn: () => post('/auth/logout'), onSuccess: () => (qc.clear(), window.location.assign('/login')) })
  return (
    <main className="mx-auto flex min-h-screen w-full max-w-[600px] flex-col justify-center px-5 py-10">
      <div className="mb-6 flex items-center gap-3"><Logo size={34} /><span className="display text-[22px] font-bold">Wabby</span></div>
      <div className="rounded-window border border-line bg-surface p-6 shadow-card sm:p-8">
      <div className="flex items-center gap-4"><CategoryIcon icon={codes ? ShieldCheck : Smartphone} tone={codes ? 'green' : 'blue'} variant="page" /><h1 className="display text-[24px] leading-8 font-semibold">{codes ? 'Save your recovery codes' : 'Set up two-factor sign-in'}</h1></div>
      {codes ? (
        <div className="mt-6 space-y-5">
          <RecoveryCodes codes={codes} />
          <label className="flex cursor-pointer items-center gap-2.5 font-medium"><input type="checkbox" className="size-[18px] accent-primary" checked={saved} onChange={(e) => setSaved(e.target.checked)} /> I have saved the recovery codes</label>
          <Button variant="primary" disabled={!saved} onClick={onDone}>Open the console</Button>
        </div>
      ) : (
        <div className="mt-5 space-y-6">
          <p className="text-muted">Your account, <b className="font-semibold text-ink">{username}</b>, needs a second factor. Have an authenticator app ready, such as PassAuth, Aegis, 1Password or Google Authenticator.</p>
          {setup ? (
            <FormErrors error={enable.error}>
              <form className="space-y-6" onSubmit={(e) => (e.preventDefault(), enable.mutate())}>
                <TotpKey setup={setup} code={code} onCode={setCode} />
                <SaveError error={enable.error} />
                <Button type="submit" variant="primary" busy={enable.isPending} disabled={code.replace(/\s/g, '').length < 6}>Turn on</Button>
              </form>
            </FormErrors>
          ) : (
            <FormErrors error={start.error}>
              <form className="space-y-5" onSubmit={(e) => (e.preventDefault(), start.mutate())}>
                {ask ? <TextField label="Your password" name="password" type="password" autoComplete="current-password" hint="Asked again, so nobody else can do this at your screen." value={password} onChange={setPassword} autoFocus /> : null}
                <Button type="submit" variant="primary" busy={start.isPending} disabled={ask && !password}>Set up</Button>
                <SaveError error={start.error} />
              </form>
            </FormErrors>
          )}
          <div className="flex flex-wrap items-center gap-3 border-t border-line pt-5">
            <Button small icon={LogOut} busy={logout.isPending} onClick={() => logout.mutate()}>Sign out</Button>
            <span className="text-[13px] text-muted">Have a passkey? Sign out and sign in with it instead.</span>
          </div>
        </div>
      )}
      </div>
    </main>
  )
}
