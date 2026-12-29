import { gloss } from './CategoryIcon'
// Everything a certificate needs, in the place where it is asked for: the Let's Encrypt account,
// the DNS provider and the request itself. No screen sends the person elsewhere first.
import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Asterisk, BadgeCheck, Check, CheckCircle2, ChevronDown, CloudCog, CodeXml, FileBadge, FileKey2, FileUp, KeyRound, Lock, Mail, Plus, Server, Upload } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { ApiError, get, post, put } from './api'
import type { Certificate, DNSProvider, DNSProviderType, Job, Res } from './api'
import { useAuth, useList } from './data'
import type { Tone as Hue } from './CategoryIcon'
import { cls, fmtDay, plainPage, utc } from './lib'
import { EditDialog, JobView, KEY_TYPES, KEY_TYPE_HINT, coveredBy } from './parts'
import { Bar, Button, Choice, Dialog, Disclosure, Field, FormErrors, ListField, Notice, SaveError, SearchBox, SecretField, SelectField, TextArea, TextField, Toggle, useToast } from './ui'
import { Dropdown } from './pick'

// ---- how a certificate looks everywhere: its source, its time left ----

export const certSources: Record<Certificate['source'], { name: string; icon: LucideIcon; tone: Hue }> = {
  acme: { name: "Let's Encrypt", icon: BadgeCheck, tone: 'green' },
  internal: { name: 'Internal CA', icon: KeyRound, tone: 'purple' },
  imported: { name: 'Imported', icon: FileBadge, tone: 'blue' },
}

/** The coloured tile that leads a row. */
export function Tile({ icon: Icon, tone, children }: { icon?: LucideIcon; tone: Hue; children?: ReactNode }) {
  return <span aria-hidden className="grid size-10 shrink-0 place-items-center rounded-[11px] w-gloss" style={gloss(tone)}>{Icon ? <Icon size={18} /> : children}</span>
}

const lifeTone = (c: Certificate) => (c.status === 'expired' || (c.daysLeft ?? 0) <= 0 ? 'bad' : (c.daysLeft ?? 99) <= 14 ? 'warn' : 'ok')
/** How much of its life a certificate still has, from 0 to 1. */
export function lifeLeft(c: Certificate): number {
  const from = Date.parse(c.notBefore), to = Date.parse(c.notAfter)
  if (!(to > from)) return 0
  return Math.max(0, Math.min(1, (to - Date.now()) / (to - from)))
}
export const daysText = (n: number | null) => (n === null ? '—' : n < 0 ? 'Expired' : n === 0 ? 'Today' : n === 1 ? '1 day' : `${n} days`)

/** The time a certificate has left: the days, a bar that runs out, and the date. */
export function TimeLeft({ cert }: { cert: Certificate }) {
  if (!cert.notAfter) return <span className="text-muted">Not issued yet</span>
  const tone = lifeTone(cert)
  return (
    <span className="block w-full max-w-[190px] min-w-[132px]" title={utc(cert.notAfter)}>
      <span className="mb-1.5 flex items-baseline justify-between gap-3">
        <span className={cls('font-semibold tnum', tone === 'warn' && 'text-warn', tone === 'bad' && 'text-bad')}>{daysText(cert.daysLeft)}</span>
        <span className="text-[12.5px] whitespace-nowrap text-muted tnum">{fmtDay(cert.notAfter)}</span>
      </span>
      <Bar value={lifeLeft(cert)} max={1} tone={tone} />
    </span>
  )
}

/** The same as a ring, for the one certificate that is open. */
export function TimeRing({ share, tone = 'ok', value, unit }: { share: number; tone?: 'ok' | 'warn' | 'bad'; value: ReactNode; unit: string }) {
  const r = 44, len = 2 * Math.PI * r
  return (
    <span className="relative grid size-[104px] shrink-0 place-items-center">
      <svg viewBox="0 0 104 104" className="absolute inset-0 -rotate-90" aria-hidden>
        <circle cx="52" cy="52" r={r} fill="none" strokeWidth="8" className="stroke-raised" />
        {share > 0 ? <circle cx="52" cy="52" r={r} fill="none" strokeWidth="8" strokeLinecap="round" strokeDasharray={`${len * share} ${len}`} className={{ ok: 'stroke-ok', warn: 'stroke-warn', bad: 'stroke-bad' }[tone]} /> : null}
      </svg>
      <span className="text-center">
        <span className="display block text-[24px] leading-7 font-semibold tnum">{value}</span>
        <span className="block text-[12px] leading-4 text-muted">{unit}</span>
      </span>
    </span>
  )
}

