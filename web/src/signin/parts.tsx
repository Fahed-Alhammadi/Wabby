import { useEffect, useId, useMemo, useRef, useState } from 'react'
import type { InputHTMLAttributes, ReactNode } from 'react'
import qrcode from 'qrcode-generator'

export function Mark() {
  return (
    <svg width="22" height="22" viewBox="0 0 64 64" aria-hidden="true">
      <path d="M6 14h11l7 23.5L31.300 18.800h1.400L40 37.500 47 14h11L45.300 50h-9.600L32 39.300 28.300 50h-9.600L6 14z" fill="#2563EB" />
      <path d="M47 14h11L45.300 50h-5.500L47 14z" fill="#38BDF8" />
    </svg>
  )
}

export const KeyIcon = () => (
  <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true"><circle cx="8" cy="15" r="4.500" /><path d="M11.300 11.700 20 3M16 7l3 3" /></svg>
)

/** The first letter of an app on a colour that stays the same for its name. */
export function Tile({ name, small }: { name: string; small?: boolean }) {
  let n = 0
  for (const c of name) n = (n * 31 + (c.codePointAt(0) ?? 0)) % 9973
  return <span aria-hidden="true" className={`tile t${n % 8}${small ? ' small' : ''}`}>{[...name][0]?.toUpperCase() ?? '?'}</span>
}

/** One request coming in, the routes of Wabby fanning out, and the one to this app lit. */
export function Road({ app, title }: { app: { name: string; host: string } | null; title?: string }) {
  const faint = ['M0 450C240 450 330 90 700 90', 'M0 450C240 450 330 270 700 270', 'M0 450C240 450 330 630 700 630', 'M0 450C240 450 330 810 700 810']
  return (
    <div className="road">
      <svg viewBox="0 0 700 900" preserveAspectRatio="none" fill="none" aria-hidden="true">
        {faint.map((d) => <path key={d} className="faint" vectorEffect="non-scaling-stroke" d={d} />)}
        <path className="lit" vectorEffect="non-scaling-stroke" d="M0 450H700" />
        <path className="spark" vectorEffect="non-scaling-stroke" d="M0 450H700" />
      </svg>
      <div className="brand"><Mark /> Wabby</div>
      {app ? (
        <div className="where"><Tile name={app.name} /><div><b>{app.name}</b><span className="mono">{app.host}</span></div></div>
      ) : title ? <div className="where"><b>{title}</b></div> : null}
    </div>
  )
}

/** The heading of a page. It names the tab, and a new step puts the focus on it. */
export function Heading({ children, step }: { children: string; step?: string }) {
  const ref = useRef<HTMLHeadingElement>(null)
  const first = useRef(step)
  useEffect(() => void (document.title = children), [children])
  useEffect(() => {
    if (step === first.current) return
    first.current = step
    if (!document.activeElement || document.activeElement === document.body) ref.current?.focus()
  }, [step])
  return <h1 ref={ref} tabIndex={-1}>{children}</h1>
}

export function Page({ app, title, children }: { app: { name: string; host: string } | null; title?: string; children: ReactNode }) {
  return (
    <div className="page">
      <Road app={app} title={title} />
      <main className="side"><div>{children}<p className="foot"><Mark /> Protected by Wabby</p></div></main>
    </div>
  )
}

export function Input({ label, hint, className, ...rest }: { label: string; hint?: string } & InputHTMLAttributes<HTMLInputElement>) {
  const id = useId()
  return (
    <div className="field">
      <label htmlFor={id}>{label}</label>
      <input id={id} aria-describedby={hint ? id + 'h' : undefined} className={`in ${className ?? ''}`} {...rest} />
      {hint ? <p id={id + 'h'} className="hint">{hint}</p> : null}
    </div>
  )
}

export const CodeInput = (p: { value: string; onChange: (v: string) => void; label?: string }) => (
  <Input label={p.label ?? 'Code'} className="code" inputMode="text" autoComplete="one-time-code" autoCapitalize="none" spellCheck={false} maxLength={14} required autoFocus value={p.value} onChange={(e) => p.onChange(e.target.value)} />
)

export const Problem = ({ text }: { text: string | null }) => <div role="alert">{text ? <p className="note bad">{text}</p> : null}</div>

/** The key for the authenticator app: to scan, or to type. */
export function CodesKey({ secret, uri }: { secret: string; uri: string }) {
  const cells = useMemo(() => {
    const q = qrcode(0, 'M')
    q.addData(uri)
    q.make()
    const n = q.getModuleCount()
    let d = ''
    for (let y = 0; y < n; y++) for (let x = 0; x < n; x++) if (q.isDark(y, x)) d += `M${x + 2} ${y + 2}h1v1h-1z`
    return { d, size: n + 4 }
  }, [uri])
  return (
    <div className="qr">
      <svg viewBox={`0 0 ${cells.size} ${cells.size}`} role="img" aria-label="QR code for your authenticator app" shapeRendering="crispEdges"><rect width="100%" height="100%" fill="#fff" /><path d={cells.d} fill="#000" /></svg>
      <div><p className="hint">Scan this with an authenticator app such as PassAuth, Aegis, 1Password or Google Authenticator. Or type the key:</p><p className="mono key">{secret.replace(/(.{4})/g, '$1 ').trim()}</p>
        <div className="pair"><a href={uri}>Open in an authenticator app</a><CopyKey text={secret} /></div></div>
    </div>
  )
}

function CopyKey({ text }: { text: string }) {
  const [done, setDone] = useState(false)
  return <button type="button" className="plain" onClick={() => navigator.clipboard?.writeText(text).then(() => setDone(true))}>{done ? 'Copied' : 'Copy the key'}</button>
}

export function Recovery({ codes, onDone }: { codes: string[]; onDone: () => void }) {
  const [saved, setSaved] = useState(false)
  return (
    <div className="stack">
      <Heading>Save your recovery codes</Heading>
      <p className="note">Each code works once instead of a code from your app, for when you lose your phone. They are shown only now.</p>
      <pre className="codes">{codes.join('\n')}</pre>
      <button type="button" className="btn" onClick={() => navigator.clipboard?.writeText(codes.join('\n'))}>Copy the codes</button>
      <label className="tick"><input type="checkbox" checked={saved} onChange={(e) => setSaved(e.target.checked)} /> I have saved the recovery codes</label>
      <button type="button" className="btn go" disabled={!saved} onClick={onDone}>Continue</button>
    </div>
  )
}
