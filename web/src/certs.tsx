// Everything a certificate needs, in the place where it is asked for: the Let's Encrypt account,
// the DNS provider and the request itself. No screen sends the person elsewhere first.
import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, CloudCog, FileKey2, Mail, Plus } from 'lucide-react'
import { ApiError, get, post, put } from './api'
import type { Certificate, DNSProvider, DNSProviderType, Job, Res } from './api'
import { useAuth, useList } from './data'
import { cls } from './lib'
import { EditDialog, JobView, KEY_TYPES, KEY_TYPE_HINT, coveredBy } from './parts'
import { Button, Choice, Dialog, Field, FormErrors, ListField, Notice, SaveError, SecretField, SelectField, TextField, Toggle, useToast } from './ui'
import { Dropdown } from './pick'

// ---- the Let's Encrypt account ----

export type Account = { ready: boolean; emailSet: boolean; agreeTos: boolean; directory: string; canEdit: boolean; email?: string }

export function useAccount() {
  return useQuery({ queryKey: ['certificates', 'account'], queryFn: () => get<Account>('/certificates/account') })
}

/** The two things Let's Encrypt asks for once, kept in a form that another screen can save. */
export function useAccountSetup() {
  const q = useAccount()
  const qc = useQueryClient()
  const [email, setEmail] = useState('')
  const [agree, setAgree] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [busy, setBusy] = useState(false)
  useEffect(() => {
    if (!q.data) return
    setEmail((e) => e || q.data.email || '')
    setAgree((a) => a || q.data.agreeTos)
  }, [q.data])
  const local = !/^[^\s@]+@[^\s@]+$/.test(email.trim()) ? 'Enter your email address.' : !agree ? "Agree to the Let's Encrypt terms to go on." : null
  const save = async () => {
    setError(null)
    setBusy(true)
    try {
      await put('/certificates/account', { email: email.trim(), agreeTos: agree })
      await qc.invalidateQueries({ queryKey: ['certificates', 'account'] })
      qc.invalidateQueries({ queryKey: ['settings'] })
    } catch (e) {
      setError(e)
      throw e
    } finally {
      setBusy(false)
    }
  }
  return { account: q.data, needed: !!q.data && !q.data.ready, canEdit: !!q.data?.canEdit, email, setEmail, agree, setAgree, error, busy, local, save }
}
type Setup = ReturnType<typeof useAccountSetup>

const terms = <a className="text-primary-ink hover:underline" href="https://letsencrypt.org/repository/" target="_blank" rel="noreferrer">Let's Encrypt Subscriber Agreement</a>

/** The fields of the account, to sit inside a larger form. Nothing shows once the account is set. */
export function AccountFields({ setup, compact }: { setup: Setup; compact?: boolean }) {
  if (!setup.needed) return null
  if (!setup.canEdit) {
    return <Notice tone="warn" title="Let's Encrypt is not set up yet">An administrator has to enter a contact email and agree to the terms once, under HTTPS, Let's Encrypt account. Until then a request waits.</Notice>
  }
  return (
    <FormErrors error={setup.error}>
      <div className="rounded-card border border-primary/30 bg-primary/[0.06] p-4">
        <div className="flex items-start gap-3">
          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px] bg-primary/15 text-primary-ink"><Mail size={16} aria-hidden /></span>
          <div className="min-w-0 flex-1">
            <div className="font-semibold">Let's Encrypt asks for this once</div>
            <p className="mt-0.5 text-[13px] text-muted">A contact address, and that you accept its terms. Wabby keeps both for every later certificate.</p>
          </div>
        </div>
        <div className={cls('mt-3.5 grid gap-3.5', !compact && 'sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] sm:items-start')}>
          <TextField label="Your email address" name="email" type="email" autoComplete="email" placeholder="you@example.com" hint="Let's Encrypt writes here only about problems with your certificates." value={setup.email} onChange={setup.setEmail} />
          <div className={cls(!compact && 'sm:pt-6')}>
            <Toggle label={<>I agree to the {terms}</>} checked={setup.agree} onChange={setup.setAgree} />
          </div>
        </div>
        {setup.error && !(setup.error instanceof ApiError && setup.error.fields.length) ? <div className="mt-3"><SaveError error={setup.error} /></div> : null}
      </div>
    </FormErrors>
  )
}

