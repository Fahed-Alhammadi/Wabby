import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, ArrowRight, Check, Code2, FileText, Layers, Waypoints } from 'lucide-react'
import { ApiError, del, get, post } from '../api'
import type { Pool, Res, Route, Site } from '../api'
import { invalidateConfig, managedRoot } from '../data'
import { clone, cls, siteAddress } from '../lib'
import { CertFields } from '../certs'
import { RootField, blankPool, blankSite, describeRoute, useLookups } from '../parts'
import { Button, Card, Choice, DefList, FormErrors, ListField, Notice, PageHeader, SaveError, SelectField, TextField } from '../ui'

type Kind = 'static' | 'spa' | 'proxy' | 'php'
const steps = ['Kind', 'Address', 'Content', 'HTTPS', 'Protection', 'Review'] as const

// What is left of a pasted address: "https://Example.com:443/shop" becomes "example.com".
const hostOnly = (v: string) => v.trim().replace(/^[a-z][a-z0-9+.-]*:\/\//i, '').replace(/[/?#].*$/, '').replace(/^[^@]*@/, '').replace(/:\d+$/, '').replace(/\.$/, '').toLowerCase()
const domainLike = /^(\*\.)?[\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?(\.[\p{L}\p{N}]([\p{L}\p{N}-]*[\p{L}\p{N}])?)*$/u

export default function SiteWizard({ preset }: { preset?: 'proxy' }) {
  const navigate = useNavigate()
  const qc = useQueryClient()
  const about = useQuery({ queryKey: ['about'], queryFn: () => get<{ publicHttpPort?: number; publicHttpsPort?: number }>('/system/about'), staleTime: Infinity })
  const look = useLookups()
  const [step, setStep] = useState(preset ? 1 : 0)
  const [kind, setKind] = useState<Kind>(preset ?? 'static')
  const [site, setSite] = useState<Site>(() => ({ ...clone(blankSite), type: preset ?? 'static' }))
  const [root, setRoot] = useState(managedRoot)
  const [poolMode, setPoolMode] = useState<'new' | 'existing'>('new')
  const [poolId, setPoolId] = useState('')
  const [upstreams, setUpstreams] = useState<string[]>([])
  const [healthPath, setHealthPath] = useState('')
  const [php, setPhp] = useState({ address: 'php:9000', scriptRoot: '/var/www/html' })
  const [https, setHttps] = useState<'off' | 'on'>('off')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)
  const [local, setLocal] = useState<string | null>(null)
  const patch = (p: Partial<Site>) => setSite((s) => ({ ...s, ...p }))
  // A warning is about what was entered then. Once something changes it is gone, and Next checks again.
  useEffect(() => setLocal(null), [site, kind, root, poolMode, poolId, upstreams, php, https])

  const buildRoutes = (pool: string): Route[] => {
    const at = { path: '/', pathType: 'prefix' as const }
    switch (kind) {
      case 'static': return [{ match: at, action: { type: 'static', static: { root, index: ['index.html'], compress: true } } }]
      case 'spa': return [{ match: at, action: { type: 'static', static: { root, index: ['index.html'], compress: true, spa: true } } }]
      case 'proxy': return [{ match: at, action: { type: 'proxy', proxy: { poolId: pool } } }]
      case 'php': return [{ match: at, action: { type: 'fastcgi', fastcgi: { address: php.address, scriptRoot: php.scriptRoot, root, index: 'index.php' } } }]
    }
  }
  const check = (): string | null => {
    if (step === 1) {
      if (!site.name.trim()) return 'Give the website a name.'
      if (site.domains.length === 0) return 'Enter at least one domain.'
      const bad = site.domains.find((d) => !domainLike.test(d))
      if (bad) return `"${bad}" is not a domain. Write only the name, for example example.com, without http:// and without a path.`
    }
    if (step === 2) {
      if (kind === 'proxy' && poolMode === 'new' && upstreams.length === 0) return 'Enter the address of the app, for example http://192.168.1.20:3000.'
      if (kind === 'proxy' && poolMode === 'new' && upstreams.some((u) => !/^https?:\/\//.test(u))) return 'Each address must start with http:// or https://.'
      if (kind === 'proxy' && poolMode === 'existing' && !poolId) return 'Choose a pool.'
      if (kind !== 'proxy' && !root.startsWith(managedRoot) && root.replace(/\/+$/, '') === '/mounts') return 'Choose a folder below /mounts.'
    }
    if (step === 3 && https === 'on' && site.certMode === 'auto' && site.acmeChallenge === 'dns-01' && !site.dnsProviderId) return 'Choose a DNS provider, or another way to check the domain.'
    return null
  }
  const next = () => {
    const problem = check()
    setLocal(problem)
    if (!problem) setStep(step + 1)
  }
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
      invalidateConfig(qc)
      navigate(`/sites/${created.id}`, { state: { created: true } })
    } catch (e) {
      // Do not leave a pool behind that nothing uses.
      if (createdPool) await del('/pools/' + createdPool).catch(() => {})
      invalidateConfig(qc)
      setError(e)
      const f = (e as ApiError).fields?.[0]?.field ?? ''
      if (f.startsWith('domains') || f === 'name') setStep(1)
    } finally {
      setBusy(false)
    }
  }
  const firstDomain = site.domains[0] ?? 'example.com'

  return (
    <>
      <PageHeader title={preset ? 'New reverse proxy' : 'New website'} crumbs={[{ label: preset ? 'Reverse proxies' : 'Websites', to: preset ? '/routes' : '/sites' }, { label: 'New' }]} description="Nothing goes live until you publish at the end." />
      <p className="mb-4 text-[13px] font-medium sm:hidden">Step {step + 1} of {steps.length} <span className="text-muted">· {steps[step]}</span></p>
      <ol className="mb-4 hidden flex-wrap gap-x-1 gap-y-2 sm:flex" aria-label="Steps">
        {steps.map((s, i) => (
          <li key={s} aria-current={i === step ? 'step' : undefined} className={cls('flex items-center gap-2 rounded-full border px-3 py-1 text-[13px] font-medium', i === step ? 'border-primary bg-primary/10 text-ink' : i < step ? 'border-line text-ink' : 'border-line text-muted')}>
            <span className={cls('flex h-5 w-5 items-center justify-center rounded-full text-[11px]', i < step ? 'bg-ok/20 text-ok' : i === step ? 'bg-primary text-white' : 'bg-raised')}>{i < step ? <Check size={12} aria-hidden /> : i + 1}</span>
            {s}
          </li>
        ))}
      </ol>
      <Card className="max-w-[860px]">
        <FormErrors error={error}>
          <div className="space-y-5">
            {step === 0 ? (
              <Choice
                label="What should this website do?"
                value={kind}
                onChange={(v) => (setKind(v), patch({ type: v === 'spa' ? 'static' : v }))}
                options={[
                  { value: 'static', icon: FileText, title: 'Serve files', text: 'HTML, images, downloads: a folder served as it is.' },
                  { value: 'spa', icon: Layers, title: 'Single-page app', text: 'A built React, Vue or similar app; unknown paths go to index.html.' },
                  { value: 'proxy', icon: Waypoints, title: 'Reverse proxy', text: 'Pass requests on to an app running on this server or another one.' },
                  { value: 'php', icon: Code2, title: 'PHP', text: 'Run PHP through a separate PHP-FPM container.' },
                ]}
              />
            ) : null}
            {step === 1 ? (
              <>
                <TextField label="Name" name="name" hint="Only for you, shown in lists." value={site.name} onChange={(v) => patch({ name: v })} placeholder="My blog" autoFocus />
                <ListField label="Domains" name="domains" hint="Press Enter or a comma after each one. A pasted address such as https://example.com/shop becomes example.com. A wildcard such as *.example.com covers every subdomain." value={site.domains} onChange={(v) => patch({ domains: v.map(hostOnly).filter((d, i, all) => d && all.indexOf(d) === i) })} placeholder="example.com" />
                <Notice tone="info">Point each domain to this server (an A or AAAA record with your DNS provider, or your router's local DNS for names used at home).</Notice>
              </>
            ) : null}
            {step === 2 && kind === 'proxy' ? (
              <>
                {look.pools.length > 0 ? <Choice label="Where is the app?" value={poolMode} onChange={setPoolMode} options={[{ value: 'new', title: 'Enter its address' }, { value: 'existing', title: 'Use an existing upstream pool' }]} /> : null}
                {poolMode === 'existing' ? (
                  <SelectField label="Upstream pool" value={poolId} onChange={setPoolId} options={look.poolOptions} />
                ) : (
                  <>
                    <ListField label="Address of the app" hint="One per line. More than one spreads the load between them. Use the container name when the app runs in the same Docker network." value={upstreams} onChange={setUpstreams} placeholder="http://192.168.1.20:3000" />
                    <TextField label="Health check path (optional)" hint="A page that answers quickly when the app is well, for example /health. Leave empty to skip regular checks." value={healthPath} onChange={setHealthPath} mono />
                    {upstreams.some((u) => u.startsWith('https://')) ? <Notice tone="info">Wabby checks the app's certificate. If it uses a private one, add its CA to the pool under Upstreams after this wizard.</Notice> : null}
                  </>
                )}
              </>
            ) : null}
            {step === 2 && kind !== 'proxy' ? (
              <>
                <RootField value={root} onChange={setRoot} label="Where are the files?" />
                {kind === 'php' ? (
                  <>
                    <Notice tone="info">PHP itself runs in its own container, for example the official php:fpm image. That container must see the same files.</Notice>
                    <TextField label="Address of PHP-FPM" hint="host:port" value={php.address} onChange={(v) => setPhp({ ...php, address: v })} mono />
                    <TextField label="The same folder, as the PHP container sees it" value={php.scriptRoot} onChange={(v) => setPhp({ ...php, scriptRoot: v })} mono />
                  </>
                ) : root.startsWith(managedRoot) ? <p className="text-[13px] text-muted">The site starts with a simple placeholder page. Upload your files after this wizard.</p> : null}
              </>
            ) : null}
            {step === 3 ? (
              <>
                <Choice label="HTTPS" value={https} onChange={setHttps} options={[{ value: 'on', title: 'Use HTTPS', text: 'Recommended for anything reachable from the internet.' }, { value: 'off', title: 'HTTP only', text: 'For a first test, or when another proxy in front already does HTTPS.' }]} />
                {https === 'on' ? (
                  <>
                    <CertFields certMode={site.certMode} acmeChallenge={site.acmeChallenge} dnsProviderId={site.dnsProviderId} keyType={site.keyType} domains={site.domains} suggest onChange={(p) => patch(p as Partial<Site>)} />
                    {site.certMode === 'auto' ? <Notice tone="info">Until the certificate arrives, visitors see a certificate warning.</Notice> : null}
                  </>
                ) : null}
              </>
            ) : null}
            {step === 4 ? (
              <>
                <SelectField label="Security profile" hint="Monitor only records what it would block. Start there for an app you do not know well, then switch to Balanced." value={site.profileId} onChange={(v) => patch({ profileId: v })} options={look.profileOptions('None')} />
                <SelectField label="Sign-in protection" hint="Asks for a password before anything of this website is shown. Create policies under Protect, Sign-in protection." value={site.accessPolicyId} onChange={(v) => patch({ accessPolicyId: v })} options={look.policyOptions('None: open to everyone')} />
              </>
            ) : null}
            {step === 5 ? (
              <>
                <DefList
                  items={[
                    ['Name', site.name],
                    ['Domains', <span className="font-mono text-[13px]">{site.domains.join(', ')}</span>],
                    ['Does', describeRoute(buildRoutes(poolMode === 'existing' ? poolId : '')[0], (id) => (id ? look.poolName(id) : upstreams.join(', ')))],
                    ['HTTPS', https === 'on' ? `${({ auto: "Let's Encrypt", internal: 'Internal CA', manual: 'Existing certificate' } as Record<string, string>)[site.certMode]}` : 'Off'],
                    ['Security profile', site.profileId ? look.profileName(site.profileId) : 'None'],
                    ['Address', <span className="font-mono text-[13px]">{siteAddress(firstDomain, https === 'on', about.data)}</span>],
                  ]}
                />
                <Notice tone="info">Creating saves the website to the draft. You then review and publish it; only that makes it live.</Notice>
              </>
            ) : null}
            {local ? <Notice tone="warn">{local}</Notice> : null}
            <SaveError error={error} />
            <div className="flex gap-2 border-t border-line pt-4">
              <Button icon={ArrowLeft} disabled={step === 0} onClick={() => (setLocal(null), setStep(step - 1))}>Back</Button>
              <div className="flex-1" />
              <Button onClick={() => navigate(-1)}>Cancel</Button>
              {step < steps.length - 1 ? <Button variant="primary" onClick={next}>Next <ArrowRight size={16} aria-hidden /></Button> : <Button variant="primary" icon={Check} busy={busy} onClick={create}>Create website</Button>}
            </div>
          </div>
        </FormErrors>
      </Card>
    </>
  )
}