// One fact inside a form: a row of its section, or a box in a window. The outer element is
// what a form section turns into a row, so the box itself keeps its own edges.
function Fact({ icon, tone, title, children, action }: { icon: LucideIcon; tone: Hue; title: ReactNode; children?: ReactNode; action?: ReactNode }) {
  return (
    <div>
      <div role="status" className="flex flex-wrap items-center gap-x-3.5 gap-y-3 rounded-card [&:not(.fs-body_*)]:border [&:not(.fs-body_*)]:border-line [&:not(.fs-body_*)]:bg-raised/40 [&:not(.fs-body_*)]:p-3.5">
        <Tile icon={icon} tone={tone} />
        <div className="min-w-0 flex-1 basis-52">
          <p className="font-semibold break-words">{title}</p>
          {children ? <p className="w-hint mt-0.5">{children}</p> : null}
        </div>
        {action}
      </div>
    </div>
  )
}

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
export function AccountFields({ setup, footer }: { setup: Setup; footer?: ReactNode }) {
  if (!setup.needed) return null
  if (!setup.canEdit) {
    return <Notice tone="warn" title="Let's Encrypt is not set up yet">An administrator has to enter a contact email and agree to the terms once, under HTTPS, Let's Encrypt account. Until then a request waits.</Notice>
  }
  return (
    <FormErrors error={setup.error}>
      <div>
        <div className="overflow-hidden rounded-card border border-primary/30 bg-primary/[0.06]">
          <div className="flex items-center gap-3.5 px-4 pt-4">
            <Tile icon={Mail} tone="blue" />
            <div className="min-w-0 flex-1">
              <p className="font-semibold">Let's Encrypt asks for this once</p>
              <p className="w-hint">Wabby keeps both answers for every later certificate.</p>
            </div>
          </div>
          <div className="space-y-4 p-4">
            <TextField label="Your email address" name="email" type="email" autoComplete="email" placeholder="you@example.com" hint="Let's Encrypt writes here only about problems with your certificates." value={setup.email} onChange={setup.setEmail} />
            <Toggle inline label={<>I agree to the {terms}</>} checked={setup.agree} onChange={setup.setAgree} />
            {setup.error && !(setup.error instanceof ApiError && setup.error.fields.length) ? <SaveError error={setup.error} /> : null}
          </div>
          {footer ? <div className="flex flex-wrap items-center gap-3 border-t border-primary/20 px-4 py-3">{footer}</div> : null}
        </div>
      </div>
    </FormErrors>
  )
}

/** The same fields with their own Save button, for a page where nothing else is being saved. */
export function AccountSetupCard({ className }: { className?: string }) {
  const setup = useAccountSetup()
  const toast = useToast()
  if (!setup.needed) return null
  return (
    <div className={className}>
      <AccountFields setup={setup} footer={
        <>
          <Button variant="primary" small busy={setup.busy} disabled={!!setup.local} onClick={() => setup.save().then(() => toast("Saved. Wabby can now ask Let's Encrypt for certificates."), () => {})}>Save and continue</Button>
          {setup.local ? <span className="text-[13px] text-muted">{setup.local}</span> : null}
        </>
      } />
    </div>
  )
}

// ---- DNS providers ----

// The field "token" lives on the provider itself, every other field under "credentials".
const fieldName = (key: string) => (key === 'token' ? 'token' : 'credentials.' + key)

export function useProviderTypes() {
  return useQuery({ queryKey: ['dns-provider-types'], queryFn: () => get<DNSProviderType[]>('/dns-provider-types'), staleTime: Infinity })
}

// The services many people use come first; the rest are one click away.
const commonProviders = ['cloudflare', 'route53', 'digitalocean', 'hetzner', 'godaddy', 'gcloud']
const providerIcons: Record<string, LucideIcon> = { rfc2136: Server, httpreq: CodeXml }

