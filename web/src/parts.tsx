import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowUp, CloudDownload, Copy, Download, File as FileIcon, FilePlus2, Folder, FolderPlus, FolderUp, Pencil, Play, Plus, Rocket, Trash2, Upload, X, } from 'lucide-react'
import { del, get, post, put, qs, upload } from './api'
import type { AccessPolicy, Certificate, DNSProvider, ErrorPage, Pool, Profile, Res, Route, Site, SiteDefaults, SiteOwn, SiteTLS, Upstream } from './api'
import { managedRoot, useEngine, useAuth, useJob, useList, useRemove, useSave } from './data'
import type { Kind } from './data'
import { ago, clone, cls, fmtBytes, fmtDate, utc } from './lib'
import {
  Badge, Button, Choice, Code, ConfirmDialog, DataTable, Dialog, EmptyState, FormErrors, IconButton, KeyValueField, ListField, Load, Notice, NumberField,
  RowMenu, SaveError, SecretField, SelectField, TextArea, TextField, Toggle, errText, useToast,
} from './ui'
import { Status } from './status'

// ---- generic editing ----

export function useDraft<T>(initial: T): [T, (patch: Partial<T>) => void, (v: T) => void] {
  const [v, setV] = useState<T>(initial)
  return [v, (patch) => setV((old) => ({ ...old, ...patch })), setV]
}

type EditProps<T> = {
  kind: Kind; item: Res<T> | 'new' | null; blank: T; noun: string; onClose: () => void; width?: number
  children: (value: T, set: (patch: Partial<T>) => void, isNew: boolean) => ReactNode; onSaved?: (r: Res<T>) => void
}

/**
 * A dialog that edits one configuration object and saves it into the draft. Every opening is a
 * fresh form that starts from the object (or from blank), so nothing from an earlier opening is
 * left over, and "changed" is measured against exactly what the form started with.
 */
export function EditDialog<T>(props: EditProps<T>) {
  const opening = useRef(0)
  const last = useRef<EditProps<T>['item']>(null)
  if (props.item !== last.current) {
    last.current = props.item
    if (props.item) opening.current++
  }
  return props.item ? <EditForm key={opening.current} {...props} item={props.item} /> : null
}

function EditForm<T>({ kind, item, blank, noun, onClose, children, width = 640, onSaved }: EditProps<T> & { item: Res<T> | 'new' }) {
  const isNew = item === 'new'
  const [first] = useState(() => (isNew ? clone(blank) : clone({ ...blank, ...item.data })))
  const [start] = useState(() => JSON.stringify(first))
  const [value, set] = useDraft<T>(first)
  const save = useSave<T>(kind)
  const toast = useToast()
  return (
    <Dialog drawer
      open
      onClose={onClose}
      dirty={JSON.stringify(value) !== start}
      width={width}
      title={isNew ? `New ${noun}` : `Edit ${noun}`}
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button
            variant="primary"
            busy={save.isPending}
            onClick={() =>
              save.mutate(isNew ? { data: value } : { id: item.id, version: item.version, data: value }, {
                onSuccess: (r) => {
                  toast(kind === 'ip-rules' || kind === 'dns-providers' || kind === 'channels' ? 'Saved.' : 'Saved to the draft. Publish to make it live.')
                  onSaved?.(r)
                  onClose()
                },
              })
            }
          >
            Save
          </Button>
        </>
      }
    >
      <FormErrors error={save.error}>
        <div className="space-y-4">
          {children(value, set, isNew)}
          <SaveError error={save.error} />
        </div>
      </FormErrors>
    </Dialog>
  )
}

export function DeleteDialog({ kind, item, noun, onClose, children, query, onDeleted }: { kind: Kind; item: Res<any> | null; noun: string; onClose: () => void; children?: ReactNode; query?: string; onDeleted?: () => void }) {
  const remove = useRemove(kind)
  const toast = useToast()
  useEffect(() => {
    if (item) remove.reset()
  }, [item]) // eslint-disable-line
  return (
    <ConfirmDialog
      open={!!item}
      onClose={onClose}
      title={`Delete ${noun}?`}
      name={item?.name || item?.data?.cidr || item?.id}
      busy={remove.isPending}
      error={remove.error}
      onConfirm={() => item && remove.mutate({ id: item.id, query }, { onSuccess: () => (toast(`Deleted. ${kind === 'ip-rules' || kind === 'dns-providers' || kind === 'channels' ? '' : 'Publish to make it live.'}`), onDeleted?.(), onClose()) })}
    >
      {children ?? 'This cannot be undone.'}
    </ConfirmDialog>
  )
}

// ---- lookups ----

export function useLookups() {
  const engine = useEngine()
  const status = engine.data
  const pools = useList<Pool>('pools')
  const profiles = useList<Profile>('profiles')
  const policies = useList<AccessPolicy>('access-policies')
  const dns = useList<DNSProvider>('dns-providers')
  return useMemo(
    () => ({
      pools: pools.data ?? [], profiles: profiles.data ?? [], policies: policies.data ?? [], dns: dns.data ?? [],
      poolName: (id: string) => pools.data?.find((p) => p.id === id)?.name ?? id,
      profileName: (id: string) => profiles.data?.find((p) => p.id === id)?.name ?? id,
      poolOptions: [{ value: '', label: 'Choose a pool…' }, ...(pools.data ?? []).map((p) => {
        const servers = status?.status?.upstreams.filter(u => u.poolId === p.id) ?? []
        const checked = servers.filter(u => u.checked)
        const health = !status?.online ? 'Unknown' : !servers.length ? 'Not published' : !checked.length ? 'Not checked' : checked.filter(u => u.healthy).length + ' of ' + checked.length + ' healthy'
        const addresses = p.data.upstreams.map(u => u.url)
        return { value: p.id, label: p.name, keywords: addresses.join(' '), hint: [health, ...addresses.slice(0,2), ...(addresses.length > 2 ? ['+' + (addresses.length - 2)] : [])].join(' · ') }
      })],
      profileOptions: (none: string) => [{ value: '', label: none }, ...(profiles.data ?? []).map((p) => ({ value: p.id, label: p.name, hint: 'Firewall · ' + p.data.waf.mode + '   /   Bots · ' + p.data.bots.mode }))],
      policyOptions: (none: string) => [{ value: '', label: none }, ...(policies.data ?? []).map((p) => ({ value: p.id, label: p.name }))],
      dnsOptions: [{ value: '', label: 'Choose a provider…' }, ...(dns.data ?? []).map((p) => ({ value: p.id, label: p.name }))],
    }),
    [pools.data, profiles.data, policies.data, dns.data, status],
  )
}

// ---- jobs ----

