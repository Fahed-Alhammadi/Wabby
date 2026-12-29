import { useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Apple, Download, KeyRound, Laptop, MonitorSmartphone, Smartphone, TabletSmartphone, Terminal } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { get } from '../api'
import { TimeRing } from '../certs'
import { fmtDay } from '../lib'
import { Card, Code, CopyButton, Disclosure, Load, Notice, PageHeader } from '../ui'

type OS = 'mac' | 'windows' | 'ios' | 'android' | 'linux'
const file = <b className="font-semibold">wabby-ca.pem</b>
const install = '/usr/local/share/ca-certificates/wabby-ca.crt'

const systems: { value: OS; label: string; icon: LucideIcon; steps: [string, ReactNode][] }[] = [
  { value: 'mac', label: 'macOS', icon: Apple, steps: [
    ['Open the file', <>Double-click {file} on the Mac.</>],
    ['Add it to the “System” keychain', 'So it counts for everyone who uses this Mac.'],
    ['Set it to “Always Trust”', 'Open the certificate in the keychain to find this choice.'],
  ] },
  { value: 'windows', label: 'Windows', icon: Laptop, steps: [
    ['Open the file', <>Open {file} and choose “Install Certificate”.</>],
    ['Choose “Local Machine”', 'So it counts for everyone who uses this computer.'],
    ['Pick the store', 'Choose “Trusted Root Certification Authorities”.'],
  ] },
  { value: 'ios', label: 'iPhone / iPad', icon: TabletSmartphone, steps: [
    ['Send the file to the device', <>Get {file} onto it and open it there.</>],
    ['Install the profile', 'It waits for you in Settings.'],
    ['Switch it on', 'In Settings: General, About, Certificate Trust Settings.'],
  ] },
  { value: 'android', label: 'Android', icon: Smartphone, steps: [
    ['Open the security settings', 'In Settings: Security, Encryption & credentials.'],
    ['Choose “Install a certificate”', 'Then “CA certificate”.'],
    ['Pick the file', <>Choose {file}.</>],
  ] },
  { value: 'linux', label: 'Linux', icon: Terminal, steps: [
    ['Copy the file', <>Save it as <Code>{install}</Code></>],
    ['Load it', <>Run <Code>update-ca-certificates</Code> as root.</>],
  ] },
]

// Start with the system this browser runs on.
const here = (): OS => {
  const ua = navigator.userAgent
  return /iPhone|iPad/.test(ua) ? 'ios' : /Android/.test(ua) ? 'android' : /Windows/.test(ua) ? 'windows' : /Mac/.test(ua) ? 'mac' : 'linux'
}

export default function InternalCA() {
  const ca = useQuery({ queryKey: ['certificates', 'ca'], queryFn: () => get<{ pem: string; notAfter: string; fingerprint: string }>('/certificates/ca') })
  const [os, setOS] = useState<OS>(here)
  const steps = systems.find((s) => s.value === os)!.steps
  return (
    <>
      <PageHeader title="Internal CA" description="Certificates for names that exist only on your network, such as nas.home.arpa. Wabby's own certificate authority issues them at once and renews them automatically." />
      <div className="grid items-start gap-5 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)]">
        <Card title="The authority" icon={KeyRound}>
          <Load q={ca}>
            {(d) => {
              const days = Math.max(0, Math.floor((Date.parse(d.notAfter) - Date.now()) / 86400000))
              const years = days >= 730
              return (
                <div className="space-y-5">
                  <div className="flex flex-wrap items-center gap-5">
                    <TimeRing share={Math.min(1, days / 3652)} tone={days < 90 ? 'warn' : 'ok'} value={years ? Math.round(days / 365.25) : days} unit={years ? 'years left' : 'days left'} />
                    <div className="min-w-0 flex-1 basis-44">
                      <div className="text-[16px] font-semibold">Valid until {fmtDay(d.notAfter)}</div>
                      <p className="w-hint mt-0.5">Its certificates last 90 days and renew by themselves.</p>
                    </div>
                  </div>
                  <a href="/api/v1/certificates/ca?download=1" data-main className="w-btn flex h-(--w-ctl) items-center justify-center gap-2 bg-btn px-4 font-semibold text-btn-ink transition-[filter] duration-150 hover:brightness-95"><Download size={16} aria-hidden />Download wabby-ca.pem</a>
                  <div>
                    <div className="mb-2 flex items-center justify-between gap-3">
                      <span className="text-[13.5px] font-medium">Fingerprint (SHA-256)</span>
                      <CopyButton text={d.fingerprint} label="Copy fingerprint" />
                    </div>
                    <p className="rounded-input bg-raised/60 px-3.5 py-2.5 font-mono text-[12.5px] leading-5 break-all">{d.fingerprint}</p>
                  </div>
                  <Disclosure title="View PEM certificate">
                    <Code block>{d.pem.trim()}</Code>
                    <CopyButton text={d.pem} label="Copy certificate" />
                  </Disclosure>
                </div>
              )
            }}
          </Load>
        </Card>
        <Card title="Make your devices trust it" icon={MonitorSmartphone}>
          <div className="space-y-5">
            <p className="text-muted">Until a device trusts this authority, its browser shows a warning. Install the file once on each device.</p>
            <div role="radiogroup" aria-label="Your device" className="grid grid-cols-3 gap-2 sm:grid-cols-5">
              {systems.map((s) => (
                <button key={s.value} type="button" role="radio" aria-checked={os === s.value} onClick={() => setOS(s.value)} data-on={os === s.value || undefined} className="w-tile flex-col items-center !gap-2 !p-3 !text-center text-[13px] font-semibold">
                  <span className="w-tile-icon"><s.icon size={18} aria-hidden /></span>{s.label}
                </button>
              ))}
            </div>
            <ol className="min-h-[176px]">
              {steps.map(([title, text], i) => (
                <li key={title} className="relative flex gap-4 pb-5 last:pb-0 not-last:before:absolute not-last:before:top-9 not-last:before:bottom-1 not-last:before:left-[15px] not-last:before:border-l-2 not-last:before:border-line">
                  <span aria-hidden className="grid size-8 shrink-0 place-items-center rounded-full bg-primary/15 font-semibold text-primary-ink tnum">{i + 1}</span>
                  <span className="min-w-0 pt-1">
                    <span className="block font-semibold">{title}</span>
                    <span className="mt-0.5 block text-[13px] leading-5 text-muted">{text}</span>
                  </span>
                </li>
              ))}
            </ol>
            <p className="w-hint">Firefox keeps its own list: add the file there under Settings, Certificates.</p>
            <Notice tone="warn" title="Install it only on devices you control">Whoever holds the authority's private key could issue certificates those devices accept. The key never leaves Wabby, except encrypted inside a backup. Restoring a backup brings the same authority back, so devices keep trusting it.</Notice>
          </div>
        </Card>
      </div>
    </>
  )
}