/** The sign of a DNS service: its first letters, or an icon for a server or script of your own. */
export function ProviderMark({ type, label }: { type: string; label: string }) {
  const Icon = providerIcons[type]
  const words = label.replace(/\(.*\)/, '').split(/[\s.]+/).filter(Boolean)
  const letters = words.length > 1 ? words[0][0] + words[1][0] : label.slice(0, 2)
  return <span className="w-tile-icon text-[13px] font-semibold" aria-hidden>{Icon ? <Icon size={17} /> : letters.charAt(0).toUpperCase() + letters.slice(1)}</span>
}

function ProviderPicker({ value, onChange, types }: { value: string; onChange: (id: string) => void; types: { id: string; label: string }[] }) {
  const [all, setAll] = useState(false)
  const [q, setQ] = useState('')
  const needle = q.trim().toLowerCase()
  const first = types.filter((t) => commonProviders.includes(t.id))
  const chosen = types.find((t) => t.id === value)
  // The chosen one always shows, also when it is not among the first.
  const short = !chosen || first.includes(chosen) ? first : [chosen, ...first.slice(0, commonProviders.length - 1)]
  const shown = all ? types.filter((t) => `${t.label} ${t.id}`.toLowerCase().includes(needle)) : short
  const pick = (id: string) => (id !== value && onChange(id), setAll(false), setQ(''))
  return (
    <fieldset className="min-w-0">
      <legend className="float-left mb-0.5 w-full text-[13.5px] font-medium">Provider</legend>
      <p className="w-hint clear-both mb-2.5">Where the DNS records of your domain are managed. Not always where it was bought.</p>
      {all ? <SearchBox value={q} onChange={setQ} placeholder={`Search ${types.length} providers`} className="mb-2.5" /> : null}
      <div className="grid gap-2 sm:grid-cols-2">
        {shown.map((t) => (
          <label key={t.id} className="w-tile items-center !p-2.5 !pr-3.5" data-on={t.id === value || undefined}>
            <input type="radio" className="sr-only" checked={t.id === value} onChange={() => pick(t.id)} onClick={() => t.id === value && setAll(false)} />
            <ProviderMark type={t.id} label={t.label} />
            <span className="min-w-0 flex-1 text-[13.5px] leading-[18px] font-semibold">{t.label}</span>
            <span className="w-dot" aria-hidden />
          </label>
        ))}
      </div>
      {all && !shown.length ? <p className="w-hint py-3">Nothing matches. “Own script (HTTP request)” works with any other service.</p> : null}
      {types.length > short.length ? (
        <Button small variant="ghost" className="mt-2 -ml-2 text-primary-ink" onClick={() => (setAll(!all), setQ(''))} aria-expanded={all}>
          {all ? 'Show fewer' : `Show all ${types.length} providers`}<ChevronDown size={15} className={cls('transition-transform', all && 'rotate-180')} aria-hidden />
        </Button>
      ) : null}
    </fieldset>
  )
}

/** Add or edit a DNS provider. It opens on top of whatever asked for it. */
export function DnsProviderDialog({ item, onClose, onSaved }: { item: Res<DNSProvider> | 'new' | null; onClose: () => void; onSaved?: (r: Res<DNSProvider>) => void }) {
  const types = useProviderTypes()
  const typeOf = (id: string) => types.data?.find((t) => t.id === id)
  return (
    <EditDialog kind="dns-providers" item={item} blank={{ name: typeOf('cloudflare')?.label ?? 'Cloudflare', type: 'cloudflare', token: '', credentials: {} } as DNSProvider} noun="DNS provider" icon={CloudCog} onClose={onClose} onSaved={onSaved}>
      {(v, set, isNew) => {
        const type = typeOf(v.type)
        const creds = v.credentials ?? {}
        return (
          <>
            <ProviderPicker
              value={v.type}
              // Values of one provider mean nothing to another, so a change starts empty.
              onChange={(x) => set({ type: x, token: '', tokenSet: false, credentials: {}, name: v.name && v.name !== type?.label ? v.name : (typeOf(x)?.label ?? x) })}
              types={types.data ?? [{ id: v.type, label: v.type }]}
            />
            <section className="space-y-4 rounded-card border border-line p-4">
              <div>
                <h3 className="font-semibold">Access to {type?.label ?? 'the provider'}</h3>
                <p className="w-hint mt-0.5">Give Wabby as little access as possible.{type?.note ? ' ' + type.note : ''}</p>
              </div>
              <div className={cls('grid gap-4', (type?.fields.length ?? 0) > 2 && 'sm:grid-cols-2')}>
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
              </div>
              <PlainPageNote what="the key">Use one that can change only this domain, and replace it once Wabby has its secure address.</PlainPageNote>
              <p className="flex items-start gap-2 text-[13px] leading-[19px] text-muted"><Lock size={14} className="mt-[3px] shrink-0" aria-hidden />Stored encrypted and never shown again. Tested the first time a certificate is requested.</p>
            </section>
            <TextField label="Name in Wabby" name="name" value={v.name} onChange={(x) => set({ name: x })} hint="Change it when you have more than one account at the same service." />
          </>
        )
      }}
    </EditDialog>
  )
}

