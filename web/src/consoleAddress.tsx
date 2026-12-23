import { useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, FileBadge, Globe, LayoutDashboard, Lock, LogIn, Send, UserRound } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Tone } from './CategoryIcon'
import { get, post } from './api'
import type { Certificate, Res, Site } from './api'
import { CertFields, Tile } from './certs'
import { RequestPath } from './flow'
import { invalidateConfig, useConfigStatus, useList } from './data'
import { blankSite, coveredBy } from './parts'
import { PublishDialog } from './shell'
import { Status } from './status'
import { Button, Dialog, FormErrors, Notice, SaveError, TextField } from './ui'
import { clone, siteAddress } from './lib'

// A website that opens the console itself, so it has a name and HTTPS. Passkeys need both, and
// the console alone listens on plain HTTP. The engine forwards the requests over a private
// socket, so the console still knows the visitor's address and that HTTPS was used.

const isConsole = (s: Res<Site>) => s.data.routes.some((r) => r.action.type === 'console')
const nameOK = (d: string) => /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/.test(d) && !/^[\d.]+$/.test(d)

export function useConsoleSite() {
  const sites = useList<Site>('sites')
  const about = useQuery({ queryKey: ['about'], queryFn: () => get<{ publicHttpPort?: number; publicHttpsPort?: number }>('/system/about'), staleTime: Infinity })
  const site = sites.data?.find(isConsole)
  return { site, url: site ? siteAddress(site.data.domains[0] ?? '', true, about.data).replace(/\/$/, '') : '' }
}

export function ConsoleAddressDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { site } = useConsoleSite()
  if (!open) return null
  return site ? <Live site={site} onClose={onClose} /> : <Create onClose={onClose} />
}

function Frame({ onClose, footer, children }: { onClose: () => void; footer: ReactNode; children: ReactNode }) {
  return (
    <Dialog open onClose={onClose} title="A secure address for the console" description="Passkeys work only at an address with a name and HTTPS." icon={Lock} tone="green" width={820} footer={footer}>
      <div className="space-y-5">{children}</div>
    </Dialog>
  )
}