/** The same fields with their own Save button, for a page where nothing else is being saved. */
export function AccountSetupCard({ compact, className }: { compact?: boolean; className?: string }) {
  const setup = useAccountSetup()
  const toast = useToast()
  if (!setup.needed) return null
  return (
    <div className={className}>
      <AccountFields setup={setup} compact={compact} />
      {setup.canEdit ? (
        <div className="mt-2.5 flex items-center gap-3">
          <Button variant="primary" small busy={setup.busy} disabled={!!setup.local} onClick={() => setup.save().then(() => toast("Saved. Wabby can now ask Let's Encrypt for certificates."), () => {})}>Save and continue</Button>
          {setup.local ? <span className="text-[12px] text-muted">{setup.local}</span> : null}
        </div>
      ) : null}
    </div>
  )
}

// ---- DNS providers ----

// The field "token" lives on the provider itself, every other field under "credentials".
const fieldName = (key: string) => (key === 'token' ? 'token' : 'credentials.' + key)

export function useProviderTypes() {
  return useQuery({ queryKey: ['dns-provider-types'], queryFn: () => get<DNSProviderType[]>('/dns-provider-types'), staleTime: Infinity })
}

/** Add or edit a DNS provider. It opens on top of whatever asked for it. */
export function DnsProviderDialog({ item, onClose, onSaved }: { item: Res<DNSProvider> | 'new' | null; onClose: () => void; onSaved?: (r: Res<DNSProvider>) => void }) {
  const types = useProviderTypes()
  const typeOf = (id: string) => types.data?.find((t) => t.id === id)
  return (
    <EditDialog kind="dns-providers" item={item} blank={{ name: typeOf('cloudflare')?.label ?? 'Cloudflare', type: 'cloudflare', token: '', credentials: {} } as DNSProvider} noun="DNS provider" onClose={onClose} onSaved={onSaved}>
      {(v, set, isNew) => {
        const type = typeOf(v.type)
        const creds = v.credentials ?? {}
        return (
          <>
            <SelectField
              label="Provider"
              name="type"
              value={v.type}
              // Values of one provider mean nothing to another, so a change starts empty.
              onChange={(x) => set({ type: x, token: '', tokenSet: false, credentials: {}, name: v.name && v.name !== type?.label ? v.name : (typeOf(x)?.label ?? x) })}
              options={(types.data ?? [{ id: v.type, label: v.type }]).map((t) => ({ value: t.id, label: t.label }))}
              hint="Where the DNS records of your domain are managed. This is not always where the domain was bought."
            />
            {type?.fields.map((f) => {
              const value = String((f.key === 'token' ? v.token : creds[f.key]) ?? '')
              const change = (x: string) => (f.key === 'token' ? set({ token: x }) : set({ credentials: { ...creds, [f.key]: x } }))
              const label = f.optional ? `${f.label} (optional)` : f.label
              return f.secret ? (
                <SecretField key={f.key} label={label} name={fieldName(f.key)} isSet={!isNew && !!(f.key === 'token' ? v.tokenSet : creds[f.key + 'Set'])} value={value} onChange={change} hint={f.hint} />
              ) : (
                <TextField key={f.key} label={label} name={fieldName(f.key)} value={value} onChange={change} placeholder={f.placeholder} hint={f.hint} />
              )
            })}
            <TextField label="Name in Wabby" name="name" value={v.name} onChange={(x) => set({ name: x })} hint="How this provider is listed. Change it when you have more than one account at the same service." />
            <Notice tone="info" title="Give Wabby as little access as possible">{type?.note ? type.note + ' ' : ''}Secret values are stored encrypted and never shown again. They are tested the first time a certificate is requested through this provider.</Notice>
          </>
        )
      }}
    </EditDialog>
  )
}