/** Choose a DNS provider, or add one without leaving the form. */
export function DnsProviderSelect({ value, onChange, name = 'dnsProviderId', error }: { value: string; onChange: (id: string) => void; name?: string; error?: string }) {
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
          <div className="flex flex-wrap items-center gap-x-3.5 gap-y-3 rounded-card border border-dashed border-muted/40 p-3.5">
            <span className="w-tile-icon"><CloudCog size={18} aria-hidden /></span>
            <div className="min-w-0 flex-1 basis-52">
              <div className="font-semibold">DNS provider</div>
              <p className="w-hint">Wabby proves the domain is yours by adding a record at the service that holds its DNS, such as Cloudflare.</p>
            </div>
            {canWrite ? <Button variant="primary" small icon={Plus} onClick={() => setAdd(true)}>Add a DNS provider</Button> : null}
          </div>
          {error ? <p role="alert" className="mt-1.5 text-[13px] text-bad">{error}</p> : null}
        </div>
      ) : (
        <Field label="DNS provider" name={name} error={error} hint="The service that holds the DNS records of these domains.">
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
  { value: 'http-01', title: 'Over HTTP', text: 'The usual choice. The internet must reach port 80 of this server.' },
  { value: 'tls-alpn-01', title: 'Over TLS', text: 'When port 80 is closed. The internet must reach port 443.' },
  { value: 'dns-01', title: 'Through DNS', text: 'For servers the internet cannot reach. Needs a DNS provider.' },
] as const