function Create({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient()
  const [name, setName] = useState('')
  const [cert, setCert] = useState({ certMode: 'auto' as Site['certMode'], acmeChallenge: 'http-01', dnsProviderId: '', keyType: 'ec256' })
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const domain = name.trim().toLowerCase().replace(/^https?:\/\//, '').replace(/[/:].*$/, '')
  const problem = domain && !nameOK(domain) ? 'Write a full name such as wabby.example.com, without https:// and not an IP address.' : null
  const create = async () => {
    setBusy(true)
    setError(null)
    try {
      const site: Site = {
        ...clone(blankSite), name: 'Wabby console', type: 'console', domains: [domain], ...cert,
        tls: { enabled: true, redirectHttp: true, hsts: null }, own: { https: true, errorPage: false },
        routes: [{ name: 'Console', match: { path: '/', pathType: 'prefix' }, action: { type: 'console', console: {} } }],
      }
      if (cert.certMode === 'auto' && cert.acmeChallenge === 'dns-01' && !cert.dnsProviderId) throw new Error('Choose a DNS provider, or another way to check the name.')
      await post('/sites', { data: site })
      invalidateConfig(qc)
    } catch (e) {
      setError(e)
    } finally {
      setBusy(false)
    }
  }
  return (
    <FormErrors error={error}>
      <Frame onClose={onClose} footer={
        <>
          <span className="mr-auto self-center text-[13px] text-muted">It goes to the draft. You publish it next.</span>
          <Button variant="primary" icon={Globe} busy={busy} disabled={!domain || !!problem} onClick={create}>Create the website</Button>
        </>
      }>
        <div className="max-sm:hidden"><RequestPath label="How the console is reached" stops={[
          { key: 'you', icon: UserRound, tone: 'slate', label: 'From', value: 'You', on: true },
          { key: 'address', icon: Globe, tone: 'cyan', label: 'Address', value: domain && !problem ? domain : 'No address yet', on: !!domain && !problem },
          { key: 'https', icon: Lock, tone: 'green', label: 'HTTPS', value: ({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing' } as Record<string, string>)[cert.certMode] ?? 'On', on: !!domain && !problem },
          { key: 'signin', icon: LogIn, tone: 'indigo', label: 'Then', value: 'Sign-in page', on: true },
          { key: 'console', icon: LayoutDashboard, tone: 'blue', label: 'Opens', value: 'This console', on: true },
        ]} /></div>
        <TextField label="Name" name="domains" mono placeholder="wabby.example.com" value={name} onChange={setName}
          hint="Point it at this server first, with an A or AAAA record at your DNS provider." error={problem ?? undefined} />
        {domain && !problem ? <CertFields {...cert} domains={[domain]} suggest onChange={(p) => setCert((c) => ({ ...c, ...p }))} /> : null}
        <Notice tone="warn" title="Anyone who can reach this address sees the sign-in page">Wabby locks out repeated wrong passwords. Use long passwords, or add a security profile or IP rules to this website afterwards.</Notice>
        <SaveError error={error} />
      </Frame>
    </FormErrors>
  )
}

function Row({ icon, tone, label, children, state }: { icon: LucideIcon; tone: Tone; label: string; children: ReactNode; state?: ReactNode }) {
  return (
    <li className="flex-wrap">
      <Tile icon={icon} tone={tone} />
      <div className="min-w-0 flex-1 basis-40">
        <div className="text-[13px] text-muted">{label}</div>
        <div className="font-data font-semibold break-all">{children}</div>
      </div>
      {state}
    </li>
  )
}

function Live({ site, onClose }: { site: Res<Site>; onClose: () => void }) {
  const base = useConsoleSite().url
  const status = useConfigStatus()
  const [publishing, setPublishing] = useState(false)
  const domain = site.data.domains[0] ?? ''
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), refetchInterval: 5000 })
  const cert = coveredBy([domain], certs.data)?.[0]
  const live = status.data?.active && !status.data.pending
  const url = `${base}/settings/account`
  const certState = !cert ? 'certPending' : cert.status === 'valid' ? 'certValid' : cert.status === 'failed' ? 'failed' : 'certPending'
  const certText = !cert ? (live ? 'Being requested' : 'Requested once published') : cert.status === 'valid' ? 'Ready' : cert.status === 'failed' ? `Failed: ${cert.lastError || 'see Certificates'}` : 'Being issued'
  return (
    <>
      <Frame onClose={onClose} footer={live ? (
        <>
          <Button onClick={onClose}>Close</Button>
          <a href={url} target="_blank" rel="noreferrer" className="inline-flex h-(--w-ctl) min-w-0 items-center gap-2 rounded-input bg-btn px-4 font-medium text-btn-ink hover:brightness-110"><span className="truncate">Open {base}</span> <ExternalLink size={14} className="shrink-0" aria-hidden /></a>
        </>
      ) : <Button variant="primary" icon={Send} onClick={() => setPublishing(true)}>Review & publish</Button>}>
        <ul className="w-rows rounded-card border border-line">
          <Row icon={Globe} tone="cyan" label="Address" state={live ? <Status of="enabled">Published</Status> : <Status of="notPublished">In the draft, not published yet</Status>}>{base}</Row>
          <Row icon={FileBadge} tone="green" label="Certificate" state={<Status of={certState}>{certText}</Status>}>{cert ? cert.domains[0] : domain}</Row>
        </ul>
        {!live ? (
          <>
            <p className="text-muted">Publish the draft to make the address live. The certificate is requested right after.</p>
            {status.data && status.data.changes > 1 ? <Notice tone="info">The draft has other changes too. Publishing makes all of them live; the review shows each one.</Notice> : null}
          </>
        ) : (
          <>
            <p>Open the console there, sign in, and add the passkey on the Account page. A passkey works only at the address where it was made.</p>
            {cert?.status !== 'valid' ? <Notice tone="info">Until the certificate is ready, the browser warns about the address.</Notice> : null}
            <p className="w-hint">If it does not open, check that the name points to this server and that ports 80 and 443 reach Wabby. The website is listed under Websites as “{site.name}”.</p>
          </>
        )}
      </Frame>
      <PublishDialog open={publishing} onClose={() => setPublishing(false)} />
    </>
  )
}