/** Choose a DNS provider, or add one without leaving the form. */
export function DnsProviderSelect({ value, onChange, name = 'dnsProviderId' }: { value: string; onChange: (id: string) => void; name?: string }) {
  const { canWrite } = useAuth()
  const list = useList<DNSProvider>('dns-providers')
  const types = useProviderTypes()
  const [add, setAdd] = useState(false)
  const rows = list.data ?? []
  const typeLabel = (id: string) => types.data?.find((t) => t.id === id)?.label ?? id
  // With exactly one provider there is nothing to choose.
  useEffect(() => {
    if (!value && rows.length === 1) onChange(rows[0].id)
  }, [value, rows.length]) // eslint-disable-line
  return (
    <>
      {rows.length === 0 && list.data ? (
        <div>
          <div className="mb-1.5 text-[13px] font-medium">DNS provider</div>
          <div className="flex flex-wrap items-center gap-3 rounded-card border border-dashed border-line px-4 py-3.5">
            <CloudCog size={20} className="shrink-0 text-muted" aria-hidden />
            <p className="min-w-0 flex-1 basis-56 text-[13px] text-muted">Wabby proves that the domain is yours by adding a DNS record. For that it needs access to the service that holds your DNS records, such as Cloudflare.</p>
            {canWrite ? <Button variant="primary" small icon={Plus} onClick={() => setAdd(true)}>Add a DNS provider</Button> : null}
          </div>
        </div>
      ) : (
        <Field label="DNS provider" name={name} hint="The service that holds the DNS records of these domains.">
          {(p) => (
            <div className="flex gap-2">
              <Dropdown {...p} value={value} onChange={onChange} placeholder="Choose a provider…" options={rows.map((r) => ({ value: r.id, label: r.name, hint: r.name === typeLabel(r.data.type) ? undefined : typeLabel(r.data.type), icon: CloudCog }))} className="min-w-0 flex-1" />
              {canWrite ? <Button icon={Plus} onClick={() => setAdd(true)}>Add</Button> : null}
            </div>
          )}
        </Field>
      )}
      <DnsProviderDialog item={add ? 'new' : null} onClose={() => setAdd(false)} onSaved={(r) => onChange(r.id)} />
    </>
  )
}

// ---- how Let's Encrypt checks a domain ----

export const challenges = [
  { value: 'http-01', title: 'Over HTTP', text: 'Port 80 of this server must be reachable from the internet. The usual choice.' },
  { value: 'tls-alpn-01', title: 'Over TLS', text: 'Port 443 must be reachable. For servers where port 80 is closed.' },
  { value: 'dns-01', title: 'Through DNS', text: 'For wildcards, and for servers the internet cannot reach. Needs a DNS provider.' },
] as const

export function ChallengeChoice({ value, onChange, wildcard }: { value: string; onChange: (v: string) => void; wildcard: boolean }) {
  // A wildcard can only be proven through DNS, so the choice makes itself.
  useEffect(() => {
    if (wildcard && value !== 'dns-01') onChange('dns-01')
  }, [wildcard, value]) // eslint-disable-line
  if (wildcard) return <Notice tone="info">Wildcard domains require DNS verification. Choose the provider that manages your domain.</Notice>
  return <SelectField label="Domain verification" value={value || 'http-01'} onChange={onChange}
    options={challenges.map(c => ({ value: c.value, label: c.title, hint: c.text }))}
    hint={challenges.find(c => c.value === (value || 'http-01'))?.text} />
}

// ---- request a certificate: one window from the domain to the result ----

const blankRequest = { source: 'acme', domains: [] as string[], challenge: 'http-01', dnsProviderId: '', keyType: 'ec256', name: '' }

export function RequestCertificateDialog({ open, onClose, domains }: { open: boolean; onClose: () => void; domains?: string[] }) {
  // A fresh form every time the window opens: nothing of the last request is left in it.
  return open ? <RequestForm onClose={onClose} domains={domains} /> : null
}

