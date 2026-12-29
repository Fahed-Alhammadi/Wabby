import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AppWindow, ArrowUp, Braces, ChevronRight, CodeXml, Copy, CornerUpRight, Download, Eye, File as FileIcon, FileArchive, FileImage, FilePlus2, FileText, FileType, FileX,
  Files as FilesIcon, Fingerprint, Folder, FolderOpen, FolderPlus, FolderTree, FolderUp, Gauge, GitBranch, Globe, Link2, MessageSquareText, Palette, Pencil, Play, Plug, Plus,
  RefreshCw, Rocket, Scale, Settings2, ShieldCheck, ShieldOff, SlidersHorizontal, Trash2, Upload, UserRoundCheck, X, CircleHelp,
} from 'lucide-react'
import { del, get, post, put, qs, upload } from './api'
import type { AccessPolicy, Certificate, DNSProvider, ErrorPage, Pool, Profile, RateLimit, Res, Route, Site, SiteDefaults, SiteOwn, SiteTLS, Upstream, UpstreamStatus } from './api'
import { managedRoot, useEngine, useAuth, useJob, useList, useRemove, useSave } from './data'
import type { Kind } from './data'
import { ago, clone, cls, fmtBytes, fmtDate, fmtMs, fmtNum, utc } from './lib'
import {
  Badge, Button, Choice, Code, ConfirmDialog, DataTable, Dialog, Disclosure, EmptyState, Field, FormErrors, Hint, IconButton, KeyValueField, ListField, Load, Notice, NumberField,
  RowMenu, SaveError, SecretField, SelectField, TextArea, TextField, Toggle, errText, useToast,
} from './ui'
import { Status } from './status'
import type { StatusKey } from './status'
import type { Tone as IconTone } from './CategoryIcon'

// ---- generic editing ----

export function useDraft<T>(initial: T): [T, (patch: Partial<T>) => void, (v: T) => void] {
  const [v, setV] = useState<T>(initial)
  return [v, (patch) => setV((old) => ({ ...old, ...patch })), setV]
}

type EditProps<T> = {
  kind: Kind; item: Res<T> | 'new' | null; blank: T; noun: string; onClose: () => void; width?: number; icon?: LucideIcon; tone?: IconTone; description?: ReactNode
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

function EditForm<T>({ kind, item, blank, noun, onClose, children, width = 640, onSaved, icon, tone, description }: EditProps<T> & { item: Res<T> | 'new' }) {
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
      icon={icon}
      tone={tone}
      description={description}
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
        <div className="space-y-5">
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

// shownCert is the certificate that browsers get at a name (servedCert in the console's code). A website
// that uses an imported one no longer shows the one that Wabby made for it, unless there is no other.
export function shownCert(name: string, certs: Certificate[] | undefined, site?: Res<Site>): Certificate | undefined {
  const retired = (c: Certificate) => site?.data.certMode === 'manual' && c.source === 'internal' && (c.siteId === site.id || (!c.siteId && !c.autoRenew))
  const at = (list: Certificate[]) => {
    const wild = '*' + name.slice(name.indexOf('.'))
    const last = (d: string) => list.filter((c) => c.status === 'valid' && c.domains.includes(d)).sort((a, b) => Date.parse(b.notAfter) - Date.parse(a.notAfter))[0]
    return last(name) ?? last(wild)
  }
  return at((certs ?? []).filter((c) => !retired(c))) ?? at(certs ?? [])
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
const pageOptions: { value: PageKind; icon: LucideIcon; title: string; text: string }[] = [
  { value: 'text', icon: MessageSquareText, title: 'Short text', text: 'One line with the error and the request ID.' },
  { value: 'page', icon: FileText, title: 'Wabby page', text: 'A plain, friendly page. Follows light and dark mode.' },
  { value: 'own', icon: CodeXml, title: 'My own page', text: 'Your HTML, kept in the configuration.' },
]
const pageHint = 'Put styles inside the page. {{status}}, {{title}}, {{message}} and {{request_id}} are filled in. The same page is used for maintenance mode. Scripts in it cannot read cookies or use the website for the visitor.'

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
        options={[{ value: 'global' as const, icon: Globe, title: 'Use the global setting', text: defaults ? `Now: ${describeDefaults(defaults).page}.` : undefined }, ...pageOptions]}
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
    <>
      <Choice
        label="HTTP to HTTPS and HSTS"
        value={own.https ? 'own' : 'global'}
        onChange={pick}
        options={[{ value: 'global' as const, icon: Globe, title: 'Use the global setting', text: describeDefaults(defaults).https || undefined }, { value: 'own' as const, icon: SlidersHorizontal, title: 'Set for this website', text: 'Also for subdomains and the browser preload list.' }]}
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
            <>
              <NumberField label="Remember for" suffix="days" min={1} value={hstsDays(tls.hsts.maxAgeSec)} onChange={(v) => set({ ...tls, hsts: { ...tls.hsts!, maxAgeSec: v * 86400 } })} />
              <Toggle label="Include subdomains" checked={tls.hsts.includeSubdomains} onChange={(v) => set({ ...tls, hsts: { ...tls.hsts!, includeSubdomains: v, preload: v ? tls.hsts!.preload : false } })} />
              <Toggle
                label="Allow the browser preload list"
                hint="Getting off the list again takes months. Needs subdomains included and at least 365 days; turning this on sets both. It only allows the listing: you still submit the domain at hstspreload.org."
                checked={tls.hsts.preload}
                onChange={(v) => set({ ...tls, hsts: v ? { maxAgeSec: Math.max(tls.hsts!.maxAgeSec, 31536000), includeSubdomains: true, preload: true } : { ...tls.hsts!, preload: false } })}
              />
            </>
          ) : null}
        </>
      ) : <DefaultsLink />}
      <SelectField label="Oldest TLS version accepted" value={tls.minVersion || '1.2'} onChange={(v) => set({ ...tls, minVersion: v })} options={[{ value: '1.2', label: 'TLS 1.2 (works with all current devices)' }, { value: '1.3', label: 'TLS 1.3 only' }]} />
    </>
  )
}

// The HTTPS rules under Settings.
export function DefaultTLSFields({ value, onChange }: { value: SiteDefaults; onChange: (d: SiteDefaults) => void }) {
  return (
    <>
      <Toggle label="Send visitors from HTTP to HTTPS" checked={value.redirectHttp} onChange={(v) => onChange({ ...value, redirectHttp: v })} />
      <Toggle label="Tell browsers to always use HTTPS (HSTS)" hint="Turn this on only when HTTPS works reliably on every website that follows this setting: browsers remember it for a long time." checked={value.hsts} onChange={(v) => onChange({ ...value, hsts: v })} />
      {value.hsts ? (
        <NumberField label="Remember for" name="siteDefaults.hstsMaxAgeSec" suffix="days" min={1} max={730} value={hstsDays(value.hstsMaxAgeSec)} onChange={(v) => onChange({ ...value, hstsMaxAgeSec: v * 86400 })} />
      ) : null}
    </>
  )
}