export function JobView({ id, onDone }: { id: string; onDone?: (ok: boolean) => void }) {
  const job = useJob(id)
  const fired = useRef(false)
  useEffect(() => {
    const s = job.data?.status
    if (!fired.current && (s === 'done' || s === 'failed')) {
      fired.current = true
      onDone?.(s === 'done')
    }
  }, [job.data?.status]) // eslint-disable-line
  const j = job.data
  if (!j) return <p className="text-muted">Starting…</p>
  const tone = j.status === 'done' ? 'ok' : j.status === 'failed' ? 'bad' : 'info'
  return (
    <div className="space-y-3">
      <div className="flex items-center gap-3">
        <Status of={tone === 'ok' ? 'done' : tone === 'bad' ? 'failed' : 'running'}>{j.status === 'done' ? 'Finished' : j.status === 'failed' ? 'Failed' : j.status === 'queued' ? 'Waiting' : 'Running'}</Status>
        <span className="min-w-0 flex-1">{j.message}</span>
        <span className="tnum text-muted">{j.progress}%</span>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-raised" role="progressbar" aria-valuenow={j.progress} aria-valuemin={0} aria-valuemax={100}>
        <div className={cls('h-full transition-[width]', j.status === 'failed' ? 'bg-bad' : 'bg-primary')} style={{ width: `${j.progress}%` }} />
      </div>
      {j.log ? <Code block>{j.log.trim()}</Code> : null}
    </div>
  )
}

export function JobDialog({ id, title, onClose }: { id: string | null; title: string; onClose: () => void }) {
  return (
    <Dialog open={!!id} onClose={onClose} title={title} footer={<Button onClick={onClose}>Close</Button>}>
      {id ? <JobView id={id} /> : null}
    </Dialog>
  )
}

// ---- HTTPS settings shared by websites and redirects ----

// The private key types Wabby can ask for. Let's Encrypt issues for these and no others.
export const KEY_TYPES = [
  { value: 'ec256', label: 'ECDSA P-256 (recommended)' },
  { value: 'ec384', label: 'ECDSA P-384' },
  { value: 'rsa2048', label: 'RSA 2048' },
  { value: 'rsa3072', label: 'RSA 3072' },
  { value: 'rsa4096', label: 'RSA 4096' },
]
export const KEY_TYPE_HINT = 'ECDSA is smaller and faster. Choose RSA only for old devices that need it.'

// keyTypeName also names the key of an imported certificate, which can be of any type.
export function keyTypeName(id: string | undefined): string {
  if (!id) return '—'
  if (id === 'ed25519') return 'Ed25519'
  if (id.startsWith('ec')) return 'ECDSA P-' + id.slice(2)
  if (id.startsWith('rsa')) return 'RSA ' + id.slice(3)
  return id
}

// coveredBy finds, for each name, a valid certificate that holds it: the name itself, or a
// wildcard for exactly one label more (the way the engine picks one). Null if any name has none.
export function coveredBy(domains: string[], certs: Certificate[] | undefined): Certificate[] | null {
  const names = domains.map((d) => d.trim().toLowerCase()).filter(Boolean)
  if (!names.length || !certs) return null
  const valid = certs.filter((c) => c.status === 'valid')
  const out: Certificate[] = []
  for (const n of names) {
    const dot = n.indexOf('.')
    const c = valid.find((x) => x.domains.includes(n)) ?? (dot > 0 && !n.startsWith('*.') ? valid.find((x) => x.domains.includes('*' + n.slice(dot))) : undefined)
    if (!c) return null
    if (!out.includes(c)) out.push(c)
  }
  return out
}

// ---- website defaults (Settings) and a website's own choice ----