function RequestForm({ onClose, domains }: { onClose: () => void; domains?: string[] }) {
  const open = true
  const qc = useQueryClient()
  const setup = useAccountSetup()
  const providers = useList<DNSProvider>('dns-providers')
  const [req, setReq] = useState({ ...blankRequest, domains: domains ?? [] })
  const [error, setError] = useState<unknown>(null)
  const [local, setLocal] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [job, setJob] = useState<string | null>(null)
  const [result, setResult] = useState<boolean | null>(null)
  const acme = req.source === 'acme'
  const wildcard = req.domains.some((d) => d.trim().startsWith('*.'))
  const provider = providers.data?.find((p) => p.id === req.dnsProviderId)
  const names = req.domains.length > 3 ? `${req.domains.slice(0, 3).join(', ')} and ${req.domains.length - 3} more` : req.domains.join(', ')
  const check = (): string | null => {
    if (!req.domains.length) return 'Enter at least one domain.'
    if (acme && req.challenge === 'dns-01' && !req.dnsProviderId) return 'Choose the DNS provider, or add one.'
    if (acme && setup.needed && setup.canEdit) return setup.local
    return null
  }
  const send = async () => {
    const problem = check()
    setLocal(problem)
    if (problem) return
    setBusy(true)
    setError(null)
    try {
      // The account is saved in the same step, so a first request needs no trip to Settings.
      if (acme && setup.needed && setup.canEdit) await setup.save()
      const r = await post<{ job: Job }>('/certificates/request', req)
      qc.invalidateQueries({ queryKey: ['certificates'] })
      setJob(r.job.id)
    } catch (e) {
      setError(e)
    } finally {
      setBusy(false)
    }
  }
  const finish = () => {
    qc.invalidateQueries({ queryKey: ['certificates'] })
    onClose()
  }
  if (job) {
    return (
      <Dialog open={open} onClose={finish} title="Requesting the certificate" width={640} footer={<Button variant={result === null ? 'secondary' : 'primary'} onClick={finish}>Close</Button>}>
        <div className="space-y-4">
          <JobView id={job} onDone={setResult} />
          {result === true ? <Notice tone="ok" title="The certificate is ready">Wabby uses it at once for {names}, and renews it by itself{acme ? '' : ' before it runs out'}.</Notice> : null}
          {result === false ? <Notice tone="bad" title="The request did not go through">The lines above say why. Fix it, then choose “Try again now” on the certificate. Wabby also tries again by itself later.</Notice> : null}
          {result === null ? <p className="text-[13px] text-muted">You can close this window. The request goes on, and the list shows the result.</p> : null}
        </div>
      </Dialog>
    )
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title="Request a certificate"
      width={720}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" icon={FileKey2} busy={busy} onClick={send}>Request certificate</Button>
        </>
      }
    >
      <FormErrors error={error}>
        <div className="space-y-5">
          <p className="text-[13px] text-muted">A website with HTTPS gets its certificate by itself. Request one here for a name that no website uses yet, or for a wildcard that several websites share.</p>
          <ListField label="Domains" name="domains" value={req.domains} onChange={(v) => setReq((r) => ({ ...r, domains: v }))} placeholder="app.example.com" hint="All of them go into one certificate. *.example.com covers every subdomain." />
          <Choice
            label="Who issues it"
            value={req.source as 'acme' | 'internal'}
            onChange={(v) => setReq((r) => ({ ...r, source: v }))}
            options={[
              { value: 'acme', title: "Let's Encrypt", text: 'Free, and trusted by every browser. For names on the public internet.' },
              { value: 'internal', title: 'Internal CA', text: 'Issued at once, for names on your own network. Devices must trust the Wabby CA.' },
            ]}
          />
          {acme ? <ChallengeChoice value={req.challenge} wildcard={wildcard} onChange={(v) => setReq((r) => ({ ...r, challenge: v }))} /> : null}
          {acme && req.challenge === 'dns-01' ? <DnsProviderSelect value={req.dnsProviderId} onChange={(id) => setReq((r) => ({ ...r, dnsProviderId: id }))} /> : null}
          {acme ? <AccountFields setup={setup} /> : null}
          <details className="rounded-card border border-line">
            <summary className="cursor-pointer px-3.5 py-2.5 font-medium">More options</summary>
            <div className="grid gap-4 border-t border-line p-3.5 sm:grid-cols-2">
              <SelectField label="Key type" name="keyType" value={req.keyType} onChange={(v) => setReq((r) => ({ ...r, keyType: v }))} options={KEY_TYPES} hint={KEY_TYPE_HINT} />
              <TextField label="Name in the list (optional)" name="name" value={req.name} onChange={(v) => setReq((r) => ({ ...r, name: v }))} placeholder={req.domains[0]} />
            </div>
          </details>
          {req.domains.length && !check() ? (
            <Summary>
              {acme ? <>Wabby asks Let's Encrypt for one certificate for <b className="font-semibold text-ink">{names}</b>, proves the {req.domains.length === 1 ? 'name' : 'names'} {req.challenge === 'dns-01' ? `through DNS at ${provider?.name ?? 'your provider'}` : req.challenge === 'tls-alpn-01' ? 'over port 443' : 'over port 80'}, and renews it by itself.</> : <>Wabby issues one certificate for <b className="font-semibold text-ink">{names}</b> from its own CA, at once.</>}
            </Summary>
          ) : null}
          {local ? <div ref={(el) => el?.scrollIntoView({ block: 'nearest' })}><Notice tone="warn">{local}</Notice></div> : null}
          <SaveError error={error} />
        </div>
      </FormErrors>
    </Dialog>
  )
}

