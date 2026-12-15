import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink, Globe, Send } from 'lucide-react'
import { get, post } from './api'
import type { Certificate, Res, Site } from './api'
import { CertFields } from './certs'
import { invalidateConfig, useConfigStatus, useList } from './data'
import { blankSite, coveredBy } from './parts'
import { PublishDialog } from './shell'
import { Status } from './status'
import { Button, DefList, Dialog, FormErrors, Notice, SaveError, TextField } from './ui'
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
  return (
    <Dialog open={open} onClose={onClose} title="A secure address for the console" width={620}>
      {site ? <Live site={site} onClose={onClose} /> : <Create />}
    </Dialog>
  )
}

function Create() {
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
      <div className="space-y-4">
        <p>Passkeys work only at an address with a name and HTTPS. Wabby can serve this console at such an address itself, with its own certificate, like any other website.</p>
        <TextField label="Name" name="domains" mono placeholder="wabby.example.com" value={name} onChange={setName}
          hint="Point this name at this server first, with an A or AAAA record at your DNS provider." error={problem ?? undefined} />
        {domain && !problem ? <CertFields {...cert} domains={[domain]} suggest onChange={(p) => setCert((c) => ({ ...c, ...p }))} /> : null}
        <Notice tone="warn" title="The sign-in page will be reachable at this name">Anyone who can reach the name sees the sign-in page. Wabby locks out repeated wrong passwords. Use long passwords, or add a security profile or IP rules to this website afterwards.</Notice>
        <div className="flex items-center gap-3 border-t border-line pt-4">
          <Button variant="primary" icon={Globe} busy={busy} disabled={!domain || !!problem} onClick={create}>Create the website</Button>
          <span className="text-[13px] text-muted">It goes to the draft. You publish it in the next step.</span>
        </div>
        <SaveError error={error} />
      </div>
    </FormErrors>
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
  const certText = !cert ? 'Requested once published' : cert.status === 'valid' ? 'Ready' : cert.status === 'failed' ? `Failed: ${cert.lastError || 'see Certificates'}` : 'Being issued'
  return (
    <div className="space-y-4">
      <DefList items={[
        ['Address', <span className="font-mono">{base}</span>],
        ['Website', live ? <Status of="enabled">Published</Status> : <Status of="notPublished">In the draft, not published yet</Status>],
        ['Certificate', <Status of={certState}>{certText}</Status>],
      ]} />
      {!live ? (
        <>
          <p>Publish the draft to make the address live. The certificate is requested right after.</p>
          {status.data && status.data.changes > 1 ? <Notice tone="info">The draft has other changes too. Publishing makes all of them live; the review shows each one.</Notice> : null}
          <Button variant="primary" icon={Send} onClick={() => setPublishing(true)}>Review & publish</Button>
        </>
      ) : (
        <>
          <p>Open the console at its new address, sign in there and add the passkey on the Account page. A passkey works only at the address where it was made.</p>
          {cert?.status !== 'valid' ? <Notice tone="info">Until the certificate is ready, the browser warns about the address.</Notice> : null}
          <div className="flex flex-wrap items-center gap-3">
            <a href={url} target="_blank" rel="noreferrer" className="inline-flex h-9 items-center gap-2 rounded-input bg-primary px-3.5 font-medium text-white hover:brightness-110">Open {base} <ExternalLink size={14} aria-hidden /></a>
            <Button onClick={onClose}>Close</Button>
          </div>
          <p className="text-[13px] text-muted">If it does not open, check that the name points to this server and that ports 80 and 443 reach Wabby. The website is listed under Websites as “{site.name}”.</p>
        </>
      )}
      <PublishDialog open={publishing} onClose={() => setPublishing(false)} />
    </div>
  )
}