// ---- upstream pools ----

export const blankPool: Pool = { name: '', strategy: 'round_robin', upstreams: [{ url: '', weight: 1 }], health: null, passive: { maxFails: 3, cooldownSec: 30 }, tls: null, h2c: false, sticky: null }

/** The last checks of a server as small bars, oldest first. */
export function HealthDots({ history }: { history?: boolean[] }) {
  if (!history?.length) return null
  return (
    <span className="inline-flex items-center gap-[2px]" aria-label={`Last ${history.length} checks: ${history.filter(Boolean).length} passed`} role="img">
      {history.slice(-20).map((ok, i) => <span key={i} className={cls('h-3.5 w-[3px] rounded-full', ok ? 'bg-ok/80' : 'bg-bad')} />)}
    </span>
  )
}

type ServerState = { url: string; of: StatusKey; title?: string; backup?: boolean; live?: UpstreamStatus }

const plainUrl = (u: string) => u.trim().replace(/\/+$/, '').toLowerCase()

/** What the engine knows about each server of a pool. A server nothing has checked is never shown as up. */
export function useServerStates() {
  const engine = useEngine()
  return (pool: Res<Pool>): ServerState[] => {
    const known = engine.data?.status?.upstreams.filter((u) => u.poolId === pool.id) ?? []
    const checks = !!pool.data.health || !pool.data.noCheck
    return pool.data.upstreams.map((u) => {
      const live = known.find((k) => k.upstreamId === u.id && plainUrl(k.url) === plainUrl(u.url))
      const own = { url: u.url, backup: u.backup, live }
      if (!engine.data?.online) return { ...own, of: 'unknown' }
      if (!live) return { ...own, of: 'notPublished', title: 'This server is only in the draft. Publish to use it.' }
      if (live.draining) return { ...own, of: 'draining' }
      if (!live.checked) return checks ? { ...own, of: 'checking' } : { ...own, of: 'notChecked', title: 'Checks are turned off for this pool, so Wabby does not know.' }
      return live.healthy ? { ...own, of: 'up' } : { ...own, of: 'down', title: live.lastError }
    })
  }
}

/** The state of a whole pool, from what is published. */
export function PoolStatus({ pool, one = 'Up' }: { pool: Res<Pool> | undefined; one?: string }) {
  const engine = useEngine()
  if (!engine.data?.online || !pool) return <Status of="unknown" />
  const ups = engine.data.status?.upstreams.filter((u) => u.poolId === pool.id) ?? []
  if (!ups.length) return <Status of="notPublished" />
  if (ups.every((u) => !u.checked)) return pool.data.health || !pool.data.noCheck ? <Status of="checking" /> : <Status of="notChecked" title="Checks are turned off for this pool, so Wabby does not know." />
  const up = ups.filter((u) => u.checked && u.healthy).length
  if (up === ups.length) return <Status of="up">{ups.length > 1 ? 'All up' : one}</Status>
  if (up === 0 && ups.every((u) => u.checked)) return <Status of="down" title={ups[0]?.lastError}>{ups.length > 1 ? 'All down' : 'Down'}</Status>
  return <Status of="partly">{up} of {ups.length} up</Status>
}

/** The servers of a pool, each with its own state. `quiet` leaves out the words where the state of the pool beside it already says the same. */
export function ServerList({ servers, quiet }: { servers: ServerState[]; quiet?: boolean }) {
  return (
    <ul className="divide-y divide-line/60">
      {servers.map((s, i) => (
        <li key={i} className="flex items-center gap-x-4 py-3 first:pt-0 last:pb-0">
          <div className="min-w-0 flex-1">
            <div className="font-data truncate font-medium" title={s.url}>{s.url}{s.backup ? <span className="ml-2 text-[12px] font-normal text-muted">Backup</span> : null}</div>
            {s.of === 'down' && s.title ? <div className="w-hint truncate" title={s.title}>{s.title}</div> : null}
          </div>
          {s.live?.checked ? (
            <span className="hidden shrink-0 items-center gap-2.5 sm:flex">
              <HealthDots history={s.live.history} />
              {s.of === 'up' ? <span className="min-w-12 text-right text-[12.5px] text-muted tnum" title="Time the last check took">{fmtMs(s.live.latencyMs)}</span> : null}
            </span>
          ) : null}
          {quiet && s.live ? null : <Status of={s.of} title={s.title} />}
        </li>
      ))}
    </ul>
  )
}