function Summary({ children }: { children: ReactNode }) {
  return (
    <p className="flex items-start gap-2.5 rounded-card bg-raised/60 px-3.5 py-3 text-[13px] text-muted">
      <CheckCircle2 size={16} className="mt-px shrink-0 text-ok" aria-hidden />
      <span>{children}</span>
    </p>
  )
}

// ---- the certificate of a website or redirect ----

export function CertFields({ certMode, acmeChallenge, dnsProviderId, keyType, onChange, domains, suggest, account }: { account?: ReactNode; certMode: string; acmeChallenge: string; dnsProviderId: string; keyType?: string; domains: string[]; suggest?: boolean; onChange: (p: { certMode?: any; acmeChallenge?: string; dnsProviderId?: string; keyType?: string }) => void }) {
  const wildcard = domains.some((d) => d.startsWith('*.'))
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const have = coveredBy(domains, certs.data)
  const haveNames = have?.map((c) => c.domains[0] + (c.domains.length > 1 ? ` +${c.domains.length - 1}` : '')).join(', ')
  // In the wizard: a certificate that already covers the names is the natural choice, so start
  // with it. Once only; the person can still choose another.
  const suggested = useRef(false)
  useEffect(() => {
    if (!suggest || suggested.current || !have) return
    suggested.current = true
    if (certMode === 'auto') onChange({ certMode: 'manual' })
  }, [suggest, have, certMode, onChange])
  return (
    <>
      <SelectField label="Certificate source" value={certMode} onChange={(v) => onChange({ certMode: v })}
        options={[
          { value: 'auto', label: "Let's Encrypt", hint: 'Wabby requests and renews a public certificate.' },
          { value: 'internal', label: 'Internal CA', hint: 'For private networks. Devices must trust the Wabby CA.' },
          { value: 'manual', label: 'Existing certificate', hint: 'Match a certificate by domain name.' },
        ]}
        hint={certMode === 'internal' ? 'Devices must trust the Wabby CA.' : undefined}
      />
      {certMode === 'manual' && have ? <Notice tone="ok">Wabby will use the certificate {haveNames}. Nothing new is requested.</Notice> : null}
      {certMode === 'manual' && !have && certs.data && domains.some((d) => d.trim()) ? <Notice tone="warn">No valid certificate under Certificates covers every domain of this website yet. Request or import one there, or visitors see a certificate warning.</Notice> : null}
      {certMode === 'auto' && have ? <Notice tone="info">The certificate {haveNames} already covers this website. Choose "An existing certificate" to use it instead of requesting another one.</Notice> : null}
      {certMode === 'auto' ? (
        <>
          <ChallengeChoice value={acmeChallenge || 'http-01'} wildcard={wildcard} onChange={(v) => onChange({ acmeChallenge: v })} />
          {acmeChallenge === 'dns-01' ? <DnsProviderSelect value={dnsProviderId} onChange={(id) => onChange({ dnsProviderId: id })} /> : null}
          {account ?? <AccountSetupCard />}
        </>
      ) : null}
      {certMode === 'auto' || certMode === 'internal' ? <details><summary>Advanced certificate settings</summary><SelectField label="Key type" name="keyType" value={keyType || 'ec256'} onChange={(v) => onChange({ keyType: v })} options={KEY_TYPES} hint={KEY_TYPE_HINT} className="max-w-sm" /></details> : null}
    </>
  )
}
