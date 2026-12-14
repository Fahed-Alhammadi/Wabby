import { useState } from 'react'
import type { FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { Fingerprint, KeyRound, LogIn, ShieldCheck } from 'lucide-react'
import { ApiError, get, post, setCsrf } from '../api'
import { getPasskey, passkeyError, passkeyProblem } from '../passkey'
import { Button, Code, Logo, Notice, TextField } from '../ui'

export default function Login() {
  const qc = useQueryClient()
  const [params] = useSearchParams()
  const state = useQuery({ queryKey: ['state'], queryFn: () => get<{ version: string; oidc: boolean; oidcName: string; passkeys?: boolean; setup?: string }>('/system/state', { quiet401: true }) })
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
  const [pkBusy, setPkBusy] = useState(false)
  const withPasskey = async () => {
    setPkBusy(true)
    setError(null)
    try {
      const o = await post('/auth/passkey/options', {}, { quiet401: true })
      const credential = await getPasskey(o.publicKey)
      done(await post('/auth/passkey', { state: o.state, credential }, { quiet401: true }))
    } catch (err) {
      setError(err instanceof ApiError ? err.message : passkeyError(err))
    } finally {
      setPkBusy(false)
    }
  }
  const offerPasskey = !!state.data?.passkeys && passkeyProblem() === null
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
    <div className="grid min-h-screen lg:grid-cols-[minmax(0,5fr)_minmax(0,6fr)]">
      <div className="relative hidden flex-col justify-between overflow-hidden p-12 text-white lg:flex" style={{ background: 'linear-gradient(165deg, #070C17 0%, #0F1F45 60%, #1D4ED8 135%)' }}>
        {/* The brand motif: one request coming in, the routes of a proxy fanning out. */}
        <svg aria-hidden viewBox="0 0 600 800" preserveAspectRatio="none" className="absolute inset-0 h-full w-full opacity-[0.16]">
          {[120, 250, 380, 510, 640].map((y) => <path key={y} d={`M0 400 C 200 400, 280 ${y}, 600 ${y}`} fill="none" stroke="#38BDF8" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />)}
        </svg>
        <div className="relative flex items-center gap-3">
          <Logo size={34} />
          <span className="display text-[24px] leading-none font-bold">Wabby</span>
        </div>
        <div className="relative">
          <p className="display text-[52px] leading-[1.04] font-semibold">Serve.<br />Route.<br />Protect.</p>
          <p className="mt-5 max-w-[34ch] text-[15px] leading-6 text-white/70">Your websites, the apps behind them and the rules that guard them, in one place.</p>
        </div>
        <div className="relative text-[12px] text-white/55 tnum">{state.data?.version ? `Version ${state.data.version}` : '\u00a0'}</div>
      </div>
      <div className="flex items-center justify-center p-5 sm:p-8">
      <div className="w-full max-w-[380px]">
        <div className="mb-8 flex items-center gap-3 lg:hidden">
          <Logo size={38} />
          <div>
            <div className="display text-[22px] leading-6 font-bold">Wabby</div>
            <div className="text-[13px] text-muted">Serve. Route. Protect.</div>
          </div>
        </div>
        <div>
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
              <h1 className="display text-[28px] leading-9 font-semibold">{step === 'password' ? 'Sign in' : 'Two-factor code'}</h1>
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
              <Button type="submit" variant="primary" icon={step === 'password' ? LogIn : KeyRound} busy={busy} className="h-10 w-full">
                {step === 'password' ? 'Sign in' : 'Verify'}
              </Button>
              {step === 'mfa' ? <Button variant="ghost" className="w-full" onClick={() => (setStep('password'), setError(null), setCode(''))}>Back</Button> : null}
              {step === 'password' && (offerPasskey || state.data?.oidc) ? <div className="flex items-center gap-3 text-[12px] text-muted"><span className="h-px flex-1 bg-line" />or<span className="h-px flex-1 bg-line" /></div> : null}
              {step === 'password' && offerPasskey ? <Button icon={Fingerprint} busy={pkBusy} className="h-10 w-full" onClick={withPasskey}>Sign in with a passkey</Button> : null}
              {step === 'password' && state.data?.oidc ? (
                <>
                  <a href="/api/v1/auth/oidc/start" className="flex h-9 w-full items-center justify-center rounded-input border border-line font-medium hover:bg-raised">{state.data.oidcName || 'Single sign-on'}</a>
                </>
              ) : null}
            </form>
          )}
        </div>
        <p className="mt-8 border-t border-line pt-4 text-[12px] leading-5 text-muted">
          Locked out? Run <Code>wabby-console reset-password &lt;username&gt;</Code> in the Wabby container.
        </p>
      </div>
      </div>
    </div>
  )
}
