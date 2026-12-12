import { useState } from 'react'
import type { FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { KeyRound, LogIn, ShieldCheck } from 'lucide-react'
import { ApiError, get, post, setCsrf } from '../api'
import { Button, Code, Logo, Notice, TextField } from '../ui'

export default function Login() {
  const qc = useQueryClient()
  const [params] = useSearchParams()
  const state = useQuery({ queryKey: ['state'], queryFn: () => get<{ version: string; oidc: boolean; oidcName: string; setup?: string }>('/system/state', { quiet401: true }) })
  const [step, setStep] = useState<'password' | 'mfa'>('password')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(params.get('error'))

  const done = (r: { csrf: string }) => {
    setCsrf(r.csrf)
    qc.invalidateQueries({ queryKey: ['me'] })
  }
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      if (step === 'password') {
        const r = await post('/auth/login', { username, password }, { quiet401: true })
        if (r.mfaRequired) {
          setStep('mfa')
          setPassword('')
        } else done(r)
      } else {
        done(await post('/auth/mfa', { code: code.trim() }, { quiet401: true }))
      }
    } catch (err) {
      const a = err as ApiError
      setError(a.message)
      if (step === 'mfa' && a.status === 401 && /expired|again/i.test(a.message)) setStep('password')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex min-h-screen items-center justify-center p-4">
      <div className="w-full max-w-[400px]">
        <div className="mb-6 flex flex-col items-center text-center">
          <Logo size={52} />
          <h1 className="mt-3 text-[26px] font-bold">Wabby</h1>
          <p className="text-muted">Serve. Route. Protect.</p>
        </div>
        <div className="rounded-card border border-line bg-surface p-6">
          {state.data?.setup ? (
            <div className="space-y-3">
              <Notice tone="warn" title="Wabby is not set up yet">{state.data.setup}</Notice>
              <p className="text-[13px] text-muted">Open the <Code>.env</Code> file next to <Code>docker-compose.yaml</Code>, set these two lines, then start Wabby again:</p>
              <Code block>{'WABBY_ADMIN_USERNAME=admin\nWABBY_ADMIN_PASSWORD=a-long-password-of-your-own'}</Code>
              <p className="text-[13px] text-muted">The password needs at least 12 characters. There is no default password.</p>
              <Button onClick={() => state.refetch()}>Check again</Button>
            </div>
          ) : (
            <form onSubmit={submit} className="space-y-4">
              <h2 className="text-[18px] font-semibold">{step === 'password' ? 'Sign in' : 'Two-factor code'}</h2>
              {error ? <Notice tone="bad">{error}</Notice> : null}
              {step === 'password' ? (
                <>
                  <TextField label="Username" value={username} onChange={setUsername} autoComplete="username" autoFocus required autoCapitalize="none" spellCheck={false} />
                  <TextField label="Password" type="password" value={password} onChange={setPassword} autoComplete="current-password" required />
                </>
              ) : (
                <>
                  <p className="flex items-start gap-2 text-[13px] text-muted"><ShieldCheck size={16} className="mt-0.5 shrink-0" aria-hidden />Enter the 6-digit code from your authenticator app, or one of your recovery codes.</p>
                  <TextField label="Code" value={code} onChange={setCode} autoComplete="one-time-code" inputMode="text" autoFocus required mono />
                </>
              )}
              <Button type="submit" variant="primary" icon={step === 'password' ? LogIn : KeyRound} busy={busy} className="w-full">
                {step === 'password' ? 'Sign in' : 'Verify'}
              </Button>
              {step === 'mfa' ? <Button variant="ghost" className="w-full" onClick={() => (setStep('password'), setError(null), setCode(''))}>Back</Button> : null}
              {step === 'password' && state.data?.oidc ? (
                <>
                  <div className="flex items-center gap-3 text-[12px] text-muted"><span className="h-px flex-1 bg-line" />or<span className="h-px flex-1 bg-line" /></div>
                  <a href="/api/v1/auth/oidc/start" className="flex h-9 w-full items-center justify-center rounded-input border border-line font-medium hover:bg-raised">{state.data.oidcName || 'Single sign-on'}</a>
                </>
              ) : null}
            </form>
          )}
        </div>
        <p className="mt-4 text-center text-[12px] text-muted">
          {state.data?.version ? `Wabby ${state.data.version} · ` : ''}Locked out? Run <Code>wabby-console reset-password &lt;username&gt;</Code> in the console container.
        </p>
      </div>
    </div>
  )
}