export function ChallengeChoice({ value, onChange, wildcard }: { value: string; onChange: (v: string) => void; wildcard: boolean }) {
  // A wildcard can only be proven through DNS, so the choice makes itself.
  useEffect(() => {
    if (wildcard && value !== 'dns-01') onChange('dns-01')
  }, [wildcard, value]) // eslint-disable-line
  if (wildcard) return <Fact icon={Asterisk} tone="blue" title="Wildcard domains require DNS verification">Choose the provider that manages your domain.</Fact>
  return <Choice label="Domain verification" columns={3} value={value || 'http-01'} onChange={onChange} options={challenges.map((c) => ({ ...c, value: c.value as string }))} />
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
      <Dialog open={open} onClose={finish} title="Requesting the certificate" icon={FileKey2} tone="green" width={640} footer={<Button variant={result === null ? 'secondary' : 'primary'} onClick={finish}>Close</Button>}>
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
      description="For a name that no website uses yet, or a wildcard that several share."
      icon={FileKey2}
      tone="green"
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
          <ListField label="Domains" name="domains" value={req.domains} onChange={(v) => setReq((r) => ({ ...r, domains: v }))} placeholder="app.example.com" hint="All go into one certificate. *.example.com covers every subdomain. A website with HTTPS gets its certificate by itself." />
          <Choice
            label="Who issues it"
            value={req.source as 'acme' | 'internal'}
            onChange={(v) => setReq((r) => ({ ...r, source: v }))}
            options={[
              { value: 'acme', icon: BadgeCheck, title: "Let's Encrypt", text: 'Free, and trusted by every browser. For names on the public internet.' },
              { value: 'internal', icon: KeyRound, title: 'Internal CA', text: 'Issued at once, for names on your own network. Devices must trust the Wabby CA.' },
            ]}
          />
          {acme ? <ChallengeChoice value={req.challenge} wildcard={wildcard} onChange={(v) => setReq((r) => ({ ...r, challenge: v }))} /> : null}
          {acme && req.challenge === 'dns-01' ? <DnsProviderSelect value={req.dnsProviderId} onChange={(id) => setReq((r) => ({ ...r, dnsProviderId: id }))} /> : null}
          {acme ? <AccountFields setup={setup} /> : null}
          <Disclosure title="More options" hint="Key type and name">
            <div className="grid gap-4 sm:grid-cols-2">
              <SelectField label="Key type" name="keyType" value={req.keyType} onChange={(v) => setReq((r) => ({ ...r, keyType: v }))} options={KEY_TYPES} hint={KEY_TYPE_HINT} />
              <TextField label="Name in the list (optional)" name="name" value={req.name} onChange={(v) => setReq((r) => ({ ...r, name: v }))} placeholder={req.domains[0]} />
            </div>
          </Disclosure>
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

// ---- import a certificate ----

/** A PEM text: choose the file, drop it on the field, or paste it. */
function PemField({ label, name, rows, value, onChange, placeholder, fileLabel, accept }: { label: string; name: string; rows: number; value: string; onChange: (v: string) => void; placeholder: string; fileLabel: string; accept: string }) {
  const [over, setOver] = useState(false)
  const [from, setFrom] = useState('')
  const read = (f: File | undefined) => f?.text().then((t) => (onChange(t), setFrom(f.name)))
  return (
    <div
      className={cls('rounded-card border border-dashed p-4 transition-colors', over ? 'border-primary bg-primary/[0.08]' : 'border-muted/40')}
      onDragOver={(e) => e.dataTransfer.types.includes('Files') && (e.preventDefault(), setOver(true))}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => (setOver(false), e.dataTransfer.files.length ? (e.preventDefault(), read(e.dataTransfer.files[0])) : undefined)}
    >
      <TextArea label={label} name={name} mono rows={rows} value={value} onChange={(v) => (onChange(v), setFrom(''))} placeholder={placeholder} />
      <div className="mt-3 flex flex-wrap items-center gap-3">
        <label className="relative inline-flex h-8 cursor-pointer items-center gap-2 w-btn border border-(--w-field-line) bg-field px-3 text-[13px] font-semibold hover:border-accent has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-accent">
          <Upload size={15} aria-hidden />Choose a file
          <input type="file" aria-label={fileLabel} accept={accept} onChange={(e) => (read(e.target.files?.[0]), (e.target.value = ''))} className="sr-only" />
        </label>
        {from ? <span className="inline-flex min-w-0 items-center gap-1.5 text-[13px]"><Check size={15} className="shrink-0 text-ok" aria-hidden /><span className="truncate">{from}</span></span> : <span className="w-hint">Or drop it here, or paste the text.</span>}
      </div>
    </div>
  )
}

const blankPem = { name: '', certPem: '', keyPem: '' }

export function ImportCertificateDialog({ open, onClose, instead }: { open: boolean; onClose: () => void; instead?: string }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [pem, setPem] = useState(blankPem)
  const doImport = useMutation({
    mutationFn: () => post('/certificates/import', pem),
    onSuccess: () => (onClose(), setPem(blankPem), toast('Certificate imported. The engine uses it at once.'), qc.invalidateQueries({ queryKey: ['certificates'] })),
  })
  useEffect(() => {
    if (open) doImport.reset()
  }, [open]) // eslint-disable-line
  return (
    <Dialog open={open} onClose={onClose} title="Import a certificate" icon={FileUp} tone="blue" description="Wabby does not renew it. Import the new one before this one runs out." width={680} footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" busy={doImport.isPending} onClick={() => doImport.mutate()}>Import</Button></>}>
      <FormErrors error={doImport.error}>
        <div className="space-y-4">
          <PlainPageNote what="the private key">{instead ?? 'Import it after Wabby has its secure address, if you can.'}</PlainPageNote>
          <PemField label="Certificate with its chain (PEM)" name="certPem" rows={5} value={pem.certPem} onChange={(v) => setPem((p) => ({ ...p, certPem: v }))} placeholder="-----BEGIN CERTIFICATE-----" fileLabel="Certificate file" accept=".pem,.crt,.cer,.txt" />
          <PemField label="Private key (PEM, without a passphrase)" name="keyPem" rows={4} value={pem.keyPem} onChange={(v) => setPem((p) => ({ ...p, keyPem: v }))} placeholder="-----BEGIN PRIVATE KEY-----" fileLabel="Key file" accept=".pem,.key,.txt" />
          <TextField label="Name (optional)" value={pem.name} onChange={(v) => setPem({ ...pem, name: v })} />
          <p className="flex items-center gap-2 text-[13px] text-muted"><Lock size={14} className="shrink-0" aria-hidden />The key is stored encrypted and is never shown again.</p>
          <SaveError error={doImport.error} />
        </div>
      </FormErrors>
    </Dialog>
  )
}