export function PoolFields({ value: p, set }: { value: Pool; set: (patch: Partial<Pool>) => void }) {
  const ups = p.upstreams ?? []
  const setUp = (i: number, patch: Partial<Upstream>) => set({ upstreams: ups.map((u, j) => (j === i ? { ...u, ...patch } : u)) })
  const https = ups.some((u) => u.url.startsWith('https://'))
  const [tlsOpen] = useState(!!(p.tls?.caPem || p.tls?.serverName || p.tls?.insecureSkipVerify))
  const extras = [p.sticky ? 'Same server by cookie' : '', p.h2c ? 'HTTP/2 without TLS' : '', p.passive ? '' : 'Failing servers stay in use'].filter(Boolean).join(', ')
  return (
    <>
      <TextField label="Name" name="name" value={p.name} onChange={(v) => set({ name: v })} placeholder="My app" autoFocus />
      <section aria-label="Servers">
        <div className="mb-2 flex items-center gap-3">
          <h3 className="field-label flex-1 text-[13.5px] font-medium">Servers</h3>
          <Button small variant="ghost" icon={Plus} onClick={() => set({ upstreams: [...ups, { url: '', weight: 1 }] })}>Add server</Button>
        </div>
        <ol className="space-y-2.5">
          {ups.map((u, i) => (
            <li key={i} className="rounded-card border border-line">
              <div className="flex items-start gap-3 p-4">
                <TextField label="Address" name={`upstreams[${i}].url`} value={u.url} onChange={(v) => setUp(i, { url: v })} placeholder="http://192.168.1.20:3000" mono className="min-w-0 flex-1" />
                <NumberField label="Weight" min={1} max={100} value={u.weight ?? 1} onChange={(v) => setUp(i, { weight: v })} className="w-20" />
                {ups.length > 1 ? <div className="flex h-(--w-ctl) items-center self-start [margin-top:27px]"><IconButton icon={X} label="Remove server" onClick={() => set({ upstreams: ups.filter((_, j) => j !== i) })} /></div> : null}
              </div>
              <div className="grid gap-x-8 gap-y-3 border-t border-line px-4 py-3 sm:grid-cols-2">
                <Toggle label="Backup" hint="Used only when the others are down." checked={!!u.backup} onChange={(v) => setUp(i, { backup: v })} />
                <Toggle label="Drain" hint="Finishes running requests, takes no new ones." checked={!!u.drain} onChange={(v) => setUp(i, { drain: v })} />
              </div>
            </li>
          ))}
        </ol>
      </section>
      {ups.length > 1 ? (
        <Choice label="How requests are spread" value={p.strategy} onChange={(v) => set({ strategy: v })} options={[
          { value: 'round_robin', icon: RefreshCw, title: 'In turn', text: 'Each server gets the next request.' },
          { value: 'weighted', icon: Scale, title: 'By weight', text: 'A higher weight gets more requests.' },
          { value: 'least_conn', icon: Gauge, title: 'Least busy', text: 'The server with the fewest open requests.' },
          { value: 'ip_hash', icon: Fingerprint, title: 'Same visitor, same server', text: 'Chosen by the visitor’s address.' },
        ]} />
      ) : null}
      <div>
        <Choice
          label="How Wabby checks the servers"
          columns={3}
          value={p.health ? 'http' : p.noCheck ? 'none' : 'connect'}
          onChange={(v: 'http' | 'none' | 'connect') => set(v === 'http'
            ? { noCheck: false, health: p.health ?? { path: '/', intervalSec: 10, timeoutSec: 3, expectMin: 200, expectMax: 399, unhealthyThreshold: 3, healthyThreshold: 2 } }
            : { noCheck: v === 'none', health: null })}
          options={[
            { value: 'connect', icon: Plug, title: 'Open a connection', text: 'Is the server there? Every 10 seconds.' },
            { value: 'http', icon: FileText, title: 'Request a page', text: 'Is the app well? You choose the page.' },
            { value: 'none', icon: CircleHelp, title: 'Do not check', text: 'Wabby does not know if it is up.' },
          ]}
        />
        <Hint className="mt-2.5">{p.health ? 'A server that fails gets no visitors until it is well again.' : p.noCheck ? 'A problem only shows when a visitor’s request fails.' : 'A server that refuses twice in a row gets no visitors until it answers again.'}</Hint>
      </div>
      {p.health ? (
        <div className="space-y-4 rounded-card border border-line p-4">
          <TextField label="Path" name="health.path" value={p.health.path} onChange={(v) => set({ health: { ...p.health!, path: v } })} mono />
          <div className="grid grid-cols-2 items-end gap-4">
            <NumberField label="Every" suffix="s" min={2} value={p.health.intervalSec} onChange={(v) => set({ health: { ...p.health!, intervalSec: v } })} />
            <NumberField label="Give up after" suffix="s" min={1} value={p.health.timeoutSec} onChange={(v) => set({ health: { ...p.health!, timeoutSec: v } })} />
            <NumberField label="Failures before down" min={1} value={p.health.unhealthyThreshold} onChange={(v) => set({ health: { ...p.health!, unhealthyThreshold: v } })} />
            <NumberField label="Successes before up" min={1} value={p.health.healthyThreshold} onChange={(v) => set({ health: { ...p.health!, healthyThreshold: v } })} />
            <NumberField label="Lowest good status" min={100} max={599} value={p.health.expectMin} onChange={(v) => set({ health: { ...p.health!, expectMin: v } })} />
            <NumberField label="Highest good status" min={100} max={599} value={p.health.expectMax} onChange={(v) => set({ health: { ...p.health!, expectMax: v } })} />
          </div>
        </div>
      ) : null}
      <div className="space-y-2.5">
        {https || p.tls ? (
          <Disclosure title="HTTPS to the servers" hint={p.tls?.insecureSkipVerify ? 'Certificate checking is off' : p.tls?.caPem ? 'Own certificate authority' : 'Certificate is checked'} open={tlsOpen}>
            <TextField label="Name on the server's certificate" hint="Leave empty to use the host name in the address." value={p.tls?.serverName ?? ''} onChange={(v) => set({ tls: { ...(p.tls ?? {}), serverName: v } })} mono />
            <TextArea label="Trust this certificate authority (PEM)" hint="For servers with a private certificate. Leave empty for public certificates." mono rows={3} value={p.tls?.caPem ?? ''} onChange={(v) => set({ tls: { ...(p.tls ?? {}), caPem: v } })} />
            <Toggle label="Do not check the server's certificate" hint="Unsafe: anyone on the path could read or change the traffic. Prefer trusting the server's CA above." checked={!!p.tls?.insecureSkipVerify} onChange={(v) => set({ tls: { ...(p.tls ?? {}), insecureSkipVerify: v } })} />
            {p.tls?.insecureSkipVerify ? <Notice tone="warn" title="Certificate checking is off for this pool" /> : null}
          </Disclosure>
        ) : null}
        <Disclosure title="Advanced" hint={extras || 'Cookies, HTTP/2, failing servers'}>
          <Toggle label="Keep a visitor on the same server (cookie)" checked={!!p.sticky} onChange={(v) => set({ sticky: v ? { cookieName: 'wabby_route', ttlSec: 3600 } : null })} />
          <Toggle label="Upstream speaks HTTP/2 without TLS (h2c)" hint="Needed for gRPC servers that do not use TLS." checked={!!p.h2c} onChange={(v) => set({ h2c: v })} />
          <Toggle
            label="Stop using a server that keeps failing"
            hint="A server that cannot be reached, or does not answer in time, a few times in a row rests for a while. This works without regular checks."
            checked={!!p.passive}
            onChange={(v) => set({ passive: v ? { maxFails: 3, cooldownSec: 30 } : null })}
          />
        </Disclosure>
      </div>
    </>
  )
}

// ---- one route of a website ----

export const blankRoute = (type: Route['action']['type'] = 'proxy'): Route => ({
  name: '', match: { path: '/', pathType: 'prefix' },
  action: type === 'static' ? { type, static: { root: managedRoot, index: ['index.html'], compress: true } } : type === 'proxy' ? { type, proxy: { poolId: '' } } : type === 'redirect' ? { type, redirect: { to: '', code: 302, preservePath: true, preserveQuery: true } } : type === 'fastcgi' ? { type, fastcgi: { address: 'php:9000', scriptRoot: '/var/www/html', root: managedRoot, index: 'index.php' } } : type === 'console' ? { type, console: {} } : type === 'signin' ? { type, signIn: {} } : { type, fixed: { status: 404, body: '', contentType: 'text/plain; charset=utf-8' } },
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
    case 'signin': return 'The sign-in page'
  }
}

