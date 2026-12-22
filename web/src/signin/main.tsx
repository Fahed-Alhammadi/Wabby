import { StrictMode, useCallback, useEffect, useState } from 'react'
import type { FormEvent, ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { createPasskey, getPasskey, passkeyError, passkeyProblem } from '../passkey'
import { Failure, call } from './api'
import type { Invite, Me, State } from './api'
import { CodeInput, CodesKey, Heading, Input, KeyIcon, Page, Problem, Recovery, Tile } from './parts'
import './style.css'

const query = new URLSearchParams(location.search)
const asked = { to: query.get('to') ?? '', path: query.get('path') ?? '', try: query.get('try') ?? '' }
const refused = query.get('no') ?? ''
const canKeys = passkeyProblem() === null

/** Runs one action at a time and keeps what went wrong. */
function useAction() {
  const [busy, setBusy] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const run = useCallback(async (f: () => Promise<unknown>) => {
    setBusy(true)
    setProblem(null)
    try {
      await f()
    } catch (e) {
      setProblem(e instanceof Failure ? e.message : passkeyError(e))
    } finally {
      setBusy(false)
    }
  }, [])
  return { busy, problem, run, setProblem }
}

/** After signing in: to the website that was asked for, or to the list of apps. */
async function goOn() {
  if (asked.to) {
    const r = await call<{ url: string }>('POST', '/s/continue', asked)
    location.assign(r.url)
    return new Promise(() => {}) // the page is on its way out
  }
  location.assign('/')
}

const form = (f: () => void) => (e: FormEvent) => (e.preventDefault(), f())

function SignIn({ state, onChange }: { state: State; onChange: () => Promise<unknown> }) {
  const [step, setStep] = useState<'start' | 'password' | 'code'>(state.needsCode ? 'code' : canKeys ? 'start' : 'password')
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const { busy, problem, run, setProblem } = useAction()
  const to = (s: typeof step) => (setProblem(null), setStep(s))
  const passkey = () => run(async () => {
    const o = await call('POST', '/s/passkey/options')
    await call('POST', '/s/passkey', { state: o.state, credential: await getPasskey(o.publicKey) })
    await goOn()
  })
  const signIn = () => run(async () => {
    const r = await call('POST', '/s/password', { username: name, password })
    if (r.next === 'code') return setPassword(''), setStep('code')
    await goOn()
  })
  const verify = () => run(async () => {
    try {
      await call('POST', '/s/code', { code })
    } catch (e) {
      if (e instanceof Failure && e.code === 'expired') setStep('password')
      throw e
    }
    await goOn()
  })
  return (
    <Page app={state.app} title={state.app ? undefined : 'Your apps'}>
      <Heading step={step}>{step === 'code' ? 'Two-factor code' : 'Sign in to continue'}</Heading>
      {asked.to && !state.app ? <p className="note bad">This address is not behind this sign-in page. Open the website again.</p> : null}
      <Problem text={problem} />
      {step === 'start' ? (
        <div className="stack">
          <button type="button" className="btn go" disabled={busy} onClick={passkey}><KeyIcon /> Sign in with a passkey</button>
          <button type="button" className="btn" disabled={busy} onClick={() => to('password')}>Use a password</button>
        </div>
      ) : step === 'password' ? (
        <form className="stack" onSubmit={form(signIn)}>
          <Input label="Username" autoComplete="username" autoCapitalize="none" spellCheck={false} required autoFocus value={name} onChange={(e) => setName(e.target.value)} />
          <Input label="Password" type="password" autoComplete="current-password" required value={password} onChange={(e) => setPassword(e.target.value)} />
          <button className="btn go" disabled={busy}>Sign in</button>
          {canKeys ? <button type="button" className="plain" onClick={() => to('start')}>Use a passkey instead</button> : null}
        </form>
      ) : (
        <form className="stack" onSubmit={form(verify)}>
          <p className="muted">Enter the 6-digit code from your authenticator app, or one of your recovery codes.</p>
          <CodeInput value={code} onChange={setCode} />
          <button className="btn go" disabled={busy}>Verify</button>
          <button type="button" className="plain" onClick={() => run(async () => { to('password'); await onChange() })}>Back</button>
        </form>
      )}
    </Page>
  )
}

const signOut = async (all: boolean) => {
  await call('POST', all ? '/s/signout/all' : '/s/signout')
  location.assign('/')
}

function NotForYou({ state }: { state: State }) {
  const { busy, problem, run } = useAction()
  const who = state.me!.name || state.me!.username
  return (
    <Page app={state.app}>
      <Heading>{`You cannot open ${state.app?.open ? 'this part of ' : ''}${state.app?.name ?? 'this website'}`}</Heading>
      <p className="muted">You are signed in as {who}, and this account has no access to {state.app?.open ? 'this part of it' : 'it'}. Ask the person who runs it.</p>
      <Problem text={problem} />
      <div className="stack">
        {state.app?.open ? <a className="btn go" href={state.app.open}>Go to {state.app.name}</a> : null}
        <a className={state.app?.open ? 'btn' : 'btn go'} href="/">Your apps</a>
        <button type="button" className="btn" disabled={busy} onClick={() => run(async () => { await call('POST', '/s/signout'); location.assign(state.app?.url ?? '/') })}>Use another account</button>
      </div>
    </Page>
  )
}

function useMe() {
  const [me, setMe] = useState<Me | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const load = useCallback(() => call<Me>('GET', '/s/me').then(setMe, (e: Failure) => (e.status === 401 ? location.assign('/') : setProblem(e.message))), [])
  useEffect(() => void load(), [load])
  return { me, load, problem }
}

function Apps() {
  const { me, problem } = useMe()
  const { busy, problem: failed, run } = useAction()
  return (
    <Page app={null} title="Your apps">
      <Heading>Your apps</Heading>
      <Problem text={problem ?? failed} />
      {me ? (
        <>
          <p className="muted">Signed in as {me.name || me.username}</p>
          {me.needsSecondFactor ? <p className="note">Your account needs a second factor from now on. <a href="/account">Set it up</a> while you are signed in. Later you would need a new link.</p> : null}
          {me.apps.length ? (
            <ul className="apps">{me.apps.map((a) => <li key={a.host}><a href={a.url}><Tile small name={a.name} /><span>{a.name}<small>{a.host}</small></span></a></li>)}</ul>
          ) : <p className="note">There is no app for you yet. Ask the person who runs this.</p>}
          <div className="row">
            <a className="btn" href="/account">Account</a>
            <button type="button" className="btn" disabled={busy} onClick={() => run(() => signOut(false))}>Sign out</button>
          </div>
        </>
      ) : null}
    </Page>
  )
}

function device(ua: string) {
  const b = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'A browser'
  const os = /iPhone|iPad/.test(ua) ? 'iPhone or iPad' : /Android/.test(ua) ? 'Android' : /Mac OS X/.test(ua) ? 'Mac' : /Windows/.test(ua) ? 'Windows' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${b} on ${os}` : b
}
const when = (t: number | string) => new Date(t).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

function Section({ title, state, children }: { title: string; state?: string; children: ReactNode }) {
  return <details><summary><span>{title}</span>{state ? <span className="muted">{state}</span> : null}</summary><div className="stack">{children}</div></details>
}

function Account() {
  const { me, load, problem } = useMe()
  const { busy, problem: failed, run } = useAction()
  const [said, setSaid] = useState<string | null>(null)
  const [pw, setPw] = useState('')
  const [next, setNext] = useState('')
  const [key, setKey] = useState<{ secret: string; uri: string } | null>(null)
  const [code, setCode] = useState('')
  const [moving, setMoving] = useState(false)
  const [old, setOld] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  if (codes) return <Page app={null} title="Account"><Recovery codes={codes} onDone={() => (setCodes(null), void load())} /></Page>
  const act = (text: string, f: () => Promise<unknown>) => run(async () => {
    setSaid(null)
    await f()
    setPw('')
    setNext('')
    await load()
    setSaid(text)
  })
  const mine = me?.hasPassword ? <Input label="Your password now" type="password" autoComplete="current-password" required value={pw} onChange={(e) => setPw(e.target.value)} hint="Asked again, so nobody can do this at your screen." /> : null
  return (
    <Page app={null} title="Account">
      <Heading>Account</Heading>
      <Problem text={problem ?? failed} />
      <div role="status">{said ? <p className="note good">{said}</p> : null}</div>
      {me ? (
        <>
          <p className="muted">{me.name ? `${me.name}, username ${me.username}` : `Username ${me.username}`}</p>
          <div className="sections">
            <Section title="Passkeys" state={String(me.passkeys.length)}>
              {me.passkeys.map((k) => (
                <div className="line" key={k.id}><span>{k.name}<small>added {when(k.createdAt)}{k.lastUsedAt ? `, last used ${when(k.lastUsedAt)}` : ''}</small></span>
                  <button type="button" className="plain" aria-label={`Remove the passkey ${k.name}`} disabled={busy} onClick={() => act('Passkey removed.', () => call('DELETE', '/s/me/passkeys/' + k.id))}>Remove</button></div>
              ))}
              {canKeys ? (
                <form className="stack" onSubmit={form(() => void act('Passkey added. It works for every app here.', async () => {
                  const o = await call('POST', '/s/me/passkeys/options', { password: pw })
                  await call('POST', '/s/me/passkeys', { state: o.state, name: device(navigator.userAgent), credential: await createPasskey(o.publicKey) })
                }))}>{mine}<button className="btn" disabled={busy}><KeyIcon /> Add a passkey</button></form>
              ) : <p className="muted">This browser cannot use passkeys.</p>}
            </Section>
            <Section title={me.hasPassword ? 'Change the password' : 'Set a password'}>
              <form className="stack" onSubmit={form(() => void act('Password saved. Your other devices were signed out.', () => call('POST', '/s/me/password', { password: pw, new: next })))}>
                {mine}
                <Input label="New password" type="password" autoComplete="new-password" minLength={me.minPassword} required hint={`At least ${me.minPassword} characters.`} value={next} onChange={(e) => setNext(e.target.value)} />
                <button className="btn" disabled={busy}>Save the password</button>
              </form>
            </Section>
            {me.hasPassword ? (
              <Section title="Two-factor codes" state={me.totpEnabled ? 'On' : 'Off'}>
                {me.totpEnabled && !key ? (
                  <><p className="muted">Recovery codes left: {me.recoveryLeft}. {moving ? 'The codes you have now work until the new ones are confirmed.' : ''}</p>
                  {moving ? (
                    <form className="stack" onSubmit={form(() => void run(async () => { setKey(await call('POST', '/s/me/codes/setup', { password: pw, code: old })); setPw(''); setOld('') }))}>
                      {mine}<CodeInput label="A code of now, or a recovery code" value={old} onChange={setOld} /><button className="btn" disabled={busy}>Next</button>
                      <button type="button" className="plain" onClick={() => setMoving(false)}>Cancel</button>
                    </form>
                  ) : <button type="button" className="btn" onClick={() => setMoving(true)}>New phone or new recovery codes</button>}</>
                ) : null}
                {me.totpEnabled && !key ? moving ? null : (
                  <form className="stack" onSubmit={form(() => void act('Two-factor codes are off.', () => call('POST', '/s/me/codes/off', { password: pw })))}>{mine}<button className="btn" disabled={busy}>Turn off</button></form>
                ) : key ? (
                  <form className="stack" onSubmit={form(() => void run(async () => { const r = await call('POST', '/s/me/codes', { code }); setKey(null); setMoving(false); setCode(''); setCodes(r.recoveryCodes) }))}>
                    <CodesKey {...key} /><CodeInput label="Code from the app" value={code} onChange={setCode} /><button className="btn go" disabled={busy}>{me.totpEnabled ? 'Use this phone' : 'Turn on'}</button>
                  </form>
                ) : (
                  <form className="stack" onSubmit={form(() => void run(async () => { setKey(await call('POST', '/s/me/codes/setup', { password: pw })); setPw('') }))}>
                    <p className="muted">After your password, a code from an app on your phone is asked for.</p>{mine}<button className="btn" disabled={busy}>Set up</button>
                  </form>
                )}
              </Section>
            ) : null}
            <Section title="Where you are signed in" state={String(me.sessions.length)}>
              {me.sessions.map((s) => (
                <div className="line" key={s.id}><span>{device(s.userAgent)}{s.current ? ' (this one)' : ''}<small>{s.ip}, last used {when(s.lastSeen)}</small></span>
                  {s.current ? null : <button type="button" className="plain" disabled={busy} onClick={() => act('That device was signed out.', () => call('DELETE', '/s/me/sessions/' + s.id))}>Sign out</button>}</div>
              ))}
              <button type="button" className="btn" disabled={busy} onClick={() => run(() => signOut(true))}>Sign out everywhere</button>
            </Section>
          </div>
          <div className="row"><a className="btn" href="/">Your apps</a><button type="button" className="btn" disabled={busy} onClick={() => run(() => signOut(false))}>Sign out</button></div>
        </>
      ) : null}
    </Page>
  )
}

// The link is out of the address bar at once, but a phone may load the page again while its owner
// is in the authenticator app. This tab remembers it until it is used.
const kept = 'wabby-link'

function Join({ token }: { token: string }) {
  const [who, setWho] = useState<Invite | null>(null)
  const [step, setStep] = useState<'start' | 'password' | 'codes'>(canKeys ? 'start' : 'password')
  const [password, setPassword] = useState('')
  const [key, setKey] = useState<{ secret: string; uri: string } | null>(null)
  const [code, setCode] = useState('')
  const [codes, setCodes] = useState<string[] | null>(null)
  const { busy, problem, run } = useAction()
  useEffect(() => {
    if (token) void run(async () => {
      try {
        setWho(await call<Invite>('POST', '/s/invite', { token }))
      } catch (e) {
        if (e instanceof Failure && e.code === 'link_over') sessionStorage.removeItem(kept)
        throw e
      }
    })
  }, [run, token])
  const home = () => (sessionStorage.removeItem(kept), location.assign('/'))
  if (!token) return <Page app={null} title="Welcome"><Heading>Your link</Heading><p className="note">Open the link from your message again. This page alone does not know who you are.</p></Page>
  if (codes) return <Page app={null} title="Welcome"><Recovery codes={codes} onDone={home} /></Page>
  const accept = (withCode: boolean) => run(async () => {
    const r = await call('POST', '/s/invite/accept', { token, password, code: withCode ? code : '' })
    sessionStorage.removeItem(kept)
    if (r.recoveryCodes) setCodes(r.recoveryCodes)
    else home()
  })
  const toCodes = () => run(async () => { setKey(await call('POST', '/s/invite/codes', { token })); setStep('codes') })
  return (
    <Page app={null} title="Welcome">
      <Heading step={step}>{who ? (step === 'codes' ? 'Two-factor codes' : `Welcome${who.name ? ', ' + who.name.split(' ')[0] : ''}`) : 'Your link'}</Heading>
      <Problem text={problem} />
      {!who ? null : step === 'start' ? (
        <div className="stack">
          <p className="muted">Choose how you want to sign in{who.again ? ' from now on. What you had before stops working' : ''}. Your username is <b>{who.username}</b>.</p>
          <button type="button" className="btn go" disabled={busy} onClick={() => run(async () => {
            const o = await call('POST', '/s/invite/passkey/options', { token })
            await call('POST', '/s/invite/passkey', { token, state: o.state, name: device(navigator.userAgent), credential: await createPasskey(o.publicKey) })
            home()
          })}><KeyIcon /> Make a passkey</button>
          <p className="hint">Your fingerprint, your face or the PIN of this device. The easiest and the safest way.</p>
          <button type="button" className="btn" disabled={busy} onClick={() => setStep('password')}>Choose a password</button>
        </div>
      ) : step === 'password' ? (
        <form className="stack" onSubmit={form(() => (who.requireSecondFactor ? toCodes() : accept(false)))}>
          <Input label="Username" value={who.username} readOnly autoComplete="username" />
          <Input label="New password" type="password" autoComplete="new-password" minLength={who.minPassword} required autoFocus hint={`At least ${who.minPassword} characters.`} value={password} onChange={(e) => setPassword(e.target.value)} />
          <button className="btn go" disabled={busy}>{who.requireSecondFactor ? 'Next' : 'Save and sign in'}</button>
          {canKeys ? <button type="button" className="plain" onClick={() => setStep('start')}>Use a passkey instead</button> : null}
        </form>
      ) : key ? (
        <form className="stack" onSubmit={form(() => accept(true))}>
          <CodesKey {...key} />
          <CodeInput label="Code from the app" value={code} onChange={setCode} />
          <button className="btn go" disabled={busy}>Save and sign in</button>
        </form>
      ) : null}
    </Page>
  )
}

function App() {
  const [state, setState] = useState<State | null>(null)
  const { problem, run } = useAction()
  const app = refused || asked.to
  const load = useCallback(() => run(async () => setState(await call<State>('GET', '/s/state?app=' + encodeURIComponent(app)))), [run, app])
  const invite = location.pathname === '/invite'
  const [token] = useState(() => {
    if (!invite) return ''
    if (location.hash.length > 1) sessionStorage.setItem(kept, location.hash.slice(1))
    return sessionStorage.getItem(kept) ?? ''
  })
  useEffect(() => {
    if (!invite) void load()
    else history.replaceState(null, '', '/invite') // the link is a secret: out of the address bar
  }, [invite, load])
  if (invite) return <Join token={token} />
  if (!state) return problem ? <Page app={null} title="Wabby"><Heading>Sign in</Heading><Problem text={problem} /><button type="button" className="btn" onClick={load}>Try again</button></Page> : null
  if (!state.me) return <SignIn state={state} onChange={load} />
  if (refused) return <NotForYou state={state} />
  if (location.pathname === '/account') return <Account />
  return <Apps />
}

createRoot(document.getElementById('root')!).render(<StrictMode><App /></StrictMode>)