/** Said beside a secret that is typed while this page is not encrypted. */
function PlainPageNote({ what, children }: { what: string; children: ReactNode }) {
  if (!plainPage()) return null
  return <Notice tone="warn" title="This page is not encrypted yet">Others on the network could read {what} while you send it. {children}</Notice>
}

// ---- the certificate of a website or redirect ----

export function CertFields({ certMode, acmeChallenge, dnsProviderId, keyType, onChange, domains, suggest, account, noSource }: { noSource?: boolean; account?: ReactNode; certMode: string; acmeChallenge: string; dnsProviderId: string; keyType?: string; domains: string[]; suggest?: boolean; onChange: (p: { certMode?: any; acmeChallenge?: string; dnsProviderId?: string; keyType?: string }) => void }) {
  const wildcard = domains.some((d) => d.startsWith('*.'))
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const have = coveredBy(domains, certs.data)
  const haveNames = have?.map((c) => c.domains[0] + (c.domains.length > 1 ? ` +${c.domains.length - 1}` : '')).join(', ')
  // The website's own certificate, issued the way that is chosen now: say how it is doing.
  const own = !!have?.every((c) => c.siteId && c.source === { auto: 'acme', internal: 'internal' }[certMode])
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
      {noSource ? null : (
        <Choice label="Certificate source" value={certMode} onChange={(v) => onChange({ certMode: v })} columns={3} options={[
          { value: 'auto', icon: BadgeCheck, title: "Let's Encrypt", text: 'Public and free. Wabby renews it.' },
          { value: 'internal', icon: KeyRound, title: 'Internal CA', text: 'For your own network. Devices must trust the Wabby CA.' },
          { value: 'manual', icon: FileBadge, title: 'Existing certificate', text: 'One you already have in Wabby.' },
        ]} />
      )}
      {certMode === 'manual' && have ? <CertFact certs={have} title={<>Wabby will use the certificate {haveNames}</>} text="Nothing new is requested." /> : null}
      {certMode === 'manual' && !have && certs.data && domains.some((d) => d.trim()) ? <Notice tone="warn" title="Visitors would see a certificate warning">No valid certificate in Wabby covers every domain here yet. Request or import one under Certificates.</Notice> : null}
      {own && have ? <CertFact certs={have} title={<>Now in use: {haveNames}</>} /> : null}
      {certMode === 'auto' && have && !own ? <CertFact certs={have} title={<>You already have one: {haveNames}</>} text="It covers every domain here, so no new request is needed." action={<Button small onClick={() => onChange({ certMode: 'manual' })}>Use this certificate</Button>} /> : null}
      {certMode === 'auto' ? (
        <>
          <ChallengeChoice value={acmeChallenge || 'http-01'} wildcard={wildcard} onChange={(v) => onChange({ acmeChallenge: v })} />
          {acmeChallenge === 'dns-01' ? <DnsProviderSelect value={dnsProviderId} onChange={(id) => onChange({ dnsProviderId: id })} /> : null}
          {account ?? <AccountSetupCard />}
        </>
      ) : null}
      {certMode === 'auto' || certMode === 'internal' ? <Disclosure title="Advanced certificate settings" hint="Key type"><SelectField label="Key type" name="keyType" value={keyType || 'ec256'} onChange={(v) => onChange({ keyType: v })} options={KEY_TYPES} hint={KEY_TYPE_HINT} /></Disclosure> : null}
    </>
  )
}

export function CertFact({ certs, title, text, action }: { certs: Certificate[]; title: ReactNode; text?: string; action?: ReactNode }) {
  // Of several, the one that runs out first counts.
  const c = [...certs].sort((a, b) => (a.daysLeft ?? 0) - (b.daysLeft ?? 0))[0]
  const from = certSources[c.source]
  return (
    <Fact icon={from.icon} tone={from.tone} title={title} action={<div className="flex flex-wrap items-center gap-4 sm:flex-nowrap"><TimeLeft cert={c} />{action}</div>}>
      {[text, `From ${from.name}${c.source === 'imported' ? ', renewed by hand' : c.autoRenew ? ', renews by itself' : ''}.`].filter(Boolean).join(' ')}
    </Fact>
  )
}
