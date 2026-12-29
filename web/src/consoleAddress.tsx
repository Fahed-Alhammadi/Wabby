// "Secure Wabby": the console gets a name and HTTPS of its own, in one window. It makes a website
// that leads to the console; the engine passes its requests on over a private socket, so the
// console still knows the visitor's address and that HTTPS was used.
import { useEffect, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { Check, CloudCog, DoorOpen, FileBadge, FileUp, Globe, Globe2, KeyRound, LoaderCircle, Lock, Minus, RefreshCw, Send, TriangleAlert, Users, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import type { Tone } from './CategoryIcon'
import { ApiError, get, post, put } from './api'
import type { AddressTest, Certificate, DiffEntry, Redirect, Res, Site } from './api'
import { AccountFields, CertFact, DnsProviderSelect, ImportCertificateDialog, Tile, useAccountSetup } from './certs'
import { invalidateConfig, useConsoleAccess, useList, useRemove } from './data'
import { clone, cls, plainPage } from './lib'
import { blankSite, coveredBy, shownCert } from './parts'
import { OpenLink, covers, onlyConsole, openCommand, useConsoleAddress } from './secure'
import { PublishDialog } from './shell'
import { Status } from './status'
import type { StatusKey } from './status'
import { Button, Choice, Code, CopyButton, Dialog, FormErrors, Notice, SaveError, Skeleton, TextField, errText, useToast } from './ui'

const nameOK = (d: string) => /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$/.test(d)
const tidy = (name: string) => name.trim().toLowerCase().replace(/^https?:\/\//, '').replace(/[/:].*$/, '')
const thisHost = () => window.location.hostname

// ---- where the certificate comes from ----

type Way = 'dns' | 'http' | 'own' | 'have'
const ways: { value: Way; icon: LucideIcon; title: string; text: string }[] = [
  { value: 'dns', icon: CloudCog, title: "Let's Encrypt, through DNS", text: 'Best at home. No open port needed. Wabby adds a record at your DNS service.' },
  { value: 'http', icon: Globe, title: "Let's Encrypt, through port 80", text: 'For a server that the internet can reach.' },
  { value: 'own', icon: KeyRound, title: "Wabby's own certificate", text: 'Works at once, without a public domain. Each device shows a warning until it trusts Wabby once.' },
  { value: 'have', icon: FileBadge, title: 'A certificate you have', text: 'One that covers this name. You renew it yourself.' },
]

function wayOf(s: Site): Way {
  if (s.certMode === 'internal') return 'own'
  if (s.certMode === 'manual') return 'have'
  return s.certMode === 'auto' && s.acmeChallenge !== 'dns-01' ? 'http' : 'dns'
}

/** The fields of the website for a way. What the way does not use stays as it was. */
function certOf(way: Way, provider: string, old?: Site): Partial<Site> {
  if (way === 'own') return { certMode: 'internal' }
  if (way === 'have') return { certMode: 'manual' }
  if (way === 'dns') return { certMode: 'auto', acmeChallenge: 'dns-01', dnsProviderId: provider }
  // Somebody chose the check over port 443 for this website before.
  const tls = old?.certMode === 'auto' && old.acmeChallenge === 'tls-alpn-01'
  return { certMode: 'auto', acmeChallenge: tls ? 'tls-alpn-01' : 'http-01' }
}

// ---- the window ----

const steps = ['Address', 'Certificate', 'Test']

function Frame({ onClose, at, title = 'Secure Wabby', sub, footer, children }: { onClose: () => void; at?: number; title?: string; sub?: string; footer?: ReactNode; children: ReactNode }) {
  // A window begins with the focus on its Close button. Each step begins at its first field instead, or
  // at its content.
  const body = useRef<HTMLDivElement>(null)
  useEffect(() => (body.current?.querySelector<HTMLElement>('[data-first]') ?? body.current)?.focus(), [at])
  return (
    <Dialog open onClose={onClose} title={title} description={sub ?? 'A name and HTTPS for Wabby itself. No other proxy needed.'} icon={Lock} tone="green" width={760} footer={footer}>
      {at === undefined ? null : (
        <ol aria-label="Steps" className="mb-6 flex gap-2 max-sm:hidden">
          {steps.map((s, i) => (
            <li key={s} aria-current={i === at ? 'step' : undefined} className={cls('flex-1 text-[13px] font-semibold', i === at ? 'text-ink' : 'text-muted')}>
              <span aria-hidden className={cls('mb-1.5 block h-[5px] rounded-full', i <= at ? 'bg-btn' : 'bg-raised')} />{s}
            </li>
          ))}
        </ol>
      )}
      <div ref={body} tabIndex={-1} className="space-y-5 outline-none">{children}</div>
    </Dialog>
  )
}

export function SecureDialog({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { ready } = useConsoleAddress()
  // Once open, a refresh of what is known must not start the window again.
  const [started, setStarted] = useState(false)
  useEffect(() => setStarted(open && (started || ready)), [open, ready]) // eslint-disable-line
  if (!open) return null
  return started ? <Flow onClose={onClose} /> : <Frame onClose={onClose}><Skeleton rows={4} /></Frame>
}

function Flow({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const start = useConsoleAddress()
  const access = useConsoleAccess().data
  const [step, setStep] = useState<'name' | 'certificate' | 'test' | 'done'>(() => (!start.published ? 'name' : access?.confirmedHost === start.name ? 'done' : 'test'))
  const [site, setSite] = useState(start.site) // as it is saved
  const [was, setWas] = useState(start.name)
  const [text, setText] = useState(start.name)
  const name = tidy(text)
  const [picked, setPicked] = useState<Way | null>(() => (start.site ? wayOf(start.site.data) : null))
  const [provider, setProvider] = useState(start.site?.data.dnsProviderId ?? '')
  const [passed, setPassed] = useState<Passed>('no')
  const navigate = useNavigate()
  const [review, setReview] = useState(false)
  const [importing, setImporting] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<unknown>(null)

  const sites = useList<Site>('sites')
  const redirects = useList<Redirect>('redirects')
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates') })
  const setup = useAccountSetup()
  const here = useConsoleAddress(name)
  // The name that is in use stays until somebody has signed in at the new one: a mistake in the new one
  // must not shut the way in. So a new name gets a website of its own.
  const inUse = !!site && !!was && name !== was && (was === thisHost() || was === access?.confirmedHost)
  const base = (sites.data ?? []).find((s) => s.id !== site?.id && onlyConsole(s) && s.data.domains.includes(name)) ?? (inUse ? null : site)
  // The one that Wabby makes for this website does not count, or it would hide an imported one.
  const others = certs.data?.filter((c) => !base || c.siteId !== base.id)
  const have = coveredBy([name], others?.filter((c) => c.source === 'imported')) ?? coveredBy([name], others)
  const way = picked ?? (have?.length ? 'have' : 'dns')
  const taken = [...(sites.data ?? []).filter((s) => s.id !== site?.id && !onlyConsole(s)), ...(redirects.data ?? [])].find((s) => s.data.domains.includes(name))
  const problem = !name ? undefined
    : !nameOK(name) ? 'Write a full name such as wabby.example.com, not an IP address.'
      : taken ? `“${taken.name}” already uses this name. Choose a name of its own for Wabby.` : undefined

  const noProvider = error instanceof NoProvider ? error.message : undefined
  // The window scrolls, so an error could come up out of sight.
  const content = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const at = error ? content.current?.querySelector<HTMLElement>('[aria-invalid="true"], [role="alert"]') : null
    if (!at) return
    if (at.tabIndex < 0) at.tabIndex = -1 // so that it can have the focus
    at.focus({ preventScroll: true })
    at.scrollIntoView({ block: 'center' })
  }, [error])

  const publish = async () => {
    setError(null)
    if (way === 'dns' && !provider) return setError(new NoProvider('Choose your DNS provider, or add one.'))
    if (way === 'have' && !have?.length) return setError(new Error(`Import a certificate that covers ${name}, or choose another way.`))
    setBusy(true)
    try {
      if ((way === 'dns' || way === 'http') && setup.needed) {
        if (setup.local) throw new Error(setup.local)
        await setup.save()
      }
      const old = base?.data ?? (site && onlyConsole(site) ? site.data : undefined)
      const domains = base ? base.data.domains.map((d) => (d === was ? name : d)) : []
      const data: Site = {
        ...(old ?? { ...clone(blankSite), name: 'Wabby console', type: 'console', own: { https: true, errorPage: false }, routes: [{ name: 'Console', match: { path: '/', pathType: 'prefix' }, action: { type: 'console', console: {} } }] }),
        ...certOf(way, provider, old), enabled: true, domains: domains.includes(name) ? domains : [...domains, name],
        tls: old?.tls.enabled ? old.tls : { enabled: true, redirectHttp: true, hsts: null },
        ...(site && !base ? { name: `Wabby console at ${name}`.slice(0, 100) } : {}),
      }
      // IP rules of the website in use hold for the new name too, or it would be open to more people.
      const copyRulesFrom = site && base?.id !== site.id ? site.id : undefined
      const saved = base ? await put<Res<Site>>('/sites/' + base.id, { version: base.version, data, copyRulesFrom }) : await post<Res<Site>>('/sites', { data, copyRulesFrom })
      setSite(saved)
      setWas(name)
      const changes = await get<DiffEntry[]>('/config/diff?from=active&to=draft')
      const { warnings } = await get<{ warnings: string[] }>('/config/warnings?to=draft')
      invalidateConfig(qc)
      if (!changes.length) return setStep('test')
      // Somebody else's changes, or a warning, are read before they go live.
      if (warnings.length || changes.some((c) => c.id !== saved.id)) return setReview(true)
      await post('/config/publish', { comment: 'A secure address for the console' })
      invalidateConfig(qc)
      qc.invalidateQueries({ queryKey: ['engine'] })
      setStep('test')
    } catch (e) {
      setError(e)
    } finally {
      setBusy(false)
    }
  }

  if (step === 'test') return <Test name={name} onClose={onClose} onBack={() => setStep('certificate')} onDone={(p) => (setPassed(p), setStep('done'))} />
  if (step === 'done') {
    return (
      <Frame onClose={onClose} {...doneTitles[passed]} footer={
        <>
          <Button className="mr-auto max-sm:mr-0" variant="ghost" onClick={() => setStep('name')}>Change</Button>
          <Button onClick={() => setStep('test')}>Test again</Button>
          {thisHost() === name ? <Button variant="primary" onClick={onClose}>Close</Button> : <OpenLink url={here.url} />}
        </>
      }>
        <ul className="w-rows rounded-card border border-line"><AddressRows at={name} /></ul>
        {passed === 'unsure' ? (
          <Notice title="Does the name lead to a proxy of your own?" actions={<Button small onClick={() => (onClose(), navigate('/settings/engine'))}>Engine and network</Button>}>
            Then enter the address of that proxy under Engine and network and publish, before you open the new address. Until then browsers are sent around in a circle there.
          </Notice>
        ) : null}
        <p className="w-hint">
          {thisHost() === name ? null : access?.mode !== 'setup' ? 'The other ways in stay as they are. '
            : access.keepOpen ? 'The IP address stays open too, because Settings says so. '
              : 'Sign in once at the new address. Only then does Wabby close the IP address, so you cannot lock yourself out. '}
          {plainPage() ? 'Your password was sent without encryption until now, so change it there. ' : null}
          If your router sends port 443 to this server, the sign-in page is reachable from the internet too.
        </p>
      </Frame>
    )
  }

  const first = step === 'name'
  return (
    <FormErrors error={error}>
      <Frame onClose={onClose} at={first ? 0 : 1} footer={first ? (
        <Button variant="primary" disabled={!name || !!problem} onClick={() => setStep('certificate')}>Next</Button>
      ) : (
        <>
          <Button onClick={() => (setError(null), setStep('name'))}>Back</Button>
          <Button variant="primary" icon={Send} busy={busy} onClick={publish}>Publish and test</Button>
        </>
      )}>
        {first ? (
          <form className="space-y-5" onSubmit={(e) => (e.preventDefault(), name && !problem && setStep('certificate'))}>
            <TextField label="Name for Wabby" name="domains" mono data-first autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="wabby.example.com" value={text} onChange={setText} hint="Use a name of its own, not one of your websites." error={problem} />
            <div className="flex items-start gap-3.5 rounded-card border border-line bg-raised/50 p-4">
              <Globe2 size={20} className="mt-0.5 shrink-0 text-muted" aria-hidden />
              <div className="min-w-0">
                <p className="font-semibold">Point the name at this server</p>
                <p className="w-hint [overflow-wrap:anywhere]">At your DNS service, or in your router for a private name: <b className="font-semibold text-ink">{name && !problem ? name : 'wabby.example.com'}</b> to <b className="font-semibold text-ink">{serverAddress()}</b>.</p>
              </div>
            </div>
            {inUse && !problem ? <p className="w-hint [overflow-wrap:anywhere]">{was} goes on to work. You can remove it here after you signed in at the new name.</p> : null}
          </form>
        ) : (
          <div ref={content} className="space-y-5">
            <Choice label="Certificate" value={way} onChange={(w) => (setError(null), setPicked(w))} options={ways} />
            {way === 'dns' ? <DnsProviderSelect value={provider} onChange={(id) => (setError(null), setProvider(id))} error={noProvider} /> : null}
            {way === 'http' ? <p className="w-hint">Port 80 of this server must be open to the internet, and the name must lead there.</p> : null}
            {way === 'dns' || way === 'http' ? <AccountFields setup={setup} /> : null}
            {way === 'own' ? <p className="w-hint">The certificate that your devices have to trust is under HTTPS, Internal CA.</p> : null}
            {way === 'have' ? have?.length ? <CertFact certs={have} title={<>Wabby will use the certificate for {have[0].domains[0]}</>} /> : (
              <div className="flex flex-wrap items-center gap-x-3.5 gap-y-3 rounded-card border border-dashed border-muted/40 p-3.5">
                <span className="w-tile-icon"><FileUp size={18} aria-hidden /></span>
                <p className="min-w-0 flex-1 basis-52 [overflow-wrap:anywhere]">No certificate in Wabby covers {name} yet.</p>
                <Button small variant="primary" icon={FileUp} onClick={() => (setError(null), setImporting(true))}>Import a certificate</Button>
              </div>
            ) : null}
            {error && !noProvider && error !== setup.error ? <SaveError error={error} /> : null}
          </div>
        )}
      </Frame>
      <ImportCertificateDialog open={importing} onClose={() => setImporting(false)} instead="To avoid that, finish here with Wabby's own certificate first. Then import yours at the secure address." />
      <PublishDialog open={review} onClose={() => setReview(false)} onPublished={() => (toast('Published. Now the address is tested.'), setStep('test'))} />
    </FormErrors>
  )
}

class NoProvider extends Error {}

// How the test ended. Without a passed test the window shows how the address is now.
type Passed = 'yes' | 'missing' | 'unsure' | 'no'
const doneTitles: Record<Passed, { title: string; sub: string }> = {
  yes: { title: 'Wabby is secure', sub: 'The test passed.' },
  missing: { title: 'Almost done: the name does not lead here yet', sub: 'This server finds no DNS entry for it. Everything else passed. Add the entry, or correct the name with Change.' },
  unsure: { title: 'Almost done: open the address once', sub: 'The test cannot tell whether the name leads to this server. Everything else passed.' },
  no: { title: 'The secure address of Wabby', sub: 'The name and HTTPS that Wabby uses for itself.' },
}

/** The address a name has to lead to, as far as this browser can tell. */
function serverAddress() {
  const host = thisHost()
  return /^[\d.]+$|^\[/.test(host) && plainPage() ? host.replace(/^\[|\]$/g, '') : 'the IP address of this server'
}

// ---- the test ----

type Line = AddressTest['lines'][number]
// What each line is called, for each state. While the test runs it has the first name.
const lineTitles: Record<Line['id'], { ok: string } & Partial<Record<Line['state'], string>>> = {
  name: { ok: 'The name leads to this server', unsure: 'Check where the name leads', missing: 'The name is not known yet' },
  certificate: { ok: 'The certificate is ready', waiting: 'The certificate is on its way', unsure: 'Look at the certificate', failed: 'There is no valid certificate' },
  address: { ok: 'The secure address opens', skipped: 'The secure address was not tested', unsure: 'The secure address could not be tested', failed: 'The secure address does not open yet' },
  page: { ok: 'The sign-in page answers', skipped: 'The sign-in page was not tested', unsure: 'The sign-in page could not be tested', failed: 'The sign-in page does not answer' },
}
const lineOrder: Line['id'][] = ['name', 'certificate', 'address', 'page']
const lineLook: Record<Line['state'], { icon: LucideIcon; look: string; said: string }> = {
  ok: { icon: Check, look: 'border-ok text-ok', said: 'Passed' },
  waiting: { icon: LoaderCircle, look: 'border-primary-ink text-primary-ink', said: 'Waiting' },
  unsure: { icon: TriangleAlert, look: 'border-warn text-warn', said: 'Not certain' },
  missing: { icon: TriangleAlert, look: 'border-warn text-warn', said: 'Not found' },
  failed: { icon: X, look: 'border-bad text-bad', said: 'Failed' },
  skipped: { icon: Minus, look: 'border-line text-muted', said: 'Not tested' },
}

function Test({ name, onClose, onBack, onDone }: { name: string; onClose: () => void; onBack: () => void; onDone: (passed: Passed) => void }) {
  const qc = useQueryClient()
  const toast = useToast()
  const [ask, setAsk] = useState<PublicAddress | null>(null)
  const state = (r: AddressTest | undefined, id: Line['id']) => r?.lines.find((l) => l.id === id)?.state
  const test = useQuery({
    queryKey: ['address-test', name],
    queryFn: () => post<AddressTest>('/console-access/test', { name }),
    gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false, refetchOnReconnect: false,
    // Another test may be running, for example in a second window.
    retry: (n, e) => n < 3 && e instanceof ApiError && e.status === 409, retryDelay: 1500,
    // By itself only while the certificate is on its way, and shortly after it came: the engine
    // needs a moment to use a new one.
    refetchInterval: (q) => {
      const r = q.state.data
      if (!r || r.works || q.state.error) return false
      return state(r, 'certificate') === 'waiting' || (state(r, 'address') === 'failed' && state(r, 'certificate') !== 'failed' && q.state.dataUpdateCount < 6) ? 3000 : false
    },
  })
  const r = test.data
  const waiting = state(r, 'certificate') === 'waiting'
  const found = state(r, 'name')
  const passed = !!r?.works && found === 'ok'
  const failed = !!r?.lines.some((l) => l.state === 'failed')
  const again = () => test.refetch()

  // Let's Encrypt says why it refused. The next try can start right here.
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), enabled: state(r, 'certificate') === 'failed' })
  const broken = state(r, 'certificate') === 'failed' ? certs.data?.find((c) => c.domains.includes(name) && c.source !== 'imported' && !!c.lastError) : undefined
  const renew = useMutation({ mutationFn: (id: string) => post(`/certificates/${id}/renew`), onSuccess: again, onError: (e) => toast(errText(e), 'bad') })

  // Only for a name that leads here: single sign-on sends people back to the public address.
  const finish = useMutation({
    mutationFn: (replace: boolean) => put<PublicAddress>('/console-access/public-address', { name, replace }),
    onSuccess: (a) => {
      if (a.state === 'ask') return setAsk(a)
      qc.invalidateQueries({ queryKey: ['settings'] })
      leave()
    },
    // The address works without it, so this must not hold anybody up.
    onError: (e) => (toast(errText(e), 'bad'), leave()),
  })
  const leave = () => (setAsk(null), qc.invalidateQueries({ queryKey: ['certificates'] }), onDone(!r?.works ? 'no' : found === 'ok' ? 'yes' : found === 'missing' ? 'missing' : 'unsure'))

  const done = !!r && !waiting && !failed
  return (
    <>
      <Frame at={2} onClose={onClose} footer={
        <>
          {waiting ? <span className="mr-auto self-center text-[13px] text-muted max-sm:w-full">You can close this window. The certificate comes all the same.</span> : null}
          {passed ? null : <Button onClick={onBack}>Back</Button>}
          {done && !passed ? <Button busy={test.isFetching} onClick={again}>Test again</Button> : null}
          {done ? <Button variant="primary" busy={finish.isPending} onClick={() => (found === 'ok' ? finish.mutate(false) : leave())}>Finish</Button>
            : <Button variant="primary" icon={RefreshCw} busy={test.isFetching || waiting} onClick={again}>{test.isFetching || waiting ? 'Testing' : 'Test again'}</Button>}
        </>
      }>
        <ul className="w-rows rounded-card border border-line" aria-live="polite" aria-busy={test.isFetching}>
          {lineOrder.map((id, i) => {
            const line = r?.lines.find((l) => l.id === id)
            const look = line && lineLook[line.state]
            return (
              <li key={id} className="!items-start" data-state={line?.state ?? 'testing'}>
                <span className={cls('grid size-7 shrink-0 place-items-center rounded-full border-2 text-[13px] font-bold', look?.look ?? 'border-line text-muted')}>
                  {look ? <look.icon size={14} strokeWidth={2.75} aria-hidden className={line.state === 'waiting' ? 'motion-safe:animate-spin' : undefined} /> : i + 1}
                </span>
                <div className="min-w-0 flex-1">
                  <p className="font-semibold">{(line && lineTitles[id][line.state]) ?? lineTitles[id].ok}{look ? <span className="sr-only">: {look.said}</span> : null}</p>
                  <p className="w-hint [overflow-wrap:anywhere]">{line?.text ?? (test.error ? 'Not tested' : 'Testing')}</p>
                </div>
              </li>
            )
          })}
        </ul>
        {broken ? <Notice tone="warn" title="Why there is no certificate" actions={<Button small busy={renew.isPending} onClick={() => renew.mutate(broken.id)}>Request it again</Button>}><span className="[overflow-wrap:anywhere]">{broken.lastError}</span></Notice> : null}
        {failed && thisHost() !== name ? <Notice tone="bad" title={`Nothing is broken. Wabby still opens at ${window.location.origin}.`}>Put right what the list says and test again. With Back you choose another name or certificate.</Notice> : null}
        {test.error && !test.isFetching ? <SaveError error={test.error} /> : null}
      </Frame>
      <Dialog open={!!ask} onClose={() => setAsk(null)} title="Use this as the public address too?" icon={Globe} tone="cyan" width={520} footer={
        <>
          <Button onClick={leave}>Keep it as it is</Button>
          <Button variant="primary" busy={finish.isPending} onClick={() => finish.mutate(true)}>Use the new address</Button>
        </>
      }>
        <div className="space-y-4">
          <p className="[overflow-wrap:anywhere]">{ask?.publicUrl ? <>The public address in Settings is <b className="font-semibold">{ask.publicUrl}</b>. </> : 'Settings has no public address. '}Single sign-on sends people back to the public address. The new one would be <b className="font-semibold">{ask?.wanted}</b>.</p>
          {ask?.singleSignOn ? (
            <Notice tone="warn" title="Single sign-on stops working until your provider knows the new address">
              Add this redirect address there first:
              <span className="mt-2 flex items-center gap-2 text-ink"><span className="min-w-0 flex-1 break-all">{ask.wanted}/api/v1/auth/oidc/callback</span><CopyButton text={`${ask.wanted}/api/v1/auth/oidc/callback`} /></span>
            </Notice>
          ) : null}
        </div>
      </Dialog>
    </>
  )
}
type PublicAddress = { state: 'saved' | 'same' | 'ask'; publicUrl: string; wanted: string; singleSignOn: boolean }

// ---- how it is now: the same rows in the window and under Settings ----

function Row({ icon, tone, label, children, side, below }: { icon: LucideIcon; tone: Tone; label: string; children: ReactNode; side?: ReactNode; below?: string }) {
  return (
    <li className="flex-wrap">
      <Tile icon={icon} tone={tone} />
      <div className="min-w-0 flex-1 basis-44">
        <div className="text-[13px] text-muted">{label}</div>
        <div className="font-semibold [overflow-wrap:anywhere]">{children}</div>
        {below ? <p className="w-hint mt-1">{below}</p> : null}
      </div>
      {side ? <div className="w-hint min-w-0 max-sm:-mt-2 max-sm:w-full max-sm:pl-[49px]">{side}</div> : null}
    </li>
  )
}

export function AddressRows({ settings, at }: { settings?: boolean; at?: string }) {
  const address = useConsoleAddress(at)
  const remove = useRemove('sites')
  const toast = useToast()
  const [review, setReview] = useState(false)
  const access = useConsoleAccess().data
  const certs = useQuery({ queryKey: ['certificates'], queryFn: () => get<Certificate[]>('/certificates'), refetchInterval: 15000 })
  const { site, name, url, published, others, off } = address
  const secure = window.location.protocol === 'https:'
  const cert = shownCert(name, certs.data, site) ?? certs.data?.find((c) => c.domains.includes(name))
  const state: [StatusKey, string] = !cert ? (secure ? ['https', 'From a proxy in front of Wabby'] : published ? ['certPending', 'On its way'] : ['notPublished', 'After publishing'])
    : cert.status === 'valid' ? ['certValid', cert.source === 'imported' || !cert.autoRenew ? 'You renew it' : 'Renews by itself']
      : cert.status === 'failed' ? ['failed', 'Failed'] : cert.status === 'expired' ? ['certExpired', 'Expired'] : ['certPending', 'On its way']
  const nets = access?.networks ?? []
  return (
    <>
      {site ? (
        <>
          <Row icon={Globe} tone="cyan" label="Address" side={published && off ? <Status of="disabled">Off, like all websites</Status> : published ? <Status of="https">{access?.confirmedHost === name ? 'Secure' : 'Published'}</Status> : <Status of="notPublished">Not published yet</Status>}>{url || site.name}</Row>
          <Row icon={FileBadge} tone="green" label="Certificate" side={<Status of={state[0]}>{state[1]}</Status>}>{cert ? { acme: "Let's Encrypt", internal: "Wabby's own certificate", imported: 'Your own certificate' }[cert.source] : 'None in Wabby'}</Row>
        </>
      ) : (
        <Row icon={Globe} tone="slate" label="Address" side={secure ? <Status of="https">Encrypted, by a proxy in front of Wabby</Status> : <Status of="httpOnly">Not encrypted</Status>}>{window.location.origin}</Row>
      )}
      {others.map((o) => (
        <Row key={o.id} icon={Globe2} tone="slate" label="Also opens at" side={access?.confirmedHost !== name ? 'Sign in at the other address before you remove one.'
          : covers(o.data.domains, thisHost()) ? 'This page uses it.'
            : <Button small busy={remove.isPending} onClick={() => remove.mutate({ id: o.id }, { onSuccess: () => setReview(true), onError: (e) => toast(errText(e), 'bad') })}>Remove</Button>}>{o.data.domains.join(', ')}</Row>
      ))}
      {review ? <li className="!contents"><PublishDialog open onClose={() => setReview(false)} /></li> : null}
      <Row icon={Users} tone="purple" label="Who can open it" side={access?.damaged ? null : nets.length ? 'Trusted networks' : access?.requireTwoFactor === 'everyone' ? 'With a passkey or two-factor code' : settings ? null : 'You can change this in Settings'}>{access?.shut ? 'Nobody, because Wabby cannot read the list' : nets.length ? 'Only ' + nets.join(', ') : 'Everyone who can reach this server'}</Row>
      <Row icon={DoorOpen} tone="slate" label="Way back in" below="One command on the server. It opens the IP address for 30 minutes."><span className="inline-flex flex-wrap items-center gap-2"><Code>{openCommand}</Code><CopyButton text={openCommand} /></span></Row>
    </>
  )
}