// The starting point for "My own page".
export const ownErrorPage = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Not available</title>
</head>
<body style="font-family: system-ui, sans-serif; max-width: 30rem; margin: 20vh auto; padding: 0 1.5rem">
<h1>We will be right back</h1>
<p>{{message}}</p>
<p><small>{{status}} · {{request_id}}</small></p>
</body>
</html>
`

export function useSiteDefaults(): SiteDefaults | undefined {
  return useQuery({ queryKey: ['config', 'engine-settings'], queryFn: () => get<{ settings: { siteDefaults: SiteDefaults } }>('/settings/engine') }).data?.settings.siteDefaults
}

// What a website decides for itself. A website saved before there were defaults has no record
// of it: it follows the defaults where it has the values every website started with.
export function siteOwn(site: Site): SiteOwn {
  return site.own ?? { https: site.tls.enabled && (!site.tls.redirectHttp || !!site.tls.hsts), errorPage: !!site.errorPage }
}

type PageKind = 'text' | 'page' | 'own'
const pageKind = (p?: ErrorPage | null): PageKind => (p ? (p.html ? 'own' : 'page') : 'text')
const pageOptions: { value: PageKind; title: string; text: string }[] = [
  { value: 'text', title: 'Short text', text: 'One line with the error and the request ID.' },
  { value: 'page', title: 'Wabby page', text: 'A plain, friendly page. Follows light and dark mode.' },
  { value: 'own', title: 'My own page', text: 'Your HTML, kept in the configuration.' },
]
const pageHint = 'Put styles inside the page. {{status}}, {{title}}, {{message}} and {{request_id}} are filled in. The same page is used for maintenance mode.'

export const describeDefaults = (d?: SiteDefaults) => ({
  page: d ? pageOptions.find((o) => o.value === pageKind(d.errorPage))!.title : '',
  https: d ? `HTTP is ${d.redirectHttp ? 'sent to HTTPS' : 'not sent to HTTPS'}. HSTS is ${d.hsts ? `on (${Math.round(d.hstsMaxAgeSec / 86400)} days)` : 'off'}.` : '',
})

// The error page choice under Settings: it applies to every website that has not made its own.
export function ErrorPageFields({ value, onChange, name }: { value: ErrorPage | null; onChange: (p: ErrorPage | null) => void; name: string }) {
  const [last, setLast] = useState(value?.html || ownErrorPage)
  const html = (v: string) => (setLast(v), onChange({ html: v }))
  return (
    <>
      <Choice label="Error page" value={pageKind(value)} columns={3} options={pageOptions} onChange={(v: PageKind) => onChange(v === 'text' ? null : { html: v === 'own' ? last : '' })} />
      {value?.html ? <TextArea label="HTML" name={name} mono rows={8} hint={pageHint} value={value.html} onChange={html} /> : null}
    </>
  )
}

// The same choice on a website, with "follow the setting" first.
export function SiteErrorPageFields({ site, onChange }: { site: Site; onChange: (p: Partial<Site>) => void }) {
  const defaults = useSiteDefaults()
  const own = siteOwn(site)
  const [last, setLast] = useState(site.errorPage?.html || ownErrorPage)
  const pick = (v: 'global' | PageKind) =>
    v === 'global' ? onChange({ own: { ...own, errorPage: false } }) : onChange({ own: { ...own, errorPage: true }, errorPage: v === 'text' ? null : { html: v === 'own' ? last : '' } })
  return (
    <>
      <Choice
        label="Error page"
        value={own.errorPage ? pageKind(site.errorPage) : 'global'}
        columns={2}
        onChange={pick}
        options={[{ value: 'global' as const, title: 'Use the global setting', text: defaults ? `Now: ${describeDefaults(defaults).page}.` : undefined }, ...pageOptions]}
      />
      {own.errorPage && site.errorPage?.html ? <TextArea label="HTML" name="errorPage.html" mono rows={8} hint={pageHint} value={site.errorPage.html} onChange={(v) => (setLast(v), onChange({ errorPage: { html: v } }))} /> : null}
      {!own.errorPage ? <DefaultsLink /> : null}
    </>
  )
}

function DefaultsLink() {
  return <p className="text-[13px] text-muted">The global setting is under <Link className="text-primary-ink hover:underline" to="/settings/websites">Settings, Website defaults</Link>.</p>
}

const hstsDays = (sec: number) => Math.round(sec / 86400)

export function TLSFields({ site, onChange }: { site: Site; onChange: (p: Partial<Site>) => void }) {
  const defaults = useSiteDefaults()
  const own = siteOwn(site)
  const tls = site.tls
  const set = (t: SiteTLS) => onChange({ tls: t })
  // Going its own way starts from what the website does now, so nothing changes at that moment.
  const pick = (v: 'global' | 'own') =>
    v === 'global'
      ? onChange({ own: { ...own, https: false } })
      : onChange({ own: { ...own, https: true }, tls: defaults ? { ...tls, redirectHttp: defaults.redirectHttp, hsts: defaults.hsts ? { maxAgeSec: defaults.hstsMaxAgeSec, includeSubdomains: false, preload: false } : null } : tls })
  return (
    <div className="space-y-4">
      <Choice
        label="HTTP to HTTPS and HSTS"
        value={own.https ? 'own' : 'global'}
        onChange={pick}
        options={[{ value: 'global' as const, title: 'Use the global setting', text: describeDefaults(defaults).https || undefined }, { value: 'own' as const, title: 'Set for this website', text: 'Also for subdomains and the browser preload list.' }]}
      />
      {own.https ? (
        <>
          <Toggle label="Send visitors from HTTP to HTTPS" checked={tls.redirectHttp} onChange={(v) => set({ ...tls, redirectHttp: v })} />
          <Toggle
            label="Tell browsers to always use HTTPS (HSTS)"
            hint="Turn this on only when HTTPS works reliably: browsers remember it for a long time."
            checked={!!tls.hsts}
            onChange={(v) => set({ ...tls, hsts: v ? { maxAgeSec: 15552000, includeSubdomains: false, preload: false } : null })}
          />
          {tls.hsts ? (
            <div className="ml-12 grid gap-4 sm:grid-cols-2">
              <NumberField label="Remember for" suffix="days" min={1} value={hstsDays(tls.hsts.maxAgeSec)} onChange={(v) => set({ ...tls, hsts: { ...tls.hsts!, maxAgeSec: v * 86400 } })} />
              <div className="space-y-3 pt-5">
                <Toggle label="Include subdomains" checked={tls.hsts.includeSubdomains} onChange={(v) => set({ ...tls, hsts: { ...tls.hsts!, includeSubdomains: v, preload: v ? tls.hsts!.preload : false } })} />
                <Toggle
                  label="Allow the browser preload list"
                  hint="Needs subdomains included and at least 365 days; turning this on sets both. It only allows the listing: you still submit the domain at hstspreload.org, and getting off the list again takes months."
                  checked={tls.hsts.preload}
                  onChange={(v) => set({ ...tls, hsts: v ? { maxAgeSec: Math.max(tls.hsts!.maxAgeSec, 31536000), includeSubdomains: true, preload: true } : { ...tls.hsts!, preload: false } })}
                />
              </div>
            </div>
          ) : null}
        </>
      ) : <DefaultsLink />}
      <SelectField label="Oldest TLS version accepted" value={tls.minVersion || '1.2'} onChange={(v) => set({ ...tls, minVersion: v })} options={[{ value: '1.2', label: 'TLS 1.2 (works with all current devices)' }, { value: '1.3', label: 'TLS 1.3 only' }]} className="max-w-sm" />
    </div>
  )
}

// The HTTPS rules under Settings.
export function DefaultTLSFields({ value, onChange }: { value: SiteDefaults; onChange: (d: SiteDefaults) => void }) {
  return (
    <div className="space-y-4">
      <Toggle label="Send visitors from HTTP to HTTPS" checked={value.redirectHttp} onChange={(v) => onChange({ ...value, redirectHttp: v })} />
      <Toggle label="Tell browsers to always use HTTPS (HSTS)" hint="Turn this on only when HTTPS works reliably on every website that follows this setting: browsers remember it for a long time." checked={value.hsts} onChange={(v) => onChange({ ...value, hsts: v })} />
      {value.hsts ? (
        <div className="ml-12 max-w-[220px]">
          <NumberField label="Remember for" name="siteDefaults.hstsMaxAgeSec" suffix="days" min={1} max={730} value={hstsDays(value.hstsMaxAgeSec)} onChange={(v) => onChange({ ...value, hstsMaxAgeSec: v * 86400 })} />
        </div>
      ) : null}
    </div>
  )
}

// ---- upstream pools ----

export const blankPool: Pool = { name: '', strategy: 'round_robin', upstreams: [{ url: '', weight: 1 }], health: null, passive: { maxFails: 3, cooldownSec: 30 }, tls: null, h2c: false, sticky: null }

export function PoolFields({ value: p, set }: { value: Pool; set: (patch: Partial<Pool>) => void }) {
  const ups = p.upstreams ?? []
  const setUp = (i: number, patch: Partial<Upstream>) => set({ upstreams: ups.map((u, j) => (j === i ? { ...u, ...patch } : u)) })
  const https = ups.some((u) => u.url.startsWith('https://'))
  return (
    <>
      <TextField label="Name" name="name" value={p.name} onChange={(v) => set({ name: v })} placeholder="My app" autoFocus />
      <div>
        <div className="mb-1 text-[12px] font-medium text-muted">Servers</div>
        <div className="space-y-2">
          {ups.map((u, i) => (
            <div key={i} className="rounded-card border border-line p-3">
              <div className="flex gap-2">
                <TextField label="Address" name={`upstreams[${i}].url`} value={u.url} onChange={(v) => setUp(i, { url: v })} placeholder="http://192.168.1.20:3000" mono className="min-w-0 flex-1" />
                <NumberField label="Weight" min={1} max={100} value={u.weight ?? 1} onChange={(v) => setUp(i, { weight: v })} className="w-20" />
                <div className="pt-5"><IconButton icon={X} label="Remove server" disabled={ups.length <= 1} onClick={() => set({ upstreams: ups.filter((_, j) => j !== i) })} /></div>
              </div>
              <div className="mt-2.5 flex flex-wrap gap-x-6 gap-y-2">
                <Toggle label="Backup" hint="Used only when the others are down." checked={!!u.backup} onChange={(v) => setUp(i, { backup: v })} />
                <Toggle label="Drain" hint="Finish running requests, take no new ones." checked={!!u.drain} onChange={(v) => setUp(i, { drain: v })} />
              </div>
            </div>
          ))}
          <Button small icon={Plus} onClick={() => set({ upstreams: [...ups, { url: '', weight: 1 }] })}>Add server</Button>
        </div>
      </div>
      {ups.length > 1 ? (
        <SelectField label="How requests are spread" value={p.strategy} onChange={(v) => set({ strategy: v })} options={[
          { value: 'round_robin', label: 'In turn (round robin)' }, { value: 'weighted', label: 'By weight' },
          { value: 'least_conn', label: 'To the server with the fewest open requests' }, { value: 'ip_hash', label: 'Same visitor, same server (by address)' },
        ]} />
      ) : null}
      <SelectField
        label="How Wabby checks the servers"
        hint={p.health ? 'Wabby requests a page on each server and stops sending visitors to one that fails.' : p.noCheck ? 'Wabby does not know whether a server is up. It only notices when a visitor’s request fails.' : 'Every 10 seconds Wabby opens a connection to each server. A server that refuses it twice in a row is marked down and gets no visitors until it answers again.'}
        value={p.health ? 'http' : p.noCheck ? 'none' : 'connect'}
        onChange={(v) => set(v === 'http'
          ? { noCheck: false, health: p.health ?? { path: '/', intervalSec: 10, timeoutSec: 3, expectMin: 200, expectMax: 399, unhealthyThreshold: 3, healthyThreshold: 2 } }
          : { noCheck: v === 'none', health: null })}
        options={[
          { value: 'connect', label: 'Open a connection (is the server there?)' },
          { value: 'http', label: 'Request a page (is the app well?)' },
          { value: 'none', label: 'Do not check' },
        ]}
      />
      {p.health ? (
        <div className="grid gap-4 sm:grid-cols-3">
          <TextField label="Path" name="health.path" value={p.health.path} onChange={(v) => set({ health: { ...p.health!, path: v } })} mono className="sm:col-span-3" />
          <NumberField label="Every" suffix="s" min={2} value={p.health.intervalSec} onChange={(v) => set({ health: { ...p.health!, intervalSec: v } })} />
          <NumberField label="Give up after" suffix="s" min={1} value={p.health.timeoutSec} onChange={(v) => set({ health: { ...p.health!, timeoutSec: v } })} />
          <NumberField label="Failures before down" min={1} value={p.health.unhealthyThreshold} onChange={(v) => set({ health: { ...p.health!, unhealthyThreshold: v } })} />
          <NumberField label="Lowest good status" min={100} max={599} value={p.health.expectMin} onChange={(v) => set({ health: { ...p.health!, expectMin: v } })} />
          <NumberField label="Highest good status" min={100} max={599} value={p.health.expectMax} onChange={(v) => set({ health: { ...p.health!, expectMax: v } })} />
          <NumberField label="Successes before up" min={1} value={p.health.healthyThreshold} onChange={(v) => set({ health: { ...p.health!, healthyThreshold: v } })} />
        </div>
      ) : null}
      <details className="rounded-card border border-line">
        <summary className="cursor-pointer px-3 py-2.5 font-medium">Advanced</summary>
        <div className="space-y-4 border-t border-line p-3">
          <Toggle label="Keep a visitor on the same server (cookie)" checked={!!p.sticky} onChange={(v) => set({ sticky: v ? { cookieName: 'wabby_route', ttlSec: 3600 } : null })} />
          <Toggle label="Upstream speaks HTTP/2 without TLS (h2c)" hint="Needed for gRPC servers that do not use TLS." checked={!!p.h2c} onChange={(v) => set({ h2c: v })} />
          <Toggle
            label="Stop using a server that keeps failing"
            hint="Without regular checks: after a few failed requests the server rests for a while."
            checked={!!p.passive}
            onChange={(v) => set({ passive: v ? { maxFails: 3, cooldownSec: 30 } : null })}
          />
          {https || p.tls ? (
            <div className="space-y-4 rounded-card border border-line p-3">
              <div className="font-medium">HTTPS to the servers</div>
              <TextField label="Name on the server's certificate" hint="Leave empty to use the host name in the address." value={p.tls?.serverName ?? ''} onChange={(v) => set({ tls: { ...(p.tls ?? {}), serverName: v } })} mono />
              <TextArea label="Trust this certificate authority (PEM)" hint="For servers with a private certificate. Leave empty for public certificates." mono rows={3} value={p.tls?.caPem ?? ''} onChange={(v) => set({ tls: { ...(p.tls ?? {}), caPem: v } })} />
              <Toggle label="Do not check the server's certificate" hint="Unsafe: anyone on the path could read or change the traffic. Prefer trusting the server's CA above." checked={!!p.tls?.insecureSkipVerify} onChange={(v) => set({ tls: { ...(p.tls ?? {}), insecureSkipVerify: v } })} />
              {p.tls?.insecureSkipVerify ? <Notice tone="warn" title="Certificate checking is off for this pool" /> : null}
            </div>
          ) : null}
        </div>
      </details>
    </>
  )
}

// ---- one route of a website ----

export const blankRoute = (type: Route['action']['type'] = 'proxy'): Route => ({
  name: '', match: { path: '/', pathType: 'prefix' },
  action: type === 'static' ? { type, static: { root: managedRoot, index: ['index.html'], compress: true } } : type === 'proxy' ? { type, proxy: { poolId: '' } } : type === 'redirect' ? { type, redirect: { to: '', code: 302, preservePath: true, preserveQuery: true } } : type === 'fastcgi' ? { type, fastcgi: { address: 'php:9000', scriptRoot: '/var/www/html', root: managedRoot, index: 'index.php' } } : type === 'console' ? { type, console: {} } : { type, fixed: { status: 404, body: '', contentType: 'text/plain; charset=utf-8' } },
})

export function describeRoute(r: Route, poolName: (id: string) => string): string {
  const a = r.action
  switch (a.type) {
    case 'proxy': return `Proxy to ${poolName(a.proxy?.poolId ?? '')}`
    case 'static': return `Files from ${a.static?.root === managedRoot ? 'the site folder' : a.static?.root}${a.static?.spa ? ' (single-page app)' : ''}`
    case 'redirect': return `Redirect to ${a.redirect?.to} (${a.redirect?.code})`
    case 'fastcgi': return `PHP at ${a.fastcgi?.address}`
    case 'fixed': return `Fixed answer ${a.fixed?.status}`
    case 'console': return 'The Wabby console'
  }
}

export function RootField({ value, onChange, label = 'Folder' }: { value: string; onChange: (v: string) => void; label?: string }) {
  const managed = value.startsWith(managedRoot)
  const [browse, setBrowse] = useState(false)
  return (
    <div className="space-y-3">
      <SelectField label={label} value={managed ? 'managed' : 'mount'}
        onChange={v => onChange(v === 'managed' ? managedRoot : '/mounts/')}
        options={[
          {value: 'managed', label: 'Managed by Wabby', hint: 'Upload files or a ZIP in the console and keep previous releases.'},
          {value: 'mount', label: 'Mounted folder', hint: 'Choose a server folder mounted below /mounts.'},
        ]}
      />
      {managed ? (
        <details open={value !== managedRoot || undefined}><summary>Subfolder {value !== managedRoot ? value.slice(managedRoot.length) : '(optional)'}</summary>
        <TextField label="Subfolder (optional)" hint="For example dist, when the pages are not at the top of the site folder." value={value.slice(managedRoot.length).replace(/^\//, '')} onChange={(v) => onChange(v ? `${managedRoot}/${v.replace(/^\/+/, '')}` : managedRoot)} mono /></details>
      ) : (
        <div className="flex items-end gap-2">
          <TextField label="Path inside the container" name="root" value={value} onChange={onChange} mono className="min-w-0 flex-1" />
          <Button onClick={() => setBrowse(true)}>Browse</Button>
        </div>
      )}
      <MountBrowser open={browse} onClose={() => setBrowse(false)} onPick={(p) => (onChange(p), setBrowse(false))} />
    </div>
  )
}

function MountBrowser({ open, onClose, onPick }: { open: boolean; onClose: () => void; onPick: (path: string) => void }) {
  const [path, setPath] = useState('.')
  const q = useQuery({ queryKey: ['mounts', path], queryFn: () => get<{ base: string; path: string; folders: { name: string }[]; files: number }>('/system/mounts' + qs({ path })), enabled: open })
  const full = q.data ? (q.data.path === '.' ? q.data.base : `${q.data.base}/${q.data.path}`) : ''
  return (
    <Dialog open={open} onClose={onClose} title="Choose a mounted folder" footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!q.data || q.data.path === '.'} onClick={() => onPick(full)}>Use this folder</Button></>}>
      <Load q={q} rows={3}>
        {(d) => (
          <div>
            <div className="mb-2 flex items-center gap-2">
              <IconButton icon={ArrowUp} label="Up" disabled={d.path === '.'} onClick={() => setPath(d.path.includes('/') ? d.path.slice(0, d.path.lastIndexOf('/')) : '.')} />
              <Code>{full}</Code>
              <span className="ml-auto text-[12px] text-muted">{d.files} files here</span>
            </div>
            {d.folders.length === 0 ? (
              <p className="py-6 text-center text-muted">{d.path === '.' ? 'Nothing is mounted below /mounts. Add a line under volumes in docker-compose.yaml, for example ./my-site:/mounts/my-site:ro, then start Wabby again.' : 'No subfolders.'}</p>
            ) : (
              <ul className="max-h-72 divide-y divide-line overflow-y-auto rounded-card border border-line">
                {d.folders.map((f) => (
                  <li key={f.name}>
                    <button type="button" className="flex w-full items-center gap-2.5 px-3 py-2 text-left hover:bg-raised" onClick={() => setPath(d.path === '.' ? f.name : `${d.path}/${f.name}`)}>
                      <Folder size={16} className="text-muted" aria-hidden />
                      {f.name}
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </Load>
    </Dialog>
  )
}

export function RouteFields({ value: r, onChange, index }: { value: Route; onChange: (r: Route) => void; index: number }) {
  const { isAdmin } = useAuth()
  const look = useLookups()
  const a = r.action
  const setAction = (patch: any) => onChange({ ...r, action: { ...a, [a.type]: { ...(a as any)[a.type], ...patch } } })
  const pre = `routes[${index}].`
  return (
    <div className="space-y-4">
      <div className="grid gap-4 sm:grid-cols-[1fr_180px]">
        <TextField label="Path" name={pre + 'match.path'} value={r.match.path} onChange={(v) => onChange({ ...r, match: { ...r.match, path: v } })} mono hint={r.match.pathType === 'regex' ? 'A regular expression, matched against the whole path.' : undefined} />
        <SelectField label="Matches" value={r.match.pathType} onChange={(v) => onChange({ ...r, match: { ...r.match, pathType: v as any } })} options={[{ value: 'prefix', label: 'This path and below' }, { value: 'exact', label: 'Exactly this path' }, { value: 'regex', label: 'Regular expression' }]} />
      </div>
      <SelectField
        label="What happens"
        value={a.type}
        onChange={(v) => onChange({ ...r, action: blankRoute(v as any).action })}
        options={[
          { value: 'proxy', label: 'Pass to an upstream (reverse proxy)' }, { value: 'static', label: 'Serve files' }, { value: 'fastcgi', label: 'Run PHP (FastCGI)' },
          { value: 'redirect', label: 'Redirect' }, { value: 'fixed', label: 'Answer with a fixed status' },
          ...(isAdmin || a.type === 'console' ? [{ value: 'console', label: 'Open the Wabby console' }] : []),
        ]}
      />
      {a.type === 'console' ? <Notice tone="info">Requests go to this console, so it can be opened at this website's address with HTTPS, which passkeys need. Only administrators can set this up.</Notice> : null}
      {a.type === 'proxy' && a.proxy ? (
        <>
          <SelectField label="Upstream pool" name={pre + 'action.proxy.poolId'} value={a.proxy.poolId} onChange={(v) => setAction({ poolId: v })} options={look.poolOptions} hint={look.pools.length === 0 ? 'Create a pool under Upstreams first.' : undefined} />
          <Toggle label="Remove the path prefix before passing on" hint={`A request for ${r.match.path.replace(/\/$/, '')}/users reaches the upstream as /users.`} checked={!!a.proxy.stripPrefix} onChange={(v) => setAction({ stripPrefix: v })} />
          <details className="rounded-card border border-line">
            <summary className="cursor-pointer px-3 py-2.5 font-medium">Advanced</summary>
            <div className="grid gap-4 border-t border-line p-3 sm:grid-cols-2">
              <SelectField label="Host header sent to the upstream" value={a.proxy.hostPolicy || 'preserve'} onChange={(v) => setAction({ hostPolicy: v })} options={[{ value: 'preserve', label: "The visitor's host name" }, { value: 'upstream', label: "The upstream's own address" }, { value: 'custom', label: 'A fixed name' }]} />
              {a.proxy.hostPolicy === 'custom' ? <TextField label="Fixed host name" value={a.proxy.customHost ?? ''} onChange={(v) => setAction({ customHost: v })} mono /> : <div />}
              <NumberField label="Connect timeout" suffix="s" min={0} hint="0 uses the default (10 s)." value={a.proxy.connectTimeoutSec ?? 0} onChange={(v) => setAction({ connectTimeoutSec: v })} />
              <NumberField label="Wait for the first byte" suffix="s" min={0} hint="0 uses the default (60 s)." value={a.proxy.responseHeaderTimeoutSec ?? 0} onChange={(v) => setAction({ responseHeaderTimeoutSec: v })} />
              <NumberField label="Retries on another server" min={0} max={5} hint="Only for requests that are safe to repeat." value={a.proxy.retries ?? 0} onChange={(v) => setAction({ retries: v })} />
            </div>
          </details>
          <Toggle
            label="Cache answers"
            hint="Wabby answers repeated requests itself instead of asking the upstream again. It follows what the upstream says in Cache-Control and never keeps answers that set cookies, are marked private, or belong to a signed-in request. Memory, disk and clearing are under Settings, Cache."
            checked={!!a.proxy.cache}
            onChange={(v) => setAction({ cache: v ? { ttlSec: 0 } : null })}
          />
          {a.proxy.cache ? (
            <NumberField label="Keep answers that say nothing about caching for" suffix="s" min={0} max={2592000} hint="0 keeps only what the upstream marks as cacheable. Use a value only for content that is the same for every visitor." value={a.proxy.cache.ttlSec} onChange={(v) => setAction({ cache: { ttlSec: v } })} className="ml-12 max-w-80" />
          ) : null}
          <p className="text-[12px] text-muted">WebSocket, server-sent events and gRPC pass through without extra settings.</p>
        </>
      ) : null}
      {a.type === 'static' && a.static ? (
        <>
          <RootField value={a.static.root} onChange={(v) => setAction({ root: v })} />
          <Toggle label="Single-page app" hint="Unknown paths get index.html, so the app's own router can handle them." checked={!!a.static.spa} onChange={(v) => setAction({ spa: v })} />
          <Toggle label="Compress text files" checked={!!a.static.compress} onChange={(v) => setAction({ compress: v })} />
          <details className="rounded-card border border-line">
            <summary className="cursor-pointer px-3 py-2.5 font-medium">Advanced</summary>
            <div className="space-y-4 border-t border-line p-3">
              <ListField label="Index files" value={a.static.index} onChange={(v) => setAction({ index: v })} rows={2} />
              <TextField label="Page for “not found”" hint="A file in the folder, for example 404.html." value={a.static.errorDocument ?? ''} onChange={(v) => setAction({ errorDocument: v })} mono />
              <TextField label="Cache-Control header" hint="For example public, max-age=3600. Empty lets browsers decide." value={a.static.cacheControl ?? ''} onChange={(v) => setAction({ cacheControl: v })} mono />
              <Toggle label="Use ready-made .br and .gz files when present" checked={!!a.static.precompressed} onChange={(v) => setAction({ precompressed: v })} />
              <Toggle label="Remove the path prefix when looking up files" checked={!!a.static.stripPrefix} onChange={(v) => setAction({ stripPrefix: v })} />
            </div>
          </details>
        </>
      ) : null}
      {a.type === 'fastcgi' && a.fastcgi ? (
        <>
          <Notice tone="info">PHP runs in its own container (for example php:fpm). Both containers must see the same files.</Notice>
          <TextField label="FastCGI address" name={pre + 'action.fastcgi.address'} hint="host:port, or unix:/path/to/socket" value={a.fastcgi.address} onChange={(v) => setAction({ address: v })} mono />
          <RootField label="The files, as Wabby sees them" value={a.fastcgi.root} onChange={(v) => setAction({ root: v })} />
          <TextField label="The same folder, as the PHP container sees it" name={pre + 'action.fastcgi.scriptRoot'} value={a.fastcgi.scriptRoot} onChange={(v) => setAction({ scriptRoot: v })} mono />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField label="Front controller" value={a.fastcgi.index ?? 'index.php'} onChange={(v) => setAction({ index: v })} mono />
            <NumberField label="Timeout" suffix="s" min={0} hint="0 uses the default (60 s)." value={a.fastcgi.timeoutSec ?? 0} onChange={(v) => setAction({ timeoutSec: v })} />
          </div>
        </>
      ) : null}
      {a.type === 'redirect' && a.redirect ? (
        <>
          <TextField label="Send visitors to" name={pre + 'action.redirect.to'} value={a.redirect.to} onChange={(v) => setAction({ to: v })} placeholder="https://example.com/new" mono />
          <div className="grid gap-4 sm:grid-cols-2">
            <SelectField label="Kind" value={String(a.redirect.code)} onChange={(v) => setAction({ code: Number(v) })} options={redirectCodes} />
            <div className="space-y-3 pt-1">
              <Toggle label="Keep the path" checked={!!a.redirect.preservePath} onChange={(v) => setAction({ preservePath: v })} />
              <Toggle label="Keep the query string" checked={!!a.redirect.preserveQuery} onChange={(v) => setAction({ preserveQuery: v })} />
            </div>
          </div>
        </>
      ) : null}
      {a.type === 'fixed' && a.fixed ? (
        <>
          <div className="grid gap-4 sm:grid-cols-2">
            <NumberField label="Status" min={200} max={599} value={a.fixed.status} onChange={(v) => setAction({ status: v })} />
            <TextField label="Content type" value={a.fixed.contentType ?? ''} onChange={(v) => setAction({ contentType: v })} mono />
          </div>
          <TextArea label="Body" value={a.fixed.body ?? ''} onChange={(v) => setAction({ body: v })} mono />
        </>
      ) : null}
      <details className="rounded-card border border-line">
        <summary className="cursor-pointer px-3 py-2.5 font-medium">Limits, protection and headers for this route</summary>
        <div className="space-y-4 border-t border-line p-3">
          <TextField label="Label (optional)" value={r.name ?? ''} onChange={(v) => onChange({ ...r, name: v })} />
          <ListField label="Only these methods" hint="One per line, for example GET. Empty means all." value={r.match.methods} onChange={(v) => onChange({ ...r, match: { ...r.match, methods: v.map((m) => m.toUpperCase()) } })} rows={2} />
          <div className="grid gap-4 sm:grid-cols-2">
            <SelectField label="Security profile" value={r.profileId ?? ''} onChange={(v) => onChange({ ...r, profileId: v })} options={look.profileOptions("Same as the website's")} />
            <SelectField label="Sign-in protection" value={r.accessPolicyId ?? ''} onChange={(v) => onChange({ ...r, accessPolicyId: v })} options={[...look.policyOptions("Same as the website's"), { value: 'none', label: 'None for this route' }]} />
          </div>
          <NumberField label="Largest upload" suffix="MB" min={0} hint="0 uses the global limit." value={Math.round((r.maxBodyBytes ?? 0) / 1048576)} onChange={(v) => onChange({ ...r, maxBodyBytes: v * 1048576 })} className="max-w-48" />
          <KeyValueField label="Add or replace request headers (sent to the upstream)" keyLabel="Header" value={r.requestHeaders?.set} onChange={(v) => onChange({ ...r, requestHeaders: { ...(r.requestHeaders ?? {}), set: v } })} />
          <KeyValueField label="Add or replace response headers (sent to the visitor)" keyLabel="Header" value={r.responseHeaders?.set} onChange={(v) => onChange({ ...r, responseHeaders: { ...(r.responseHeaders ?? {}), set: v } })} />
          <ListField label="Remove response headers" value={r.responseHeaders?.remove} onChange={(v) => onChange({ ...r, responseHeaders: { ...(r.responseHeaders ?? {}), remove: v } })} rows={2} placeholder="X-Powered-By" />
        </div>
      </details>
    </div>
  )
}

export const redirectCodes = [
  { value: '301', label: '301 Permanent' }, { value: '302', label: '302 Temporary' }, { value: '307', label: '307 Temporary, same method' }, { value: '308', label: '308 Permanent, same method' },
]

export const blankSite: Site = {
  name: '', enabled: true, type: 'static', domains: [], tls: { enabled: false, redirectHttp: false, hsts: null }, own: { https: false, errorPage: false }, certMode: 'auto', acmeChallenge: 'http-01', dnsProviderId: '', keyType: 'ec256',
  routes: [], profileId: '', accessPolicyId: '', allowEncodedSlashes: false, accessLog: true, notes: '',
}

// ---- files and releases of a website ----

type Entry = { name: string; type: 'file' | 'dir' | 'link'; size: number; modTime: string; editable: boolean }

export function FileManager({ siteId }: { siteId: string }) {
  const { canFiles } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const [path, setPath] = useState('.')
  const [edit, setEdit] = useState<{ path: string; text: string; isNew: boolean } | null>(null)
  const [remove, setRemove] = useState<Entry | null>(null)
  const [rename, setRename] = useState<{ from: string; to: string } | null>(null)
  const [mkdir, setMkdir] = useState<string | null>(null)
  const [progress, setProgress] = useState<number | null>(null)
  const input = useRef<HTMLInputElement>(null)
  const folderInput = useRef<HTMLInputElement>(null)
  const base = `/sites/${siteId}/files`
  const q = useQuery({ queryKey: ['files', siteId, path], queryFn: () => get<{ path: string; release: number; entries: Entry[]; folder?: string }>(base + qs({ path })) })
  const refresh = () => qc.invalidateQueries({ queryKey: ['files', siteId] })
  const join = (name: string) => (path === '.' ? name : `${path}/${name}`)
  const act = useMutation({ mutationFn: (fn: () => Promise<any>) => fn(), onSuccess: refresh, onError: (e) => toast(errText(e), 'bad') })
  useEffect(() => setPath('.'), [siteId])

  const doUpload = async (files: FileList | File[]) => {
    const fd = new FormData()
    // A file from a chosen folder carries its path inside that folder; the server keeps it.
    for (const f of Array.from(files)) fd.append('file', f, f.webkitRelativePath || f.name)
    setProgress(0)
    try {
      const r = await upload('POST', `${base}/upload${qs({ path })}`, fd, setProgress)
      toast(`${r.files} file${r.files === 1 ? '' : 's'} uploaded. They are live now.`)
      refresh()
    } catch (e) {
      toast(errText(e), 'bad')
    } finally {
      setProgress(null)
      if (folderInput.current) folderInput.current.value = ''
      if (input.current) input.current.value = ''
    }
  }
  const openFile = async (e: Entry) => {
    if (e.editable) {
      try {
        const text = await get<string>(`${base}/content${qs({ path: join(e.name), text: 1 })}`, { raw: true })
        setEdit({ path: join(e.name), text, isNew: false })
      } catch (err) {
        toast(errText(err), 'bad')
      }
    } else window.open(`/api/v1${base}/content${qs({ path: join(e.name) })}`)
  }
  const crumbs = path === '.' ? [] : path.split('/')
  return (
    <div
      onDragOver={(e) => canFiles && e.preventDefault()}
      onDrop={(e) => {
        if (!canFiles) return
        e.preventDefault()
        if (e.dataTransfer.files.length) doUpload(e.dataTransfer.files)
      }}
    >
      <div className="flex flex-wrap items-center gap-2 border-b border-line p-3">
        <nav aria-label="Folder" className="flex min-w-0 flex-1 flex-wrap items-center gap-1 font-mono text-[13px]">
          <button type="button" className="rounded px-1 hover:bg-raised" onClick={() => setPath('.')}>site</button>
          {crumbs.map((c, i) => (
            <span key={i} className="flex items-center gap-1">
              <span className="text-muted">/</span>
              <button type="button" className="rounded px-1 hover:bg-raised" onClick={() => setPath(crumbs.slice(0, i + 1).join('/'))}>{c}</button>
            </span>
          ))}
        </nav>
        {q.data ? <Badge tone="muted" icon={false}>Release {q.data.release}</Badge> : null}
        {q.data?.folder ? <span className="font-mono text-[12px] text-muted" title="The website's folder on the server, under the sites folder">sites/{q.data.folder}</span> : null}
        {canFiles ? (
          <>
            <input ref={input} type="file" multiple hidden onChange={(e) => e.target.files?.length && doUpload(e.target.files)} />
            <input ref={folderInput} type="file" multiple hidden aria-label="Folder to upload" {...({ webkitdirectory: '' } as object)} onChange={(e) => e.target.files?.length && doUpload(e.target.files)} />
            <Button small icon={Upload} busy={progress !== null} onClick={() => input.current?.click()}>{progress !== null ? `${progress}%` : 'Upload files'}</Button>
            <Button small icon={FolderUp} disabled={progress !== null} onClick={() => folderInput.current?.click()}>Upload folder</Button>
            <Button small icon={FilePlus2} onClick={() => setEdit({ path: join('new-file.html'), text: '', isNew: true })}>New file</Button>
            <Button small icon={FolderPlus} onClick={() => setMkdir('')}>New folder</Button>
          </>
        ) : null}
      </div>
      <Load q={q}>
        {(d) => (
          <DataTable<Entry>
            rows={d.entries}
            rowKey={(e) => e.name}
            pageSize={50}
            empty={<EmptyState icon={Folder} title="This folder is empty">{canFiles ? 'Drop files here, or use Upload.' : undefined}</EmptyState>}
            columns={[
              {
                key: 'name', header: 'Name', sort: (e) => (e.type === 'dir' ? '0' : '1') + e.name.toLowerCase(),
                cell: (e) => (
                  <button type="button" className="flex items-center gap-2.5 text-left hover:underline" onClick={() => (e.type === 'dir' ? setPath(join(e.name)) : openFile(e))}>
                    {e.type === 'dir' ? <Folder size={16} className="text-accent" aria-hidden /> : <FileIcon size={16} className="text-muted" aria-hidden />}
                    <span className="font-mono text-[13px]">{e.name}</span>
                    {e.type === 'link' ? <Badge tone="warn">Link (not served)</Badge> : null}
                  </button>
                ),
              },
              { key: 'size', header: 'Size', align: 'right', sort: (e) => e.size, cell: (e) => (e.type === 'dir' ? '' : fmtBytes(e.size)), width: '110px' },
              { key: 'mod', header: 'Changed', sort: (e) => e.modTime, cell: (e) => <span title={utc(e.modTime)}>{ago(e.modTime)}</span>, width: '150px', hideBelow: 'md' },
              {
                key: 'menu', header: '', align: 'right', width: '56px',
                cell: (e) => (
                  <RowMenu
                    items={[
                      { label: 'Edit', icon: Pencil, onClick: () => openFile(e), hidden: !e.editable || !canFiles },
                      { label: 'Download', icon: Download, onClick: () => window.open(`/api/v1${base}/content${qs({ path: join(e.name) })}`), hidden: e.type !== 'file' },
                      { label: 'Rename or move', icon: Copy, onClick: () => setRename({ from: join(e.name), to: join(e.name) }), hidden: !canFiles },
                      { label: 'Delete', icon: Trash2, danger: true, onClick: () => setRemove(e), hidden: !canFiles },
                    ]}
                  />
                ),
              },
            ]}
          />
        )}
      </Load>
      <Dialog
        open={!!edit}
        onClose={() => setEdit(null)}
        width={900}
        title={edit?.isNew ? 'New file' : `Edit ${edit?.path}`}
        footer={
          <>
            <Button onClick={() => setEdit(null)}>Cancel</Button>
            {canFiles ? <Button variant="primary" busy={act.isPending} onClick={() => edit && act.mutate(() => put(`${base}/content${qs({ path: edit.path })}`, edit.text), { onSuccess: () => (toast('Saved. The change is live.'), setEdit(null)) })}>Save</Button> : null}
          </>
        }
      >
        {edit ? (
          <div className="space-y-3">
            {edit.isNew ? <TextField label="Path" value={edit.path} onChange={(v) => setEdit({ ...edit, path: v })} mono /> : null}
            <TextArea label="Content" value={edit.text} onChange={(v) => setEdit({ ...edit, text: v })} mono rows={22} readOnly={!canFiles} />
          </div>
        ) : null}
      </Dialog>
      <Dialog open={mkdir !== null} onClose={() => setMkdir(null)} title="New folder" width={420} footer={<><Button onClick={() => setMkdir(null)}>Cancel</Button><Button variant="primary" disabled={!mkdir} onClick={() => act.mutate(() => post(`${base}/mkdir`, { path: join(mkdir!) }), { onSuccess: () => setMkdir(null) })}>Create</Button></>}>
        <TextField label="Name" value={mkdir ?? ''} onChange={setMkdir} mono autoFocus />
      </Dialog>
      <Dialog open={!!rename} onClose={() => setRename(null)} title="Rename or move" width={480} footer={<><Button onClick={() => setRename(null)}>Cancel</Button><Button variant="primary" onClick={() => rename && act.mutate(() => post(`${base}/rename`, rename), { onSuccess: () => setRename(null) })}>Save</Button></>}>
        {rename ? <TextField label="New path inside the site" value={rename.to} onChange={(v) => setRename({ ...rename, to: v })} mono autoFocus /> : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title={remove?.type === 'dir' ? 'Delete folder?' : 'Delete file?'} name={remove ? join(remove.name) : ''} busy={act.isPending} onConfirm={() => remove && act.mutate(() => del(`${base}${qs({ path: join(remove.name) })}`), { onSuccess: () => setRemove(null) })}>
        {remove?.type === 'dir' ? 'The folder and everything in it is removed from the live site at once.' : 'The file is removed from the live site at once.'} To be able to go back, create a release first.
      </ConfirmDialog>
    </div>
  )
}

type Release = { number: number; createdAt: string; author: string; note: string; size: number; files: number; source: string; active: boolean }

export function Releases({ siteId }: { siteId: string }) {
  const { canFiles } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const input = useRef<HTMLInputElement>(null)
  const [note, setNote] = useState('')
  const [progress, setProgress] = useState<number | null>(null)
  const [remove, setRemove] = useState<Release | null>(null)
  const [fetching, setFetching] = useState(false)
  const [job, setJob] = useState<string | null>(null)
  const base = `/sites/${siteId}/releases`
  const q = useQuery({ queryKey: ['releases', siteId], queryFn: () => get<Release[]>(base) })
  const refresh = () => (qc.invalidateQueries({ queryKey: ['releases', siteId] }), qc.invalidateQueries({ queryKey: ['files', siteId] }))
  const act = useMutation({ mutationFn: (fn: () => Promise<any>) => fn(), onSuccess: refresh, onError: (e) => toast(errText(e), 'bad') })
  const uploadZip = async (f: File) => {
    setProgress(0)
    try {
      const r = await upload('POST', base + qs({ note: note || f.name }), f, setProgress)
      toast(`Release ${r.number} created. Activate it to make it live.`)
      setNote('')
      refresh()
    } catch (e) {
      toast(errText(e), 'bad')
    } finally {
      setProgress(null)
      if (input.current) input.current.value = ''
    }
  }
  return (
    <div>
      {canFiles ? (
        <div className="flex flex-wrap items-end gap-2 border-b border-line p-3">
          <TextField label="Note for the next release" value={note} onChange={setNote} placeholder="What changed" className="min-w-48 flex-1" />
          <input ref={input} type="file" accept=".zip,application/zip" hidden onChange={(e) => e.target.files?.[0] && uploadZip(e.target.files[0])} />
          <Button icon={Upload} busy={progress !== null} onClick={() => input.current?.click()}>{progress !== null ? `${progress}%` : 'Upload ZIP as a release'}</Button>
          <Button icon={CloudDownload} onClick={() => setFetching(true)}>Download a ZIP</Button>
          <Button icon={Copy} onClick={() => act.mutate(() => post(base + qs({ copy: 1, note: note || 'Copy of the live release' })), { onSuccess: (r: any) => (toast(`Release ${r.number} created as a copy.`), setNote('')) })}>Copy the live release</Button>
        </div>
      ) : null}
      <Load q={q}>
        {(rows) => (
          <DataTable<Release>
            rows={rows}
            rowKey={(r) => r.number}
            empty={<EmptyState icon={Rocket} title="No releases yet" />}
            columns={[
              { key: 'n', header: 'Release', cell: (r) => <span className="flex items-center gap-2 font-medium tnum">#{r.number}{r.active ? <Badge tone="ok">Live</Badge> : null}</span>, width: '130px' },
              { key: 'note', header: 'Note', cell: (r) => r.note || <span className="text-muted">—</span> },
              { key: 'src', header: 'From', cell: (r) => ({ zip: 'ZIP upload', url: 'Download', copy: 'Copy', git: 'Git', initial: 'Starter page', starter: 'Starter page' } as Record<string, string>)[r.source] ?? r.source, hideBelow: 'md' },
              { key: 'size', header: 'Size', align: 'right', cell: (r) => `${r.files} files · ${fmtBytes(r.size)}`, hideBelow: 'md' },
              { key: 'when', header: 'Created', cell: (r) => <span title={utc(r.createdAt)}>{fmtDate(r.createdAt)} by {r.author}</span>, hideBelow: 'lg' },
              {
                key: 'act', header: '', align: 'right',
                cell: (r) =>
                  canFiles && !r.active ? (
                    <span className="inline-flex gap-1.5">
                      <Button small icon={Play} onClick={() => act.mutate(() => post(`${base}/${r.number}/activate`), { onSuccess: () => toast(`Release ${r.number} is live.`) })}>Make live</Button>
                      <IconButton icon={Trash2} label={`Delete release ${r.number}`} onClick={() => setRemove(r)} />
                    </span>
                  ) : null,
              },
            ]}
          />
        )}
      </Load>
      <DownloadZipDialog open={fetching} base={base} note={note} onClose={() => setFetching(false)} onStarted={(id) => (setFetching(false), setNote(''), setJob(id))} />
      <JobDialog id={job} title="Download" onClose={() => (setJob(null), refresh())} />
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete release?" name={remove ? `Release ${remove.number}` : ''} busy={act.isPending} onConfirm={() => remove && act.mutate(() => del(`${base}/${remove.number}`), { onSuccess: () => setRemove(null) })}>
        Its files are deleted. The live release is not affected.
      </ConfirmDialog>
    </div>
  )
}

function DownloadZipDialog({ open, base, note, onClose, onStarted }: { open: boolean; base: string; note: string; onClose: () => void; onStarted: (job: string) => void }) {
  const [url, setUrl] = useState('')
  const [token, setToken] = useState('')
  const [activate, setActivate] = useState(false)
  const start = useMutation({
    mutationFn: () => post<{ id: string }>(base, { url: url.trim(), token, note, activate }),
    onSuccess: (j) => (setUrl(''), setToken(''), onStarted(j.id)),
  })
  return (
    <Dialog open={open} onClose={onClose} title="Download a ZIP as a release" width={560}>
      <FormErrors error={start.error}>
        <div className="space-y-4">
          <p>Wabby downloads the file and unpacks it into a new release, for example a ZIP that a CI workflow attached to a GitHub Release.</p>
          <TextField label="Address" name="url" value={url} onChange={setUrl} placeholder="https://github.com/you/site/releases/download/v1.0/site.zip" mono />
          <SecretField label="Access token (optional)" hint="Sent once with this download and not kept. For a private GitHub repository, use the asset's API address (api.github.com/repos/…/releases/assets/…)." value={token} onChange={setToken} />
          <Toggle label="Make it live at once" checked={activate} onChange={setActivate} />
          <p className="text-[13px] text-muted">Only HTTPS. Addresses on this machine are refused. The file may not be larger than the upload limit in Settings.</p>
          <div className="flex gap-2 border-t border-line pt-4">
            <Button variant="primary" icon={CloudDownload} busy={start.isPending} disabled={!url.trim()} onClick={() => start.mutate()}>Download</Button>
            <Button onClick={onClose}>Cancel</Button>
          </div>
          <SaveError error={start.error} />
        </div>
      </FormErrors>
    </Dialog>
  )
}

export function SecretNote({ children }: { children: ReactNode }) {
  return <p className="text-[12px] text-muted">{children}</p>
}

export { SecretField }
