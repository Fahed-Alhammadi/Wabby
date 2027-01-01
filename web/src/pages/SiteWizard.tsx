import { useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { AppWindow, ArrowLeft, ArrowRight, BadgeCheck, Check, CodeXml, FileBadge, FileText, FolderOpen, Globe, KeyRound, Layers, Lock, LockOpen, Pencil, ShieldCheck, Signpost, Waypoints } from 'lucide-react'
import { ApiError, del, get, post, put } from '../api'
import type { Certificate, FieldError, Pool, Res, Route, Site } from '../api'
import { SiteRecordFields, noSiteRecords, places, plannedRecords, useDNS } from '../dnsrecords'
import { RequestPath, siteStops } from '../flow'
import { invalidateConfig, managedRoot, useAuth } from '../data'
import { clone, cls, siteAddress } from '../lib'
import { CertFields } from '../certs'
import { ProfilePicker, RootField, blankPool, blankSite, coveredBy, useLookups } from '../parts'
import { Button, Choice, Disclosure, FormErrors, FormSection, ListField, Notice, PageHeader, SaveError, Segmented, SelectField, TextField, errText, useToast } from '../ui'

type Kind = 'static' | 'spa' | 'proxy' | 'php'
const steps = ['Website', 'HTTPS & access', 'Review'] as const

// What is left of a pasted address: "https://Example.com:443/shop" becomes "example.com".
const hostOnly = (v: string) => v.trim().replace(/^[a-z][a-z0-9+.-]*:\/\//i, '').replace(/[/?#].*$/, '').replace(/^[^@]*@/, '').replace(/:\d+$/, '').replace(/\.$/, '').toLowerCase()
const domainLike = /^(\*\.)?[\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?(\.[\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?)*$/u

export default function SiteWizard({ preset }: { preset?: 'proxy' }) {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const about = useQuery({ queryKey: ['about'], queryFn: () => get<{ publicHttpPort?: number; publicHttpsPort?: number }>('/system/about'), staleTime: Infinity })
  const look = useLookups()
  const toast = useToast()
  const { isAdmin } = useAuth()
  const dns = useDNS(isAdmin).data
  const [records, setRecords] = useState(noSiteRecords)
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const [step, setStep] = useState(0)
  const [nameEdited, setNameEdited] = useState(false)
  const [kind, setKind] = useState<Kind>(preset ?? 'static')
  const [site, setSite] = useState<Site>(() => ({ ...clone(blankSite), type: preset ?? 'static' }))
  const [root, setRoot] = useState(managedRoot)
  const [poolMode, setPoolMode] = useState<'new' | 'existing'>('new')
  const [poolId, setPoolId] = useState('')
  const [upstreams, setUpstreams] = useState<string[]>([])
  const [healthPath, setHealthPath] = useState('')
  const [php, setPhp] = useState({ address: 'php:9000', scriptRoot: '/var/www/html' })
  const [https, setHttps] = useState<'off' | 'on'>('off')
  const [httpsEdited, setHttpsEdited] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [found, setFound] = useState<FieldError[]>([])
  const patch = (p: Partial<Site>) => setSite((s) => ({ ...s, ...p }))

  const buildRoutes = (pool: string): Route[] => {
    const at = { path: '/', pathType: 'prefix' as const }
    switch (kind) {
      case 'static': return [{ match: at, action: { type: 'static', static: { root, index: ['index.html'], compress: true } } }]
      case 'spa': return [{ match: at, action: { type: 'static', static: { root, index: ['index.html'], compress: true, spa: true } } }]
      case 'proxy': return [{ match: at, action: { type: 'proxy', proxy: { poolId: pool } } }]
      case 'php': return [{ match: at, action: { type: 'fastcgi', fastcgi: { address: php.address, scriptRoot: php.scriptRoot, root, index: 'index.php' } } }]
    }
  }
  // Everything that is missing or wrong on a step, each at its field, in the order of the page.
  const check = (stage: number): FieldError[] => {
    const out: FieldError[] = []
    const add = (field: string, message: string) => out.push({ field, message })
    if (stage === 0) {
      const bad = site.domains.find((d) => !domainLike.test(d))
      if (site.domains.length === 0) add('domains', 'Enter at least one domain.')
      else if (bad) add('domains', `"${bad}" is not a domain. Write only the name, for example example.com, without http:// and without a path.`)
      if (!site.name.trim()) add('name', 'Give the website a name.')
      if (kind === 'proxy' && poolMode === 'new' && upstreams.length === 0) add('upstreams', 'Enter the address of the app, for example http://192.168.1.20:3000.')
      if (kind === 'proxy' && poolMode === 'new' && upstreams.some((u) => !/^https?:\/\//.test(u))) add('upstreams', 'Each address must start with http:// or https://.')
      if (kind === 'proxy' && poolMode === 'existing' && !poolId) add('poolId', 'Choose a pool.')
      if (kind !== 'proxy' && !root.startsWith(managedRoot) && root.replace(/\/+$/, '') === '/mounts') add('root', 'Choose a folder below /mounts.')
      if (kind === 'php' && !php.address.trim()) add('php.address', 'Enter the address of PHP-FPM, for example php:9000.')
      if (kind === 'php' && !php.scriptRoot.trim()) add('php.scriptRoot', 'Enter the folder as the PHP container sees it, for example /var/www/html.')
    }
    if (stage === 1 && https === 'on' && site.certMode === 'auto' && site.acmeChallenge === 'dns-01' && !site.dnsProviderId) add('dnsProviderId', 'Choose a DNS provider, or another way to check the domain.')
    return out
  }
  // A message goes as soon as its own field is right, and the others stay. New ones only come with Continue.
  const now = check(step)
  const problems = found.filter((p) => now.some((n) => n.field === p.field && n.message === p.message))
  const go = (target: number) => {
    if (busy) return
    const wrong = target > step ? check(step) : []
    setFound(wrong)
    setError(null)
    if (wrong.length) return
    // A certificate that already covers every name is the natural choice, so start with it. The person can still choose another.
    if (target === 1 && !httpsEdited && coveredBy(site.domains, certs.data)) {
      setHttpsEdited(true)
      setHttps('on')
      patch({ certMode: 'manual' })
    }
    setStep(target)
    document.getElementById('main')?.scrollTo(0, 0)
  }
  useEffect(() => {
    if (!found.length) return
    const first = document.querySelector<HTMLElement>('#main [aria-invalid="true"]')
    if (!first) return document.getElementById('wizard-problem')?.scrollIntoView({ block: 'center' })
    first.scrollIntoView({ block: 'center' })
    first.focus({ preventScroll: true })
  }, [found])
  const finalSite = (pool: string): Site => ({
    ...site,
    type: kind === 'spa' ? 'static' : kind,
    tls: https === 'on' ? { ...site.tls, enabled: true } : { enabled: false, redirectHttp: false, hsts: null },
    certMode: https === 'on' ? site.certMode : 'auto',
    routes: buildRoutes(pool),
  })
  const create = async () => {
    setBusy(true)
    setError(null)
    let createdPool: string | null = null
    try {
      let pool = poolId
      if (kind === 'proxy' && poolMode === 'new') {
        const p: Pool = { ...clone(blankPool), name: site.name, upstreams: upstreams.map((u) => ({ url: u, weight: 1 })) }
        if (healthPath.trim()) p.health = { path: healthPath.trim(), intervalSec: 10, timeoutSec: 3, expectMin: 200, expectMax: 399, unhealthyThreshold: 3, healthyThreshold: 2 }
        const r = await post<Res<Pool>>('/pools', { data: p })
        pool = createdPool = r.id
      }
      const created = await post<Res<Site>>('/sites', { data: finalSite(pool) })
      const make = plannedRecords(dns, site, records)
      // The website is saved by now. Its records can also be added later.
      if (make.length) await put('/dns/website/' + created.id, { records: make }).catch((e) => toast('The website is saved, but not its DNS records: ' + errText(e), 'bad'))
      invalidateConfig(qc)
      navigate(`/sites/${created.id}`, { state: { created: true } })
    } catch (e) {
      // Do not leave a pool behind that nothing uses.
      if (createdPool) await del('/pools/' + createdPool).catch(() => {})
      invalidateConfig(qc)
      setError(e)
      const f = (e as ApiError).fields?.[0]?.field ?? ''
      if (f.startsWith('domains') || f.startsWith('routes') || f === 'name') setStep(0)
      else if (f.startsWith('tls') || f.startsWith('dnsProvider') || f === 'profileId') setStep(1)
    } finally {
      setBusy(false)
    }
  }
  const firstDomain = site.domains[0] ?? 'example.com'
  const target = kind === 'proxy'
    ? poolMode === 'existing' ? (poolId ? look.poolName(poolId) : '') : upstreams.map((u) => u.replace(/^https?:\/\//, '')).join(', ')
    : root === managedRoot ? 'Its own folder' : root.replace(managedRoot + '/', 'Its folder, ')
  const certificate = https === 'off' ? '' : ({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' } as Record<string, string>)[site.certMode]
  const policy = look.policies.find((p) => p.id === site.accessPolicyId)?.name ?? ''
  const profile = site.profileId ? look.profileName(site.profileId) : ''
  const kindName = { static: 'Files', spa: 'Single-page app', proxy: 'Reverse proxy', php: 'PHP' }[kind]
  const kindIcon = { static: FolderOpen, spa: Layers, proxy: AppWindow, php: CodeXml }[kind]
  const address = siteAddress(firstDomain, https === 'on', about.data)
  const planned = plannedRecords(dns, site, records)
  const connection = https === 'off' ? 'http' : site.certMode
  const review: { icon: typeof Globe; title: string; value: ReactNode; more?: string; step: number }[] = [
    { icon: Globe, title: site.domains.length > 1 ? 'Domains' : 'Domain', value: site.domains.join(', '), more: `Named ${site.name} in the console.`, step: 0 },
    { icon: kindIcon, title: kindName, value: target || 'Not set', more: kind === 'php' ? `PHP runs at ${php.address}.` : healthPath && kind === 'proxy' ? `Health check at ${healthPath}.` : undefined, step: 0 },
    { icon: https === 'on' ? Lock : LockOpen, title: 'Connection', value: certificate || 'HTTP only', more: https === 'on' && site.certMode === 'auto' ? 'Visitors see a warning until the certificate arrives.' : https === 'on' && site.certMode === 'internal' ? 'Browsers warn until the device trusts the Wabby CA.' : https === 'off' ? 'Not encrypted.' : undefined, step: 1 },
    { icon: ShieldCheck, title: 'Protection', value: profile || 'None', more: policy ? `Sign-in: ${policy}.` : 'Open to everyone, without a sign-in.', step: 1 },
    ...(planned.length ? [{ icon: Signpost, title: 'DNS records', value: planned.map((r) => `${r.name} at ${places[r.place].service}`).join(', '), more: 'Made when you publish the website.', step: 1 }] : []),
  ]

  return (
    <div className="mx-auto max-w-[1080px]">
      <PageHeader title={preset ? 'New reverse proxy' : 'New website'} crumbs={[{ label: preset ? 'Reverse proxies' : 'Websites', to: preset ? '/routes' : '/sites' }, { label: 'New' }]} description="Nothing is live until you publish it." />
      <RequestPath label="What you are building" stops={siteStops({ domains: site.domains, https: certificate, profile, signIn: policy, target, targetIcon: kindIcon })} />
      <ol className="my-7 grid grid-cols-3 gap-2" aria-label="Steps">
        {steps.map((label, i) => (
          <li key={label}>
            <button type="button" aria-current={i === step ? 'step' : undefined} disabled={busy || i > step} onClick={() => go(i)}
              className={cls('group block w-full text-left disabled:cursor-default', i === step ? 'text-ink' : 'text-muted enabled:hover:text-ink')}>
              <span className={cls('block h-1 rounded-full transition-colors duration-200', i <= step ? 'bg-primary' : 'bg-raised')} />
              <span className="mt-2.5 flex items-center gap-2 text-[13.5px] font-semibold">
                {i < step ? <Check size={15} className="text-primary-ink" aria-hidden /> : <span className="tnum text-muted">{i + 1}</span>}{label}
              </span>
            </button>
          </li>
        ))}
      </ol>
      <FormErrors error={problems.length ? new ApiError(0, 'validation', '', problems) : error}>
        {step === 0 ? (
          <div className="space-y-8">
            {!preset ? (
              <Choice
                tall
                heading
                columns={4}
                label="What do you want to put online?"
                value={kind}
                onChange={(v) => (setKind(v), patch({ type: v === 'spa' ? 'static' : v }))}
                options={[
                  { value: 'static', icon: FileText, title: 'Serve files', text: 'Pages, images and downloads from a folder.' },
                  { value: 'spa', icon: Layers, title: 'Single-page app', text: 'A finished React, Vue or similar build.' },
                  { value: 'proxy', icon: Waypoints, title: 'Reverse proxy', text: 'An app that already runs somewhere.' },
                  { value: 'php', icon: CodeXml, title: 'PHP', text: 'PHP pages, run by a PHP-FPM container.' },
                ]}
              />
            ) : null}
            <div>
              <FormSection title="Address" icon={Globe} tone="cyan" description="Point the DNS records of these names to this server before you open the website.">
                <ListField label="Domains" name="domains" hint="Press Enter or comma to add another domain." value={site.domains} normalize={hostOnly} onChange={(domains) => {
                  const suggested = domains[0]?.replace(/^\*\./, '').split('.')[0] ?? ''
                  patch({ domains, ...(!nameEdited && { name: suggested.charAt(0).toUpperCase() + suggested.slice(1) }) })
                }} placeholder="example.com" />
                <TextField label="Name" name="name" hint="Shown in the console only." value={site.name} onChange={(v) => { setNameEdited(true); patch({ name: v }) }} placeholder="My blog" />
              </FormSection>
              {kind === 'proxy' ? (
                <FormSection title="Your app" icon={AppWindow} tone="purple" description="Where Wabby sends the requests." actions={look.pools.length > 0 ? <Segmented small label="Where is the app?" value={poolMode} onChange={setPoolMode} options={[{ value: 'new', label: 'Enter an address' }, { value: 'existing', label: 'Use an upstream pool' }]} /> : undefined}>
                  {poolMode === 'existing' ? (
                    <SelectField label="Upstream pool" name="poolId" value={poolId} onChange={setPoolId} options={look.poolOptions} />
                  ) : (
                    <>
                      <ListField label="Address of the app" name="upstreams" hint="In the same Docker network, use the container name. Add more than one address to spread the load between them." value={upstreams} onChange={setUpstreams} placeholder="http://192.168.1.20:3000" />
                      {upstreams.some((u) => u.startsWith('https://')) ? <div><Notice tone="info">Wabby checks the app's certificate. If it uses a private one, add its CA to the pool under Upstreams afterwards.</Notice></div> : null}
                      <Disclosure title="Health check" hint={healthPath || 'Optional'}>
                        <TextField label="Health check path" hint="A page that answers quickly when the app is well, for example /health. Leave empty to only check that the server is there." value={healthPath} onChange={setHealthPath} mono />
                      </Disclosure>
                    </>
                  )}
                </FormSection>
              ) : (
                <FormSection title="Files" icon={FolderOpen} tone="teal" description={root.startsWith(managedRoot) && kind !== 'php' ? 'The website starts with a placeholder page. You upload your files after this.' : undefined}>
                  <RootField value={root} onChange={setRoot} label="Where are the files?" />
                  {kind === 'php' ? (
                    <>
                      <TextField label="Address of PHP-FPM" name="php.address" hint="PHP runs in its own container, for example the official php:fpm image. Write host:port." value={php.address} onChange={(v) => setPhp({ ...php, address: v })} mono />
                      <TextField label="The same folder, as the PHP container sees it" name="php.scriptRoot" hint="Both containers must see the same files." value={php.scriptRoot} onChange={(v) => setPhp({ ...php, scriptRoot: v })} mono />
                    </>
                  ) : null}
                </FormSection>
              )}
            </div>
          </div>
        ) : null}
        {step === 1 ? (
          <div>
            <FormSection title="Connection" icon={Lock} tone="green" description="How visitors reach the website. Choose HTTP only for testing, or behind a proxy that handles HTTPS.">
              <Choice label="HTTPS" columns={4} tall value={connection} onChange={(v) => {
                setHttpsEdited(true)
                setHttps(v === 'http' ? 'off' : 'on')
                if (v !== 'http') patch({ certMode: v as Site['certMode'] })
              }} options={[
                { value: 'auto', icon: BadgeCheck, title: "Let's Encrypt", text: 'Public and free. Wabby renews it.' },
                { value: 'internal', icon: KeyRound, title: 'Internal CA', text: 'For your own network. Devices must trust the Wabby CA.' },
                { value: 'manual', icon: FileBadge, title: 'Existing certificate', text: 'One you already have in Wabby.' },
                { value: 'http', icon: LockOpen, title: 'HTTP only', text: 'Not encrypted.' },
              ]} />
              {https === 'on' ? <CertFields noSource certMode={site.certMode} acmeChallenge={site.acmeChallenge} dnsProviderId={site.dnsProviderId} keyType={site.keyType} domains={site.domains} onChange={(p) => patch(p as Partial<Site>)} /> : null}
            </FormSection>
            <FormSection title="Access and protection" icon={ShieldCheck} tone="red" description="What Wabby checks before a request reaches the website. For an app you do not know well, start with Monitor only: it records what it would block.">
              <ProfilePicker value={site.profileId} onChange={(v) => patch({ profileId: v })} />
              <SelectField label="Sign-in protection" hint="Asks people to sign in before anything is shown. Policies are kept under Security, Sign-in protection." value={site.accessPolicyId} onChange={(v) => patch({ accessPolicyId: v })} options={look.policyOptions('None: open to everyone')} />
            </FormSection>
            <SiteRecordFields domains={site.domains} value={records} onChange={setRecords} />
          </div>
        ) : null}
        {step === 2 ? (
          <section>
            <h2 className="display text-[19px] font-semibold">Ready to save</h2>
            <p className="mt-1 text-muted">Once published, it answers at <span className="font-medium break-all text-ink">{address}</span></p>
            <div className="w-rows mt-4 overflow-hidden rounded-card border border-line bg-surface shadow-card">
              {review.map((r) => (
                <div key={r.title}>
                  <span className="w-tile-icon"><r.icon size={18} aria-hidden /></span>
                  <div className="min-w-0 flex-1">
                    <div className="text-[13px] text-muted">{r.title}</div>
                    <div className="font-semibold break-words">{r.value}</div>
                    {r.more ? <div className="w-hint">{r.more}</div> : null}
                  </div>
                  <Button small variant="ghost" icon={Pencil} aria-label={`Change ${r.title}`} onClick={() => go(r.step)}>Change</Button>
                </div>
              ))}
            </div>
          </section>
        ) : null}
        {/* Without a provider there is no list to show the message at, only the button that adds one. */}
        {look.dns.length === 0 && problems.some((p) => p.field === 'dnsProviderId') ? <div id="wizard-problem" role="alert" className="mt-6"><Notice tone="warn">{problems[0].message}</Notice></div> : null}
        {!!error && <div role="alert" className="mt-6"><SaveError error={error} /></div>}
        <div className="w-savebar-wrap"><div className="w-savebar !pl-2.5">
          <Button variant="ghost" icon={ArrowLeft} disabled={step === 0 || busy} onClick={() => go(step - 1)}>Back</Button>
          <div className="flex-1" />
          <Button variant="ghost" disabled={busy} className="max-sm:hidden" onClick={() => navigate(-1)}>Cancel</Button>
          {step < steps.length - 1 ? <Button variant="primary" onClick={() => go(step + 1)}>{step === 0 ? 'Continue' : 'Review website'} <ArrowRight size={16} aria-hidden /></Button> : <Button variant="primary" icon={Check} busy={busy} onClick={create}>Save as draft</Button>}
        </div></div>
      </FormErrors>
    </div>
  )
}
