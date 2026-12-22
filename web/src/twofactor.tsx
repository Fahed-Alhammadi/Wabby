import { useMemo } from 'react'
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
  return <div role="img" aria-label="QR code for your authenticator app" className="h-44 w-44 overflow-hidden rounded-lg bg-white p-1" dangerouslySetInnerHTML={{ __html: svg }} />
}

/** The code to scan, the key to type, and the field for the first code from the app. */
export function TotpKey({ setup, code, onCode }: { setup: TotpStart; code: string; onCode: (v: string) => void }) {
  return (
    <>
      <p className="text-muted">Scan this code with your authenticator app, or enter the key by hand.</p>
      <div className="flex flex-wrap items-start gap-4">
        <QR text={setup.uri} />
        <div className="min-w-0 flex-1 space-y-2">
          <div className="text-[12px] font-medium text-muted">Key</div>
          <Code block>{setup.secret.replace(/(.{4})/g, '$1 ').trim()}</Code>
          <CopyButton text={setup.secret} label="Copy key" />
        </div>
      </div>
      <TextField label="Code from the app" name="code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={onCode} className="max-w-48" autoFocus />
    </>
  )
}

export function RecoveryCodes({ codes }: { codes: string[] }) {
  return (
    <>
      <Notice tone="warn">Two-factor sign-in is on. Each of these codes works once instead of a code from your app, for when you lose your phone. They are shown only now.</Notice>
      <Code block>{codes.join('\n')}</Code>
      <div className="flex gap-2"><CopyButton text={codes.join('\n')} label="Copy codes" /><Button small onClick={() => download('wabby-recovery-codes.txt', codes.join('\n') + '\n')}>Download</Button></div>
    </>
  )
}