/** Where the files of a website are. Several fields in a row, so a form section can show each as its own row. */
export function RootField({ value, onChange, label = 'Folder' }: { value: string; onChange: (v: string) => void; label?: string }) {
  const managed = value.startsWith(managedRoot)
  const [browse, setBrowse] = useState(false)
  const sub = value.slice(managedRoot.length).replace(/^\//, '')
  const [subOpen] = useState(managed && !!sub)
  return (
    <>
      <Choice label={label} value={managed ? 'managed' : 'mount'} onChange={(v) => onChange(v === 'managed' ? managedRoot : '/mounts/')} options={[
        { value: 'managed', icon: Upload, title: 'Managed by Wabby', text: 'Upload files or a ZIP here. Older versions are kept.' },
        { value: 'mount', icon: FolderTree, title: 'Mounted folder', text: 'A folder of the server, mounted below /mounts.' },
      ]} />
      {managed ? (
        <Disclosure title="Subfolder" hint={sub || 'Optional'} open={subOpen}>
          <TextField label="Subfolder" hint="For example dist, when the pages are not at the top of the site folder." value={sub} onChange={(v) => onChange(v ? `${managedRoot}/${v.replace(/^\/+/, '')}` : managedRoot)} mono />
        </Disclosure>
      ) : (
        <Field label="Path inside the container" name="root">
          {(p) => (
            <div className="flex gap-2">
              <input {...p} value={value} onChange={(e) => onChange(e.target.value)} className="w-input h-(--w-ctl) min-w-0 flex-1 px-3" />
              <Button onClick={() => setBrowse(true)}>Browse</Button>
            </div>
          )}
        </Field>
      )}
      <MountBrowser open={browse} onClose={() => setBrowse(false)} onPick={(p) => (onChange(p), setBrowse(false))} />
    </>
  )
}

const modeWord: Record<string, string> = { off: 'off', detect: 'watches', block: 'blocks' }
// The same words as the tiles under Strictness.
const levelWord: Record<number, string> = { 1: 'standard', 2: 'stricter', 3: 'very strict', 4: 'extreme' }

function rateWords(limits: RateLimit[]): string {
  const [r] = limits
  const per = { 1: 'a second', 60: 'a minute', 3600: 'an hour' }[r?.windowSec]
  // One limit for everything a visitor does can be said as a number. Any other needs its own page.
  if (limits.length === 1 && per && r.key === 'ip' && r.action === 'reject' && !r.pathPrefix && !r.methods?.length) return `${fmtNum(r.requests)} requests ${per}`
  return limits.length ? `${limits.length} rate limit${limits.length === 1 ? '' : 's'}` : ''
}

/** What a security profile does, in one short sentence. It reads the settings, so a changed profile says what it does now. */
export function describeProfile(p: Profile): string {
  return [
    `Firewall ${modeWord[p.waf.mode] ?? p.waf.mode}${p.waf.mode === 'off' ? '' : ` with ${levelWord[p.waf.paranoiaLevel] ?? 'standard'} rules`}`,
    p.bots.mode !== 'off' ? `${p.bots.blockAiCrawlers ? 'bots and AI crawlers' : 'bots'} ${p.bots.mode === 'block' ? 'blocked' : 'watched'}` : '',
    rateWords(p.rateLimits ?? []),
    p.geo.mode !== 'off' ? 'country rule' : '',
    p.autoBan ? 'bans repeat attackers' : '',
  ].filter(Boolean).join(', ') + '.'
}

/** The security profile of a website: tiles that say what each one does, or a list when there are many. */
export function ProfilePicker({ value, onChange, name = 'profileId' }: { value: string; onChange: (id: string) => void; name?: string }) {
  const look = useLookups()
  if (look.profiles.length > 7) return <SelectField label="Security profile" name={name} value={value} onChange={onChange} options={look.profileOptions('None')} />
  const icon = (p: Profile) => (p.waf.mode === 'block' ? ShieldCheck : p.waf.mode === 'detect' ? Eye : SlidersHorizontal)
  return (
    <Choice label="Security profile" name={name} value={value} onChange={onChange} options={[
      { value: '', icon: ShieldOff, title: 'None', text: 'No firewall, rate limits or bot rules.' },
      ...look.profiles.map((p) => ({ value: p.id, icon: icon(p.data), title: p.name, text: describeProfile(p.data) })),
    ]} />
  )
}

function MountBrowser({ open, onClose, onPick }: { open: boolean; onClose: () => void; onPick: (path: string) => void }) {
  const [path, setPath] = useState('.')
  const q = useQuery({ queryKey: ['mounts', path], queryFn: () => get<{ base: string; path: string; folders: { name: string }[]; files: number }>('/system/mounts' + qs({ path })), enabled: open })
  const full = q.data ? (q.data.path === '.' ? q.data.base : `${q.data.base}/${q.data.path}`) : ''
  return (
    <Dialog open={open} onClose={onClose} icon={FolderTree} tone="teal" title="Choose a mounted folder" footer={<><Button onClick={onClose}>Cancel</Button><Button variant="primary" disabled={!q.data || q.data.path === '.'} onClick={() => onPick(full)}>Use this folder</Button></>}>
      <Load q={q} rows={3}>
        {(d) => (
          <div className="overflow-hidden rounded-card border border-line">
            <div className="flex items-center gap-2 border-b border-line px-3 py-2.5">
              <IconButton icon={ArrowUp} label="Up" disabled={d.path === '.'} onClick={() => setPath(d.path.includes('/') ? d.path.slice(0, d.path.lastIndexOf('/')) : '.')} />
              <span className="font-data min-w-0 flex-1 truncate font-medium" title={full}>{full}</span>
              <span className="shrink-0 text-[12.5px] text-muted tnum">{d.files} files here</span>
            </div>
            {d.folders.length === 0 ? (
              <p className="px-6 py-8 text-center text-muted">{d.path === '.' ? 'Nothing is mounted below /mounts. Add a line under volumes in docker-compose.yaml, for example ./my-site:/mounts/my-site:ro, then start Wabby again.' : 'No subfolders.'}</p>
            ) : (
              <ul className="max-h-72 overflow-y-auto p-1.5">
                {d.folders.map((f) => (
                  <li key={f.name}>
                    <button type="button" className="flex w-full items-center gap-3 rounded-input px-2.5 py-2 text-left font-medium hover:bg-raised" onClick={() => setPath(d.path === '.' ? f.name : `${d.path}/${f.name}`)}>
                      <Folder size={17} style={{ color: 'var(--tone-teal-ink)' }} aria-hidden />
                      <span className="min-w-0 flex-1 truncate">{f.name}</span>
                      <ChevronRight size={15} className="text-muted" aria-hidden />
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

const actionTiles: Record<Route['action']['type'], { icon: LucideIcon; title: string; text: string }> = {
  proxy: { icon: AppWindow, title: 'Reverse proxy', text: 'Pass it to an app.' },
  static: { icon: FolderOpen, title: 'Serve files', text: 'Pages from a folder.' },
  fastcgi: { icon: CodeXml, title: 'Run PHP', text: 'Through PHP-FPM.' },
  redirect: { icon: CornerUpRight, title: 'Redirect', text: 'Send to another address.' },
  fixed: { icon: MessageSquareText, title: 'Fixed answer', text: 'A status and a short text.' },
  console: { icon: Settings2, title: 'Wabby console', text: 'Open this console here.' },
  signin: { icon: UserRoundCheck, title: 'Sign-in page', text: "Wabby's own sign-in page." },
}

export function RouteFields({ value: r, onChange, index }: { value: Route; onChange: (r: Route) => void; index: number }) {
  const { isAdmin } = useAuth()
  const look = useLookups()
  const a = r.action
  const setAction = (patch: any) => onChange({ ...r, action: { ...a, [a.type]: { ...(a as any)[a.type], ...patch } } })
  const pre = `routes[${index}].`
  const states = useServerStates()
  const pool = a.type === 'proxy' ? look.pools.find((p) => p.id === a.proxy?.poolId) : undefined
  const types = (['proxy', 'static', 'fastcgi', 'redirect', 'fixed', 'console', 'signin'] as const).filter((t) => (t === 'console' ? isAdmin || a.type === t : t === 'signin' ? a.type === t : true))
  const count = (n: number, word: string) => (n ? `${n} ${word}${n === 1 ? '' : 's'}` : '')
  const own = [
    r.profileId ? look.profileName(r.profileId) : '', r.accessPolicyId === 'none' ? 'No sign-in' : r.accessPolicyId ? 'Own sign-in' : '',
    r.match.methods?.length ? r.match.methods.join(', ') : '', r.maxBodyBytes ? `Uploads up to ${Math.round(r.maxBodyBytes / 1048576)} MB` : '',
  ].filter(Boolean).join(' · ')
  const headers = [
    count(Object.keys(r.requestHeaders?.set ?? {}).length, 'request header'),
    count(Object.keys(r.responseHeaders?.set ?? {}).length + (r.responseHeaders?.remove?.length ?? 0), 'response header'),
  ].filter(Boolean).join(' · ')
  return (
    <div className="space-y-6">
      <div className="grid gap-4 sm:grid-cols-[1fr_210px]">
        <TextField label="Path" name={pre + 'match.path'} value={r.match.path} onChange={(v) => onChange({ ...r, match: { ...r.match, path: v } })} mono hint={r.match.pathType === 'regex' ? 'A regular expression, matched against the whole path.' : undefined} />
        <SelectField label="Matches" value={r.match.pathType} onChange={(v) => onChange({ ...r, match: { ...r.match, pathType: v as any } })} options={[{ value: 'prefix', label: 'This path and below' }, { value: 'exact', label: 'Exactly this path' }, { value: 'regex', label: 'Regular expression' }]} />
      </div>
      <Choice label="What happens" columns={3} value={a.type} onChange={(v) => onChange({ ...r, action: blankRoute(v).action })} options={types.map((t) => ({ value: t, ...actionTiles[t] }))} />
      {a.type === 'console' ? <Notice tone="info">Requests go to this console, so it can be opened at this website's address with HTTPS, which passkeys need. Only administrators can set this up.</Notice> : null}
      {a.type === 'proxy' && a.proxy ? (
        <>
          <div>
            <SelectField label="Upstream pool" name={pre + 'action.proxy.poolId'} value={a.proxy.poolId} onChange={(v) => setAction({ poolId: v })} options={look.poolOptions} hint={look.pools.length === 0 ? 'Create a pool under Upstreams first.' : undefined} />
            {pool ? <div className="mt-2.5 rounded-card border border-line px-4 py-3"><ServerList servers={states(pool)} /></div> : null}
          </div>
          <Toggle label="Remove the path prefix before passing on" hint={`A request for ${r.match.path.replace(/\/$/, '')}/users reaches the app as /users.`} checked={!!a.proxy.stripPrefix} onChange={(v) => setAction({ stripPrefix: v })} />
          <Toggle
            label="Cache answers"
            hint="Wabby answers repeated requests itself instead of asking the app again. It follows what the app says in Cache-Control and never keeps answers that set cookies, are marked private, or belong to a signed-in request. Memory, disk and clearing are under Settings, Cache."
            checked={!!a.proxy.cache}
            onChange={(v) => setAction({ cache: v ? { ttlSec: 0 } : null })}
          />
          {a.proxy.cache ? (
            <NumberField label="Keep answers that say nothing about caching for" suffix="s" min={0} max={2592000} hint="Use a value only for content that is the same for every visitor. 0 keeps only what the app marks as cacheable." value={a.proxy.cache.ttlSec} onChange={(v) => setAction({ cache: { ttlSec: v } })} />
          ) : null}
        </>
      ) : null}
      {a.type === 'static' && a.static ? (
        <>
          <RootField value={a.static.root} onChange={(v) => setAction({ root: v })} />
          <Toggle label="Single-page app" hint="Unknown paths get index.html, so the app's own router can handle them." checked={!!a.static.spa} onChange={(v) => setAction({ spa: v })} />
          <Toggle label="Compress text files" checked={!!a.static.compress} onChange={(v) => setAction({ compress: v })} />
        </>
      ) : null}
      {a.type === 'fastcgi' && a.fastcgi ? (
        <>
          <TextField label="FastCGI address" name={pre + 'action.fastcgi.address'} hint="PHP runs in its own container, for example php:fpm. Write host:port, or unix:/path/to/socket." value={a.fastcgi.address} onChange={(v) => setAction({ address: v })} mono />
          <RootField label="The files, as Wabby sees them" value={a.fastcgi.root} onChange={(v) => setAction({ root: v })} />
          <TextField label="The same folder, as the PHP container sees it" name={pre + 'action.fastcgi.scriptRoot'} hint="Both containers must see the same files." value={a.fastcgi.scriptRoot} onChange={(v) => setAction({ scriptRoot: v })} mono />
          <div className="grid gap-4 sm:grid-cols-2">
            <TextField label="Front controller" value={a.fastcgi.index ?? 'index.php'} onChange={(v) => setAction({ index: v })} mono />
            <NumberField label="Timeout" suffix="s" min={0} hint="How long PHP may stay silent. 0 uses the default (60 s)." value={a.fastcgi.timeoutSec ?? 0} onChange={(v) => setAction({ timeoutSec: v })} />
          </div>
        </>
      ) : null}
      {a.type === 'redirect' && a.redirect ? (
        <>
          <div className="grid gap-4 sm:grid-cols-[1fr_210px]">
            <TextField label="Send visitors to" name={pre + 'action.redirect.to'} value={a.redirect.to} onChange={(v) => setAction({ to: v })} placeholder="https://example.com/new" mono />
            <SelectField label="Kind" value={String(a.redirect.code)} onChange={(v) => setAction({ code: Number(v) })} options={redirectCodes} />
          </div>
          <div className="grid gap-x-10 gap-y-4 sm:grid-cols-2">
            <Toggle label="Keep the path" checked={!!a.redirect.preservePath} onChange={(v) => setAction({ preservePath: v })} />
            <Toggle label="Keep the query string" checked={!!a.redirect.preserveQuery} onChange={(v) => setAction({ preserveQuery: v })} />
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
      <div className="space-y-2.5">
        {a.type === 'proxy' && a.proxy ? (
          <Disclosure title="Connection to the app" hint="Host header, timeouts, retries">
            <div className="grid gap-4 sm:grid-cols-2">
              <SelectField label="Host header sent to the upstream" value={a.proxy.hostPolicy || 'preserve'} onChange={(v) => setAction({ hostPolicy: v })} options={[{ value: 'preserve', label: "The visitor's host name" }, { value: 'upstream', label: "The upstream's own address" }, { value: 'custom', label: 'A fixed name' }]} />
              {a.proxy.hostPolicy === 'custom' ? <TextField label="Fixed host name" value={a.proxy.customHost ?? ''} onChange={(v) => setAction({ customHost: v })} mono /> : <div className="hidden sm:block" />}
              <NumberField label="Connect timeout" suffix="s" min={0} hint="0 uses the default (10 s)." value={a.proxy.connectTimeoutSec ?? 0} onChange={(v) => setAction({ connectTimeoutSec: v })} />
              <NumberField label="Wait for the first byte" suffix="s" min={0} hint="0 means no limit." value={a.proxy.responseHeaderTimeoutSec ?? 0} onChange={(v) => setAction({ responseHeaderTimeoutSec: v })} />
              <NumberField label="Retries on another server" min={0} max={5} hint="Only for requests that are safe to repeat." value={a.proxy.retries ?? 0} onChange={(v) => setAction({ retries: v })} />
            </div>
            <p className="w-hint">WebSocket, server-sent events and gRPC pass through without extra settings.</p>
          </Disclosure>
        ) : null}
        {a.type === 'static' && a.static ? (
          <Disclosure title="File options" hint="Index files, not found page, browser cache">
            <ListField label="Index files" value={a.static.index} onChange={(v) => setAction({ index: v })} rows={2} />
            <TextField label="Page for “not found”" hint="A file in the folder, for example 404.html." value={a.static.errorDocument ?? ''} onChange={(v) => setAction({ errorDocument: v })} mono />
            <TextField label="Cache-Control header" hint="For example public, max-age=3600. Empty lets browsers decide." value={a.static.cacheControl ?? ''} onChange={(v) => setAction({ cacheControl: v })} mono />
            <Toggle label="Use ready-made .br and .gz files when present" checked={!!a.static.precompressed} onChange={(v) => setAction({ precompressed: v })} />
            <Toggle label="Remove the path prefix when looking up files" checked={!!a.static.stripPrefix} onChange={(v) => setAction({ stripPrefix: v })} />
          </Disclosure>
        ) : null}
        <Disclosure title="Limits and protection" hint={own || "Same as the website's"}>
          <div className="grid gap-4 sm:grid-cols-2">
            <SelectField label="Security profile" value={r.profileId ?? ''} onChange={(v) => onChange({ ...r, profileId: v })} options={look.profileOptions("Same as the website's")} />
            <SelectField label="Sign-in protection" value={r.accessPolicyId ?? ''} onChange={(v) => onChange({ ...r, accessPolicyId: v })} options={[...look.policyOptions("Same as the website's"), { value: 'none', label: 'None for this route' }]} />
            <ListField label="Only these methods" hint="For example GET. Empty means all." value={r.match.methods} onChange={(v) => onChange({ ...r, match: { ...r.match, methods: v.map((m) => m.toUpperCase()) } })} rows={2} />
            <NumberField label="Largest upload" suffix="MB" min={0} hint="0 uses the global limit." value={Math.round((r.maxBodyBytes ?? 0) / 1048576)} onChange={(v) => onChange({ ...r, maxBodyBytes: v * 1048576 })} />
          </div>
          <TextField label="Label (optional)" hint="Shown in the list of routes." value={r.name ?? ''} onChange={(v) => onChange({ ...r, name: v })} />
        </Disclosure>
        <Disclosure title="Headers" hint={headers || 'Unchanged'}>
          <KeyValueField label="Add or replace request headers (sent to the upstream)" keyLabel="Header" value={r.requestHeaders?.set} onChange={(v) => onChange({ ...r, requestHeaders: { ...(r.requestHeaders ?? {}), set: v } })} />
          <KeyValueField label="Add or replace response headers (sent to the visitor)" keyLabel="Header" value={r.responseHeaders?.set} onChange={(v) => onChange({ ...r, responseHeaders: { ...(r.responseHeaders ?? {}), set: v } })} />
          <ListField label="Remove response headers" value={r.responseHeaders?.remove} onChange={(v) => onChange({ ...r, responseHeaders: { ...(r.responseHeaders ?? {}), remove: v } })} rows={2} placeholder="X-Powered-By" />
        </Disclosure>
      </div>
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

const fileKinds: [RegExp, LucideIcon, IconTone][] = [
  [/\.(html?|php|xml|vue|svelte)$/i, CodeXml, 'orange'], [/\.(css|scss|less)$/i, Palette, 'blue'], [/\.(m?js|cjs|tsx?|jsx|json|map|wasm|ya?ml|toml)$/i, Braces, 'amber'],
  [/\.(png|jpe?g|gif|webp|avif|svg|ico|bmp)$/i, FileImage, 'purple'], [/\.(woff2?|ttf|otf|eot)$/i, FileType, 'indigo'], [/\.(zip|gz|tgz|br|tar|7z|rar)$/i, FileArchive, 'green'],
  [/\.(md|txt|pdf|docx?|csv|log)$/i, FileText, 'cyan'],
]

/** A quiet tile in the colour of a kind of thing. */
function Tint({ icon: Icon, tone }: { icon: LucideIcon; tone: IconTone }) {
  const ink = `var(--tone-${tone}-ink)`
  return <span className="w-tile-icon" style={{ color: ink, background: `color-mix(in srgb, ${ink} 13%, transparent)` }}><Icon size={17} aria-hidden /></span>
}

function EntryIcon({ entry: e }: { entry: Entry }) {
  if (e.type === 'dir') return <Tint icon={Folder} tone="teal" />
  if (e.type === 'link') return <Tint icon={Link2} tone="amber" />
  const kind = fileKinds.find(([re]) => re.test(e.name))
  return <Tint icon={kind?.[1] ?? FileIcon} tone={kind?.[2] ?? 'slate'} />
}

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
  const [dragging, setDragging] = useState(false)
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
      className="relative"
      onDragOver={(e) => {
        if (!canFiles) return
        e.preventDefault()
        if (e.dataTransfer.types.includes('Files')) setDragging(true)
      }}
      onDragLeave={(e) => !e.currentTarget.contains(e.relatedTarget as Node | null) && setDragging(false)}
      onDrop={(e) => {
        setDragging(false)
        if (!canFiles) return
        e.preventDefault()
        if (e.dataTransfer.files.length) doUpload(e.dataTransfer.files)
      }}
    >
      {dragging ? (
        <div className="pointer-events-none absolute inset-1.5 z-10 grid place-items-center rounded-card border-2 border-dashed border-primary-ink bg-float/95">
          <span className="flex items-center gap-3 text-[15px] font-semibold"><Upload size={20} className="text-primary-ink" aria-hidden />Drop to upload{path === '.' ? '' : ` to ${path}`}</span>
        </div>
      ) : null}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3 px-5 pt-5 pb-4">
        <Tint icon={FolderOpen} tone="teal" />
        <div className="min-w-0 flex-1 basis-40">
          <h2 className="display text-[17px] leading-6 font-semibold">Live files</h2>
          <p className="w-hint flex flex-wrap items-center gap-x-2">
            {q.data ? <span>Version {q.data.release}</span> : null}
            {q.data?.folder ? <><span aria-hidden>·</span><span title="The website's folder on the server, under the sites folder">sites/{q.data.folder}</span></> : null}
          </p>
        </div>
        {canFiles ? (
          <div className="flex flex-wrap items-center gap-2">
            <input ref={input} type="file" multiple hidden onChange={(e) => e.target.files?.length && doUpload(e.target.files)} />
            <input ref={folderInput} type="file" multiple hidden aria-label="Folder to upload" {...({ webkitdirectory: '' } as object)} onChange={(e) => e.target.files?.length && doUpload(e.target.files)} />
            <Button small variant="ghost" icon={FilePlus2} onClick={() => setEdit({ path: join('new-file.html'), text: '', isNew: true })}>New file</Button>
            <Button small variant="ghost" icon={FolderPlus} onClick={() => setMkdir('')}>New folder</Button>
            <Button small icon={FolderUp} disabled={progress !== null} onClick={() => folderInput.current?.click()}>Upload folder</Button>
            <Button small variant="primary" icon={Upload} busy={progress !== null} onClick={() => input.current?.click()}>{progress !== null ? `${progress}%` : 'Upload files'}</Button>
          </div>
        ) : null}
      </div>
      <div className="h-0.5" aria-hidden>{progress !== null ? <div className="h-full bg-primary transition-[width]" style={{ width: `${progress}%` }} /> : null}</div>
      {crumbs.length ? (
        <nav aria-label="Folder" className="flex min-w-0 flex-wrap items-center gap-0.5 border-t border-line px-4 py-2.5 font-medium">
          <button type="button" className="rounded-input px-1.5 py-1 text-primary-ink hover:bg-raised" onClick={() => setPath('.')}>site</button>
          {crumbs.map((c, i) => (
            <span key={i} className="flex items-center gap-0.5">
              <ChevronRight size={14} className="text-muted" aria-hidden />
              <button type="button" aria-current={i === crumbs.length - 1 ? 'page' : undefined} className={cls('rounded-input px-1.5 py-1 hover:bg-raised', i < crumbs.length - 1 && 'text-primary-ink')} onClick={() => setPath(crumbs.slice(0, i + 1).join('/'))}>{c}</button>
            </span>
          ))}
        </nav>
      ) : null}
      <Load q={q}>
        {(d) => (
          <DataTable<Entry>
            rows={d.entries}
            rowKey={(e) => e.name}
            pageSize={50}
            empty={<EmptyState icon={Folder} title="This folder is empty">{canFiles ? 'Drop files here, or use Upload files.' : undefined}</EmptyState>}
            columns={[
              {
                key: 'name', header: 'Name', sort: (e) => (e.type === 'dir' ? '0' : '1') + e.name.toLowerCase(),
                cell: (e) => (
                  <button type="button" className="group flex items-center gap-3 text-left" onClick={() => (e.type === 'dir' ? setPath(join(e.name)) : openFile(e))}>
                    <EntryIcon entry={e} />
                    <span className="font-data font-medium break-all group-hover:underline">{e.name}</span>
                    {e.type === 'link' ? <Badge tone="warn">Link (not served)</Badge> : null}
                  </button>
                ),
              },
              { key: 'size', header: 'Size', align: 'right', sort: (e) => e.size, cell: (e) => (e.type === 'dir' ? '' : <span className="whitespace-nowrap text-muted">{fmtBytes(e.size)}</span>), width: '110px' },
              { key: 'mod', header: 'Changed', sort: (e) => e.modTime, cell: (e) => <span className="text-muted" title={utc(e.modTime)}>{ago(e.modTime)}</span>, width: '150px', hideBelow: 'md' },
              {
                key: 'menu', header: '', align: 'right', width: '56px',
                cell: (e) => (
                  <RowMenu
                    label={`Actions for ${e.name}`}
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
      {canFiles && q.data?.entries.length ? <p className="w-hint border-t border-line px-5 py-3">Changes are live at once. Drop files here to upload them to this folder.</p> : null}
      <Dialog
        icon={edit?.isNew ? FilePlus2 : FileText}
        tone="teal"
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
      <Dialog icon={FolderPlus} tone="teal" open={mkdir !== null} onClose={() => setMkdir(null)} title="New folder" width={420} footer={<><Button onClick={() => setMkdir(null)}>Cancel</Button><Button variant="primary" disabled={!mkdir} onClick={() => act.mutate(() => post(`${base}/mkdir`, { path: join(mkdir!) }), { onSuccess: () => setMkdir(null) })}>Create</Button></>}>
        <TextField label="Name" value={mkdir ?? ''} onChange={setMkdir} mono autoFocus />
      </Dialog>
      <Dialog icon={Pencil} tone="teal" open={!!rename} onClose={() => setRename(null)} title="Rename or move" width={480} footer={<><Button onClick={() => setRename(null)}>Cancel</Button><Button variant="primary" onClick={() => rename && act.mutate(() => post(`${base}/rename`, rename), { onSuccess: () => setRename(null) })}>Save</Button></>}>
        {rename ? <TextField label="New path inside the site" value={rename.to} onChange={(v) => setRename({ ...rename, to: v })} mono autoFocus /> : null}
      </Dialog>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title={remove?.type === 'dir' ? 'Delete folder?' : 'Delete file?'} name={remove ? join(remove.name) : ''} busy={act.isPending} onConfirm={() => remove && act.mutate(() => del(`${base}${qs({ path: join(remove.name) })}`), { onSuccess: () => setRemove(null) })}>
        {remove?.type === 'dir' ? 'The folder and everything in it is removed from the live site at once.' : 'The file is removed from the live site at once.'} To be able to go back, save a copy of the live site first.
      </ConfirmDialog>
    </div>
  )
}

type Release = { number: number; createdAt: string; author: string; note: string; size: number; files: number; source: string; active: boolean }

/** The files of a website and, below them, its versions: one place for both. */
export function SiteFiles({ siteId }: { siteId: string }) {
  return (
    <>
      <section className="overflow-hidden rounded-card border border-line bg-surface shadow-card"><FileManager siteId={siteId} /></section>
      <section className="mt-9">
        <h2 className="display text-[18px] font-semibold">Versions</h2>
        <Hint className="mb-4 max-w-[76ch]">Complete copies of the site that you can switch to and back from. Making a version live switches the whole site in one step. Save a copy before a big change, because edits to the files above are live at once.</Hint>
        <Releases siteId={siteId} />
      </section>
    </>
  )
}

const sources: Record<string, [string, LucideIcon, IconTone]> = {
  zip: ['ZIP upload', FileArchive, 'green'], url: ['Download', Download, 'cyan'], copy: ['Saved copy', FilesIcon, 'blue'], git: ['Git', GitBranch, 'indigo'],
  initial: ['Starter page', FileText, 'slate'], starter: ['Starter page', FileText, 'slate'],
}
const firstVersions = 8

export function Releases({ siteId }: { siteId: string }) {
  const { canFiles } = useAuth()
  const qc = useQueryClient()
  const toast = useToast()
  const input = useRef<HTMLInputElement>(null)
  const [note, setNote] = useState('')
  const [progress, setProgress] = useState<number | null>(null)
  const [remove, setRemove] = useState<Release | null>(null)
  const [all, setAll] = useState(false)
  const base = `/sites/${siteId}/releases`
  const q = useQuery({ queryKey: ['releases', siteId], queryFn: () => get<Release[]>(base) })
  const refresh = () => (qc.invalidateQueries({ queryKey: ['releases', siteId] }), qc.invalidateQueries({ queryKey: ['files', siteId] }))
  const act = useMutation({ mutationFn: (fn: () => Promise<any>) => fn(), onSuccess: refresh, onError: (e) => toast(errText(e), 'bad') })
  const uploadZip = async (f: File) => {
    setProgress(0)
    try {
      const r = await upload('POST', base + qs({ note: note || f.name }), f, setProgress)
      toast(r.replacedStarter ? `Version 1 uploaded in place of the starter page. It is live.` : r.active ? `Version ${r.number} uploaded and live.` : `Version ${r.number} uploaded. Make it live when you are ready.`)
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
      <div className="overflow-hidden rounded-card border border-line bg-surface shadow-card">
        {canFiles ? (
          <div className="flex flex-wrap items-end gap-2.5 border-b border-line px-5 py-4">
            <TextField label="Note for the next version" value={note} onChange={setNote} placeholder="What changed" className="min-w-48 flex-1 basis-56" />
            <input ref={input} type="file" accept=".zip,application/zip" hidden onChange={(e) => e.target.files?.[0] && uploadZip(e.target.files[0])} />
            <Button icon={Copy} onClick={() => act.mutate(() => post(base + qs({ copy: 1, note: note || 'Saved copy of the live site' })), { onSuccess: (r: any) => (toast(`Version ${r.number} saved. You can go back to it at any time.`), setNote('')) })}>Save a copy of the live site</Button>
            <Button icon={Upload} busy={progress !== null} onClick={() => input.current?.click()}>{progress !== null ? `${progress}%` : 'Upload a new version (ZIP)'}</Button>
          </div>
        ) : null}
        <Load q={q}>
          {(rows) => rows.length === 0 ? <EmptyState icon={Rocket} title="No versions yet" /> : (
            <>
              <ul className="w-rows">
                {(all ? rows : rows.slice(0, firstVersions)).map((r) => {
                  const [from, icon, tone] = sources[r.source] ?? [r.source, FileX, 'slate']
                  return (
                    <li key={r.number} className="flex-wrap sm:flex-nowrap">
                      <Tint icon={icon} tone={tone} />
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2 font-semibold tnum">Version {r.number}</div>
                        <div className="w-hint truncate" title={r.note}>{r.source === 'copy' && r.note ? r.note : [from, r.note].filter(Boolean).join(' · ')}</div>
                      </div>
                      <div className="w-hint hidden shrink-0 text-right tnum md:block">
                        <div title={utc(r.createdAt)}>{fmtDate(r.createdAt)}, {r.author}</div>
                        <div>{r.files} {r.files === 1 ? 'file' : 'files'} · {fmtBytes(r.size)}</div>
                      </div>
                      {r.active ? <span className={cls('flex shrink-0 justify-end', canFiles && 'sm:w-[146px]')}><Badge tone="ok">Live</Badge></span> : canFiles ? (
                        <span className="flex shrink-0 justify-end gap-1.5 sm:w-[146px]">
                          <Button small icon={Play} onClick={() => act.mutate(() => post(`${base}/${r.number}/activate`), { onSuccess: () => toast(`Version ${r.number} is live.`) })}>Make live</Button>
                          <IconButton icon={Trash2} label={`Delete version ${r.number}`} onClick={() => setRemove(r)} />
                        </span>
                      ) : null}
                    </li>
                  )
                })}
              </ul>
              {rows.length > firstVersions ? <div className="border-t border-line p-2 text-center"><Button small variant="ghost" onClick={() => setAll(!all)}>{all ? 'Show fewer' : `Show all ${rows.length} versions`}</Button></div> : null}
            </>
          )}
        </Load>
      </div>
      <ConfirmDialog open={!!remove} onClose={() => setRemove(null)} title="Delete version?" name={remove ? `Version ${remove.number}` : ''} busy={act.isPending} onConfirm={() => remove && act.mutate(() => del(`${base}/${remove.number}`), { onSuccess: () => setRemove(null) })}>
        Its files are deleted. The live site is not affected.
      </ConfirmDialog>
    </div>
  )
}

export function SecretNote({ children }: { children: ReactNode }) {
  return <p className="w-hint">{children}</p>
}

export { SecretField }
