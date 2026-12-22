import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { LogOut } from 'lucide-react'
import { post } from '../api'
import { RecoveryCodes, TotpKey } from '../twofactor'
import type { TotpStart } from '../twofactor'
import { Button, FormErrors, Logo, SaveError } from '../ui'

/** What someone sees instead of the console while an administrator requires two-factor sign-in
 *  and they have not set it up. The console refuses everything else until then. */
export default function TwoFactorRequired({ username, onDone }: { username: string; onDone: () => void }) {
  const qc = useQueryClient()
  const [setup, setSetup] = useState<TotpStart | null>(null)
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const [saved, setSaved] = useState(false)
  const start = useMutation({ mutationFn: () => post<TotpStart>('/auth/totp/setup'), onSuccess: setSetup })
  const enable = useMutation({ mutationFn: () => post<{ recoveryCodes: string[] }>('/auth/totp/enable', { code }), onSuccess: (r) => setCodes(r.recoveryCodes) })
  const logout = useMutation({ mutationFn: () => post('/auth/logout'), onSuccess: () => (qc.clear(), window.location.assign('/login')) })
  return (
    <main className="mx-auto flex min-h-screen w-full max-w-[560px] flex-col justify-center px-5 py-10">
      <div className="mb-6 flex items-center gap-3"><Logo size={30} /><span className="display text-[20px] font-bold">Wabby</span></div>
      <h1 className="text-[22px] font-semibold">{codes ? 'Save your recovery codes' : 'Set up two-factor sign-in'}</h1>
      {codes ? (
        <div className="mt-4 space-y-4">
          <RecoveryCodes codes={codes} />
          <label className="flex items-center gap-2.5"><input type="checkbox" className="h-4 w-4" checked={saved} onChange={(e) => setSaved(e.target.checked)} /> I have saved the recovery codes</label>
          <Button variant="primary" disabled={!saved} onClick={onDone}>Open the console</Button>
        </div>
      ) : (
        <div className="mt-3 space-y-5">
          <p className="text-muted">This console asks for a second factor from your account, <b className="text-ink">{username}</b>. You need an authenticator app such as PassAuth, Aegis, 1Password or Google Authenticator.</p>
          {setup ? (
            <FormErrors error={enable.error}>
              <form className="space-y-4" onSubmit={(e) => (e.preventDefault(), enable.mutate())}>
                <TotpKey setup={setup} code={code} onCode={setCode} />
                <SaveError error={enable.error} />
                <Button type="submit" variant="primary" busy={enable.isPending} disabled={code.replace(/\s/g, '').length < 6}>Turn on</Button>
              </form>
            </FormErrors>
          ) : (
            <>
              <Button variant="primary" busy={start.isPending} onClick={() => start.mutate()}>Set up</Button>
              <SaveError error={start.error} />
            </>
          )}
          <div className="flex flex-wrap items-center gap-3 border-t border-line pt-4">
            <Button small icon={LogOut} busy={logout.isPending} onClick={() => logout.mutate()}>Sign out</Button>
            <span className="text-[13px] text-muted">Have a passkey? Sign out and sign in with it instead.</span>
          </div>
        </div>
      )}
    </main>
  )
}
