import { useMemo } from 'react'
import type { ReactNode } from 'react'
import { Download } from 'lucide-react'
import qrcode from 'qrcode-generator'
import { download } from './lib'
import { Button, Code, CopyButton, Notice, TextField } from './ui'

// The parts of the two-factor setup, used by the Account page and by the page an administrator's
// rule sends people to (pages/TwoFactorRequired.tsx).

export type TotpStart = { secret: string; uri: string }

function QR({ text }: { text: string }) {
  const svg = useMemo(() => {
    const q = qrcode(0, 'M')
    q.addData(text)
    q.make()
    return q.createSvgTag({ cellSize: 4, margin: 2, scalable: true })
  }, [text])
  return <div role="img" aria-label="QR code for your authenticator app" className="size-44 shrink-0 overflow-hidden rounded-card bg-white p-2 ring-1 ring-line" dangerouslySetInnerHTML={{ __html: svg }} />
}

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <div className="flex gap-3.5">
      <span className="mt-px grid size-6 shrink-0 place-items-center rounded-full bg-primary text-[13px] font-semibold text-white" aria-hidden>{n}</span>
      <div className="min-w-0 flex-1">
        <p className="mb-3 font-semibold">{title}</p>
        {children}
      </div>
    </div>
  )
}

/** The code to scan, the key to type, and the field for the first code from the app. */
export function TotpKey({ setup, code, onCode }: { setup: TotpStart; code: string; onCode: (v: string) => void }) {
  return (
    <div className="space-y-6">
      <Step n={1} title="Scan this with your authenticator app">
        <div className="flex flex-wrap items-center gap-5">
          <QR text={setup.uri} />
          <div className="min-w-0 flex-1 basis-48 space-y-2.5">
            <p className="w-hint">No camera? Enter this key by hand.</p>
            <Code block>{setup.secret.replace(/(.{4})/g, '$1 ').trim()}</Code>
            <CopyButton text={setup.secret} label="Copy key" />
          </div>
        </div>
      </Step>
      <Step n={2} title="Enter the code the app shows">
        <TextField label="Code from the app" name="code" inputMode="numeric" autoComplete="one-time-code" placeholder="123 456" value={code} onChange={onCode} className="max-w-52" autoFocus />
      </Step>
    </div>
  )
}

export function RecoveryCodes({ codes }: { codes: string[] }) {
  return (
    <>
      <Notice tone="warn" title="These codes are shown only now">Two-factor sign-in is on. Each code works once instead of a code from your app, for when you lose your phone.</Notice>
      <ol className="grid grid-cols-2 gap-x-6 gap-y-2 rounded-card border border-line bg-field px-5 py-4 font-mono text-[14px]">{codes.map((c) => <li key={c}>{c}</li>)}</ol>
      <div className="flex gap-2"><CopyButton text={codes.join('\n')} label="Copy codes" /><Button small icon={Download} onClick={() => download('wabby-recovery-codes.txt', codes.join('\n') + '\n')}>Download</Button></div>
    </>
  )
}
