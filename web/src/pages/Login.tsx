import { useState } from 'react'
import type { FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useSearchParams } from 'react-router-dom'
import { Eye, EyeOff, Fingerprint, KeyRound, LogIn } from 'lucide-react'
import { ApiError, get, post, setCsrf } from '../api'
import { getPasskey, passkeyError, passkeyProblem } from '../passkey'
import { Button, Code, Field, IconButton, Logo, Notice, TextField } from '../ui'

export default function Login() {
  const qc = useQueryClient()
  const [params] = useSearchParams()
  const state = useQuery({ queryKey: ['state'], queryFn: () => get<{ version: string; oidc: boolean; oidcName: string; passkeys?: boolean; setup?: string }>('/system/state', { quiet401: true }) })
  const [step, setStep] = useState<'password' | 'mfa'>('password')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [shown, setShown] = useState(false)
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
          setShown(false)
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
    <main className="grid min-h-dvh place-items-center px-4 py-6">
      <div className="grid w-full max-w-[420px] overflow-hidden rounded-[32px] border border-(--w-edge) bg-surface shadow-card lg:max-w-[960px] lg:grid-cols-2">
      <div className="relative flex flex-col justify-between gap-5 overflow-hidden p-7 text-white lg:min-h-[560px] lg:p-10" style={{ background: 'linear-gradient(160deg, #0B1220 0%, #12264F 55%, #2563EB 130%)' }}>
        {/* The brand motif: one request coming in, the routes of a proxy fanning out. */}
        <svg aria-hidden viewBox="0 0 600 800" preserveAspectRatio="none" className="absolute inset-0 h-full w-full opacity-40 [mask-image:linear-gradient(to_right,transparent_45%,#000)]">
          {[120, 250, 380, 510, 640].map((y) => <path key={y} d={`M0 400 C 200 400, 280 ${y}, 600 ${y}`} fill="none" stroke="#90b7ff" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />)}
        </svg>
        <div className="relative flex items-center gap-3">
          <Logo size={34} />
          <span className="display text-[24px] leading-none font-bold">Wabby</span>
        </div>
        <div className="relative">
          <p className="display text-[26px] leading-[1.06] font-semibold lg:text-[46px]">Serve. <br className="max-lg:hidden" />Route. <br className="max-lg:hidden" />Protect.</p>
          <p className="mt-5 max-w-[34ch] text-[15px] leading-7 text-white/80 max-lg:hidden">Your websites, the apps behind them and the rules that guard them, in one place.</p>
        </div>
        <div className="relative text-[13px] text-white/75 tnum max-lg:hidden">{state.data?.version ? `Version ${state.data.version}` : '\u00a0'}</div>
      </div>
      <div className="flex items-center justify-center p-7 lg:p-10">
      <div className="w-full max-w-[380px]">
        <div>
          {state.data?.setup ? (
            <div className="space-y-4">
              <Notice tone="warn" title="Wabby is not set up yet">{state.data.setup}</Notice>
              <p className="text-muted">Open the <Code>.env</Code> file next to <Code>docker-compose.yaml</Code>, set these two lines, then start Wabby again:</p>
              <Code block>{'WABBY_ADMIN_USERNAME=admin\nWABBY_ADMIN_PASSWORD=a-long-password-of-your-own'}</Code>
              <p className="text-muted">The password needs at least 12 characters. There is no default password.</p>
              <Button onClick={() => state.refetch()}>Check again</Button>
            </div>
          ) : (
            <form onSubmit={submit} className="space-y-5">
              <div>
                <h1 className="display">{step === 'password' ? 'Sign in' : 'Two-factor code'}</h1>
                <p className="mt-1.5 text-muted">{step === 'password' ? 'To the console of this Wabby.' : 'Enter the 6-digit code from your authenticator app, or one of your recovery codes.'}</p>
              </div>
              {error ? <Notice tone="bad">{error}</Notice> : null}
              {step === 'password' ? (
                <>
                  <TextField label="Username" value={username} onChange={setUsername} autoComplete="username" autoFocus required autoCapitalize="none" spellCheck={false} />
                  <Field label="Password">
                    {(p) => (
                      <div className="relative">
                        <input {...p} type={shown ? 'text' : 'password'} value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="current-password" autoCapitalize="none" spellCheck={false} required className="w-input h-(--w-ctl) pr-12 pl-3" />
                        {/* Its name does not repeat the word on the field, so that both can be told apart. */}
                        <IconButton icon={shown ? EyeOff : Eye} label={shown ? 'Hide what is typed' : 'Show what is typed'} className="absolute top-1/2 right-1.5 -translate-y-1/2" onClick={() => setShown(!shown)} />
                      </div>
                    )}
                  </Field>
                </>
              ) : (
                <>
                  <TextField label="Code" value={code} onChange={setCode} autoComplete="one-time-code" inputMode="text" autoFocus required mono />
                </>
              )}
              <Button type="submit" variant="primary" icon={step === 'password' ? LogIn : KeyRound} busy={busy} className="!h-11 w-full">
                {step === 'password' ? 'Sign in' : 'Verify'}
              </Button>
              {step === 'mfa' ? <Button variant="ghost" className="w-full" onClick={() => (setStep('password'), setError(null), setCode(''))}>Back</Button> : null}
              {step === 'password' && (offerPasskey || state.data?.oidc) ? <div className="flex items-center gap-3 text-[13px] text-muted"><span className="h-px flex-1 bg-line" />or<span className="h-px flex-1 bg-line" /></div> : null}
              {step === 'password' && offerPasskey ? <Button icon={Fingerprint} busy={pkBusy} className="!h-11 w-full" onClick={withPasskey}>Sign in with a passkey</Button> : null}
              {step === 'password' && state.data?.oidc ? (
                <>
                  <a href="/api/v1/auth/oidc/start" className="w-btn flex h-11 w-full items-center justify-center gap-2 border border-(--w-field-line) bg-field font-semibold transition-colors hover:border-accent"><KeyRound size={16} aria-hidden />{state.data.oidcName || 'Single sign-on'}</a>
                </>
              ) : null}
            </form>
          )}
        </div>
      </div>
      </div>
      </div>
    </main>
  )
}
